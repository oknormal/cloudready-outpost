package chat

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// unsaid is something that the agent wrote, and that CloudReady hasn't confirmed.
type unsaid struct {
	text    string
	refused int // how often CloudReady said no
}

const (
	// longest is how much a reply can have, in bytes.
	longest = 12_000
	// mostRefused is how often CloudReady can refuse one. A no can also be only a failure in there, so the first one doesn't count.
	mostRefused = 5
)

// Reply says something in the chat in place of the agent. When that can't be done now, it is done before the next listen.
func (t *Tools) Reply(ctx context.Context, text string) {
	if text = strings.TrimSpace(text); len(text) > longest {
		cut := longest - len("…")
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
	}
	t.Chat.saying.Lock()
	t.Chat.unsaid = append(t.Chat.unsaid, unsaid{text: text})
	t.Chat.saying.Unlock()
	if err := t.Chat.Say(ctx); err != nil {
		t.Chat.host.Log("%v", err)
	}
}

// Say tries once to say all that waits from Reply, in its order. What may have got there or not is said again, because an answer that comes twice is better than
// one that never comes.
func (c *Chat) Say(ctx context.Context) error {
	c.saying.Lock()
	defer c.saying.Unlock()
	for len(c.unsaid) > 0 {
		err := c.flush(ctx) // CloudReady knows from the turn what an answer is about
		if err == nil {
			next := &c.unsaid[0]
			var no *Error
			if err = c.say(ctx, next.text); errors.As(err, &no) {
				if next.refused++; next.refused == mostRefused {
					c.host.Log("What the agent wrote can't be said in the chat: %v", err)
					err = nil
				}
			}
		}
		if err != nil {
			return fmt.Errorf("what the agent wrote isn't in the chat yet: %w", err)
		}
		c.unsaid = c.unsaid[1:]
	}
	return nil
}

func (c *Chat) say(ctx context.Context, text string) error {
	said, err := c.Ask(ctx, "tools/call", map[string]any{"name": "reply", "arguments": map[string]any{"text": text}})
	if err != nil {
		return err
	}
	var result struct {
		Content jsontext.Value `json:"content"`
		IsError bool           `json:"isError"`
	}
	if json.Unmarshal(said, &result) == nil && result.IsError {
		return &Error{Message: Heard{Blocks: blocks(result.Content)}.text()}
	}
	return nil
}
