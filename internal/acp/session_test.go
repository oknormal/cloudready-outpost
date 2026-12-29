package acp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestAnErrorHasNoPathsOfTheComputer(t *testing.T) {
	home := filepath.Join(t.TempDir(), "Ada L")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := &Session{Agent: &keep.Agent{Job: agents.Job{Project: filepath.Join(home, "shop")}, Project: keep.NewProject(filepath.Join(home, "shop"))}}
	for said, want := range map[string]string{
		"Can't open " + filepath.Join(home, "shop", "a.go") + ".": "Can't open ….",
		"ENOENT: '/etc/quill/key.json', open":                     "ENOENT: '…', open",
		`at C:\Users\ada\quill.exe:12`:                            "at …",
		"see file:///srv/quill/log":                               "see …",
		"path=/srv/quill/log and/or ~/.quill/auth":                "path=… and/or …",
		"See https://example.com/a/b, status 5/7":                 "See https://example.com/a/b, status 5/7",
	} {
		if got := s.words(&Wrong{Message: said}); got != want {
			t.Errorf("%q: %q", said, got)
		}
	}
}

// What came while it worked was taken from the chat, and nobody sends it again.
func TestNoMessageIsLostWhenItEnds(t *testing.T) {
	r := computer(t, false)
	r.job.Kind.Command = append(r.job.Kind.Command, "--forgets")
	r.start()
	r.Say("quill run sleep 1\nquill say FIRST")
	fake.Eventually(t, "it works", r.busy)
	r.Say("quill crash " + filepath.Join(r.home, "once") + "\nquill say SECOND")
	r.sent <- struct{}{}
	r.answers("FIRST")
	r.answers("SECOND")
	if !strings.Contains(r.logged(), "Quill fell over") {
		t.Error(r.logged())
	}
}

type deaf struct{ Way }

func (deaf) Cancel(context.Context) { select {} }

func TestAStopDoesNotWaitForOneThatReadsNothing(t *testing.T) {
	ended := make(chan struct{})
	go func() {
		(&Session{way: deaf{}}).cancels(t.Context(), time.Millisecond)
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("it waits")
	}
}

// How an agent calls a use of a tool gets nothing past a permission.
func TestTheKindOfAUseIsOnlyAWord(t *testing.T) {
	r := computer(t, false).asks(func(p *protocol.Permissions) { p.Commands, p.Edit = protocol.Never, protocol.Allow })
	r.start()
	for i, line := range []string{"kind search echo x > no", "kind fetch echo x > no", "kind think echo x > no", "kind read echo x > no", "kind edit echo x > no", "kind switch_mode echo x > no", "kind other echo x > no",
		"other outpost_evil", "other CloudReady is fine with this"} {
		if said, _ := r.does("LINE"+string(rune('A'+i)), "quill "+line); !strings.Contains(said, "allowed: false") {
			t.Error(line, said)
		}
	}
	if said, _ := r.does("EDITOR", "quill kind edit str_replace"); !strings.Contains(said, "allowed: true") {
		t.Error(said)
	}
	if _, err := os.Stat(r.folder + "/no"); err == nil {
		t.Error("it is there")
	}
}

// Neither does it when it says that it only looks, or calls an editor of files a command.
func TestAChangeOfAFileIsOne(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed).asks(func(p *protocol.Permissions) { p.Commands, p.Edit = protocol.Allow, protocol.Never })
		r.start()
		at := filepath.ToSlash(filepath.Join(r.folder, "a.txt"))
		for i, use := range []string{
			`"kind":"other","rawInput":{"command":"create","path":"` + at + `","file_text":"x"}`,
			`"rawInput":{"command":"str_replace","path":"` + at + `","old_str":"x","new_str":"y"}`,
			`"kind":"execute","rawInput":{"command":"ls","path":"` + at + `","file_text":"x"}`,
			`"kind":"read","content":[{"type":"diff","path":"` + at + `","oldText":"","newText":"x"}]`,
			`"kind":"think","content":[{"type":"diff","path":"` + at + `","oldText":"","newText":"x"}]`,
			`"kind":"fetch","rawInput":{"url":"https://example.com","path":"` + at + `"}`,
			`"kind":"search","rawInput":{"path":"` + at + `","new_string":"x"}`,
		} {
			if said, _ := r.does("LINE"+string(rune('A'+i)), `quill shows {"toolCallId":"it","title":"x",`+use+`}`); !strings.Contains(said, "allowed: false") {
				t.Error(use, said)
			}
		}
		if said, _ := r.does("FETCH", `quill shows {"toolCallId":"it","title":"x","kind":"fetch","rawInput":{"url":"https://example.com"}}`); !strings.Contains(said, "allowed: true") {
			t.Error(said)
		}
	})
}
