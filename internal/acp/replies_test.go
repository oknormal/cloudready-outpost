package acp_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/oknormal/cloudready-outpost/internal/acp"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/replies"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// repliesHere is a computer with an agent that only prints, for which Quill stands in. See its prints.go.
func repliesHere(t *testing.T, boxed bool, flags ...string) (*acp.Try, *replies.Runner) {
	r := acp.Computer(t, boxed)
	runner := replies.New(r.Keeper(), "1.2.3")
	runner.Patience = 5 * time.Second
	k := r.Job().Kind
	k.Way, k.Command, k.Can = settings.WayReplies, append([]string{k.Command[0], "prints"}, flags...), replies.Can()
	r.Is(k, runner.Runner)
	return r, runner
}

func TestAnAgentThatOnlyReplies(t *testing.T) {
	acp.Both(t, func(t *testing.T, boxed bool) {
		for _, flags := range [][]string{nil, {"--text={message}", "{message}"}, {"--reads", "{input}"}} {
			r, _ := repliesHere(t, boxed, flags...)
			r.Job().Settings.Prompt = "This computer is slow."
			r.Start()
			r.Say("quill say The code is BLUE")
			r.Answers(`reply {"text":"The code is BLUE"}`)
			// It is another one each time, and hears what was said before
			r.Say("quill knows The code is BLUE\nquill say SECOND")
			if said := r.Answers("SECOND"); !strings.Contains(said, "knows: true") {
				t.Error(flags, said)
			}
			r.Say("quill got")
			got := r.Answers("# The message that you answer now")
			for _, part := range []string{"# Where you are", "> This computer is slow.", "TANGERINE", "Person: quill say The code is BLUE", "Chat agent: The code is BLUE", "SECOND"} {
				if !strings.Contains(got, part) {
					t.Errorf("%v: it didn't get %q: %s", flags, part, got)
				}
			}
			if strings.Contains(got, "<message") || strings.Contains(got, "`reply`") || strings.Contains(got, "in a sandbox") != boxed {
				t.Error(got)
			}
			r.Say("quill colours")
			if said := r.Answers("Bold"); said != `reply {"text":"Bold\nDone �"}` {
				t.Errorf("%q", said)
			}
			r.Say("quill lots")
			if said := r.Answers("START"); len(said) > 12_100 || !strings.HasSuffix(said, `…"}`) || !utf8.ValidString(said) {
				t.Error(len(said), said[len(said)-20:])
			}
		}
	})
}

func TestWhatOneThatOnlyRepliesCanOpen(t *testing.T) {
	r, _ := repliesHere(t, true)
	p := r.May0()
	p.Commands, p.Edit = protocol.Ask, protocol.Never
	r.Says("yes")
	r.Start()
	r.Say(fmt.Sprintf("quill run cat %[1]s/.quill/login %[1]s/.ssh/id\nquill write made it\nquill say END1", r.Home()))
	if said := r.Answers("END1"); strings.Contains(said, "SECRET") || !acp.Closed(said) {
		t.Error(said)
	}
	if asked := r.Questions(); !strings.HasPrefix(asked, "commands: cat ") {
		t.Error(asked)
	}
	r.Says("no")
	r.Say("quill run echo $((40+2))\nquill say END2")
	if said := r.Answers("END2"); strings.Contains(said, "42") {
		t.Error(said)
	}
	// Nobody answers: that doesn't count as if it printed nothing, and Stop takes the question back
	r.Says("")
	r.Say("quill run echo later")
	fake.Eventually(t, "the question", func() bool { return strings.Contains(r.Questions(), "echo later") })
	r.Stops()
	fake.Eventually(t, "it is taken back", func() bool { return strings.Contains(r.Questions(), "taken back") })
}

func TestOneThatOnlyRepliesAndDoesNotEnd(t *testing.T) {
	acp.Both(t, func(t *testing.T, boxed bool) {
		r, runner := repliesHere(t, boxed)
		t.Cleanup(func() {
			if t.Failed() {
				t.Log(r.Needed())
			}
		})
		runner.Quiet = 1500 * time.Millisecond
		r.Start()
		r.Say("quill never")
		fake.Eventually(t, "it is stopped", func() bool { return strings.Contains(r.Needed(), "Quill printed nothing for 1.5s, so it was stopped.") })
		// The next one hears of it, and what was wrong is over
		r.Say("quill knows (No answer: this was stopped, or it failed.)\nquill say AFTER")
		if said := r.Answers("AFTER"); !strings.Contains(said, "knows: true") {
			t.Error(said)
		}
		fake.Eventually(t, "it is fine again", func() bool { return strings.HasSuffix(r.Needed(), "-turn-failed") })
		runner.Quiet = time.Minute
		r.Say("quill never")
		fake.Eventually(t, "it works", r.Busy)
		time.Sleep(500 * time.Millisecond)
		r.Tells("quill say MEANWHILE")
		r.Stops()
		r.Answers("MEANWHILE")
		if left := running(r.Home()); len(left) > 0 {
			t.Error("this goes on:", left)
		}
		r.Say("quill quiet")
		fake.Eventually(t, "it says why", func() bool { return strings.Contains(r.Needed(), "printed no answer. It said: I have nothing to say") })
		r.Say("quill fail")
		fake.Eventually(t, "it says why", func() bool {
			return strings.Contains(r.Needed(), "ended with an error (exit status 1): The model is busy")
		})
		r.Say("quill endless")
		fake.Eventually(t, "it is stopped", func() bool { return strings.Contains(r.Needed(), "Quill didn't stop printing") })
	})
}

// running is what works in a folder of the test.
func running(home string) (all []string) {
	places, _ := filepath.Glob("/proc/[0-9]*/cwd")
	for _, p := range places {
		if at, _ := os.Readlink(p); strings.HasPrefix(at, home) {
			said, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "cmdline"))
			all = append(all, strings.ReplaceAll(string(said), "\x00", " "))
		}
	}
	return all
}

func TestTheLimitOfOneThatOnlyReplies(t *testing.T) {
	r, runner := repliesHere(t, false)
	runner.Again = 700 * time.Millisecond
	r.Write("limit", "")
	r.Start()
	r.Say("quill limit " + r.Home() + "/limit\nquill say DONE AFTER ALL")
	fake.Eventually(t, "the limit", func() bool { return strings.Contains(r.Needed(), "+usage-limit") })
	os.Remove(r.Home() + "/limit")
	r.Answers("DONE AFTER ALL")
	r.Say("quill knows (No answer\nquill say END")
	if said := r.Answers("END"); !strings.Contains(said, "knows: false") {
		t.Error(said)
	}
	// Without a login it isn't started again and again
	os.Remove(r.Home() + "/.quill/login")
	r.Say("quill say Hello")
	var failure *agents.Failure
	if err := r.Ends(); !errors.As(err, &failure) || failure.Reason != protocol.NotLoggedIn {
		t.Error(err)
	}
}

// A new one goes on with what was said, and answers what waits. All that is only for agents with tools starts nothing.
func TestOneThatOnlyRepliesGoesOn(t *testing.T) {
	r, _ := repliesHere(t, false)
	r.Start()
	r.Tell(map[string]any{"text": ""}, "The rules changed. Now call `listen` again.")
	r.Tell(map[string]any{"text": "", "before": "Person: Which color?\n\nChat agent: BLUE"}, "<earlier>")
	r.Say("quill knows Chat agent: BLUE\nquill say FIRST")
	if said := r.Answers("FIRST"); !strings.Contains(said, "knows: true") {
		t.Error(said)
	}
	if said := r.Said(); len(said) != 1 {
		t.Error(said)
	}
	r.Tell(map[string]any{"text": "", "before": "Person: quill say HELLO", "waits": true}, "<earlier>")
	fake.Eventually(t, "it was started", func() bool { return strings.Contains(r.Needed(), "printed no answer") })
}

func TestHelpOfOneThatOnlyReplies(t *testing.T) {
	acp.Both(t, func(t *testing.T, boxed bool) {
		r, _ := repliesHere(t, boxed)
		if said, err := r.Helps("quill say It is fine"); err != nil || said != "It is fine" {
			t.Error(said, err)
		}
		said, err := r.Helps("quill got")
		if err != nil || !strings.Contains(said, "is not the word of the person") || strings.Contains(said, "of a chat in CloudReady") {
			t.Error(said, err)
		}
	})
}

func TestTheTestOfOneThatOnlyReplies(t *testing.T) {
	acp.Both(t, func(t *testing.T, boxed bool) {
		r, runner := repliesHere(t, boxed)
		quill := r.Job().Kind.Command[0]
		all := agents.Kinds{Ways: map[settings.Way]agents.Runner{settings.WayACP: &acp.Runner{Keeper: r.Keeper(), Version: "1", Begins: 2 * time.Second}, settings.WayReplies: runner}}
		for _, one := range []struct {
			command []string
			takes   settings.Message
			said    string // when it can't be used
		}{
			{[]string{quill, "prints"}, settings.AsWord, ""},
			{[]string{quill, "prints", "--reads"}, settings.OnInput, ""},
			{[]string{quill, "prints", "--reads", settings.AnInput}, settings.OnInput, ""},
			{[]string{quill, "prints", settings.AWord}, settings.AsWord, ""},
			{[]string{quill, "prints", "--reads", settings.AWord}, "", "usage: quill"},
			{[]string{quill, "prints", "--echo"}, "", "It answered: "},
			{[]string{quill, "prints", "--deaf"}, "", "usage: quill"},
		} {
			job := *r.Job()
			job.Kind.Way, job.Kind.Command, job.Kind.Can = settings.WayACP, one.command, settings.Untried()
			if job.Kind.Takes() != "" { // see settings.NewKind
				job.Kind.Way = settings.WayReplies
			}
			checks := map[string]agents.TestCheck{}
			job.TestCheck = func(c agents.TestCheck) { checks[c.ID] = c }
			var doing []string
			found, err := all.Test(t.Context(), job, func(s string) { doing = append(doing, s) })
			if one.said == "" {
				if err != nil || found.Way != settings.WayReplies || found.Message != one.takes || found.Can != replies.Can() {
					t.Errorf("%v: %+v %v", one.command, found, err)
				}
				if checks["start"].State != "passed" || checks["reply"].State != "passed" || checks["tools"].State != "unsupported" || checks["resume"].State != "unsupported" {
					t.Errorf("reply-only results: %+v", checks)
				}
				if told := slices.Contains(doing, "Quill doesn't speak ACP with this command."); told != (job.Kind.Way == settings.WayACP) {
					t.Error(doing)
				}
				continue
			}
			var unfit *agents.Unfit
			if !errors.As(err, &unfit) || unfit.Way != settings.WayReplies || !strings.Contains(unfit.Said, one.said) || found.Way != "" {
				t.Errorf("%v: %+v %v", one.command, found, err)
			}
		}
		// One that was tested before isn't another one now
		job := *r.Job()
		job.Kind.Way, job.Kind.Tested = settings.WayACP, &settings.Tested{}
		var unfit *agents.Unfit
		if _, err := all.Test(t.Context(), job, func(string) {}); !errors.As(err, &unfit) || unfit.Way != "" {
			t.Error(err)
		}
		os.Remove(r.Home() + "/.quill/login")
		var failure *agents.Failure
		if _, err := runner.Test(t.Context(), *r.Job(), func(string) {}); !errors.As(err, &failure) || failure.Reason != protocol.NotLoggedIn {
			t.Error(err)
		}
	})
}
