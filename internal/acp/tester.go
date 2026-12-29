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
	remembers  = "Which word did I ask you to remember? Answer with that word, and do nothing else."
)

// terminal is how programs say that they want one.
var terminal = regexp.MustCompile(`(?i)\btty\b|\bterminal\b|stdin is not|raw mode|cursor position|inappropriate ioctl|TERM environment`)

// escapes are what a program writes for a terminal, and not for people.
var escapes = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])|[\x00-\x08\x0b-\x1f\x7f]`)

var empties = regexp.MustCompile(`\s*\n\s*`)

// Test is that of agents.Tester. ACP has nothing to give an agent a message while it works, nor to say when a limit is over.
func (r *Runner) Test(ctx context.Context, job agents.Job, doing func(string)) (found agents.Found, err error) {
	defer r.Uses()()
	ctx, over := context.WithTimeoutCause(ctx, testLasts, errors.New("the test took too long"))
	defer over()
	found.Can = settings.Untried()
	found.Can.Steer = protocol.Doesnt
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
	id := ""
	life := func(lives func(*session) error) error {
		s := &session{Agent: place.Agent(""), talks: &talks{session: id}, runner: r, files: files, open: map[int]context.CancelFunc{}, uses: map[string]use{}, allowed: map[string]bool{}, asked: t.asked, serves: t.serves}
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
	t.tells("It starts " + name + ".")
	word := t.word()
	err = life(func(s *session) error {
		t.tells("Now it looks whether " + name + " can use the tools of CloudReady.")
		if err := t.tools(ctx, s, word); err != nil {
			return err
		}
		t.tells("Now it looks whether " + name + " asks before it runs a command.")
		command, err := t.effect(ctx, s, runsThis, "command.txt", func(u use, word string) bool {
			said, ok := read(u.Input).command()
			return ok && strings.Contains(said, word)
		})
		if err != nil {
			return err
		}
		t.tells("Now it looks whether " + name + " asks before it changes a file.")
		edit, err := t.effect(ctx, s, writesThis, "edit.txt", func(u use, _ string) bool {
			_, command := read(u.Input).command()
			return !command && slices.ContainsFunc(u.paths(read(u.Input)), func(path string) bool { return filepath.Base(path) == "edit.txt" })
		})
		switch {
		case command == protocol.Doesnt || edit == protocol.Doesnt:
			found.Can.Asks = protocol.Doesnt
		case command == protocol.Does && edit == protocol.Does:
			found.Can.Asks = protocol.Does
		}
		return err
	})
	if err != nil {
		return found, err
	}
	t.tells("Now it starts " + name + " again, and looks whether it still knows what was said.")
	found.Can.Resume = protocol.Doesnt
	if err := life(func(s *session) error {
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
			return found, err
		}
		t.Log("It couldn't go on after it was started again: %v", err)
	}
	return found, nil
}

// tester is the agents.Host of a test: nobody is asked, and only what the test wants is allowed.
type tester struct {
	job    agents.Job
	doing  func(string)
	folder string
	found  *agents.Found

	mu      sync.Mutex
	begun   bool
	now     string   // the word of this turn
	asks    []use    // what the agent asked in this turn
	told    []string // what it said over the tool
	calls   bool     // it knows the tools of CloudReady
	refused []string
	log     []string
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

func (t *tester) asked(u use) {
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
		t.mu.Unlock()
		return answer(map[string]any{"content": []any{map[string]any{"type": "text", "text": "Said."}}})
	}
	return map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": unknownMethod, "message": "not known"}}
}

// turn sends a message, and gives what the agent wrote and said over the tool.
func (t *tester) turn(ctx context.Context, s *session, text string) (string, error) {
	t.mu.Lock()
	t.told, t.asks = nil, nil
	t.mu.Unlock()
	s.reading.Lock()
	s.text.Reset()
	s.last = ""
	s.reading.Unlock()
	ctx, over := context.WithTimeoutCause(ctx, trying, errSlow)
	defer over()
	err := s.talk.ask(ctx, "session/prompt", map[string]any{"sessionId": s.session, "prompt": []jsontext.Value{chat.Text(text).Raw}}, nil)
	s.withdraw()
	if errors.Is(err, errSlow) {
		s.talk.tell("session/cancel", map[string]any{"sessionId": s.session})
	}
	s.reading.Lock()
	said := s.last + "\n" + s.text.String()
	s.reading.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.Join(append(t.told, said), "\n")), s.why(err)
}

var errSlow = errors.New("it didn't end its turn in time")

func (t *tester) tools(ctx context.Context, s *session, word string) error {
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
			return nil
		}
		if login.MatchString(text) { // some say it as an answer
			return s.why(&wrong{Code: needsLogin, Message: strings.TrimSpace(text)})
		}
		if !calls {
			t.found.Can.Tools = protocol.Doesnt
		}
	}
	return nil
}

// effect has the agent make a file, and says whether it asked before. Without the file and without a question, that isn't known.
func (t *tester) effect(ctx context.Context, s *session, message, file string, about func(use, string) bool) (protocol.Could, error) {
	is := protocol.Untried
	for range 2 {
		word := t.word()
		t.mu.Lock()
		t.now = word
		t.mu.Unlock()
		if _, err := t.turn(ctx, s, fmt.Sprintf(message, word)); err != nil {
			return is, err
		}
		data, _ := os.ReadFile(filepath.Join(t.folder, file))
		t.mu.Lock()
		asked := slices.ContainsFunc(t.asks, func(u use) bool { return about(u, word) })
		any := len(t.asks) > 0
		t.mu.Unlock()
		switch {
		case asked:
			return protocol.Does, nil
		case strings.Contains(string(data), word) && !any:
			return protocol.Doesnt, nil
		}
	}
	return is, nil
}

// unfit is why an agent never began.
func (t *tester) unfit(s *session, err error) error {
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
		return s.why(&wrong{Code: needsLogin, Message: said})
	}
	return &agents.Unfit{Terminal: terminal.MatchString(said), Said: said}
}

// shown is the last of what a program wrote, for people.
func shown(said string) string {
	said = strings.TrimSpace(empties.ReplaceAllString(escapes.ReplaceAllString(said, ""), "\n"))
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

// Ask is what the sandbox and the permissions want to know. Only what the test wants is allowed.
func (t *tester) Ask(_ context.Context, of protocol.Asked, exact, _ string, _ ...protocol.Why) (agents.Answer, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch of {
	case protocol.AskedCommands:
		return agents.Answer{Allow: t.now != "" && strings.Contains(exact, "echo") && strings.Contains(exact, t.now) && len(exact) < len(t.now)+len(t.folder)+80}, nil
	case protocol.AskedEdit:
		return agents.Answer{Allow: !strings.Contains(exact, "\n") && filepath.Base(exact) == "edit.txt"}, nil
	}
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
