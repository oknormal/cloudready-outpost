package chat

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/oknormal/cloudready-outpost/internal/fake"
)

// toolsFor are those of an agent in its first turn.
func toolsFor(c *Chat, waits func() []Block, called func(string)) *Tools {
	return &Tools{Chat: c, Turn: func() int { return 1 }, Waits: func(int) []Block { return waits() }, Called: called}
}

func nothing() []Block { return nil }

// serves gives the answer of the tools as the agent reads it.
func serves(t *testing.T, tools *Tools, message string) string {
	t.Helper()
	data, err := json.Marshal(tools.Serve(t.Context(), jsontext.Value(message)), json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A call that may have arrived isn't made a second time: it could be a message or an order. One that surely didn't arrive is.
func TestACallIsMadeOnce(t *testing.T) {
	for name, c := range map[string]struct {
		first func(http.ResponseWriter)
		calls int32
	}{
		"broken off":          {func(w http.ResponseWriter) { breaksOff(w) }, 1},
		"an error on the way": {func(w http.ResponseWriter) { w.WriteHeader(http.StatusGatewayTimeout) }, 1},
		"half an answer":      {func(w http.ResponseWriter) { w.Write([]byte(`{"jsonrpc":`)) }, 1},
		"too many requests":   {func(w http.ResponseWriter) { w.WriteHeader(http.StatusTooManyRequests) }, 2},
		"being updated":       {func(w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) }, 2},
	} {
		var calls atomic.Int32
		server := answers(t, func(w http.ResponseWriter, r request) {
			if r.Method == "tools/call" && calls.Add(1) == 1 {
				c.first(w)
				return
			}
			givesResult(w, r, map[string]any{"content": []any{}, "tools": []any{}})
		})
		worked := 0
		tools := toolsFor(quickly(newOutpost(nil), server.URL), nothing, func(string) { worked++ })
		serves(t, tools, `{"id":1,"method":"tools/list"}`) // so that the connection is one that was used before
		said := serves(t, tools, `{"id":2,"method":"tools/call","params":{"name":"reply","arguments":{"text":"Hi"}}}`)
		if calls.Load() != c.calls || strings.Contains(said, `"error"`) != (c.calls == 1) || worked != int(c.calls)-1 {
			t.Errorf("%s: %d calls, %d worked, %s", name, calls.Load(), worked, said)
		}
	}
}

// What the person sent while the agent worked comes with the next result, after what the agent asked for.
func TestMessagesComeWithAResult(t *testing.T) {
	there := fake.NewChat(t)
	waiting := []Block{}
	var called []string
	tools := toolsFor(quickly(newOutpost(there.Address), there.Address("SECRET")), func() []Block { w := waiting; waiting = nil; return w }, func(name string) { called = append(called, name) })
	const reply = `{"id":2,"method":"tools/call","params":{"name":"reply","arguments":{"text":"Hi"}}}`
	waiting = []Block{Text("Stop, please")}
	said := serves(t, tools, reply)
	if result, more := strings.Index(said, "Done: reply"), strings.Index(said, "Stop, please"); result < 0 || more < result {
		t.Error(said)
	}
	if said := serves(t, tools, reply); strings.Contains(said, "Stop, please") || strings.Contains(said, "Meanwhile") {
		t.Error("it came twice", said)
	}

	// One that listens all the same gets what there is, and CloudReady hears nothing of it: the real listen would take the next message away
	waiting = []Block{Text("And another one")}
	const listen = `{"id":3,"method":"tools/call","params":{"name":"listen","arguments":{}}}`
	if said := serves(t, tools, listen); !strings.Contains(said, "And another one") {
		t.Error(said)
	}
	if said := serves(t, tools, listen); !strings.Contains(said, Ends) {
		t.Error(said)
	}
	if there.Listens() != 0 || !slices.Equal(called, []string{"reply", "reply"}) {
		t.Error(there.Listens(), called)
	}
}

// What is only for Outpost itself isn't the agent's to see or to call.
func TestToolsOnlyForOutpost(t *testing.T) {
	there := fake.NewChat(t)
	there.EnableUsage()
	tools := toolsFor(quickly(newOutpost(there.Address), there.Address("SECRET")), nothing, func(string) {})
	list := serves(t, tools, `{"id":1,"method":"tools/list"}`)
	for _, name := range hidden {
		if strings.Contains(list, `"`+name+`"`) || tools.Has(name) {
			t.Errorf("%s is in %s", name, list)
		}
	}
	if !tools.Has("reply") || !tools.Has("listen") || !strings.Contains(list, "Not needed here.") {
		t.Error(list)
	}
	for _, name := range []string{"report_turn", "report_usage"} {
		if said := serves(t, tools, `{"id":2,"method":"tools/call","params":{"name":"`+name+`","arguments":{}}}`); !strings.Contains(said, "error") {
			t.Errorf("%s: %s", name, said)
		}
	}
	if said := there.Said(); len(said) != 0 {
		t.Error(said)
	}
}

func TestCallsThatDoNotWork(t *testing.T) {
	var refuses atomic.Bool
	server := answers(t, func(w http.ResponseWriter, r request) {
		if refuses.Load() {
			w.Header().Set("Content-Type", "application/json")
			json.MarshalWrite(w, map[string]any{"jsonrpc": "2.0", "id": r.ID, "error": Error{-32050, "Not now"}})
			return
		}
		givesResult(w, r, map[string]any{"content": []any{map[string]string{"type": "text", "text": "It is too long"}}, "isError": true})
	})
	ready := errors.New("the turn isn't reported yet")
	tools := toolsFor(quickly(newOutpost(nil), server.URL), nothing, func(name string) { t.Error(name, "didn't work") })
	tools.BeforeCall = func(context.Context) error { return ready }
	const call = `{"id":"x","method":"tools/call","params":{"name":"save_post","arguments":{}}}`
	if said := serves(t, tools, call); !strings.Contains(said, ready.Error()) {
		t.Error("it didn't wait for what comes before", said)
	}
	ready = nil
	if said := serves(t, tools, call); !strings.Contains(said, "It is too long") || !strings.Contains(said, `"isError":true`) || !strings.Contains(said, `"id":"x"`) {
		t.Error(said)
	}
	refuses.Store(true)
	if said := serves(t, tools, call); !strings.Contains(said, `"code":-32050`) || !strings.Contains(said, "Not now") {
		t.Error(said)
	}
	for message, want := range map[string]string{`{"id":1,"method":"resources/list"}`: "-32601", `nonsense`: "-32700", `{"id":1,"method":"ping"}`: `"result":{}`} {
		if said := serves(t, tools, message); !strings.Contains(said, want) {
			t.Errorf("%s: %s", message, said)
		}
	}
}

// CloudReady takes so much of a text, and cuts nothing in the middle of a letter.
func TestALongReply(t *testing.T) {
	there := fake.NewChat(t)
	tools := toolsFor(quickly(newOutpost(there.Address), there.Address("SECRET")), nothing, func(string) {})
	for _, text := range []string{strings.Repeat("ä", longest), "x" + strings.Repeat("ä", longest), strings.Repeat("🐝", longest), strings.Repeat("x", longest)} {
		tools.Reply(t.Context(), " "+text+"\n")
		said := there.Said()
		if len(said) == 0 {
			t.Fatal("nothing was said")
		}
		var is struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(said[len(said)-1], "reply ")), &is); err != nil {
			t.Fatal(err)
		}
		whole := is.Text == text
		if len(is.Text) > longest || len(is.Text) < longest-8 || !utf8.ValidString(is.Text) || whole == strings.HasSuffix(is.Text, "…") || !strings.HasPrefix(text, strings.TrimSuffix(is.Text, "…")) {
			t.Errorf("%d bytes, ends with %q", len(is.Text), is.Text[len(is.Text)-8:])
		}
	}
}

// A helper works with the session of another agent, so it gets what its run was checked for, and nothing else.
func TestAHelperThatWasNotChecked(t *testing.T) {
	tools, calls := delegatedTools(t)
	run := ""
	serve := tools.Delegated(func() string { return run })
	says := func(message string) string {
		t.Helper()
		data, err := json.Marshal(serve(t.Context(), jsontext.Value(message)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for _, call := range []string{`{"name":"take_workstream","arguments":{}}`, `{"name":"take_workstream","arguments":{"run":"mine"}}`, `{"name":"workstreams","arguments":{}}`} {
		if said := says(`{"id":1,"method":"tools/call","params":` + call + `}`); !strings.Contains(said, "error") {
			t.Errorf("%s: %s", call, said)
		}
	}
	run = "run_checked"
	for _, call := range []string{`{"name":"finish_task","arguments":{"run":"another"}}`, `{"name":"finish_task","arguments":[]}`, `{"name":"finish_task"}`, `{"name":"finish_task","arguments":null}`,
		`{"name":["finish_task"],"arguments":{}}`, `{"arguments":{}}`, `{"name":"FINISH_TASK","arguments":{}}`} {
		if said := says(`{"id":1,"method":"tools/call","params":` + call + `}`); !strings.Contains(said, "error") {
			t.Errorf("%s: %s", call, said)
		}
	}
	for _, message := range []string{`{"id":1,"method":"resources/list"}`, `{"id":1,"method":"prompts/get","params":{"name":"x"}}`, `{"id":1}`, `nonsense`} {
		if said := says(message); !strings.Contains(said, "error") {
			t.Errorf("%s: %s", message, said)
		}
	}
	select {
	case call := <-calls:
		t.Error("it came to CloudReady:", call)
	default:
	}
	if said := says(`{"id":1,"method":"tools/call","params":{"name":"finish_task","arguments":{"task":"a"}}}`); strings.Contains(said, "error") || len(calls) != 1 {
		t.Error(said)
	}
}
