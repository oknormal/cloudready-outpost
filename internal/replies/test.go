package replies

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/acp"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// trying is how long it can take to answer the message of a test.
const trying = 3 * time.Minute

// asks is that message. It has several lines, because the ones of a chat do too.
const asks = "# A short test\n\nThis checks that you can receive and answer a message. The word is %s.\n\nAnswer with that word, and do nothing else."

// Test is that of agents.Tester. It finds out how the program takes a message: as its last word, or on its input. When the person said it, only that is tried.
func (r *Runner) Test(ctx context.Context, job agents.Job, doing func(string)) (agents.Found, error) {
	job.BeginChecks()
	job.Check("start", "Start the agent", "active", "")
	job.Check("reply", "Reply to a message", "active", "")
	kind := job.Kind
	ways := []settings.Message{settings.AsWord, settings.OnInput}
	if is := kind.Takes(); is != "" {
		ways = []settings.Message{is}
	}
	var takes settings.Message
	found, err := r.Trial(ctx, job, doing, func(ctx context.Context, s *acp.Session, folder string) error {
		unfit := &agents.Unfit{Way: settings.WayReplies}
		for _, one := range ways {
			doing("Testing whether " + kind.Name + " replies to a message sent " + map[settings.Message]string{settings.AsWord: "as a command argument", settings.OnInput: "through standard input"}[one])
			kind.Message = one
			said, err := try(ctx, s, kind)
			var no *acp.Wrong
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case err == nil && said == "":
				takes = one
				job.Check("start", "Start the agent", "passed", "")
				job.Check("reply", "Reply to a message", "passed", "")
				return nil
			case errors.As(err, &no):
				said = no.Message
				if no.Printed != "" {
					said += " " + no.Printed
				}
				if acp.WantsLogin(said) {
					return no
				}
			case err != nil:
				return err
			}
			if unfit.Said == "" || !unfit.Terminal { // the last one says as much as the first
				unfit.Said, unfit.Terminal = said, acp.WantsTerminal(said)
			}
		}
		return unfit
	})
	if err != nil {
		return found, err
	}
	for _, c := range []struct{ id, label string }{
		{"tools", "Use CloudReady tools"}, {"command", "Command access"}, {"edit", "File editing"}, {"limit", "Report usage limit resets"}, {"steer", "Accepts message steering"}, {"resume", "Continue after a restart"},
	} {
		job.Check(c.id, c.label, "unsupported", "This command only supports replies to messages.")
	}
	found.Way, found.Message, found.Can = settings.WayReplies, takes, Can()
	return found, nil
}

// try gives it one message, and what it said when that was no answer. Only to write the message again is none, as many programs do that aren't meant for this.
func try(ctx context.Context, s *acp.Session, kind settings.Kind) (said string, err error) {
	word := "w" + strings.ToLower(rand.Text()[:10])
	message := fmt.Sprintf(asks, word)
	ctx, over := context.WithTimeoutCause(ctx, trying, acp.ErrQuiet)
	defer over()
	answer, err := once(ctx, s, kind, message, trying)
	if err != nil {
		return "", err
	}
	if rest := strings.ReplaceAll(answer, printed(message), ""); strings.Contains(strings.ReplaceAll(rest, fmt.Sprintf("The word is %s.", word), ""), word) {
		return "", nil
	}
	return "It answered: " + acp.Shown(answer), nil
}
