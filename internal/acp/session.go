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
	"slices"
	"strings"
	"sync"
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
	// speaks is the version of the protocol.
	speaks = 1
	// begins is how long it has to begin. Some of them look for a newer version of themselves first.
	begins = 2 * time.Minute
	// cut is how long it has to end a turn that was stopped.
	cut = 30 * time.Second
	// short is how long Outpost listens while the agent works. What it was told of is there already.
	short = 10 * time.Second
	// again is how often a usage limit is tried. Few of them say when it is over, and none in a way that is the same for all.
	again = 30 * time.Minute
	// checks is how often the clock on the wall is looked at. A timer stands still while the computer sleeps.
	checks = time.Minute
)

// talks is what stays when the agent is started once more: its chat, and what it hasn't done yet.
type talks struct {
	chat    *chat.Chat
	session string // of the agent, to go on with
	changed bool   // it has that from an earlier Job, with other settings
	crashed bool
	turn    []chat.Block // what the turn that runs was started with, when that came from the chat
	left    []chat.Block // what a usage limit stopped
	next    time.Time    // when that is tried again

	mu      sync.Mutex
	pending []chat.Block // what the person sent while it worked
	spoke   bool         // it said something in the chat since the last message
}

// waits hands over what the person sent while it worked.
func (t *talks) waits() []chat.Block {
	t.mu.Lock()
	defer t.mu.Unlock()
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

// session is the agent while it runs.
type session struct {
	*keep.Agent
	*talks
	runner *Runner
	files  []string // from the home folder

	pid      int // of the agent, or of what is around it
	talk     *talk
	tools    *chat.Tools
	sockets  map[string]string // by the names of the servers
	pictures bool              // it takes them
	fresh    bool              // it hasn't heard yet where it is
	failed   func()            // takes back that a turn failed
	limited  func()            // takes back that it is at its limit

	reading sync.Mutex
	text    strings.Builder            // what it wrote since its last use of a tool
	last    string                     // the same before that, when it wrote nothing since
	open    map[int]context.CancelFunc // the questions of this turn
	number  int                        // of the last one
	uses    map[string]use             // of tools in this turn, by their ids
	allowed map[string]bool            // of those, what was just allowed. See use.about
	nos     []string                   // why something was refused in this turn
	given   int                        // how many turns in a row it ended because of that

	asked   func(use)                                 // for a test: hears of each question that the agent asks itself
	serves  func(context.Context, jsontext.Value) any // for a test: the tools of CloudReady
	answer  string                                    // of a helper, which has no chat
	version string                                    // as the agent says it
	tail    *keep.Tail                                // the end of what it wrote about its problems
	lives   func(context.Context) error               // for a test: takes the place of live
}

// run is one life of the agent. It only returns when nothing of it is left.
func (s *session) run(ctx context.Context, work string) error {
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
		cmd, end, err = s.start(ctx, work, keep.Streams{In: inR, Out: outW, Err: said})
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
	s.talk = &talk{out: inW, waiting: map[string]chan line{}}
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
		s.talk.read(outR, func(l line) { s.got(ctx, l, &working) })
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
		if !errors.As(err, &failure) {
			err = why
		}
	}
	s.fine()
	over(nil)
	end()
	inW.Close()
	<-ended
	outR.Close()
	working.Wait()
	return err
}

// start makes its place and starts it. `end` ends it with all that it started.
func (s *session) start(ctx context.Context, work string, with keep.Streams) (_ *exec.Cmd, end func(), err error) {
	kind := s.Job.Kind
	argv, its := slices.Clone(kind.Command), keep.Program{Path: kind.Command[0], Files: s.files, Websites: kind.Websites, Refused: s.refused, Gate: s.gate, Instead: "Add the program that it starts in place of it"}
	_, its.ReadOnly = known.Files(kind)
	if s.Job.Sandbox == protocol.SandboxOn {
		if argv[0], its.Path, its.More, err = sandbox.Program(argv[0]); err != nil {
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
	s.tools = &chat.Tools{Chat: s.chat, Waits: s.waits, Called: func(tool string) {
		if slices.Contains(speaking, tool) {
			s.said(true)
		}
	}}
	s.sockets = map[string]string{}
	cloudready := s.tools.Serve
	if s.serves != nil {
		cloudready = s.serves
	}
	for name, serve := range map[string]func(context.Context, jsontext.Value) any{"cloudready": cloudready, keep.Own: s.serve} {
		if name != keep.Own && s.Job.Helps != "" {
			continue
		}
		socket := filepath.Join(own, name)
		os.Remove(socket) // from before a crash, where the folder stays
		close, err := bridge.Serve(ctx, socket, serve)
		if err != nil {
			return nil, nil, fmt.Errorf("the tools of the agent can't be offered: %w", err)
		}
		closing = append(closing, close)
		s.sockets[name] = socket
	}
	cmd, err := s.Start(argv, slices.Concat(known.Environment(kind, known.Asks(s.Job.Settings.Permissions)), s.runner.Env), with)
	return cmd, end, err
}

// refused hears of each website that the filter refused, once. It must not wait for anything.
func (s *session) refused(r filter.Refusal) {
	go func() {
		s.Host.Log("Refused for the agent: %s", r)
		if s.Job.Settings.Permissions.Internet == protocol.Listed && r.Why == filter.NotListed {
			s.Host.Refused(r.Name)
		}
	}()
}

// can is what the agent says about itself when it begins.
type can struct {
	Version int `json:"protocolVersion"`
	Agent   struct {
		Version string `json:"version"`
	} `json:"agentInfo"`
	Can struct {
		Load    bool `json:"loadSession"`
		Prompts struct {
			Image bool `json:"image"`
		} `json:"promptCapabilities"`
		Sessions struct {
			Resume jsontext.Value `json:"resume"`
		} `json:"sessionCapabilities"`
	} `json:"agentCapabilities"`
}

// begin has it open a session, the one from before when it can.
func (s *session) begin(ctx context.Context) error {
	ctx, over := context.WithTimeoutCause(ctx, begins, errors.New("it didn't begin"))
	defer over()
	var is can
	if err := s.talk.ask(ctx, "initialize", map[string]any{"protocolVersion": speaks, "clientInfo": map[string]any{"name": keep.Own, "title": "Outpost", "version": s.runner.Version},
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false}}, &is); err != nil {
		return s.why(err)
	}
	if is.Version != speaks {
		return &agents.Failure{Reason: protocol.Other, Err: fmt.Errorf("%s speaks version %d of the Agent Client Protocol, and Outpost version %d", s.Job.Kind.Name, is.Version, speaks)}
	}
	s.pictures, s.version = is.Can.Prompts.Image, is.Agent.Version
	servers, err := s.servers()
	if err != nil {
		return err
	}
	session := map[string]any{"cwd": s.Project.Now(), "mcpServers": servers}
	if s.session != "" {
		how := ""
		if len(is.Can.Sessions.Resume) > 0 && !slices.Contains([]string{"null", "false"}, string(is.Can.Sessions.Resume)) {
			how = "session/resume"
		} else if is.Can.Load { // it tells all that was said again, which nobody needs
			how = "session/load"
		}
		if how != "" {
			session["sessionId"] = s.session
			err := s.talk.ask(ctx, how, session, nil)
			if err == nil {
				return nil
			}
			var no *wrong
			if !errors.As(err, &no) || no.Code == needsLogin {
				return s.why(err)
			}
			s.Host.Log("%s can't go on with its session, so it starts anew: %v", s.Job.Kind.Name, err)
			delete(session, "sessionId")
		}
	}
	var made struct {
		ID string `json:"sessionId"`
	}
	if err := s.talk.ask(ctx, "session/new", session, &made); err != nil {
		return s.why(err)
	}
	if made.ID == "" {
		return errors.New("it opened no session")
	}
	s.reading.Lock()
	defer s.reading.Unlock()
	s.session, s.fresh = made.ID, true
	return nil
}

// login is how agents and the services of their models say that nobody is logged in. There is no other way to know it from many of them.
var login = regexp.MustCompile(`(?i)\b401\b|unauthori[sz]ed|not (logged|signed) in|(log|sign) ?in (first|again|to )|please (log|sign) ?in|(invalid|missing|no|incorrect) (api[ _-]?key|credentials)|api[ _-]?key (is )?(missing|required|invalid|not set)|authentication (required|failed|error)|(token|session) (has |is )?expired`)

// limit is the same for a usage limit. How long a text can be is also called one, and is something else.
var limit = regexp.MustCompile(`(?i)\b429\b|too many requests|\bquota\b|\b(usage|rate|session|spend(ing)?|hourly|daily|weekly|monthly)[ _-]?limit|(out of|insufficient|not enough) (credits?|balance|funds)|resource[ _]exhausted`)

// secret is what nobody needs to read in an error: a number of a request, or a key.
var secret = regexp.MustCompile(`[A-Za-z0-9_-]{24,}`)

// words is an error of the agent for the person. The log has all of it.
func words(no *wrong) string { return secret.ReplaceAllString(no.Message, "…") }

// why says it when the agent wants a login first.
func (s *session) why(err error) error {
	if no := (*wrong)(nil); errors.As(err, &no) && (no.Code == needsLogin || login.MatchString(no.Error())) {
		return &agents.Failure{Reason: protocol.NotLoggedIn, Err: fmt.Errorf("%s isn't logged in. %s: %w", s.Job.Kind.Name, known.HowToLogIn(s.Job.Kind), err)}
	}
	return err
}

// servers are the two that it gets its tools from. The variables are there because the protocol wants a list.
func (s *session) servers() (list []any, err error) {
	self, err := s.Itself()
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"cloudready", keep.Own} {
		if s.sockets[name] == "" {
			continue
		}
		list = append(list, map[string]any{"name": name, "command": self, "args": bridge.Arguments(s.sockets[name]), "env": []any{}})
	}
	return list, nil
}

// live gives it one message after another.
func (s *session) live(ctx context.Context) error {
	if err := s.begin(ctx); err != nil {
		return err
	}
	s.Host.Running(s.session)
	s.Host.Left(false)
	next := s.first()
	s.next = time.Time{} // one that was started again tries what is left at once
	for {
		if len(next) == 0 && len(s.left) == 0 {
			next = s.waits()
		}
		if len(next) == 0 {
			s.Host.Working(false)
			listening, over := s.until(ctx)
			heard, err := s.chat.Listen(listening)
			over()
			if err != nil && (ctx.Err() != nil || listening.Err() == nil) {
				return err
			}
			if s.Page != nil {
				s.Page.Heard(heard.Content)
			}
			next = heard.Blocks
			s.turn = next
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
		fresh := s.fresh
		switch err := s.take(ctx, next); {
		case errors.Is(err, errLimit):
			if s.fresh = fresh; len(s.left) == 0 { // nobody knows what it kept of the turn
				s.left = next
			}
			s.next = time.Now().Round(0).Add(cmp.Or(s.runner.Again, again))
		case err != nil:
			return err
		default:
			s.left = nil
		}
		next, s.turn = nil, nil
	}
}

// until ends when a usage limit is tried again. Without one, that is never.
func (s *session) until(ctx context.Context) (context.Context, context.CancelFunc) {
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
func (s *session) fine() {
	for _, over := range []*func(){&s.failed, &s.limited} {
		if *over != nil {
			(*over)()
			*over = nil
		}
	}
}

// first is what it hears without a message of the person: that it was started again.
func (s *session) first() []chat.Block {
	defer func() { s.changed, s.crashed = false, false }()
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
func (s *session) instructions(all bool) string {
	text := func() string { return keep.Instructions(s.Job, s.Found, s.Project.Now(), s.Box, s.Page != nil) }
	if !all { // the agent writes down what is said to it, and these stay as they are
		job := s.Job
		defer func() { s.Job = job }()
		s.Job.Settings.Prompt, s.Job.Browser.Instructions = "", ""
		return text()
	}
	whole := keep.WithPrompt(s.Job, text())
	if of := s.OfProject(s.Project.Now()); of != "" {
		whole += "\n" + of + "\n"
	}
	return whole
}

// take is one turn. It ends early when the person has something to read now.
func (s *session) take(ctx context.Context, blocks []chat.Block) error {
	if s.fresh {
		text := s.instructions(true)
		if s.Job.Helps == "" { // otherwise the message says it, see keep.Asked
			text += "\n# What is new in the chat\n"
		}
		blocks = append([]chat.Block{chat.Text(text)}, blocks...)
		s.fresh = false
	}
	prompt := []jsontext.Value{}
	for _, b := range blocks {
		if b.Type != "text" && !(b.Type == "image" && s.pictures) {
			b = chat.Text("Here was something of the type " + b.Type + ", which you can't take. Say so in the chat when it matters.")
		}
		prompt = append(prompt, b.Raw)
	}
	s.reading.Lock()
	s.text.Reset()
	s.last = ""
	clear(s.uses)
	clear(s.allowed)
	s.nos = nil
	s.reading.Unlock()
	type end struct {
		Why string `json:"stopReason"`
		err error
	}
	before, running := hold.Now(s.pid), hold.Processes{} // before it can start anything
	since := func() {
		names := []string(nil)
		if s.Box != nil { // where it is known how a command begins
			names = hold.IntoBox
		}
		maps.Copy(running, before.Since(s.pid, s.Job.Kind.Command[0], names...))
	}
	ended := make(chan end, 1)
	go func() {
		var e end
		e.err = s.talk.ask(ctx, "session/prompt", map[string]any{"sessionId": s.session, "prompt": prompt}, &e)
		ended <- e
	}()
	stopped, hearing := false, false
	defer func() {
		if !stopped {
			return
		}
		since() // it can have started more before it heard of the end
		if n := running.End(s.pid); n > 0 {
			s.Host.Log("Ended what %s still ran after it was stopped (%d)", s.Job.Kind.Name, n)
		}
	}()
	heard := make(chan []chat.Block, 1)
	var late <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-late:
			return errStuck
		case <-s.Host.Interrupted():
			if stopped {
				continue
			}
			stopped, late = true, time.After(cmp.Or(s.runner.Patience, cut))
			s.StopHelpers()
			since() // now, because what a command leaves can't be told apart once its shell is gone
			s.talk.tell("session/cancel", map[string]any{"sessionId": s.session})
			s.withdraw()
		case <-s.Host.Notified():
			if hearing || stopped {
				continue
			}
			hearing = true
			go func() {
				listening, over := context.WithTimeout(ctx, short)
				defer over()
				h, _ := s.chat.Listen(listening)
				if s.Page != nil {
					s.Page.Heard(h.Content)
				}
				heard <- h.Blocks
			}()
		case blocks := <-heard:
			hearing = false
			s.waiting(blocks)
		case e := <-ended:
			if hearing { // what comes of it is for the next turn
				s.waiting(<-heard)
			}
			return s.ended(ctx, e.Why, e.err, stopped)
		}
	}
}

// ended is about the end of a turn. When the agent said nothing in the chat, what it wrote last goes there.
func (s *session) ended(ctx context.Context, why string, err error, stopped bool) error {
	s.withdraw()
	s.StopHelpers() // nobody would hear what they say
	var no *wrong
	switch {
	case err != nil && !errors.As(err, &no):
		return err
	case err != nil && s.why(err) != err:
		return s.why(err)
	case err != nil && !stopped:
		s.Host.Log("A turn ended with an error: %v", err)
		if s.Job.Helps != "" && limit.MatchString(no.Error()) {
			return &agents.Failure{Reason: protocol.Limit, Err: err}
		} else if s.Job.Helps != "" {
			return &agents.Said{Text: words(no)}
		}
		if limit.MatchString(no.Error()) {
			if s.limited == nil {
				s.fine()
				s.limited = s.Host.Needs(protocol.UsageLimit, time.Time{}, words(no))
			}
			return errLimit
		}
		s.fine() // the words are other ones now
		s.failed = s.Host.Needs(protocol.TurnFailed, time.Time{}, words(no))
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
	if stopped || !s.silent() {
		return nil
	}
	if text == "" {
		s.Host.Log("A turn ended (%s), and the agent said nothing", why)
		return nil
	}
	if s.Job.Helps != "" {
		s.answer = text
		return nil
	}
	if err := s.tools.Reply(ctx, text); err != nil {
		s.Host.Log("What the agent wrote couldn't be said in the chat: %v", err)
	}
	return nil
}

// got is each request and each notification of the agent.
func (s *session) got(ctx context.Context, l line, working *sync.WaitGroup) {
	switch l.Method {
	case "session/update":
		s.updated(l.Params)
	case "session/request_permission":
		s.permission(ctx, l, working)
	default:
		if len(l.ID) > 0 {
			s.talk.answer(l.ID, nil, &wrong{Code: unknownMethod, Message: "not known"})
		}
	}
}

// updated follows what it writes.
func (s *session) updated(params jsontext.Value) {
	var is struct {
		Session string `json:"sessionId"`
		Update  struct {
			Kind    string         `json:"sessionUpdate"`
			Content jsontext.Value `json:"content"` // of a text, a block, and of a tool, a list
		} `json:"update"`
	}
	if json.Unmarshal(params, &is) != nil {
		return
	}
	s.reading.Lock()
	defer s.reading.Unlock()
	if is.Update.Kind == "tool_call" || is.Update.Kind == "tool_call_update" {
		s.noted(params)
	}
	if is.Session != s.session { // such as of an agent that it started itself
		return
	}
	switch is.Update.Kind {
	case "agent_message_chunk":
		var block struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(is.Update.Content, &block) == nil && s.text.Len() < 1<<20 {
			s.text.WriteString(block.Text)
		}
	case "tool_call":
		if text := strings.TrimSpace(s.text.String()); text != "" {
			s.last = text
		}
		s.text.Reset()
	}
}

// noted keeps what the agent says about a use of a tool, because a question about it later can leave that out. s.reading is held.
func (s *session) noted(params jsontext.Value) {
	var is struct {
		Update use `json:"update"`
	}
	if json.Unmarshal(params, &is) != nil || is.Update.ID == "" {
		return
	}
	u := is.Update
	if u.Status == "completed" || u.Status == "failed" {
		delete(s.uses, u.ID)
		return
	}
	s.uses[u.ID] = s.uses[u.ID].with(u)
}

// serve answers for the tools of Outpost. Each call is asked about before it runs.
func (s *session) serve(ctx context.Context, message jsontext.Value) any {
	var m struct {
		ID     jsontext.Value `json:"id"`
		Method string         `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments jsontext.Value `json:"arguments"`
		} `json:"params"`
	}
	if json.Unmarshal(message, &m) == nil && m.Method == "tools/call" {
		if v := s.AllowTool(ctx, m.Params.Name, m.Params.Arguments); !v.Allow {
			s.Host.Log("Refused %s: %s", m.Params.Name, v.Why)
			return map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": v.Why}}, "isError": true}}
		}
	}
	return s.Serve(ctx, message)
}
