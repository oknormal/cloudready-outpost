package acp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

const (
	// mostPrinted is how much of what a program prints is kept, and endless is how much of it ends the program.
	mostPrinted = 1 << 20
	endless     = 256 << 20
)

// Printed is what a program wrote that was started for one message.
type Printed struct {
	Out, Err string
	// Failed says how it ended, when that wasn't well.
	Failed error
}

var (
	// ErrQuiet says that the program was ended because nothing came from it for too long, and ErrEndless that far too much did.
	ErrQuiet   = errors.New("it printed nothing for too long, so it was stopped")
	ErrEndless = errors.New("it didn't stop printing, so it was stopped")
)

// runEach is the life of an agent of which nothing runs between two messages.
func (s *Session) runEach(ctx context.Context) error {
	s.way = s.runner.way(s)
	s.offers()
	defer s.fine()
	live := s.live
	if s.lives != nil {
		live = s.lives
	}
	return live(ctx)
}

// Once starts a program where the agent is, and waits for its end. `input` is what it can read, or nil for nothing at all. It is ended with all that it started
// when ctx is over, and when it prints nothing for as long as `quiet`. All of it is gone when this returns.
func (s *Session) Once(ctx context.Context, argv []string, input *string, quiet time.Duration) (p Printed, err error) {
	// What is around an agent ends with it, so each time has its own. A new place for that is made for each start, also after a crash
	one := &Session{Agent: s.place.Agent(""), place: s.place, talks: s.talks, runner: s.runner, files: s.files, open: map[int]context.CancelFunc{}, uses: map[string]Use{}, allowed: map[string]bool{}}
	ctx, over := context.WithCancelCause(ctx)
	defer over(nil)
	in, inW, err := os.Pipe()
	if err != nil {
		return p, err
	}
	defer inW.Close()
	out, outW, err := os.Pipe()
	if err != nil {
		in.Close()
		return p, err
	}
	defer out.Close()
	var cmd *exec.Cmd
	var end func()
	var said *keep.Tail
	for tries := 1; ; tries++ {
		said = &keep.Tail{}
		cmd, end, err = one.start(ctx, s.place.Work, argv, keep.Streams{In: in, Out: outW, Err: said})
		if tries == 5 || !errors.Is(err, sandbox.ErrPortTaken) {
			break
		}
		s.Host.Log("Trying again with other ports: %v", err)
	}
	in.Close()
	outW.Close()
	if err != nil {
		return p, err
	}
	if input != nil {
		go func() {
			io.WriteString(inW, *input) // some never read it, and that ends with the pipe
			inW.Close()
		}()
	} else {
		inW.Close()
	}
	var last atomic.Int64
	heard := func() { last.Store(time.Now().UnixNano()) }
	heard()
	text, read := strings.Builder{}, make(chan struct{})
	go func() {
		defer close(read)
		buffer, all := make([]byte, 1<<15), 0
		for {
			n, err := out.Read(buffer)
			if n > 0 {
				heard()
				text.Write(buffer[:min(n, mostPrinted-text.Len())])
				if all += n; all > endless {
					over(ErrEndless)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	looks := time.NewTicker(min(time.Second, max(quiet/4, time.Millisecond)))
	defer looks.Stop()
	for waits := true; waits; {
		select {
		case p.Failed = <-ended:
			waits = false
		case <-ctx.Done():
			end()
			<-ended
			waits = false
		case <-looks.C:
			if one.asking() { // the person has a question of it, and it can't go on before that
				heard()
			}
			if time.Since(time.Unix(0, last.Load())) > quiet {
				over(ErrQuiet)
			}
		}
	}
	one.withdraw()
	end()
	select {
	case <-read:
	case <-time.After(2 * time.Second): // something else still has the other end
		out.Close()
		<-read
	}
	p.Out, p.Err = text.String(), said.Text()
	return p, context.Cause(ctx)
}

// asking says whether a question of this turn waits for the person.
func (s *Session) asking() bool {
	s.reading.Lock()
	defer s.reading.Unlock()
	return len(s.open) > 0
}

// Failing is what a program that failed said, for the person, as an error of a turn. What it is about is known from its words.
func Failing(format string, values ...any) *Wrong {
	return &Wrong{Code: failed, Message: fmt.Sprintf(format, values...)}
}

// WantsLogin and WantsTerminal say what a program wants, by its words.
func WantsLogin(said string) bool    { return login.MatchString(said) }
func WantsTerminal(said string) bool { return terminal.MatchString(said) }

// Shown is the last of what a program wrote, for people.
func Shown(said string) string { return shown(said) }

// Trial is a test of an agent that is started for each message. `looks` starts it with Once, and says what came of it.
func (r *Runner) Trial(ctx context.Context, job agents.Job, doing func(string), looks func(ctx context.Context, s *Session, folder string) error) (agents.Found, error) {
	return r.trial(ctx, job, doing, func(ctx context.Context, t *tester, place *keep.Place, files []string) error {
		s := &Session{Agent: place.Agent(""), place: place, talks: &talks{}, runner: r, files: files}
		if err := looks(ctx, s, t.folder); err != nil {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return s.why(err)
		}
		return nil
	})
}
