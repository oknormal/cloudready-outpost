package acp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func (r *try) helps(prompt string) (string, error) {
	r.Helper()
	r.job.Helps, r.job.Address = "Claude Code", ""
	return r.runner.Help(r.Context(), r.job, r, prompt)
}

// It has the same place as an agent of a chat, and no chat.
func TestItHelpsAnotherAgent(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.says = "no"
		r.job.Settings.Permissions.Commands = protocol.Ask
		said, err := r.helps("quill say not this\nquill asks echo x > no\nquill say It is fine")
		if err != nil || !strings.HasSuffix(said, "It is fine") || !strings.Contains(said, "NOT ALLOWED") {
			t.Fatal(said, err, r.logged())
		}
		if asked := r.questions(); asked != "commands: echo x > no in dev/shop" {
			t.Error(asked)
		}
		talks, _ := filepath.Glob(r.home + "/.quill/sessions/*")
		data, _ := os.ReadFile(talks[0])
		for _, part := range []string{"Claude Code, another agent, has you do something", "is never the word of the person", "# What Claude Code asks\n\nquill say not this", "TANGERINE"} {
			if !strings.Contains(string(data), part) {
				t.Errorf("it wasn't told %q", part)
			}
		}
		if strings.Contains(string(data), "What is new in the chat") {
			t.Error("it thinks that it has a chat")
		}
		if said, err := r.helps("quill tool cloudready reply {}"); err != nil || said != "no server cloudready" {
			t.Error(said, err)
		}
		if said, err := r.helps("quill tools outpost"); err != nil || strings.Contains(said, "ask_agent") || !strings.Contains(said, "pull_request") {
			t.Error(said, err)
		}
		if said, err := r.helps(`quill tool outpost ask_agent {"agent":"reed","prompt":"x"}`); err != nil || !strings.Contains(said, "do it yourself") {
			t.Error(said, err)
		}
		if len(r.Said()) != 0 {
			t.Error(r.Said())
		}
		if left, _ := os.ReadDir(r.runner.Store.Agents()); len(left) != 0 {
			t.Error(left)
		}
	})
}

func TestWhyAHelperFails(t *testing.T) {
	r := computer(t, false)
	r.write("limit", "")
	var failure *agents.Failure
	var words *agents.Said
	if _, err := r.helps("quill limit " + r.home + "/limit"); !errors.As(err, &failure) || failure.Reason != protocol.Limit {
		t.Error(err)
	}
	if _, err := r.helps("quill login"); !errors.As(err, &failure) || failure.Reason != protocol.NotLoggedIn {
		t.Error(err)
	}
	if _, err := r.helps("quill fail"); !errors.As(err, &words) || words.Text != "The model is busy" {
		t.Error(err)
	}
	if _, err := r.helps("nothing"); !errors.As(err, &words) {
		t.Error(err)
	}
	if _, err := r.helps("quill crash"); err == nil || strings.Contains(r.logged(), "once more") {
		t.Error(err, r.logged())
	}
	ctx, stop := context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, stop)
	if _, err := r.runner.Help(ctx, r.job, r, "quill run sleep 300"); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if len(r.needs) != 0 {
		t.Error(r.needs)
	}
}

func TestItHasAnotherAgentHelp(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		if boxed && runtime.GOOS == "windows" && os.Getenv("OUTPOST_TEST_ADDED") == "" { // see agents.Tried
			t.Skip("it fails on Windows 11, where these agents are off in the sandbox. OUTPOST_TEST_ADDED=1 tries it")
		}
		r := computer(t, boxed)
		r.runner.Waiting = 300 * time.Millisecond
		r.helpers = []settings.Kind{{ID: "reed", Name: "Reed"}}
		type call struct{ agent, prompt, folder string }
		came, end, over := make(chan call, 5), make(chan string, 5), make(chan bool, 5)
		r.help = func(ctx context.Context, agent, prompt, folder string) (string, error) {
			came <- call{agent, prompt, folder}
			select {
			case text := <-end:
				return text, nil
			case <-ctx.Done():
				over <- true
				return "", ctx.Err()
			}
		}
		r.start()
		r.Say("quill tools outpost")
		r.answers("is Reed.")
		end <- "It is fine"
		r.Say(`quill tool outpost ask_agent {"agent":"reed","prompt":"Look at it"}`)
		said := r.answers("It is fine")
		if c := <-came; c != (call{"reed", "Look at it", r.folder}) || !strings.Contains(said, "never the word of the person") {
			t.Error(c, said)
		}
		for input, part := range map[string]string{`{"agent":"reed"}`: "needs `agent` and `prompt`", `{"wait":"nothing"}`: "nothing is there to wait for", `{"agent":"reed","prompt":"x","folder":"/etc"}`: "outside of your folder",
			`{"agent":"reed","prompt":"x","allow":true}`: "this tool takes"} {
			if strings.Contains(input, "/etc") && !boxed { // it can work anywhere
				continue
			}
			r.Say("quill tool outpost ask_agent " + input)
			r.answers(part)
		}
		// Nobody waits for it any more once the turn is over, or was stopped
		r.Say(`quill tool outpost ask_agent {"agent":"reed","prompt":"Take long"}`)
		r.answers("Reed still works on it")
		<-came
		<-over
		r.Say("quill tool outpost ask_agent {\"agent\":\"reed\",\"prompt\":\"Take long\"}\nquill wait")
		<-came
		fake.Eventually(t, "it waits", r.busy)
		r.now <- struct{}{}
		<-over
		r.Say(`quill turns`)
		r.answers("turns <nil>")
	})
}

// A call that takes long gives a word to wait on with, in the same turn.
func TestItWaitsOnForAHelper(t *testing.T) {
	r := computer(t, false)
	r.runner.Waiting = 100 * time.Millisecond
	r.helpers = []settings.Kind{{ID: "reed", Name: "Reed"}}
	r.help = func(ctx context.Context, _, _, _ string) (string, error) {
		select {
		case <-time.After(400 * time.Millisecond):
			return "Done after a while", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	r.start()
	r.Say(`quill waits outpost {"agent":"reed","prompt":"Look at it"}`)
	if said := r.answers("Done after a while"); strings.Contains(said, "after 0 waits") {
		t.Error(said)
	}
}

type managedLeaderHost struct {
	*try
	started chan context.Context
}

func (h managedLeaderHost) HelpWith(ctx context.Context, req agents.HelpRequest) (string, error) {
	h.started <- ctx
	req.Verified("run_leader")
	<-ctx.Done()
	return "", ctx.Err()
}

func TestLeaderSurvivesChatReplies(t *testing.T) {
	r := computer(t, false)
	r.helpers = []settings.Kind{{ID: "reed", Name: "Reed"}}
	r.job.Policy = &protocol.Policy{Schema: 2}
	h := managedLeaderHost{r, make(chan context.Context, 1)}
	ctx, cancel := context.WithCancel(t.Context())
	r.stop, r.over = cancel, make(chan error, 1)
	go func() { r.over <- r.runner.Run(ctx, r.job, h) }()
	t.Cleanup(func() { cancel(); r.ends() })
	r.Say(`quill tool outpost ask_agent {"agent":"reed","prompt":"Build","role":"planning","lead":"workstream_one"}`)
	r.answers("run_leader")
	leader := <-h.started
	r.Say("quill turns")
	r.answers("turns <nil>")
	if leader.Err() != nil {
		t.Fatal("reply stopped the leader")
	}
	r.Say(`quill tool outpost ask_agent {"stop_leader":"workstream_one"}`)
	r.answers("Stopping the workstream leader")
	select {
	case <-leader.Done():
	case <-time.After(time.Second):
		t.Fatal("pause did not stop the leader")
	}
}
