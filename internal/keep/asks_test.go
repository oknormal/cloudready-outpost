package keep

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// another is the agent that is asked. It works until it is told what to say, or has to end.
type another struct {
	*owner
	began chan string // what it was asked, and where
	says  chan string
	ended chan struct{}
}

func (o *another) Helpers() []settings.Kind {
	return []settings.Kind{{ID: "codex", Name: "Codex"}}
}

func (o *another) Help(ctx context.Context, id, prompt, folder string) (string, error) {
	o.began <- fmt.Sprintf("%s: %s in %s", id, prompt, folder)
	select {
	case said := <-o.says:
		if said == "" {
			return "", errors.New("Codex isn't logged in")
		}
		return said, nil
	case <-ctx.Done():
		o.ended <- struct{}{}
		return "", ctx.Err()
	}
}

func asksAnother(t *testing.T) (*Agent, *another) {
	t.Helper()
	a, p, _ := one(t)
	o := &another{owner: p, began: make(chan string, 9), says: make(chan string, 9), ended: make(chan struct{}, 9)}
	a.Host = o
	a.Keeper.Waiting = time.Minute
	t.Cleanup(a.noHelpers)
	return a, o
}

const review = `{"agent":"codex","prompt":"Review this"}`

var toWait = regexp.MustCompile("`wait`: (\"[a-z0-9]+\")")

func TestAnAnswerOfAnotherAgent(t *testing.T) {
	a, o := asksAnother(t)
	o.says <- "All fine."
	said, err := a.ask(t.Context(), jsontext.Value(review))
	if err != nil || !strings.Contains(said, "Codex") || !strings.HasSuffix(said, "\n\nAll fine.") || <-o.began != "codex: Review this in "+a.Job.Folder {
		t.Error(said, err)
	}
	o.says <- ""
	if said, err := a.ask(t.Context(), jsontext.Value(review)); err == nil || said != "" || !strings.Contains(err.Error(), "logged in") {
		t.Error("it failed, and that is why:", said, err)
	}
	o.says <- strings.Repeat("ö", longestAnswer+1)
	if said, err := a.ask(t.Context(), jsontext.Value(review)); err != nil || strings.Count(said, "ö") != longestAnswer || !utf8.ValidString(said) || !strings.Contains(said, "left out") {
		t.Error("a long one is cut, and says so:", len(said), err)
	}
}

// An agent gives up on a tool that takes long, so it gets a name for the answer and asks for that again. It gets each answer once.
func TestWaitForAnotherAgent(t *testing.T) {
	a, o := asksAnother(t)
	a.Keeper.Waiting = time.Millisecond
	said, err := a.ask(t.Context(), jsontext.Value(review))
	id := toWait.FindStringSubmatch(said)
	if err != nil || id == nil {
		t.Fatal(said, err)
	}
	wait := jsontext.Value(`{"wait":` + id[1] + `}`)
	if again, err := a.ask(t.Context(), wait); err != nil || again != said {
		t.Error("it still works, so the same name counts:", again, err)
	}
	if said, err := a.ask(t.Context(), jsontext.Value(`{"wait":"abcdefgh"}`)); err == nil {
		t.Error("nobody works under that name:", said)
	}
	a.Keeper.Waiting = time.Minute
	o.says <- "Two mistakes."
	if said, err := a.ask(t.Context(), wait); err != nil || !strings.HasSuffix(said, "Two mistakes.") {
		t.Error(said, err)
	}
	if said, err := a.ask(t.Context(), wait); err == nil {
		t.Error("it had the answer already:", said)
	}
	if len(o.began) != 1 {
		t.Error("waiting started another one")
	}
}

// What another agent does is done for this one, so nothing of it goes on once nobody wants it.
func TestAnotherAgentEnds(t *testing.T) {
	a, o := asksAnother(t)
	ask := func(ctx context.Context) chan error {
		done := make(chan error, 1)
		go func() { _, err := a.ask(ctx, jsontext.Value(review)); done <- err }()
		<-o.began
		return done
	}
	gone := func(why string) {
		t.Helper()
		select {
		case <-o.ended:
		case <-time.After(10 * time.Second):
			t.Fatal("it still works, although", why)
		}
	}

	ctx, stop := context.WithCancel(t.Context())
	took, stays := ask(ctx), ask(t.Context())
	stop()
	if gone("the call was taken back"); !errors.Is(<-took, context.Canceled) {
		t.Error("the call had an answer")
	}
	select {
	case <-o.ended:
		t.Error("the other call ended with it")
	case err := <-stays:
		t.Error("the other call is over:", err)
	case <-time.After(20 * time.Millisecond):
	}

	a.StopHelpers()
	if gone("the turn is over"); <-stays == nil {
		t.Error("a call after the turn had an answer")
	}

	left := ask(t.Context())
	var all sync.WaitGroup
	all.Go(a.noHelpers)
	if gone("the agent ended"); <-left == nil {
		t.Error("a call of an agent that ended had an answer")
	}
	all.Wait()
	if _, err := a.ask(t.Context(), jsontext.Value(review)); err == nil || len(o.began) != 0 {
		t.Error("another one began after the end:", err)
	}
}

func TestAnAgentThatHelpsAsksNobody(t *testing.T) {
	a, o := asksAnother(t)
	a.Job.Helps = "Claude Code"
	if said, err := a.ask(t.Context(), jsontext.Value(review)); err == nil || len(o.began) != 0 || len(a.helpers()) != 0 {
		t.Error(said, err)
	}
}
