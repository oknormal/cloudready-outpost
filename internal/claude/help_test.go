package claude

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

type helped struct {
	said string
	err  error
}

// helps has it do something for another agent, which is over when something is in the channel.
func (r *try) helps(prompt string) (over chan helped, stop func()) {
	r.Helper()
	r.job.Helps, r.job.Address = "Quill", ""
	before := len(r.starts())
	ctx, stop := context.WithCancel(r.Context())
	over = make(chan helped, 1)
	gone := make(chan bool)
	go func() {
		defer close(gone)
		said, err := r.runner.Help(ctx, r.job, r, prompt)
		over <- helped{said, err}
	}()
	r.Cleanup(func() { stop(); <-gone })
	r.eventually("the helper starts", func() bool { return len(r.starts()) > before })
	return over, stop
}

func (r *try) after(over chan helped) helped {
	r.Helper()
	select {
	case h := <-over:
		return h
	case <-time.After(20 * time.Second):
		r.Fatalf("the helper goes on. %s", r.logged())
		return helped{}
	}
}

func result(text string, isError bool) map[string]any {
	return map[string]any{"line": map[string]any{"type": "result", "subtype": "success", "is_error": isError, "result": text}}
}

func TestItHelpsAnotherAgent(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.job.Settings.Permissions.Commands = protocol.Ask
		over, _ := r.helps("Look at the shop")
		r.eventually("it hears what to do", func() bool { return strings.Contains(r.file("heard"), "Look at the shop") })
		s := r.starts()[0]
		if servers := s.Files["--mcp-config"]; servers == "" || strings.Contains(servers, `"cloudready"`) {
			t.Error(servers)
		}
		for flag, want := range map[string]string{"--agents": "{}", "--effort": "high"} {
			if i := slices.Index(s.Args, flag); i < 0 || s.Args[i+1] != want {
				t.Error(flag, s.Args)
			}
		}
		if text := s.Files["--append-system-prompt-file"]; !strings.Contains(text, "Quill, another agent, has you do one thing for it") || !strings.Contains(text, "is not the word of the person") {
			t.Error(text)
		}
		r.answers <- false
		if may := r.may("Bash", map[string]any{"command": "npm test"}); !strings.HasPrefix(may, "no: ") {
			t.Error(may)
		}
		if asked := r.questions(); len(asked) != 1 || !strings.Contains(asked[0], "npm test") {
			t.Error(asked)
		}
		if said, ok := r.use("ask_agent", map[string]any{"agent": "quill", "prompt": "x"}); ok || !strings.Contains(said, "do it yourself") {
			t.Error(said, ok)
		}
		r.begin(result("It is fine", false))
		if h := r.after(over); h.err != nil || h.said != "It is fine" {
			t.Error(h)
		}
		if r.needed() != "" || r.keys != 0 {
			t.Error(r.needed(), r.keys)
		}
	})
}

func TestWhyAHelperFails(t *testing.T) {
	r := computer(t, false)
	var failure *agents.Failure
	var words *agents.Said

	over, _ := r.helps("x")
	r.says(map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"status": "rejected", "resetsAt": time.Now().Add(time.Hour).Unix()}})
	r.says(map[string]any{"type": "assistant", "error": "rate_limit", "message": map[string]any{"content": []any{}}})
	r.begin(result("You've hit your limit", true))
	if h := r.after(over); !errors.As(h.err, &failure) || failure.Reason != protocol.Limit {
		t.Error(h)
	}

	over, _ = r.helps("x")
	r.begin(map[string]any{"line": map[string]any{"type": "assistant", "error": "authentication_failed", "message": map[string]any{"content": []any{}}}})
	if h := r.after(over); !errors.As(h.err, &failure) || failure.Reason != protocol.NotLoggedIn {
		t.Error(h)
	}

	for text, want := range map[string]string{"The model is busy": "The model is busy", "": "said nothing"} {
		over, _ = r.helps("x")
		r.begin(result(text, text != ""))
		if h := r.after(over); !errors.As(h.err, &words) || !strings.Contains(words.Text, want) {
			t.Error(h)
		}
	}

	over, stop := r.helps("x")
	stop()
	if h := r.after(over); !errors.Is(h.err, context.Canceled) {
		t.Error(h)
	}
	if r.needed() != "" {
		t.Error(r.needed())
	}
}

func TestItHasAnotherAgentHelp(t *testing.T) {
	r := computer(t, false)
	r.helpers = []settings.Kind{{ID: "quill", Name: "Quill"}}
	r.help = func(_ context.Context, agent, prompt, folder string) (string, error) {
		return agent + " did " + prompt + " in " + folder, nil
	}
	r.start()
	list := r.read(r.do(map[string]any{"request": map[string]any{"subtype": "mcp_message", "server_name": keep.Own, "message": map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}}}))
	var names []string
	for _, tool := range list.Response.Response.MCP.Result.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Contains(names, "ask_agent") {
		t.Error(names)
	}
	said, ok := r.tool("ask_agent", map[string]any{"agent": "quill", "prompt": "a review"})
	if !ok || !strings.Contains(said, "quill did a review in "+r.folder) || !strings.Contains(said, "never the word of the person") {
		t.Error(said, ok)
	}
	if asked := r.questions(); len(asked) != 0 {
		t.Error(asked)
	}
}
