package claude

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/keep"
)

// managedChat adapts Claude Code's native command lifecycle to the shared MCP delivery protocol.
// Its state is only used by the stream reader. Tools use the same MCP connection through the SDK bridge.
type managedChat struct {
	refresh *incoming
	cloud   *chat.Chat
	turns   *chat.Turns
	tools   *chat.Tools
	model   string

	heard   chan incoming
	polling bool
	urgent  bool
	pending map[string]*chat.Delivery
	seen    []string
	turn    *chat.Turn
	usage   *runUsage
	meter   atomic.Pointer[chat.Usage] // Separate-agent calls run off the stream reader.
	room    string                     // the chat of its last delivery
	spoke   bool
	stopped bool
	prefix  string
	asked   bool // it had a message of the person since it was started, and not only what Outpost tells it then
	did     bool // a turn after that came to its end
}

type incoming struct {
	chat.Heard
	err    error
	urgent bool
}

func newManagedChat(cloud *chat.Chat, turns *chat.Turns) *managedChat {
	return &managedChat{
		cloud: cloud, turns: turns, tools: &chat.Tools{Chat: cloud, Turn: func() int { return 0 }, Waits: func(int) []chat.Block { return nil }, Called: func(string) {}},
		heard: make(chan incoming, 2), pending: make(map[string]*chat.Delivery),
	}
}

func (c *managedChat) listen(ctx context.Context, urgent, idle bool) {
	if urgent {
		if c.urgent {
			return
		}
		c.urgent = true
	} else {
		if c.polling || len(c.pending) > 0 {
			return
		}
		c.polling = true
	}
	model := c.model
	go func() {
		h := incoming{urgent: urgent}
		parent, hear := ctx, c.cloud.Listen
		if urgent || !idle {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			hear = c.cloud.Meanwhile
		}
		if urgent {
			h.Heard, h.err = c.cloud.Urgent(ctx)
		} else {
			// Only the model came from the client. A CLI effort flag is not runtime evidence.
			h.Heard, h.err = hear(ctx, &chat.Runtime{Model: model})
		}
		// The reader can be between turns when a short poll expires.
		select {
		case c.heard <- h:
		case <-parent.Done():
		}
	}()
}

func (s *session) promptManaged(h chat.Heard, priority string) error {
	c := s.managed
	if h.Delivery != nil && slices.Contains(c.seen, h.Delivery.ID) {
		return nil
	}
	blocks := h.Blocks
	if said := keep.CameOf(s.Host); said != "" {
		blocks = append([]chat.Block{chat.Text(said)}, blocks...)
	}
	if c.prefix != "" {
		blocks = append([]chat.Block{chat.Text(c.prefix)}, blocks...)
		c.prefix = ""
	}
	content := make([]any, 0, len(blocks))
	for _, b := range blocks {
		if b.Type == "image" {
			var picture struct {
				Data string `json:"data"`
				Mime string `json:"mimeType"`
			}
			if json.Unmarshal(b.Raw, &picture) == nil {
				content = append(content, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "data": picture.Data, "media_type": picture.Mime}})
				continue
			}
		}
		content = append(content, map[string]string{"type": "text", "text": cmp.Or(b.Text, "An attachment could not be read.")})
	}
	id := uuid()
	if err := s.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content},
		"priority": priority, "uuid": id, "origin": map[string]string{"kind": "human"}}); err != nil {
		return err
	}
	c.pending[id] = h.Delivery
	if h.Delivery != nil {
		c.seen = append(c.seen, h.Delivery.ID)
		if len(c.seen) > 20 {
			c.seen = c.seen[1:]
		}
	}
	// Keep foreground work from blocking input Claude has queued between tool calls.
	if c.turn != nil {
		s.news.notice = id
		s.free()
	}
	return nil
}

func (s *session) commandStarted(ctx context.Context, id string) bool {
	c := s.managed
	delivery, known := c.pending[id]
	if !known {
		return false
	}
	delete(c.pending, id)
	if delivery != nil {
		c.room = delivery.Chat
	}
	c.asked = c.asked || delivery != nil
	c.refresh = nil // The runtime has accepted the delivery.
	if c.turn == nil {
		s.turnBegan(ctx, delivery)
	} else if delivery != nil {
		c.spoke = false
		c.turn.Steered(ctx, delivery)
	}
	if s.news.notice == id {
		s.news.notice = ""
	}
	return true
}

// beside tells CloudReady whether subagents go on beside its turns.
func (c *managedChat) beside(ctx context.Context, runs bool) { c.turns.Background(ctx, c.room, runs) }

// turnBegan is also for a turn that Claude Code began by itself, such as for an event of Monitor. It has no delivery.
func (s *session) turnBegan(ctx context.Context, delivery *chat.Delivery) {
	c := s.managed
	c.turn = c.turns.New(delivery)
	c.meter.Store(c.turn.Usage())
	if sink := c.turn.Usage(); sink != nil && s.resume == "" {
		c.usage = newRunUsage(sink)
	}
	c.spoke, c.stopped = false, false
	c.turn.Started(ctx)
	s.busy(true)
}

func (s *session) managedResult(ctx context.Context, m message, kept bool) bool {
	c := s.managed
	if c.turn == nil {
		return false
	}
	state := "completed"
	switch {
	case strings.HasPrefix(m.Terminal, "aborted"):
		state = "interrupted"
	case kept || m.IsError:
		state = "failed"
	}
	c.did = c.did || c.asked && state == "completed"
	if state == "completed" && !c.spoke && !c.stopped {
		var said string
		if json.Unmarshal(m.Result, &said) == nil && strings.TrimSpace(said) != "" {
			c.tools.Reply(ctx, said)
		}
	}
	if c.usage != nil {
		c.usage.sink.Finish(c.usage.tokens(true))
		c.usage = nil
	}
	c.turn.Ended(ctx, state)
	c.turn = nil
	c.meter.Store(nil)
	return state == "interrupted"
}

func (s *session) managedText(text string) error {
	text = strings.TrimSpace(strings.ReplaceAll(text, "Then call listen again.", ""))
	text = strings.TrimSpace(strings.ReplaceAll(text, "Call listen again.", ""))
	if text == "" {
		return nil
	}
	return s.promptManaged(chat.Heard{Blocks: []chat.Block{chat.Text(text)}}, "next")
}

func (s *session) serveCloudReady(ctx context.Context, payload jsontext.Value) any {
	return s.managed.tools.Serve(ctx, payload)
}
