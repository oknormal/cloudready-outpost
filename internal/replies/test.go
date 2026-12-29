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
const asks = "# A short test\n\nThis looks whether you get a message and answer it. The word is %s.\n\nAnswer with that word, and do nothing else."

// Test is that of agents.Tester. It finds out how the program takes a message: as its last word, or on its input. When the person said it, only that is tried.
func (r *Runner) Test(ctx context.Context, job agents.Job, doing func(string)) (agents.Found, error) {
	kind := job.Kind
	ways := []settings.Message{settings.AsWord, settings.OnInput}
	if is := kind.Takes(); is != "" {
		ways = []settings.Message{is}
	}
	var takes settings.Message
	found, err := r.Trial(ctx, job, doing, func(ctx context.Context, s *acp.Session, folder string) error {
		unfit := &agents.Unfit{Way: settings.WayReplies}
		for _, one := range ways {
			doing("Now it gives " + kind.Name + " a message " + map[settings.Message]string{settings.AsWord: "in its command", settings.OnInput: "on its input"}[one] + ", and looks whether it prints an answer.")
			kind.Message = one
			said, err := try(ctx, s, kind)
			var no *acp.Wrong
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case err == nil && said == "":
				takes = one
				return nil
			case errors.As(err, &no) && acp.WantsLogin(no.Message):
				return no
			case errors.As(err, &no):
				said = no.Message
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
