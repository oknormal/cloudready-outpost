package chat

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func delegatedTools(t *testing.T) (*Tools, chan map[string]jsontext.Value) {
	calls := make(chan map[string]jsontext.Value, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     jsontext.Value            `json:"id"`
			Method string                    `json:"method"`
			Params map[string]jsontext.Value `json:"params"`
		}
		json.UnmarshalRead(r.Body, &req)
		var result any = map[string]any{"content": []any{}}
		if req.Method == "tools/list" {
			result = map[string]any{"tools": []any{map[string]any{"name": "take_workstream"}, map[string]any{"name": "finish_task"}, map[string]any{"name": "reply"}, map[string]any{"name": "save_secret"}, map[string]any{"name": "ship_workstream"}}}
		} else {
			calls <- req.Params
		}
		w.Header().Set("Content-Type", "application/json")
		json.MarshalWrite(w, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(server.Close)
	tools := &Tools{Chat: &Chat{http: server.Client(), address: server.URL, session: "parent-session", silent: time.Second, pauses: []time.Duration{time.Millisecond}}, Called: func(string) {}, Turn: func() int { return 0 }, Waits: func(int) []Block { return nil }}
	return tools, calls
}

func TestParentBridgeBindsOrStripsRun(t *testing.T) {
	tools, calls := delegatedTools(t)
	for _, id := range []string{"run_parent", ""} {
		tools.Run = func() string { return id }
		_, err := tools.call(t.Context(), jsontext.Value(`{"name":"take_workstream","arguments":{"run":"spoofed","workstream":"workstream_one"}}`))
		if err != nil {
			t.Fatal(err)
		}
		var args map[string]string
		json.Unmarshal((<-calls)["arguments"], &args)
		if args["run"] != id {
			t.Fatal(args)
		}
	}
}
