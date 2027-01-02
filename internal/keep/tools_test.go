package keep

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/remote"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
)

// withRemote is an agent whose folder has a repository with the branch "feature", and another one with the same remote, in "second".
func withRemote(t *testing.T) (*Agent, *owner, *hub.Hub) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the server for this test needs a POSIX system")
	}
	a, p, _ := one(t)
	there := hub.New(t)
	there.Project(a.Job.Folder)
	hub.Git(t, a.Job.Folder, "clone", "-q", there.Address, "second")
	hub.Git(t, filepath.Join(a.Job.Folder, "second"), "switch", "-qc", "feature")
	found, err := repositories.Find(t.Context(), a.Job.Folder)
	if err != nil {
		t.Fatal(err)
	}
	a.Found = found
	if a.Remotes, err = remote.Look(t.Context(), t.TempDir(), found); err != nil {
		t.Fatal(err)
	}
	a.Shared = t.TempDir()
	a.Seen = a.Shared
	return a, p, there
}

// calls is a tool as an agent uses it: it gives what the agent hears, and whether that is an error.
func (a *Agent) calls(t *testing.T, name, arguments string) (string, bool) {
	t.Helper()
	message, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{"name": name, "arguments": jsontext.Value(arguments)}})
	if err != nil {
		t.Fatal(err)
	}
	answer, err := json.Marshal(a.Serve(t.Context(), message))
	if err != nil {
		t.Fatal(err)
	}
	var said struct {
		ID     int `json:"id"`
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(answer, &said); err != nil || said.ID != 7 || len(said.Result.Content) != 1 {
		t.Fatalf("%s %v", answer, err)
	}
	return said.Result.Content[0].Text, said.Result.IsError
}

func allowed(t *testing.T, a *Agent, name, arguments string) {
	t.Helper()
	if v := a.AllowTool(t.Context(), name, jsontext.Value(arguments)); !v.Allow {
		t.Fatalf("%s %s: %+v", name, arguments, v)
	}
}

// A yes is for one push of one repository, and a program that never asks gets nowhere.
func TestOneYesForOnePush(t *testing.T) {
	a, p, there := withRemote(t)
	const before = "main:first"
	refused := func(why, arguments string) {
		t.Helper()
		if said, failed := a.calls(t, "push", arguments); !failed || there.Has() != before {
			t.Fatalf("%s: %s, and there is %s", why, said, there.Has())
		}
	}
	refused("nobody was asked", `{"branch":"feature"}`)

	allowed(t, a, "push", `{"branch":"feature"}`)
	commit := strings.TrimSpace(hub.Git(t, a.Job.Folder, "rev-parse", "--short=12", "HEAD"))
	if asked := p.heard(); len(asked) != 1 || !strings.Contains(asked[0], "git push "+there.Address+" "+commit+":feature in "+a.Job.Folder) {
		t.Fatal(asked)
	}
	second := `{"branch":"feature","folder":"` + a.Job.Folder + `/second"}`
	refused("the same address and branch in another repository", second)
	refused("another branch", `{"branch":"main"}`)
	refused("another way to push it", `{"branch":"feature","replace":true}`)
	if said, failed := a.calls(t, "push", `{"branch":"feature"}`); failed || there.Has() != "feature:third main:first" {
		t.Fatal(said, there.Has())
	}
	hub.Git(t, a.Job.Folder, "commit", "-q", "--allow-empty", "-m", "fourth")
	if said, failed := a.calls(t, "push", `{"branch":"feature"}`); !failed || there.Has() != "feature:third main:first" {
		t.Error("the same yes twice:", said, there.Has())
	}
}

func TestNoPushWithoutAYes(t *testing.T) {
	a, p, there := withRemote(t)
	p.says = func() (agents.Answer, error) { return agents.Answer{}, nil }
	if v := a.AllowTool(t.Context(), "push", jsontext.Value(`{"branch":"feature"}`)); v.Allow || len(p.heard()) != 1 {
		t.Error(v)
	}
	p.says = nil
	// Main is another permission than a branch
	p.change(func(now *protocol.Permissions) { now.PullRequest, now.PushMain = protocol.Allow, protocol.Never })
	if v := a.AllowTool(t.Context(), "push", jsontext.Value(`{"branch":"main"}`)); v.Allow || len(p.heard()) != 0 {
		t.Error(v)
	}
	allowed(t, a, "push", `{"branch":"feature"}`)
	p.change(func(now *protocol.Permissions) { now.PullRequest = protocol.Never })
	if said, failed := a.calls(t, "push", `{"branch":"feature"}`); !failed || there.Has() != "main:first" {
		t.Error("it was taken away after the yes:", said, there.Has())
	}
	if said, failed := a.calls(t, "push", `{"branch":"main"}`); !failed || there.Has() != "main:first" {
		t.Error(said, there.Has())
	}
}

// What can't be what the person saw is refused before anybody is asked.
func TestToolsTakeOnlyWhatTheyKnow(t *testing.T) {
	a, p, there := withRemote(t)
	for _, c := range [][2]string{
		{"push", `{"branch":"feature","remote_url":"https://example.org/x.git"}`}, {"push", `{"branch":["feature"]}`}, {"push", `{"branch":"feature"`}, {"push", `[]`},
		{"push", `{"branch":"feature","remote":"` + there.Address + `"}`}, {"push", `{"branch":"feature","folder":"/"}`}, {"push", `{}`},
		{"delete", `{"branch":"feature"}`}, {"", `{}`},
	} {
		if v := a.AllowTool(t.Context(), c[0], jsontext.Value(c[1])); v.Allow || v.Why == "" {
			t.Errorf("%s %s: %+v", c[0], c[1], v)
		}
		if c[1] != `{"branch":"feature"` { // which is no message
			if said, failed := a.calls(t, c[0], c[1]); !failed || said == "" {
				t.Errorf("%s %s: %s", c[0], c[1], said)
			}
		}
	}
	if asked := p.heard(); len(asked) != 0 || there.Has() != "main:first" {
		t.Error(asked, there.Has())
	}
}

// What a tool tells the agent to run needs no permission, and nothing else gets one with it.
func TestTheCommandOfATool(t *testing.T) {
	a, p, _ := withRemote(t)
	p.change(func(now *protocol.Permissions) {
		now.Commands, now.Commit, now.PullRequest = protocol.Never, protocol.Never, protocol.Allow
	})
	allowed(t, a, "push", `{"branch":"feature"}`)
	said, failed := a.calls(t, "push", `{"branch":"feature"}`)
	_, command, found := strings.Cut(said, a.Job.Folder+":\n")
	if failed || !found {
		t.Fatal(said)
	}
	if v := a.Command(t.Context(), Bash, command, false); !v.Allow {
		t.Error(command, v)
	}
	if v := a.Command(t.Context(), Bash, command+"; make", false); v.Allow {
		t.Error("with something else behind it", v)
	}
	if v := a.command(t.Context(), Bash, command, "", false, false, "GIT_DIR=/elsewhere"); v.Allow {
		t.Error("with a variable", v)
	}
}

// Any program can talk to these tools, and what makes no sense ends nothing.
func TestMessagesToTheTools(t *testing.T) {
	a, _, _ := one(t)
	for message, want := range map[string]string{
		`{"jsonrpc":"2.0","id":"a","method":"ping"}`:         `{"id":"a","jsonrpc":"2.0","result":{}}`,
		`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`: `-32601`,
		`not JSON`: `-32700`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`: `"protocolVersion":"2025-06-18"`,
	} {
		answer, err := json.Marshal(a.Serve(t.Context(), jsontext.Value(message)), json.Deterministic(true))
		if err != nil || !strings.Contains(string(answer), want) {
			t.Errorf("%s: %s %v", message, answer, err)
		}
	}
}
