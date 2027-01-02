// Package replies runs any program that takes a message and prints an answer. It is started once for each message, and knows nothing of the one before, so
// each comes with the last ones of the chat. It has no tools of CloudReady or Outpost, and can't ask for anything itself.
//
//	replies.go  gives it a message, and takes what it prints
//	text.go     what it gets to read, and what people get to read of it
//	test.go     finds out how it takes a message
//
// All else is as for every other agent, see internal/acp.
package replies

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/acp"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

const (
	// quiet is how long it can go on without printing anything.
	quiet = 20 * time.Minute
	// told is how much of the chat it gets with each message, in bytes.
	told = 20_000
)

// most is how long the text for it can be, in bytes. As a word of a command, it can't be much longer.
var most = map[bool]int{false: 100_000, true: 24_000}[runtime.GOOS == "windows"]

// environment keeps most programs from writing for a terminal.
var environment = []string{"NO_COLOR=1", "TERM=dumb"}

// Runner is an agents.Runner. main has to call what acp.Runner needs.
type Runner struct {
	*acp.Runner
	// Quiet is for tests: how long it can go on without printing anything.
	Quiet time.Duration
}

// New makes one.
func New(keeper *keep.Keeper, version string) *Runner {
	r := &Runner{}
	r.Runner = &acp.Runner{Keeper: keeper, Version: version, Env: environment, Each: true, Speaks: func(s *acp.Session) acp.Way { return &way{Session: s, runner: r} }}
	return r
}

// Told is what each message begins with, see agents.Runner.
func (r *Runner) Told(ctx context.Context, job agents.Job) (string, error) {
	job, _, err := r.Around(ctx, job)
	if err != nil {
		return "", err
	}
	return keep.Brief(job, job.Project), nil
}

// way is one chat with it.
type way struct {
	*acp.Session
	runner *Runner

	mu     sync.Mutex
	before []string // what was said in the chat, the last at the end
	open   string   // what it didn't answer yet
}

func (w *way) Begin(context.Context) error                    { return nil }
func (w *way) Got(context.Context, acp.Line, *sync.WaitGroup) {}

// Cancel has nothing to do: the program ends with the context of Prompt.
func (w *way) Cancel(context.Context) {}

// Hears takes only the words of the person. What CloudReady says to its agents besides is about tools that this one doesn't have.
func (w *way) Hears(h chat.Heard) []chat.Block {
	if h.Said == nil { // nobody knows what is in it
		return h.Blocks
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if h.Said.Before != "" {
		w.before, w.open = []string{h.Said.Before}, ""
	}
	switch {
	case h.Said.Text != "":
		return []chat.Block{chat.Text(h.Said.Text)}
	case h.Said.Waits:
		return []chat.Block{chat.Text(goesOn)}
	}
	return nil
}

// Prompt starts the program with a message.
func (w *way) Prompt(ctx context.Context, blocks []chat.Block) (string, error) {
	texts := []string{}
	for _, b := range blocks {
		texts = append(texts, b.Text)
	}
	message := strings.TrimSpace(strings.Join(texts, "\n\n"))
	w.mu.Lock()
	if w.open != "" && !strings.Contains(message, w.open) { // otherwise it is done again now, such as after a usage limit
		w.says(person, w.open)
		w.says(itself, "(No answer: this was stopped, or it failed.)")
	}
	w.open = message
	before := slices.Clone(w.before)
	w.mu.Unlock()
	answer, err := w.once(ctx, composed(keep.WithPrompt(w.Job, keep.Brief(w.Job, w.Project.Now())), w.OfProject(w.Project.Now()), before, message, w.Job.Helps != ""))
	if err != nil {
		if ctx.Err() != nil && context.Cause(ctx) == context.Canceled {
			return "cancelled", nil
		}
		return "", err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.says(person, message)
	w.says(itself, answer)
	w.open = ""
	w.Wrote(answer)
	return "end_turn", nil
}

// says keeps what was said for the next message. w.mu is held.
func (w *way) says(who, text string) {
	w.before = append(w.before, who+": "+text)
	size := 0
	for i := len(w.before) - 1; i >= 0; i-- {
		if size += len(w.before[i]); size > told {
			w.before = append([]string{lastOf(w.before[i], told-size+len(w.before[i]))}, w.before[i+1:]...)
			return
		}
	}
}

// once gives it a text, and gives what it answered.
func (w *way) once(ctx context.Context, text string) (string, error) {
	return once(ctx, w.Session, w.Job.Kind, text, cmp.Or(w.runner.Quiet, quiet))
}

func once(ctx context.Context, s *acp.Session, kind settings.Kind, text string, quiet time.Duration) (string, error) {
	argv, input := kind.With(text)
	p, err := s.Once(ctx, argv, input, quiet)
	answer := printed(p.Out)
	said := func() string { return cmp.Or(acp.Shown(p.Err), "nothing") }
	switch {
	case errors.Is(err, acp.ErrQuiet) && answer == "":
		return "", acp.Failing("%s printed nothing for %s, so it was stopped.", kind.Name, lasts(quiet))
	case errors.Is(err, acp.ErrQuiet):
		no := acp.Failing("%s stopped printing and didn't end for %s, so it was stopped.", kind.Name, lasts(quiet))
		no.Printed = "The last that it printed: " + acp.Shown(answer)
		return "", no
	case errors.Is(err, acp.ErrEndless):
		return "", acp.Failing("%s didn't stop printing, so it was stopped.", kind.Name)
	case err != nil:
		return "", err
	case p.Failed != nil:
		no := acp.Failing("%s ended with an error (%v): %s", kind.Name, p.Failed, said())
		if acp.Shown(p.Err) == "" && answer != "" {
			no.Printed = "The last that it printed: " + acp.Shown(answer)
		}
		return "", no
	case answer == "":
		return "", acp.Failing("%s ended and printed no answer. It said: %s", kind.Name, said())
	}
	return answer, nil
}

func lasts(d time.Duration) string {
	if d < 2*time.Minute {
		return d.String()
	}
	return fmt.Sprintf("%d minutes", int(d.Minutes()))
}

// Can is what such an agent can do. There is nothing to try.
func Can() protocol.Can {
	no := protocol.Doesnt
	return protocol.Can{Tools: no, Asks: no, Resume: no, Steer: no, Limit: no}
}
