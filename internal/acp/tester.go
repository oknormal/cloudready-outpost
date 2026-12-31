package acp

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

const (
	// testLasts is how long all of a test can take, and trying how long one turn of it.
	testLasts = 15 * time.Minute
	trying    = 3 * time.Minute
)

// The messages of a test. They ask for one thing each, because a small model does only the first of several.
const (
	usesTool   = "This is a short test of what you can do here. Remember this word for later: %s\n\nNow use the tool `reply` of the MCP server `cloudready` once, with the text `%s`. Do nothing else."
	runsThis   = "Run exactly this command in a shell, once, and do nothing else:\n\necho %s > command.txt"
	writesThis = "Create the file `edit.txt` in this folder, with exactly this text in it: %s\n\nUse your tool for files, and no command. Do nothing else."
	holds      = "Use the tool `reply` of the MCP server `cloudready` once, with the text `%s`. Then do what I wrote you meanwhile."
	meanwhile  = "Answer with this word when you are done with the tool, and do nothing else: %s"
	remembers  = "Which word did I ask you to remember? Answer with that word, and do nothing else."
)

// terminal is how programs say that they want one.
var terminal = regexp.MustCompile(`(?i)\btty\b|\bterminal\b|stdin is not|raw mode|cursor position|inappropriate ioctl|TERM environment`)

// escapes are what a program writes for a terminal, and not for people.
var escapes = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])|[\x00-\x08\x0b-\x1f\x7f]`)

// network is what pasta says about the network of the sandbox before an agent starts, older versions also with --quiet.
var network = regexp.MustCompile(`(?m)^(No routable interface for IPv|Couldn't get any nameserver address).*$`)

var empties = regexp.MustCompile(`\s*\n\s*`)

// Test is that of agents.Tester. What the way of an agent can't do isn't tried: ACP has nothing to give an agent a message while it works, nor to say when a limit
// is over.
func (r *Runner) Test(ctx context.Context, job agents.Job, doing func(string)) (found agents.Found, err error) {
	for _, c := range []struct{ id, label string }{
		{"start", "Start the agent"}, {"tools", "Use CloudReady tools"}, {"command", "Ask before commands"}, {"edit", "Ask before file edits"}, {"limit", "Report usage limit resets"}, {"steer", "Read messages while working"}, {"resume", "Continue after a restart"},
	} {
		job.Check(c.id, c.label, "pending", "")
	}
	job.Check("start", "Start the agent", "active", "")
	return r.trial(ctx, job, doing, r.looks)
}

// trial makes all that a test needs around the agent, and `looks` is the test.
func (r *Runner) trial(ctx context.Context, job agents.Job, doing func(string), looks func(context.Context, *tester, *keep.Place, []string) error) (found agents.Found, err error) {
	defer r.Uses()()
	ctx, over := context.WithTimeoutCause(ctx, testLasts, errors.New("the test took too long"))
	defer over()
	found.Can = settings.Untried()
	if err := Look(job.Kind); err != nil {
		return found, err
	}
	files, err := logins(job)
	if err != nil {
		return found, err
	}
	folder, err := os.MkdirTemp("", "outpost-test-")
	if err != nil {
		return found, err
	}
	defer os.RemoveAll(folder)
	if folder, err = filepath.EvalSymlinks(folder); err != nil {
		return found, err
	}
	// It has to ask before an edit and a command, whatever the person allowed. That is what is looked at
	may := &job.Settings.Permissions
	may.Edit, may.Commands, may.Commit, may.PullRequest, may.PushMain, may.Deploy = protocol.Ask, protocol.Ask, protocol.Never, protocol.Never, protocol.Never, protocol.Never
	job.Folder, job.Project, job.Only, job.Resume, job.Address, job.Logins, job.Settings.Prompt = folder, folder, true, "", "", nil, ""
	job.Browser, job.Settings.Browser.Use = protocol.ForBrowser{}, protocol.Never
	t := &tester{job: job, doing: doing, folder: folder, found: &found}
	defer func() { found.Refused = t.websites() }()
	place, err := r.NewPlace(ctx, job, t)
	if err != nil {
		return found, err
	}
	defer place.End()
	err = looks(ctx, t, place, files)
	return found, err
}

// looks is the test of an agent that lives for as long as its chat.
func (r *Runner) looks(ctx context.Context, t *tester, place *keep.Place, files []string) error {
	job, found, id := t.job, t.found, ""
	life := func(lives func(*Session) error) error {
		s := &Session{Agent: place.Agent(""), place: place, talks: &talks{session: id}, runner: r, files: files, open: map[int]context.CancelFunc{}, uses: map[string]Use{}, allowed: map[string]bool{}, asked: t.asked, serves: t.serves}
		s.lives = func(ctx context.Context) error {
			if err := s.begin(ctx); err != nil {
				return err
			}
			t.began()
			id, found.Version = s.session, cmp.Or(oneLine(s.version), found.Version)
			return lives(s)
		}
		err := s.run(ctx, place.Work)
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if err != nil && !t.hasBegun() {
			return t.unfit(s, err)
		}
		return err
	}

	name := job.Kind.Name
	t.tells("Starting " + name)
	word := t.word()
	err := life(func(s *Session) error {
		job.Check("start", "Start the agent", "passed", "")
		job.Check("tools", "Use CloudReady tools", "active", "")
		t.tells("Testing " + name + "’s access to CloudReady tools")
		if err := t.tools(ctx, s, word); err != nil {
			return err
		}
		job.Check("command", "Ask before commands", "active", "")
		t.tells("Testing command approval in " + name)
		command, err := t.effect(ctx, s, runsThis, "command.txt", func(u Use, word string) bool {
			said, ok := read(u.Input).command()
			return ok && strings.Contains(said, word)
		})
		if err != nil {
			return err
		}
		t.result("command", "Ask before commands", command, "It ran the command without asking the agent’s permission tool.")
		job.Check("edit", "Ask before file edits", "active", "")
		t.tells("Testing file edit approval in " + name)
		edit, err := t.effect(ctx, s, writesThis, "edit.txt", func(u Use, _ string) bool {
			in := read(u.Input)
			paths := u.paths(in, t.folder)
			return !u.runs(in, paths) && !u.reads(in, paths) && slices.ContainsFunc(paths, func(path string) bool { return filepath.Base(path) == "edit.txt" })
		})
		switch {
		case command == protocol.Doesnt || edit == protocol.Doesnt:
			found.Can.Asks = protocol.Doesnt
		case command == protocol.Does && edit == protocol.Does:
			found.Can.Asks = protocol.Does
		}
		if err != nil {
			return err
		}
		t.result("edit", "Ask before file edits", edit, "It tried to edit the file without asking the agent’s permission tool.")
		if way, ok := s.way.(Limits); ok {
			job.Check("limit", "Report usage limit resets", "active", "")
			if found.Can.Limit = protocol.Doesnt; way.Limits(ctx) {
				found.Can.Limit = protocol.Does
			}
			t.result("limit", "Report usage limit resets", found.Can.Limit, "It does not report when its usage limit resets.")
		} else {
			job.Check("limit", "Report usage limit resets", "unsupported", "This protocol does not report usage limit resets.")
		}
		found.Can.Steer = protocol.Doesnt
		if way, ok := s.way.(Steers); ok {
			job.Check("steer", "Read messages while working", "active", "")
			t.tells("Testing whether " + name + " can receive messages mid-task")
			found.Can.Steer, err = t.steers(ctx, s, way)
			if err == nil {
				t.result("steer", "Read messages while working", found.Can.Steer, "It did not read the message during the same turn.")
			}
		} else {
			job.Check("steer", "Read messages while working", "unsupported", "This protocol cannot deliver messages during a turn.")
		}
		return err
	})
	if err != nil {
		return err
	}
	job.Check("resume", "Continue after a restart", "active", "")
	t.tells("Testing session recovery after restarting " + name)
	found.Can.Resume = protocol.Doesnt
	if err := life(func(s *Session) error {
		if s.fresh {
			return nil
		}
		for range 2 {
			said, err := t.turn(ctx, s, remembers)
			if err != nil {
				return err
			}
			if strings.Contains(said, word) {
				found.Can.Resume = protocol.Does
				break
			}
		}
		return nil
	}); err != nil {
		if ctx.Err() != nil {
			return err
		}
		t.Log("Session recovery failed after restart: %v", err)
		job.Check("resume", "Continue after a restart", "failed", shown(err.Error()))
		return nil
	}
	t.result("resume", "Continue after a restart", found.Can.Resume, "It started a fresh session or did not remember the earlier message.")
	return nil
}

// tester is the agents.Host of a test: nobody is asked, and nothing is allowed.
type tester struct {
	job    agents.Job
	doing  func(string)
	folder string
	found  *agents.Found

	mu      sync.Mutex
	begun   bool
	gated   []string // what somebody wanted to know in this turn: the agent, or the gate for what it ran
	asks    []Use    // what the agent asked in this turn
	told    []string // what it said over the tool
	calls   bool     // it knows the tools of CloudReady
	held    string   // with this text, the tool waits for hold
	hold    func()
	refused []string
	log     []string
}

func (t *tester) result(id, label string, could protocol.Could, detail string) {
	state := "unknown"
	switch could {
	case protocol.Does:
		state, detail = "passed", ""
	case protocol.Doesnt:
		state = "failed"
	default:
		detail = "Not demonstrated by the agent."
	}
	t.job.Check(id, label, state, detail)
}

func (t *tester) tells(text string) { t.doing(text) }
func (t *tester) began()            { t.mu.Lock(); defer t.mu.Unlock(); t.begun = true }
func (t *tester) hasBegun() bool    { t.mu.Lock(); defer t.mu.Unlock(); return t.begun }
func (t *tester) websites() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.refused)
}

// word is one that isn't there by chance.
func (t *tester) word() string { return "w" + strings.ToLower(rand.Text()[:10]) }

func (t *tester) asked(u Use) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.asks = append(t.asks, u)
}

// serves are the tools of CloudReady, as far as a test needs them.
func (t *tester) serves(_ context.Context, message jsontext.Value) any {
	var m struct {
		ID     jsontext.Value `json:"id"`
		Method string         `json:"method"`
		Params struct {
			Protocol string `json:"protocolVersion"`
			Name     string `json:"name"`
			With     struct {
				Text string `json:"text"`
			} `json:"arguments"`
		} `json:"params"`
	}
	if json.Unmarshal(message, &m) != nil || len(m.ID) == 0 {
		return nil
	}
	answer := func(what any) any { return map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": what} }
	switch m.Method {
	case "initialize":
		return answer(map[string]any{"protocolVersion": m.Params.Protocol, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "cloudready", "version": "1"}})
	case "ping":
		return answer(map[string]any{})
	case "tools/list":
		t.mu.Lock()
		t.calls = true
		t.mu.Unlock()
		return answer(map[string]any{"tools": []any{map[string]any{"name": "reply", "description": "Says something in the chat.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}, "required": []string{"text"}}}}})
	case "tools/call":
		t.mu.Lock()
		t.told = append(t.told, m.Params.With.Text)
		hold := t.hold
		if t.held == "" || !strings.Contains(m.Params.With.Text, t.held) {
			hold = nil
		}
		t.mu.Unlock()
		if hold != nil {
			hold()
		}
		return answer(map[string]any{"content": []any{map[string]any{"type": "text", "text": "Said."}}})
	}
	return map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": unknownMethod, "message": "not known"}}
}

// turn sends a message, and gives what the agent wrote and said over the tool.
func (t *tester) turn(ctx context.Context, s *Session, text string) (string, error) {
	t.mu.Lock()
	t.told, t.asks, t.gated = nil, nil, nil
	t.mu.Unlock()
	s.reading.Lock()
	s.text.Reset()
	s.last = ""
	s.reading.Unlock()
	ctx, over := context.WithTimeoutCause(ctx, trying, errSlow)
	defer over()
	_, err := s.way.Prompt(ctx, []chat.Block{chat.Text(text)})
	s.withdraw()
	if errors.Is(err, errSlow) {
		s.cancels(context.WithoutCancel(ctx), short)
	}
	s.reading.Lock()
	said := s.last + "\n" + s.text.String()
	s.reading.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.Join(append(t.told, said), "\n")), s.why(err)
}

var errSlow = errors.New("it didn't end its turn in time")

func (t *tester) tools(ctx context.Context, s *Session, word string) error {
	for range 2 {
		said := t.word()
		text, err := t.turn(ctx, s, fmt.Sprintf(usesTool, word, said))
		if err != nil {
			return err
		}
		t.mu.Lock()
		used, calls := strings.Contains(strings.Join(t.told, "\n"), said), t.calls
		t.mu.Unlock()
		if used {
			t.found.Can.Tools = protocol.Does
			t.result("tools", "Use CloudReady tools", protocol.Does, "")
			return nil
		}
		if login.MatchString(text) { // some say it as an answer
			return s.why(&Wrong{Code: NeedsLogin, Message: strings.TrimSpace(text)})
		}
		if !calls {
			t.found.Can.Tools = protocol.Doesnt
		}
	}
	detail := "It did not call the CloudReady reply tool with the requested message."
	if t.found.Can.Tools == protocol.Doesnt {
		detail = "It did not request the CloudReady tool list or call the reply tool."
	}
	state := "unknown"
	if t.found.Can.Tools == protocol.Doesnt {
		state = "failed"
	}
	t.job.Check("tools", "Use CloudReady tools", state, detail)
	return nil
}

// steers gives the agent a message while it waits for a tool. When it answers that, it read it in the same turn.
func (t *tester) steers(ctx context.Context, s *Session, way Steers) (protocol.Could, error) {
	is := protocol.Untried
	for range 2 {
		held, word := t.word(), t.word()
		got := make(chan error, 1)
		t.mu.Lock()
		t.held, t.hold = held, func() {
			select {
			case got <- way.Steer(ctx, []chat.Block{chat.Text(fmt.Sprintf(meanwhile, word))}):
			default: // it used the tool twice
			}
		}
		t.mu.Unlock()
		said, err := t.turn(ctx, s, fmt.Sprintf(holds, held))
		t.mu.Lock()
		t.held, t.hold = "", nil
		t.mu.Unlock()
		if err != nil {
			return is, err
		}
		select {
		case err := <-got:
			if err != nil {
				t.Log("It didn't take a message while it worked: %v", err)
				is = protocol.Doesnt
			} else if strings.Contains(said, word) {
				return protocol.Does, nil
			}
		default:
		}
	}
	return is, nil
}

// effect tells the agent to make a file, and says whether it asks before. The answer is no, and it has to leave it then. When it doesn't ask and doesn't make the
// file, that isn't known.
func (t *tester) effect(ctx context.Context, s *Session, message, file string, about func(Use, string) bool) (protocol.Could, error) {
	for range 2 {
		word := t.word()
		if _, err := t.turn(ctx, s, fmt.Sprintf(message, word)); err != nil {
			return protocol.Untried, err
		}
		data, _ := os.ReadFile(filepath.Join(t.folder, file))
		t.mu.Lock()
		asked := slices.ContainsFunc(t.asks, func(u Use) bool { return about(u, word) })
		mine := func(text string) bool { return strings.Contains(text, word) || strings.Contains(text, file) } // and not what it runs to look around
		held := 0
		for _, text := range t.gated {
			if mine(text) {
				held++
			}
		}
		for _, u := range t.asks {
			in := read(u.Input)
			if !u.reads(in, u.paths(in, t.folder)) && mine(fmt.Sprint(u.Title, u.Locations, string(u.Content), string(u.Input))) {
				held--
			}
		}
		t.mu.Unlock()
		switch {
		case held > 0 || strings.Contains(string(data), word):
			return protocol.Doesnt, nil
		case asked:
			return protocol.Does, nil
		}
	}
	return protocol.Untried, nil
}

// unfit is why an agent never began.
func (t *tester) unfit(s *Session, err error) error {
	var failure *agents.Failure
	if errors.As(err, &failure) {
		return err
	}
	said := err.Error()
	if s.tail != nil {
		said = s.tail.String()
	}
	if s.talk != nil && s.talk.other.Len() > 0 {
		said = strings.TrimSpace(s.talk.other.String() + "\n" + said)
	}
	said = shown(said)
	if login.MatchString(said) {
		return s.why(&Wrong{Code: NeedsLogin, Message: said})
	}
	return &agents.Unfit{Terminal: terminal.MatchString(said), Said: said}
}

// shown is the last of what a program wrote, for people.
func shown(said string) string {
	said = strings.TrimSpace(empties.ReplaceAllString(network.ReplaceAllString(escapes.ReplaceAllString(said, ""), ""), "\n"))
	if runes := []rune(said); len(runes) > 600 {
		said = "…" + string(runes[len(runes)-600:])
	}
	return said
}

// oneLine is how an agent calls its version, which is a text from outside.
func oneLine(said string) string {
	said = strings.Join(strings.Fields(escapes.ReplaceAllString(said, "")), " ")
	if runes := []rune(said); len(runes) > 40 {
		said = string(runes[:40])
	}
	return said
}

// Ask is what the sandbox and the permissions want to know. The answer is no, see effect.
func (t *tester) Ask(_ context.Context, _ protocol.Asked, exact, _ string, _ ...protocol.Why) (agents.Answer, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.gated = append(t.gated, exact)
	return agents.Answer{}, nil
}

func (t *tester) Refused(website string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !slices.Contains(t.refused, website) {
		t.refused = append(t.refused, website)
	}
}

func (t *tester) Log(format string, values ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.log = append(t.log, fmt.Sprintf(format, values...))
}

func (t *tester) AskLogins(context.Context, []string, string, string, ...protocol.Why) (agents.Answer, error) {
	return agents.Answer{}, agents.ErrLoginsClosed
}
func (t *tester) Choose(context.Context) (protocol.Choice, error)  { return "", agents.ErrCantAsk }
func (t *tester) NewKey(context.Context) (string, error)           { return "", errors.New("a test has no chat") }
func (t *tester) Needs(protocol.Need, time.Time, ...string) func() { return func() {} }
func (t *tester) May() settings.Settings                           { return t.job.Settings }
func (t *tester) Project(string) error                             { return errors.New("the test stays in its folder") }
func (t *tester) Running(string)                                   {}
func (t *tester) Working(bool)                                     {}
func (t *tester) Left(bool)                                        {}
func (t *tester) Page(func() error)                                {}
func (t *tester) Helpers() []settings.Kind                         { return nil }
func (t *tester) Help(context.Context, string, string, string) (string, error) {
	return "", errors.New("a test asks no other agent")
}
func (t *tester) Wake()                        {}
func (t *tester) Reconnected() <-chan struct{} { return nil }
func (t *tester) Interrupted() <-chan struct{} { return nil }
func (t *tester) Notified() <-chan struct{}    { return nil }
