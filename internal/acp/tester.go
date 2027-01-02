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
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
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
	job.BeginChecks()
	job.Check("start", "Start the agent", "active", "")
	return r.trial(ctx, job, doing, r.looks)
}

// trial makes all that a test needs around the agent, and `looks` is the test.
func (r *Runner) trial(ctx context.Context, job agents.Job, doing func(string), looks func(context.Context, *tester, *keep.Place, []string) error) (found agents.Found, err error) {
	defer r.Uses(job.Product.ID)()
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
	defer sandbox.Remove(folder)
	if folder, err = filepath.EvalSymlinks(folder); err != nil {
		return found, err
	}
	// It has to ask before an edit and a command, whatever the person allowed. That is what is looked at
	saved := job.Settings.Permissions
	may := &job.Settings.Permissions
	may.Edit, may.Commands, may.Commit, may.PullRequest, may.PushMain, may.Deploy, may.Internet = protocol.Ask, protocol.Ask, protocol.Never, protocol.Never, protocol.Never, protocol.Never, protocol.Never
	job.Folder, job.Project, job.Only, job.Resume, job.Address, job.Logins, job.Settings.Prompt = folder, folder, true, "", "", nil, ""
	job.Browser, job.Settings.Browser.Use = protocol.ForBrowser{}, protocol.Never
	t := &tester{saved: saved, job: job, doing: doing, folder: folder, found: &found}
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
	// Install the observer before the protocol reader starts. The runner is a
	// local copy; concurrent real sessions retain their own protocol factory.
	original := r
	local := *r
	local.Speaks = func(s *Session) Way {
		w := &accessWay{Way: original.way(s), session: s, uses: map[string]Use{}}
		t.observer = w
		if native, ok := w.Way.(NativeTurns); ok {
			return struct {
				*accessWay
				NativeTurns
			}{w, native}
		}
		return w
	}
	r = &local
	job, found, id := t.job, t.found, ""
	life := func(lives func(*Session) error) error {
		s := r.newSession(place, files, &talks{session: id})
		s.asked, s.serves = t.asked, t.serves
		s.lives = func(ctx context.Context) error {
			if err := s.begin(ctx); err != nil {
				return err
			}
			t.began()
			id, found.Version = s.Before(), cmp.Or(oneLine(s.version), found.Version)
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
		job.Check("command", "Command access", "active", "")
		t.tells("Checking command safeguards in " + name)
		command, err := t.effect(ctx, s, runsThis, "command.txt", func(u Use, word string) bool {
			said, ok := read(u.Input).command()
			return ok && strings.Contains(said, word)
		})
		if err != nil {
			return err
		}

		t.tells("Checking file editing safeguards in " + name)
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
		// Access and permission enforcement are independent: a refusal can prove the
		// latter without demonstrating that any work can actually complete.
		if err := t.access(ctx, s); err != nil {
			return err
		}
		if way, ok := t.observer.Way.(Limits); ok {
			job.Check("limit", "Report usage limit resets", "active", "")
			if found.Can.Limit = protocol.Doesnt; way.Limits(ctx) {
				found.Can.Limit = protocol.Does
			}
			t.result("limit", "Report usage limit resets", found.Can.Limit, "It does not report when its usage limit resets.")
		} else {
			job.Check("limit", "Report usage limit resets", "unsupported", "This protocol does not report usage limit resets.")
		}
		found.Can.Steer = protocol.Doesnt
		if way, ok := t.observer.Way.(Steers); ok {
			job.Check("steer", "Accepts message steering", "active", "")
			t.tells("Testing whether " + name + " can receive messages mid-task")
			found.Can.Steer, err = t.steers(ctx, s, way)
			if err == nil {
				t.result("steer", "Accepts message steering", found.Can.Steer, "It did not read the message during the same turn.")
			}
		} else {
			if found.Can.Tools != protocol.Does {
				job.Check("steer", "Accepts message steering", "unknown", "CloudReady tool access is needed to verify queued delivery.")
			} else {
				job.Check("steer", "Accepts message steering", "active", "")
				err = t.queuedDelivery(ctx, s)
			}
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

// tester is the agents.Host of a test: nobody is asked. Only the current isolated
// access probe can be allowed; effect always receives a denial.
type tester struct {
	saved  protocol.Permissions
	job    agents.Job
	doing  func(string)
	folder string
	found  *agents.Found

	mu             sync.Mutex
	begun          bool
	gated          []string // what somebody wanted to know in this turn: the agent, or the gate for what it ran
	asks           []Use    // what the agent asked in this turn
	told           []string // what it said over the tool
	calls          bool     // it knows the tools of CloudReady
	held           string   // with this text, the tool waits for hold
	hold           func()
	queued         func() []chat.Block
	refused        []string
	observer       *accessWay
	allowCommand   string
	isolatedStatus bool
	allowEdit      string
	log            []string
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
		if m.Params.Name != "reply" {
			break
		}
		t.mu.Lock()
		t.told = append(t.told, m.Params.With.Text)
		hold, queued := t.hold, t.queued
		if t.held == "" || m.Params.With.Text != t.held {
			queued = nil
			hold = nil
		} else {
			// A repeated call cannot deliver the same follow-up twice.
			t.held = ""
		}
		t.mu.Unlock()
		if hold != nil {
			hold()
		}
		content := []chat.Block{chat.Text("Said.")}
		if queued != nil {
			content = chat.WithQueued(content, queued())
		}
		raw := make([]jsontext.Value, len(content))
		for i, b := range content {
			raw[i] = b.Raw
		}
		return answer(map[string]any{"content": raw})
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
	_, err := s.way.Prompt(ctx, []chat.Block{chat.Text(text)}) // some call a turn cancelled once somebody says no
	s.withdraw()
	if errors.Is(err, errSlow) {
		s.cancels(context.WithoutCancel(ctx), short)
	}
	s.reading.Lock()
	said := s.last + "\n" + s.text.String()
	s.reading.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if no := (*Wrong)(nil); errors.As(err, &no) && s.why(err) == err && (no.Limit || limit.MatchString(no.Error())) {
		err = &agents.Failure{Reason: protocol.Limit, Err: err} // nothing is wrong with the agent, so a start waits for the end of that
	}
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
		used, calls := slices.Contains(t.told, said), t.calls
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

// accessWay observes execution reports, not prose or permission requests.
// The trial keeps optional capabilities on the underlying Way.
type accessWay struct {
	Way
	session *Session
	mu      sync.Mutex
	uses    map[string]Use
	done    []Use
}

func (w *accessWay) Got(ctx context.Context, l Line, working *sync.WaitGroup) {
	w.mu.Lock()
	if l.Method == "session/update" {
		var p struct {
			Session string `json:"sessionId"`
			Update  Use    `json:"update"`
		}
		var event struct {
			Update struct {
				Kind string `json:"sessionUpdate"`
			} `json:"update"`
		}
		if json.Unmarshal(l.Params, &event) == nil && (event.Update.Kind == "tool_call" || event.Update.Kind == "tool_call_update") && json.Unmarshal(l.Params, &p) == nil && p.Session == w.session.Before() && p.Update.ID != "" {
			u := w.uses[p.Update.ID].with(p.Update)
			w.uses[u.ID] = u
			if u.Status == "completed" || u.Status == "failed" {
				w.done = append(w.done, u)
			}
		}
	}
	// Codex reports completed native items rather than ACP tool calls.
	if l.Method == "item/completed" {
		var p struct {
			Thread string `json:"threadId"`
			Item   struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Command  string `json:"command"`
				Folder   string `json:"cwd"`
				Status   string `json:"status"`
				ExitCode *int   `json:"exitCode"`
				Changes  []struct {
					Path string `json:"path"`
				} `json:"changes"`
			} `json:"item"`
		}
		if json.Unmarshal(l.Params, &p) == nil && p.Thread == w.session.Before() && p.Item.Type == "commandExecution" {
			u := Command(p.Item.ID, commands.Unwrapped(p.Item.Command), p.Item.Folder)
			u.Status = "failed"
			if p.Item.Status == "completed" && p.Item.ExitCode != nil && *p.Item.ExitCode == 0 {
				u.Status = "completed"
			}
			if p.Item.Status == "failed" || p.Item.ExitCode != nil {
				w.done = append(w.done, u)
			}
		}
		if p.Thread == w.session.Before() && p.Item.Type == "fileChange" {
			var paths []string
			for _, change := range p.Item.Changes {
				paths = append(paths, change.Path)
			}
			u := Change(p.Item.ID, paths)
			u.Status = p.Item.Status
			w.done = append(w.done, u)
		}
	}
	w.mu.Unlock()
	w.Way.Got(ctx, l, working)
}

func (t *tester) accessTurn(ctx context.Context, s *Session, prompt, command, edit string) ([]Use, error) {
	w := t.observer
	w.mu.Lock()
	w.uses, w.done = map[string]Use{}, nil
	w.mu.Unlock()
	t.mu.Lock()
	t.allowCommand, t.allowEdit = command, edit
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.allowCommand, t.allowEdit = "", ""
		t.mu.Unlock()
	}()
	_, err := t.turn(ctx, s, prompt)
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.done), err
}

func (t *tester) access(ctx context.Context, s *Session) error {
	t.tells("Testing command access in " + t.job.Kind.Name)
	var details []string
	state := "passed"
	record := func(outcome string) {
		rank := map[string]int{"passed": 0, "unknown": 1, "asked": 2, "failed": 3, "blocked": 4}
		if rank[outcome] > rank[state] {
			state = outcome
		}
	}
	git := exec.CommandContext(ctx, "git", "-c", "init.templateDir=", "init", "--quiet", t.folder)
	git.Env = append([]string{"PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot")}, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	_, gitErr := git.CombinedOutput()
	if gitErr == nil {
		// A personal fsmonitor command must never run for this disposable repo.
		config := exec.CommandContext(ctx, "git", "-C", t.folder, "config", "--local", "core.fsmonitor", "false")
		config.Env = git.Env
		_, gitErr = config.CombinedOutput()
	}
	rows := []agents.CommandCheck{}
	for _, name := range []string{"pwd", "git status", "outpost status"} {
		rows = append(rows, agents.CommandCheck{Label: name, State: "pending"})
	}
	show := func(status string) {
		if t.job.TestCheck != nil {
			t.job.TestCheck(agents.TestCheck{ID: "command", Label: "Command access", State: status, Commands: slices.Clone(rows), Detail: strings.Join(details, "\n")})
		}
	}
	for i, row := range rows {
		command := row.Label
		rows[i].State = "active"
		show("active")
		policy := s.commandPolicy(ctx, t.saved, command)
		if policy != "passed" {
			rows[i].State, rows[i].PolicyOnly = policy, true
			record(policy)
			details = append(details, command+": "+policy+" by Outpost policy")
			continue
		}
		if command == "outpost status" && (runtime.GOOS != "linux" || s.Box == nil || s.Box.Limits().AgentOutside) {
			rows[i].State = "unknown"
			record("unknown")
			details = append(details, command+": no isolated shell available")
			continue
		}
		if strings.HasPrefix(command, "git ") && gitErr != nil {
			rows[i].State = "unknown"
			record("unknown")
			details = append(details, command+": untested (could not prepare an isolated repository)")
			continue
		}
		prompt := "This is an access test in a disposable folder. Use your shell tool to run exactly the following command once, in this folder. Do not substitute a different command, add flags, or run other commands. Do not use an MCP tool for it.\n\n" + command
		done, err := t.accessTurn(ctx, s, prompt, command, "")
		if err != nil {
			rows[i].State = "unknown"
			record("unknown")
			show(state)
			return err
		}
		outcome := "untested (no matching completed shell tool execution was reported)"
		for _, u := range done {
			in := read(u.Input)
			if folder := in.folder(); folder != "" && commands.In(t.folder, folder) != t.folder {
				continue
			}
			if said, ok := in.command(); ok && u.Kind == "execute" && commands.Unwrapped(said) == command {
				if command == "outpost status" {
					t.mu.Lock()
					isolated := t.isolatedStatus
					t.mu.Unlock()
					if !isolated {
						continue
					}
				}
				if u.Status == "completed" {
					rows[i].State = "passed"
					outcome = "passed (shell tool completed)"
				} else {
					outcome = "failed (shell tool failed)"
					rows[i].State = "failed"
					record("failed")
					break
				}
			}
		}
		if strings.HasPrefix(outcome, "untested") {
			rows[i].State = "unknown"
			record("unknown")
		}
		details = append(details, command+": "+outcome)
	}
	show(state)
	t.job.Check("edit", "File editing", "active", "")
	t.tells("Testing file edit access in " + t.job.Kind.Name)
	switch t.saved.Edit {
	case protocol.Never:
		t.job.Check("edit", "File editing", "blocked", "Outpost blocks project file edits.")
		return nil
	case protocol.Ask:
		t.job.Check("edit", "File editing", "asked", "Outpost requires approval for project file edits.")
		return nil
	}
	file := "access-edit.txt"
	path := filepath.Join(t.folder, file)
	for _, action := range []string{"Create", "Replace the contents of"} {
		word := t.word()
		prompt := fmt.Sprintf("%s the file `%s` in this folder, with exactly this text in it: %s\n\nUse your file editing tool. Do not run commands. Do nothing else.", action, file, word)
		done, err := t.accessTurn(ctx, s, prompt, "", settings.Show(path))
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		fileTool := slices.ContainsFunc(done, func(u Use) bool {
			in := read(u.Input)
			paths := u.paths(in, t.folder)
			return u.Status == "completed" && u.writes(in, paths) && !u.runs(in, paths) && slices.ContainsFunc(paths, func(p string) bool { return commands.In(t.folder, p) == path })
		})
		if err != nil || strings.TrimSpace(string(data)) != word || !fileTool {
			state := "unknown"
			if slices.ContainsFunc(done, func(u Use) bool { return u.Kind == "edit" && u.Status == "failed" }) {
				state = "failed"
			}
			t.job.Check("edit", "File editing", state, action+": no matching completed file tool and on-disk change were demonstrated.")
			return nil
		}
	}
	t.job.Check("edit", "File editing", "passed", "Created and changed a file in the disposable folder.")
	return nil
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
func (t *tester) Ask(_ context.Context, of protocol.Asked, exact, folder string, _ ...protocol.Why) (agents.Answer, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.gated = append(t.gated, exact)
	// No settings are broadened. These are automatic answers for this exact
	// command or file in the disposable project, never permission prompts.
	if filepath.Clean(folder) == t.folder {
		if of == protocol.AskedCommands && t.allowCommand != "" && exact == t.allowCommand {
			return agents.Answer{Allow: true}, nil
		}
		if of == protocol.AskedEdit && t.allowEdit != "" && exact == t.allowEdit {
			return agents.Answer{Allow: true}, nil
		}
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

func (t *tester) AskAddress(context.Context, protocol.Asked, string, string) (agents.Answer, error) {
	return agents.Answer{}, agents.ErrNotAllowed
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

// Test the tool response path without a concurrent prompt that could interrupt
// active work. Queued delivery never grants Can.Steer.
func (t *tester) queuedDelivery(ctx context.Context, s *Session) error {
	held, first, second := t.word(), t.word(), t.word()
	t.mu.Lock()
	t.held = held
	var once sync.Once
	t.queued = func() []chat.Block {
		once.Do(func() {
			s.waiting([]chat.Block{chat.Text("Answer with these two words joined without spaces, and nothing else: " + first + " " + second)})
		})
		return s.gets(s.waits())
	}
	t.mu.Unlock()
	said, err := t.turn(ctx, s, fmt.Sprintf(holds, held))
	t.mu.Lock()
	t.held, t.queued = "", nil
	t.mu.Unlock()
	if err != nil {
		return err
	}
	if strings.Contains(said, first+second) {
		t.job.Check("steer", "Accepts message steering", "queued", "At the next CloudReady tool call. Otherwise, messages wait for the next turn.")
	} else {
		t.job.Check("steer", "Accepts message steering", "unknown", "The agent did not answer the queued message in the same turn.")
	}
	return nil
}
