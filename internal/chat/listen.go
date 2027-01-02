package chat

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Heard is what came of listening, with the blocks of MCP that it is made of: texts, and pictures that the person sent.
type Heard struct {
	Content jsontext.Value
	Blocks  []Block
	// Said is only what was said, for an agent without the tools of CloudReady. An older CloudReady doesn't give it.
	Said     *Said
	Delivery *Delivery
}

// Delivery is the offer the runtime can accept or return to the chat.
type Delivery struct {
	ID     string `json:"id"`
	Chat   string `json:"chat,omitempty"`
	Urgent bool   `json:"urgent,omitempty"`
}

// Said is what people and agents said in the chat, without a word about tools.
type Said struct {
	// Before is what was said before this agent connected, and only comes then.
	Before string `json:"before"`
	Text   string `json:"text"`
	// Waits says that the last message in Before has no answer.
	Waits bool `json:"waits"`
}

// Block is a part of what the person sent. Raw is all of it.
type Block struct {
	Type string
	Text string
	Raw  jsontext.Value
}

// What CloudReady says about the end of a listen, for a client that is no agent itself.
const (
	gives    = "cloudready.dev/listen"
	words    = "cloudready.dev/said"
	delivery = "cloudready.dev/delivery"
	message  = "message" // the agent has to do something
	over     = "over"    // the chat is closed for it
)

// The pauses before it tries again, while CloudReady can't be reached or has nothing again and again.
var pauses = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second}

// pause is how long it waits after so many tries. It is never quite the same, so that not all agents come back in the same moment.
func (c *Chat) pause(tries int) time.Duration {
	return time.Duration(float64(c.pauses[min(tries, len(c.pauses)-1)]) * (0.5 + rand.Float64()))
}

// steady is how long a listen lasts at least when nothing is wrong with it.
const steady = 10 * time.Second

// closed is how long it waits before it looks again whether a chat is open, such as after the product wasn't paid.
const closed = 5 * time.Minute

// Runtime is the current chat session's model and effort, as reported by the agent client.
type Runtime struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// Listen waits until there is something for the agent, however long that takes, and through all that breaks meanwhile. It only fails when ctx ends, or when
// CloudReady refuses the agent. Before it says what is left from Reply, because CloudReady takes an answer for one to what the agent was given last.
func (c *Chat) Listen(ctx context.Context, runtime *Runtime) (Heard, error) {
	return c.hear(ctx, runtime, c.Say)
}

// Meanwhile is a short Listen while a turn runs. It says nothing, because what is cut off in the middle would be said twice.
func (c *Chat) Meanwhile(ctx context.Context, runtime *Runtime) (Heard, error) {
	return c.hear(ctx, runtime, c.flush)
}

func (c *Chat) hear(ctx context.Context, runtime *Runtime, first func(context.Context) error) (Heard, error) {
	args := map[string]any{}
	if runtime != nil {
		args["runtime"] = runtime
	}
	if turns := c.turns.Load(); turns != nil {
		args["turn_session"] = turns.session
	}
	quick := 0
	for {
		back := c.host.Reconnected()
		begun := time.Now()
		var heard Heard
		var is string
		err := first(ctx)
		if err == nil {
			err = c.flush(ctx)
		}
		if err == nil {
			heard, is, err = c.listen(ctx, args)
		}
		if err == nil && is == message { // also when ctx ended right then: nobody sends it again
			return heard, nil
		}
		if ctx.Err() != nil {
			return Heard{}, ctx.Err()
		}
		if time.Since(begun) > steady {
			quick = 0
		}
		pause := time.Duration(0)
		switch {
		case err == nil && is == over:
			pause = closed
			c.host.Log("The chat is closed for the agent: %s", heard.text())
		case errors.Is(err, errRefused): // a start with another key would only be refused too
			return Heard{}, &agents.Failure{Reason: protocol.Crashed, Err: err}
		case err != nil:
			c.host.Log("Listening in the chat ended: %v", err)
			fallthrough
		default: // It lasted for as long as CloudReady lets one last, or a newer one took over
			if err == nil && quick == 0 {
				quick++
				continue
			}
			pause = c.pause(quick)
			quick++
		}
		select {
		case <-ctx.Done():
			return Heard{}, ctx.Err()
		case <-back:
		case <-c.host.Notified():
		case <-time.After(pause):
		}
	}
}

// Urgent only checks for a message sent now. The caller can distinguish that input from a request to stop.
func (c *Chat) Urgent(ctx context.Context) (Heard, error) {
	turns := c.turns.Load()
	if turns == nil {
		return Heard{}, errors.New("turn delivery isn't supported")
	}
	if err := turns.flush(ctx); err != nil {
		return Heard{}, err
	}
	h, state, err := c.listen(ctx, map[string]any{"turn_session": turns.session, "urgent_only": true})
	if state != message {
		return Heard{}, err
	}
	return h, err
}

func (c *Chat) listen(ctx context.Context, args map[string]any) (h Heard, is string, err error) {
	result, err := c.Ask(ctx, "tools/call", map[string]any{"name": "listen", "arguments": args})
	if err != nil {
		return h, "", err
	}
	var r struct {
		Content jsontext.Value            `json:"content"`
		Meta    map[string]jsontext.Value `json:"_meta"`
	}
	if err := json.Unmarshal(result, &r); err != nil {
		return h, "", errors.New("CloudReady answered something that isn't known")
	}
	json.Unmarshal(r.Meta[gives], &is)
	// The relay may have delivered the notification to a previous connection.
	var release string
	if json.Unmarshal(r.Meta["cloudready.dev/tools-release"], &release) == nil && release != "" {
		if last := c.release.Swap(&release); last == nil || *last != release {
			c.changes.Add(1)
		}
	}
	h = Heard{Content: r.Content, Blocks: blocks(r.Content)}
	if said := (Said{}); json.Unmarshal(r.Meta[words], &said) == nil {
		h.Said = &said
	}
	if given := (Delivery{}); json.Unmarshal(r.Meta[delivery], &given) == nil && given.ID != "" {
		h.Delivery = &given
	}
	return h, is, nil
}

func blocks(content jsontext.Value) (all []Block) {
	var parts []jsontext.Value
	json.Unmarshal(content, &parts)
	for _, part := range parts {
		var b struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(part, &b) == nil {
			all = append(all, Block{Type: b.Type, Text: b.Text, Raw: part})
		}
	}
	return all
}

func (h Heard) text() (text string) {
	for _, b := range h.Blocks {
		text += b.Text
	}
	return text
}
