package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Ends is what an agent hears that calls listen all the same.
const Ends = "You don't have to listen: end your turn when you are done, and the next message comes by itself."

// Tools is CloudReady as the agent sees it: an MCP server with the same tools, over the bridge.
type Tools struct {
	Chat *Chat
	Run  func() string
	// Waits gives what the person sent meanwhile, and hands it over with that. Nothing when there is nothing.
	Waits func() []Block
	// Called hears of each tool that worked, before the agent does.
	Called func(tool string)
	// BeforeCall waits for any native delivery that must precede this tool.
	BeforeCall func(context.Context) error

	mu      sync.Mutex
	names   []string
	pages   map[string][32]byte
	checked uint64
}

// Has says whether that is one of them. Before the agent asked for the list, nobody knows.
func (t *Tools) Has(name string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Contains(t.names, name)
}

// patience is how long a tool waits for a CloudReady that can't be reached, such as while it is updated.
const patience = time.Minute

// hidden are for a client that has more of Claude Code than the tools.
var hidden = []string{"sent_now", "report_turn", "report_usage"}

// Serve answers one message of the agent.
func (t *Tools) Serve(ctx context.Context, message jsontext.Value) any {
	var m struct {
		ID     jsontext.Value `json:"id"`
		Method string         `json:"method"`
		Params jsontext.Value `json:"params"`
	}
	if err := json.Unmarshal(message, &m); err != nil {
		return map[string]any{"jsonrpc": "2.0", "id": nil, "error": Error{-32700, "not understood"}}
	}
	result, err := t.result(ctx, m.Method, m.Params)
	if err != nil {
		var wrong *Error
		if !errors.As(err, &wrong) {
			t.Chat.host.Log("A tool of CloudReady failed for the agent: %v", err)
			wrong = &Error{-32603, err.Error()}
		}
		return map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": wrong}
	}
	return map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}
}

func (t *Tools) result(ctx context.Context, method string, params jsontext.Value) (any, error) {
	switch method {
	case "initialize":
		var asks struct {
			Protocol string `json:"protocolVersion"`
		}
		json.Unmarshal(params, &asks)
		hello, err := t.Chat.Hello(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"protocolVersion": asks.Protocol, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": hello.Server,
			"instructions": Ends + " So leave out every `listen` in what follows.\n\n" + hello.Instructions}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return t.list(ctx, params)
	case "tools/call":
		return t.call(ctx, params)
	}
	return nil, &Error{-32601, "not known"}
}

func (t *Tools) list(ctx context.Context, params jsontext.Value) (any, error) {
	if len(params) == 0 {
		params = jsontext.Value("{}")
	}
	generation := t.Chat.changes.Load()
	said, err := t.ask(ctx, "tools/list", params)
	if err != nil {
		return nil, err
	}
	var list map[string]jsontext.Value
	var tools []map[string]jsontext.Value
	if json.Unmarshal(said, &list) != nil || json.Unmarshal(list["tools"], &tools) != nil {
		return said, nil
	}
	name := func(tool map[string]jsontext.Value) (name string) { json.Unmarshal(tool["name"], &name); return name }
	tools = slices.DeleteFunc(tools, func(tool map[string]jsontext.Value) bool { return slices.Contains(hidden, name(tool)) })
	t.mu.Lock()
	if t.pages == nil {
		t.pages = make(map[string][32]byte)
		t.checked = generation
	}
	// Keep only the cursor. Request metadata can include a different progress
	// token each time, and must not be replayed as part of a probe.
	var page struct {
		Cursor string `json:"cursor,omitempty"`
	}
	json.Unmarshal(params, &page)
	key, _ := json.Marshal(page)
	t.pages[string(key)] = sha256.Sum256(said)
	for _, tool := range tools { // there can be more than one page of them
		t.names = append(t.names, name(tool))
	}
	t.mu.Unlock()
	for _, tool := range tools {
		if name(tool) == "listen" {
			tool["description"], _ = json.Marshal("Not needed here. " + Ends)
		}
	}
	list["tools"], err = json.Marshal(tools)
	return list, err
}

// Changed compares the pages the runtime actually cached. Check only between
// turns and only after a release. Failed probes never acknowledge a change.
func (t *Tools) Changed(ctx context.Context) bool {
	if t == nil || t.Chat == nil {
		return false
	}
	gen := t.Chat.changes.Load()
	t.mu.Lock()
	if t.checked == gen || len(t.pages) == 0 {
		t.mu.Unlock()
		return false
	}
	pages := make(map[string][32]byte, len(t.pages))
	for params, sum := range t.pages {
		pages[params] = sum
	}
	t.mu.Unlock()
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for params, sum := range pages {
		// A read-only probe can also be retried after an ambiguous network failure.
		var said jsontext.Value
		var err error
		for attempt := 0; attempt < 3; attempt++ {
			said, err = t.ask(probe, "tools/list", jsontext.Value(params))
			if err == nil || probe.Err() != nil || attempt == 2 {
				break
			}
			select {
			case <-probe.Done():
				return false
			case <-time.After(t.Chat.pauses[min(attempt, len(t.Chat.pauses)-1)]):
			}
		}
		if err != nil {
			t.Chat.host.Log("Could not check CloudReady tools. Will retry next turn: %v", err)
			return false
		}
		if sha256.Sum256(said) != sum {
			return true
		}
	}
	t.mu.Lock()
	t.checked = gen
	t.mu.Unlock()
	return false
}

func (t *Tools) call(ctx context.Context, params jsontext.Value) (any, error) {
	var asks struct {
		Name string `json:"name"`
	}
	json.Unmarshal(params, &asks)
	if t.Run != nil && (asks.Name == "plan_workstream" || asks.Name == "take_workstream" || asks.Name == "take_task" || asks.Name == "report_work") {
		id := t.Run()

		var raw map[string]jsontext.Value
		var args map[string]jsontext.Value
		if json.Unmarshal(params, &raw) != nil || json.Unmarshal(raw["arguments"], &args) != nil || args == nil {
			return nil, &Error{-32602, "Invalid tool arguments"}
		}
		if id == "" {
			delete(args, "run")
		} else {
			args["run"], _ = json.Marshal(id)
		}
		raw["arguments"], _ = json.Marshal(args)
		params, _ = json.Marshal(raw)
	}
	if asks.Name == "report_turn" || asks.Name == "report_usage" {
		return nil, &Error{-32602, "this tool is used by Outpost"}
	}
	if t.BeforeCall != nil {
		if err := t.BeforeCall(ctx); err != nil {
			return nil, err
		}
	}
	if asks.Name == "listen" {
		waiting := t.Waits()
		if len(waiting) == 0 {
			waiting = []Block{Text(Ends)}
		}
		return map[string]any{"content": raws(waiting)}, nil
	}
	said, err := t.ask(ctx, "tools/call", params)
	if err != nil {
		return nil, err
	}
	var result map[string]jsontext.Value
	if json.Unmarshal(said, &result) != nil {
		return said, nil
	}
	if string(result["isError"]) != "true" {
		t.Called(asks.Name)
	}
	if waiting := t.Waits(); len(waiting) > 0 {
		all := WithQueued(blocks(result["content"]), waiting)
		if result["content"], err = json.Marshal(raws(all)); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// ask makes a request again when it surely never got to CloudReady.
func (t *Tools) ask(ctx context.Context, method string, params any) (jsontext.Value, error) {
	for end, try := time.Now().Add(patience), 0; ; try++ {
		said, err := t.Chat.Ask(ctx, method, params)
		if !errors.Is(err, errAway) || time.Now().After(end) {
			return said, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(t.Chat.pauses[min(try, len(t.Chat.pauses)-1)]):
		}
	}
}

// longest is how much a reply can have, in bytes.
const longest = 12_000

// Reply says something in the chat in place of the agent.
func (t *Tools) Reply(ctx context.Context, text string) error {
	if err := t.Chat.FlushTurnReports(ctx); err != nil {
		return err
	}
	if text = strings.TrimSpace(text); len(text) > longest {
		cut := longest - len("…")
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
	}
	said, err := t.ask(ctx, "tools/call", map[string]any{"name": "reply", "arguments": map[string]any{"text": text}})
	if err != nil {
		return err
	}
	var result struct {
		Content jsontext.Value `json:"content"`
		IsError bool           `json:"isError"`
	}
	if json.Unmarshal(said, &result) == nil && result.IsError {
		return errors.New(Heard{Blocks: blocks(result.Content)}.text())
	}
	return nil
}

// Text is a block with only a text.
func Text(text string) Block {
	raw, _ := json.Marshal(map[string]string{"type": "text", "text": text}, json.Deterministic(true))
	return Block{Type: "text", Text: text, Raw: raw}
}

func raws(all []Block) []jsontext.Value {
	list := []jsontext.Value{}
	for _, b := range all {
		list = append(list, b.Raw)
	}
	return list
}

// WithQueued attaches pending messages to a CloudReady tool response.
func WithQueued(content, waiting []Block) []Block {
	if len(waiting) == 0 {
		return content
	}
	return append(append(content, Text("Meanwhile, the person sent you this. Answer it too, and then go on with what you were doing.")), waiting...)
}
