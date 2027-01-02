package acp

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/bridge"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/hold"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

const (
	// begins is how long it has to begin. Some of them look for a newer version of themselves first.
	begins = 2 * time.Minute
	// cut is how long it has to end a turn that was stopped.
	cut = 30 * time.Second
	// short is how long Outpost listens while the agent works. What it was told of is there already.
	short = 10 * time.Second
	// again is how often a usage limit is tried. Few of them say when it is over, and none in a way that is the same for all.
	again = 30 * time.Minute
	// settles is how long after the end of a limit it is tried, when that is known.
	settles = 5 * time.Second
	// checks is how often the clock on the wall is looked at. A timer stands still while the computer sleeps.
	checks = time.Minute
)

// talks is what stays when the agent is started once more: its chat, and what it hasn't done yet.
type talks struct {
	refresh *chat.Heard // accepted from the transport but never sent to the client
	chat    *chat.Chat
	session string // of the agent, to go on with
	changed bool   // it has that from an earlier Job, with other settings
	crashed bool
	turn    []chat.Block // what the turn that runs was started with, when that came from the chat
	left    []chat.Block // what a usage limit stopped
	next    time.Time    // when that is tried again

	mu      sync.Mutex
	steered []chat.Block // what it got while that ran
	pending []chat.Block // what the person sent while it worked
	spoke   bool         // it said something in the chat since the last message
	turns   int          // how many began
	runs    int          // the number of the one that runs, or 0
}

// begins is for each turn. What it gives back is for its end, and can be called more than once.
func (t *talks) begins() (ends func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.turns++
	t.runs = t.turns
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.runs = 0
	}
}

func (t *talks) turnNow() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.runs
}

// waitsIn is waits for a turn that still runs.
func (t *talks) waitsIn(turn int) []chat.Block {
	t.mu.Lock()
	defer t.mu.Unlock()
	if turn == 0 || turn != t.runs {
		return nil
	}
	return t.hands()
}

// waits hands over what the person sent while it worked.
func (t *talks) waits() []chat.Block {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.hands()
}

func (t *talks) hands() []chat.Block {
	blocks := t.pending
	t.pending = nil
	if len(blocks) > 0 {
		t.spoke = false
	}
	return blocks
}

func (t *talks) waiting(more []chat.Block) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pending = append(t.pending, more...)
}

// gets keeps what it gets while a turn runs, for when that doesn't come to its end.
func (t *talks) gets(blocks []chat.Block) []chat.Block {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.steered = append(t.steered, blocks...)
	return blocks
}

// got gives that, once.
func (t *talks) got() []chat.Block {
	t.mu.Lock()
	defer t.mu.Unlock()
	blocks := t.steered
	t.steered = nil
	return blocks
}

func (t *talks) said(is bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.spoke = is
}

func (t *talks) silent() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.spoke
}

// errStuck says that it was stopped and went on. It is started again then, which ends all that it ran.
var errStuck = errors.New("it didn't end a turn that was stopped")

// errLimit says that a usage limit ended a turn. What it was about is done later.
var errLimit = errors.New("it is at its usage limit")

// mostGiven is how many turns in a row can end because of a refusal before the agent isn't asked to go on any more.
const mostGiven = 3

// speaking are the tools with which it says something in the chat.
var speaking = []string{"reply", "ask"}

// Session is the agent while it runs. A Way has all of it.
type Session struct {
	*keep.Agent
	*talks
	runner *Runner
	place  *keep.Place
	files  []string // from the home folder

	pid         int    // of the agent, or of what is around it
	program     string // what it is, without what starts that
	talk        *talk
	way         Way
	tools       *chat.Tools
	sockets     map[string]string // by the names of the servers
	resumable   bool
	pictures    bool          // it takes them
	fresh       bool          // it hasn't heard yet where it is
	knows       bool          // the way tells it that when it begins
	heardPerson bool          // the running turn came from a message of the person
	did         bool          // a turn after a message of the person came to its end in this life
	runtime     *chat.Runtime // reported for this session before its first listen
	turns       *chat.Turns
	native      *nativeTurn   // protected by reading
	steering    chan struct{} // protected by reading
	resets      time.Time     // when its limit is over, as the person was told
	failed      func()        // takes back that a turn failed
	limited     func()        // takes back that it is at its limit

	reading sync.Mutex
	runID   string                     // active run id for CloudReady tool calls
	text    strings.Builder            // what it wrote since its last use of a tool
	last    string                     // the same before that, when it wrote nothing since
	open    map[int]context.CancelFunc // the questions of this turn
	number  int                        // of the last one
	uses    map[string]Use             // of tools in this turn, by their ids
	allowed map[string]bool            // of those, what was just allowed. See Use.about
	nos     []string                   // why something was refused in this turn
	stopped bool                       // the person stopped this turn, so nobody is asked anything for it
	given   int                        // how many turns in a row it ended because of that

	asked   func(Use)                                 // for a test: hears of each question that the agent asks itself
	serves  func(context.Context, jsontext.Value) any // for a test: the tools of CloudReady
	answer  string                                    // of a helper, which has no chat
	version string                                    // as the agent says it
	tail    *keep.Tail                                // the end of what it wrote about its problems
	lives   func(context.Context) error               // for a test: takes the place of live
}

// The sandbox can ask about commands as soon as the program starts, even
// for a login or discovery probe that never begins an ACP turn.
func (r *Runner) newSession(place *keep.Place, files []string, its *talks) *Session {
	return &Session{
		Agent: place.Agent(""), place: place, talks: its, runner: r, files: files,
		open: map[int]context.CancelFunc{}, uses: map[string]Use{}, allowed: map[string]bool{},
	}
}

type nativeTurn struct {
	*chat.Turn
	given   *chat.Delivery
	started atomic.Bool
	ready   chan struct{}
	release sync.Once
}

// TurnUsage is the negotiated usage sink for the prompt the provider is handling.
func (s *Session) TurnUsage() *chat.Usage {
	s.reading.Lock()
	defer s.reading.Unlock()
	if s.native == nil {
		return nil
	}
	return s.native.Usage()
}

// TurnStarted is called by the provider once the native turn/start request is accepted.
func (s *Session) TurnStarted(ctx context.Context) {
	s.reading.Lock()
	turn := s.native
	s.reading.Unlock()
	if turn != nil && ctx.Err() == nil && turn.started.CompareAndSwap(false, true) {
		turn.Started(ctx)
		turn.release.Do(func() { close(turn.ready) })
	}
}

func (s *Session) beforeNativeTool(ctx context.Context) error {
	s.reading.Lock()
	turn, steering := s.native, s.steering
	s.reading.Unlock()
	if turn != nil {
		select {
		case <-turn.ready:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if steering != nil {
		select {
		case <-steering:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// run is one life of the agent. It only returns when nothing of it is left.
func (s *Session) run(ctx context.Context, work string) error {
	if s.runner.Each {
		return s.runEach(ctx)
	}
	parentCtx := ctx
	ctx, over := context.WithCancelCause(ctx)
	defer over(nil)
	inR, inW, err := os.Pipe()
	if err != nil {
		return err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return err
	}
	// When it doesn't read any more, a line for it could wait forever, and with it the end
	defer context.AfterFunc(ctx, func() { inW.Close() })()
	var said *keep.Tail
	var cmd *exec.Cmd
	var end func()
	for tries := 1; ; tries++ {
		said = &keep.Tail{}
		s.tail = said
		cmd, end, err = s.start(ctx, work, s.Job.Kind.Command, keep.Streams{In: inR, Out: outW, Err: said})
		if tries == 5 || !errors.Is(err, sandbox.ErrPortTaken) {
			break
		}
		s.Host.Log("Trying again with other ports: %v", err)
	}
	inR.Close()
	outW.Close()
	if err != nil {
		inW.Close()
		outR.Close()
		return err
	}
	s.pid = cmd.Process.Pid
	s.talk = &talk{out: inW, waiting: map[string]chan Line{}}
	s.way = s.runner.way(s)
	var working sync.WaitGroup
	ended := make(chan error, 1)
	working.Go(func() {
		err := cmd.Wait()
		if err == nil {
			err = errors.New("it ended without an error")
		}
		over(fmt.Errorf("%w: %s", err, said))
		ended <- err
	})
	working.Go(func() {
		s.talk.read(outR, func(l Line) { s.way.Got(ctx, l, &working) })
		select { // its end says more
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			over(fmt.Errorf("%w: %s", errGone, said))
		}
	})
	live := s.live
	if s.lives != nil {
		live = s.lives
	}
	err = live(ctx)
	if errors.Is(err, errGone) || errors.Is(err, syscall.EPIPE) { // how it ended comes right after
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
	if why := context.Cause(ctx); why != nil {
		var failure *agents.Failure
		if !errors.As(err, &failure) && (err != nil || s.lives == nil || parentCtx.Err() != nil) {
			err = why
		}
	}
	s.fine()
	s.withdraw()
	end()
	over(nil)
	inW.Close()
	<-ended
	outR.Close()
	working.Wait()
	return err
}

// start makes its place and starts it. `end` ends it with all that it started.
func (s *Session) start(ctx context.Context, work string, argv []string, with keep.Streams) (_ *exec.Cmd, end func(), err error) {
	kind := s.Job.Kind
	argv = slices.Clone(argv)
	if argv[0], err = known.Program(argv[0]); err != nil {
		return nil, nil, &agents.Failure{Reason: protocol.NotInstalled, Err: err}
	}
	its := keep.Program{Path: argv[0], Files: s.files, Hidden: known.Hidden(kind), Websites: known.Websites(kind), Refused: s.refused, Gate: s.gate, Instead: "Add the program that it starts in place of it"}
	_, its.ReadOnly = known.Files(kind)
	boxed, script := s.Job.Sandbox == protocol.SandboxOn, false
	s.program = argv[0]
	if runtime.GOOS == "windows" {
		given := len(argv)
		if argv, err = sandbox.Behind(argv, boxed); err != nil {
			return nil, nil, &agents.Failure{Reason: protocol.NotInstalled, Err: err}
		}
		n := len(argv) - given // what starts its script is a program like any other
		script, s.program = n > 0, argv[n]
	}
	if boxed {
		if argv[0], its.Path, its.More, err = sandbox.Program(argv[0]); err == nil && script {
			var more []string
			_, _, more, err = sandbox.Program(s.program)
			its.More = append(its.More, more...)
		}
		if err != nil {
			return nil, nil, &agents.Failure{Reason: protocol.NotInstalled, Err: err}
		}
	}
	own, over, err := s.Enter(work, its)
	if err != nil {
		return nil, nil, err
	}
	var closing []func()
	end = func() {
		for _, f := range closing {
			f()
		}
		over()
	}
	defer func() {
		if err != nil {
			end()
		}
	}()
	s.offers()
	s.sockets = map[string]string{}
	s.tools.Run = s.CurrentRun
	cloudready := s.tools.Serve
	if s.Job.Tools != nil {
		cloudready = s.Job.Tools
	}
	if s.serves != nil {
		cloudready = s.serves
	}
	for name, serve := range map[string]func(context.Context, jsontext.Value) any{"cloudready": cloudready, keep.Own: s.serve} {
		if s.Job.Discovery || s.runner.Each || name != keep.Own && (s.Job.Preflight || s.Job.Helps != "" && s.Job.Tools == nil) {
			continue
		}
		socket := filepath.Join(own, name)
		os.Remove(socket) // from before a crash, where the folder stays
		close, err := bridge.Serve(ctx, socket, bridge.Tools, serve)
		if err != nil {
			return nil, nil, fmt.Errorf("the tools of the agent can't be offered: %w", err)
		}
		closing = append(closing, close)
		s.sockets[name] = socket
	}
	env := slices.Concat(known.Environment(kind, known.Asks(s.Job.Settings.Permissions)), s.runner.Env)
	cmd, err := s.Start(argv, env, with)
	return cmd, end, err
}

// offers makes the tools of CloudReady for this agent, with which Outpost also says in the chat what the agent wrote.
func (s *Session) offers() {
	s.tools = &chat.Tools{Chat: s.chat, BeforeCall: s.beforeNativeTool, Turn: s.turnNow, Waits: func(turn int) []chat.Block { return s.gets(s.waitsIn(turn)) }, Called: func(tool string) {
		if slices.Contains(speaking, tool) {
			s.said(true)
		}
	}}
}

// refused hears of each website that the filter refused, once. It must not wait for anything.
func (s *Session) refused(r filter.Refusal) {
	if _, testing := s.Host.(*tester); testing {
		s.Host.Log("Refused for the agent: %s", r)
		if r.Why == filter.NotListed {
			s.Host.Refused(r.Name)
		}
		return
	}
	go func() {
		s.Host.Log("Refused for the agent: %s", r)
		if s.Job.Settings.Permissions.Internet == protocol.Listed && r.Why == filter.NotListed {
			s.Host.Refused(r.Name)
		}
	}()
}

// login is how agents and the services of their models say that nobody is logged in. There is no other way to know it from many of them.
var login = regexp.MustCompile(`(?i)\b401\b|unauthori[sz]ed|not (logged|signed) in|(log|sign) ?in (first|again|to )|please (log|sign) ?in|(invalid|missing|no|incorrect) (api[ _-]?key|credentials)|api[ _-]?key (is )?(missing|required|invalid|not set)|authentication (required|failed|error)|(token|session) (has |is )?expired`)

// limit is the same for a usage limit. How long a text can be is also called one, and is something else.
var limit = regexp.MustCompile(`(?i)\b429\b|too many requests|\bquota\b|\b(usage|rate|session|spend(ing)?|hourly|daily|weekly|monthly)[ _-]?limit|(out of|insufficient|not enough) (credits?|balance|funds)|resource[ _]exhausted`)

// secret is what nobody needs to read in an error: a number of a request, or a key.
var secret = regexp.MustCompile(`[A-Za-z0-9_-]{24,}`)

// place is a path of this computer. An address of a website isn't one, and neither is "and/or".
var (
	word  = regexp.MustCompile("[^\\s\"'`<>()|,;]+")
	place = regexp.MustCompile(`(?:^|[=:\[{])(?:file://)?(?:~[/\\]|/[^/]+/|[A-Za-z]:[/\\]|\\\\)\S*`)
)

// words is an error of the agent for the person, without what is only for this computer. The log has all of it.
func (s *Session) words(no *Wrong) string {
	text := no.Message
	if no.Printed != "" {
		text += " " + no.Printed
	}
	home, _ := os.UserHomeDir()
	for _, folder := range []string{s.Project.Now(), home} { // there can be a space in these
		if len(folder) > 3 {
			text = strings.ReplaceAll(text, folder, "~")
		}
	}
	text = word.ReplaceAllStringFunc(text, func(w string) string {
		if strings.Contains(w, "://") && !strings.Contains(w, "file://") {
			return w
		}
		return place.ReplaceAllStringFunc(w, func(p string) string {
			before := ""
			if strings.ContainsAny(p[:1], "=:[{") {
				before = p[:1]
			}
			return before + "…" + p[len(strings.TrimRight(p, ".:]}!?")):]
		})
	})
	return secret.ReplaceAllString(text, "…")
}

// why says it when the agent wants a login first.
func (s *Session) why(err error) error {
	if no := (*Wrong)(nil); errors.As(err, &no) && (no.Code == NeedsLogin || login.MatchString(no.Error())) {
		return &agents.Failure{Reason: protocol.NotLoggedIn, Err: fmt.Errorf("%s isn't logged in. %s: %w", s.Job.Kind.Name, known.HowToLogIn(s.Job.Kind), err)}
	}
	return err
}

func (s *Session) canRefresh() bool {
	if !s.resumable || s.Before() == "" {
		return false
	}
	if provider, ok := s.way.(interface{ Busy() bool }); ok && provider.Busy() {
		return false
	}
	return true
}

// live gives it one message after another.
func (s *Session) live(ctx context.Context) error {
	if _, err := s.chat.Ready(ctx); err != nil { // one that begins while CloudReady is away could stay without the tools of it
		return err
	}
	if err := s.begin(ctx); err != nil {
		return err
	}
	s.Host.Running(s.Before())
	if _, native := s.way.(NativeTurns); native {
		s.resumable = true
		turns, err := s.chat.EnableTurns(ctx)
		if err != nil {
			return err
		}
		s.turns = turns
	}
	s.Host.Left(false)
	next := s.first()
	person := false
	s.next = time.Time{} // one that was started again tries what is left at once
	for {
		var delivery *chat.Delivery
		if s.refresh != nil {
			next, delivery = s.refresh.Blocks, s.refresh.Delivery
			s.refresh = nil
			s.turn = next
			person = true
		}
		if len(next) == 0 && len(s.left) == 0 {
			next = s.waits()
			s.turn = next
		}
		if len(next) == 0 {
			s.Host.Working(false)
			listening, over := s.until(ctx)
			heard, err := s.chat.Listen(listening, s.currentRuntime())
			timed := listening.Err() != nil // what a limit stopped is tried again now, and nothing was heard
			over()
			if err != nil && (ctx.Err() != nil || !timed) {
				return err
			}
			if s.Page != nil {
				s.Page.Heard(heard.Content)
			}
			// Never interrupt a running turn or replay one. Carry only an unsubmitted
			// delivery across the restart, using the existing session and turn sink.
			if len(heard.Blocks) > 0 && len(s.left) == 0 && s.canRefresh() && s.tools.Changed(ctx) {
				s.refresh = &heard
				return errToolRefresh
			}
			next = heard.Blocks
			delivery = heard.Delivery
			if way, ok := s.way.(Hears); ok && err == nil {
				if next = way.Hears(heard); len(next) == 0 && len(s.left) == 0 { // it was only for one with the tools
					continue
				}
			}
			s.turn = next
			person = len(next) > 0
			if len(s.left) > 0 { // a new message is a try too
				s.left = slices.Concat(s.left, s.waits(), next)
				next = append([]chat.Block{chat.Text("A usage limit stopped you at what is below. Look at how far you got with it, and continue.")}, s.left...)
				s.turn = s.left
			}
			// It was told of what it has now. When there is more, the end of this turn brings it
			for _, signal := range []<-chan struct{}{s.Host.Interrupted(), s.Host.Notified()} {
				select {
				case <-signal:
				default:
				}
			}
		}
		s.said(false)
		s.Host.Working(true)
		s.chat.Say(ctx) // without a listen before this turn, the last answer can still wait
		fresh := s.fresh
		s.heardPerson = person
		switch err := s.takeDelivery(ctx, next, delivery); {
		case errors.Is(err, errLimit):
			s.fresh = fresh
			for _, all := range [][]chat.Block{s.turn, s.left, next} { // nobody knows what it kept of the turn
				if len(all) > 0 {
					s.left = append(slices.Clip(all), s.got()...)
					break
				}
			}
			if s.next = s.resets.Add(settles); s.next.Before(time.Now()) { // nobody said it, or it was wrong
				s.next = time.Now().Round(0).Add(cmp.Or(s.runner.Again, again))
			}
		case err != nil:
			return err
		default:
			s.left = nil
		}
		next, s.turn, person = nil, nil, false
	}
}

// until ends when a usage limit is tried again. Without one, that is never.
func (s *Session) until(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, over := context.WithCancel(ctx)
	if len(s.left) > 0 {
		at := s.next
		go func() {
			for time.Now().Before(at) {
				select {
				case <-ctx.Done():
					return
				case <-time.After(min(checks, time.Until(at))):
				}
			}
			over()
		}()
	}
	return ctx, over
}

// fine takes back all that the person was told.
func (s *Session) fine() {
	for _, over := range []*func(){&s.failed, &s.limited} {
		if *over != nil {
			(*over)()
			*over = nil
		}
	}
}

// first is what it hears without a message of the person: that it was started again.
func (s *Session) first() []chat.Block {
	defer func() { s.changed, s.crashed = false, false }()
	if s.crashed { // it can end once more before it is through with that
		s.turn = append(slices.Clip(s.turn), s.got()...)
	}
	switch {
	case s.crashed && s.fresh && len(s.turn) > 0:
		return append([]chat.Block{chat.Text("You were started again, because you ended while you worked on what is below. Look at how far that got, and continue.")}, s.turn...)
	case s.crashed && len(s.turn) > 0:
		return []chat.Block{chat.Text("You were started again, because you ended in the middle of something. Look at how far it got, and continue.")}
	case s.changed && !s.fresh:
		return []chat.Block{chat.Text(keep.Restarted(s.Job, s.instructions(false)))}
	}
	return nil
}

// instructions are those of Outpost and, with `all`, those of the person and of the project after them.
func (s *Session) instructions(all bool) string {
	job := s.Job
	if !all { // the agent writes down what is said to it, and these stay as they are
		job.Settings.Prompt, job.Browser.Instructions = "", ""
		return keep.Instructions(job, s.Found, s.Project.Now(), s.Box, s.Page != nil)
	}
	whole := keep.WithPrompt(job, keep.Instructions(job, s.Found, s.Project.Now(), s.Box, s.Page != nil))
	if of := s.OfProject(s.Project.Now()); of != "" {
		whole += "\n" + of + "\n"
	}
	return whole
}

// take is one turn. It ends early when the person has something to read now.
func (s *Session) take(ctx context.Context, blocks []chat.Block) error {
	return s.takeDelivery(ctx, blocks, nil)
}

func (s *Session) takeDelivery(ctx context.Context, blocks []chat.Block, delivery *chat.Delivery) error {
	if said := keep.CameOf(s.Host); said != "" {
		blocks = append([]chat.Block{chat.Text(said)}, blocks...)
	}
	if s.fresh && !s.knows {
		text := s.instructions(true)
		if s.Job.Helps == "" { // otherwise the message says it, see keep.Asked
			text += "\n# What is new in the chat\n"
		}
		blocks = append([]chat.Block{chat.Text(text)}, blocks...)
	}
	s.fresh = false
	s.got()
	over := s.begins()
	defer over()
	blocks = s.takes(blocks)
	s.reading.Lock()
	s.text.Reset()
	s.last = ""
	clear(s.uses)
	clear(s.allowed)
	s.nos, s.stopped = nil, false
	var native *nativeTurn
	if s.turns != nil {
		native = &nativeTurn{Turn: s.turns.New(delivery), given: delivery, ready: make(chan struct{})}
		s.native = native
	}
	s.reading.Unlock()
	type end struct {
		why string
		err error
	}
	before, running := hold.Processes(nil), hold.Processes{}
	if s.pid != 0 { // before it can start anything
		before = hold.Now(s.pid)
	}
	since := func() {
		if s.pid == 0 { // see Runner.Each
			return
		}
		names := []string(nil)
		if s.Box != nil { // where it is known how a command begins
			names = hold.IntoBox
		}
		maps.Copy(running, before.Since(s.pid, s.program, names...))
	}
	prompting, stop := context.WithCancel(ctx)
	state := "failed"
	defer func() {
		stop()
		if native == nil {
			return
		}
		s.reading.Lock()
		s.native = nil
		s.reading.Unlock()
		native.release.Do(func() { close(native.ready) })
		if native.started.Load() {
			native.Ended(context.WithoutCancel(ctx), state)
		} else {
			if native.given != nil {
				s.turn = nil // CloudReady still has this input
			}
			native.Deferred(context.WithoutCancel(ctx), native.given)
		}
	}()
	ended := make(chan end, 1)
	go func() {
		why, err := s.way.Prompt(prompting, blocks)
		ended <- end{why, err}
	}()
	stopped, hearing := false, false
	defer func() {
		if !stopped || s.pid == 0 {
			return
		}
		since() // it can have started more before it heard of the end
		if n := running.End(s.pid); n > 0 {
			s.Host.Log("Ended what %s still ran after it was stopped (%d)", s.Job.Kind.Name, n)
		}
	}()
	heard, hears := make(chan chat.Heard, 1), context.CancelFunc(nil)
	returnInput := func(h chat.Heard) {
		if native != nil && h.Delivery != nil {
			native.Deferred(context.WithoutCancel(ctx), h.Delivery)
		} else {
			s.waiting(h.Blocks)
		}
	}
	defer func() {
		if hearing { // what comes of it is for the next turn, also when that is after another start
			hears()
			returnInput(<-heard)
		}
	}()
	var late <-chan time.Time
	interrupt := func() {
		if stopped {
			return
		}
		stopped, late = true, time.After(cmp.Or(s.runner.Patience, cut))
		over()
		s.StopHelpers()
		since() // now, because what a command leaves can't be told apart once its shell is gone
		if s.runner.Each {
			stop()
		} else {
			s.cancels(ctx, min(cmp.Or(s.runner.Patience, cut), 2*time.Second)) // the questions of the turn are open until then
		}
		s.reading.Lock()
		s.stopped = true
		s.reading.Unlock()
		s.withdraw()
	}
	for {
		select {
		case <-ctx.Done():
			if s.runner.Each { // the program that runs for this turn ends now, and has to be gone
				<-ended
			}
			return context.Cause(ctx)
		case <-late:
			if s.runner.Each {
				<-ended
			}
			return errStuck
		case <-s.Host.Interrupted():
			interrupt()
		case <-s.Host.Notified():
			if hearing || stopped || s.runner.Each { // nothing can bring it to the program, so it waits for the end of this turn, and the person sees that
				continue
			}
			listening, over := context.WithTimeout(ctx, short)
			hearing, hears = true, over
			go func() {
				defer over()
				h, _ := s.chat.Meanwhile(listening, s.currentRuntime())
				if s.Page != nil {
					s.Page.Heard(h.Content)
				}
				heard <- h
			}()
		case text := <-s.OutOfMemory(): // it gets that with the next tool of CloudReady, or after this turn
			s.waiting([]chat.Block{chat.Text(text)})
		case h := <-heard:
			hearing = false
			if h.Delivery != nil && h.Delivery.Urgent {
				interrupt()
			}
			if stopped || !s.steerDelivery(ctx, native, h) {
				returnInput(h)
			}
		case e := <-ended:
			over()
			if hearing { // it is told of that before the turn is over
				hearing = false
				hears()
				returnInput(<-heard)
			}
			switch {
			case e.why == "cancelled":
				state = "interrupted"
			case e.err == nil:
				state = "completed"
			}
			err := s.ended(ctx, e.why, e.err, stopped)
			if e.err == nil && !stopped && e.why != "cancelled" && err == nil {
				s.did = s.did || s.heardPerson
			}
			if e.err != nil && (err == nil || errors.Is(err, errLimit)) {
				s.TurnStarted(ctx) // given back, what the agent refused would come again at once, for as long as it does
			}
			return err
		}
	}
}

// cancels ends the turn. One that reads nothing any more doesn't hear of it, and isn't waited for.
func (s *Session) cancels(ctx context.Context, most time.Duration) {
	told := make(chan struct{})
	go func() {
		defer close(told)
		s.way.Cancel(ctx)
	}()
	select {
	case <-told:
	case <-ctx.Done():
	case <-time.After(most):
	}
}

// steer gives what the person sent to the turn that runs, when its way can do that. Otherwise the next use of a tool brings it, or the next turn.
func (s *Session) steer(ctx context.Context, blocks []chat.Block) bool {
	way, can := s.way.(Steers)
	if !can || len(blocks) == 0 {
		return false
	}
	ctx, over := context.WithTimeout(ctx, short)
	defer over()
	if err := way.Steer(ctx, s.takes(blocks)); err != nil {
		s.Host.Log("%s couldn't get a message while it works, so it gets it later: %v", s.Job.Kind.Name, err)
		return false
	}
	s.said(false)
	s.gets(blocks)
	return true
}

func (s *Session) steerDelivery(ctx context.Context, native *nativeTurn, h chat.Heard) bool {
	if native == nil || h.Delivery == nil {
		return s.steer(ctx, h.Blocks)
	}
	gate := make(chan struct{})
	s.reading.Lock()
	s.steering = gate
	s.reading.Unlock()
	defer func() {
		s.reading.Lock()
		s.steering = nil
		s.reading.Unlock()
		close(gate)
	}()
	if !s.steer(ctx, h.Blocks) {
		return false
	}
	native.Steered(ctx, h.Delivery)
	return true
}

// takes has a word in place of what the agent can't take.
func (s *Session) takes(blocks []chat.Block) []chat.Block {
	blocks = slices.Clone(blocks)
	for i, b := range blocks {
		if b.Type != "text" && !(b.Type == "image" && s.pictures) {
			blocks[i] = chat.Text("Here was something of the type " + b.Type + ", which you can't take. Say so in the chat when it matters.")
		}
	}
	return blocks
}

// ended is about the end of a turn. When the agent said nothing in the chat, what it wrote last goes there.
func (s *Session) ended(ctx context.Context, why string, err error, stopped bool) error {
	s.withdraw()
	s.StopHelpers()
	var no *Wrong
	switch {
	case err != nil && !errors.As(err, &no):
		return err
	case err != nil && !no.Limit && s.why(err) != err:
		return s.why(err)
	case err != nil && !stopped:
		s.Host.Log("A turn ended with an error: %v", err)
		no.Limit = no.Limit || limit.MatchString(no.Error())
		geminiReset(s.Job.Kind, no, time.Now())
		if s.Job.Helps != "" && no.Limit {
			return &agents.Failure{Reason: protocol.Limit, Err: err}
		} else if s.Job.Helps != "" {
			return &agents.Said{Text: s.words(no)}
		}
		if no.Limit {
			if s.limited == nil || !s.resets.Equal(no.Until) {
				s.fine()
				s.resets, s.limited = no.Until, s.Host.Needs(protocol.UsageLimit, no.Until, s.words(no))
			}
			return errLimit
		}
		s.fine() // the words are other ones now
		s.failed = s.Host.Needs(protocol.TurnFailed, time.Time{}, s.words(no))
		return nil
	}
	s.fine()
	s.reading.Lock()
	text := strings.TrimSpace(s.text.String())
	if text == "" {
		text = s.last
	}
	nos := s.nos
	s.reading.Unlock()
	if stopped || len(nos) == 0 || why != "cancelled" && (text != "" || !s.silent()) {
		s.given = 0
	} else if s.given++; s.given <= mostGiven { // some end their turn when somebody says no, and never hear why
		s.waiting([]chat.Block{chat.Text("Your last turn ended because something was refused: " + strings.Join(nos, " ") + " Go on without it, or say in the chat what you can't do.")})
		return nil
	}
	if stopped {
		return nil
	}
	early := unfinished[why]
	if why == "cancelled" && len(nos) > 0 { // what it wrote says how it goes on without that
		early = ""
	}
	if s.silent() && text == "" {
		s.Host.Log("A turn ended (%s), and the agent said nothing", why)
		if early == "" && slices.ContainsFunc(s.turn, func(b chat.Block) bool { return strings.Contains(b.Text, "<message ") }) { // all else can need no answer
			early = "It ended its turn and said nothing."
		}
	}
	if s.Job.Helps != "" {
		if said := strings.TrimSpace(text + "\n\n" + early); said != "" && s.silent() {
			s.answer = said
		}
		return nil
	}
	if s.silent() && text != "" {
		s.tools.Reply(ctx, text)
	}
	if early != "" {
		s.failed = s.Host.Needs(protocol.TurnFailed, time.Time{}, early)
	}
	return nil
}

// unfinished is what the person reads when a turn ended before the work was done, by the reason that the agent gives.
var unfinished = map[string]string{
	"max_tokens":        "It reached the limit of what it can write in one turn.",
	"max_turn_requests": "It reached the limit of steps for one turn.",
	"refusal":           "Its model refused to go on.",
	"cancelled":         "It ended its turn before it was done.",
}

// serve answers for the tools of Outpost. Each call is asked about before it runs.
func (s *Session) serve(ctx context.Context, message jsontext.Value) any {
	var m struct {
		ID     jsontext.Value `json:"id"`
		Method string         `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments jsontext.Value `json:"arguments"`
		} `json:"params"`
	}
	if json.Unmarshal(message, &m) == nil && m.Method == "tools/call" {
		ask, over := s.opens(ctx)
		v := s.AllowTool(ask, m.Params.Name, m.Params.Arguments)
		stopped := ask.Err() != nil
		over()
		if !v.Allow || stopped {
			why := v.Why
			if v.Allow { // the turn ended at the same moment as the answer
				why = "This turn ended before that could run."
			}
			s.Host.Log("Refused %s: %s", m.Params.Name, why)
			return map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": why}}, "isError": true}}
		}
	}
	return s.Serve(ctx, message)
}
