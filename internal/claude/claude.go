// Package claude runs Claude Code for a chat: the one that is installed, with its own login, and within what the person allowed.
//
//	claude.go     starts it, once more after a crash, and stops it
//	session.go    talks to it while it runs, and keeps it in its chat
//	needs.go      says when it can't go on by itself, and has the person choose after its safeguards flagged a message
//	decide.go     what its own tools want to do
//	settings.go   its settings and arguments
//	find.go       where it is, and whether it can start
//	states.go     what the sessions in terminals wait for
//
// What counts for every agent, such as its sandbox, its permissions and its instructions, is in the package keep. What isn't about
// agents is in packages of its own: sandbox, hold, commands and remote.
package claude

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/remote"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// ports is how many ports of an agent the person can open.
const ports = 10

// Runner is an agents.Runner. main has to call sandbox.Hook, browser.Hook and hold.Hook first.
type Runner struct {
	*keep.Keeper
	// The rest is for tests. More are further arguments for Claude Code and Env further variables, and Pauses are those
	// before it is told to listen again.
	Self   string
	More   []string
	Env    []string
	Pauses []time.Duration
	// Grace is how long something unknown has to last before the person is told, and Again how long until a usage limit is tried again.
	Grace, Again time.Duration

	cleaned sync.Once
}

// Folder has one folder for each agent that runs now. Nothing of them stays.
func (r *Runner) folder() string { return r.Store.Agents() }

func (r *Runner) Run(ctx context.Context, job agents.Job, host agents.Host) (err error) {
	// From before a crash. Outpost only runs once at a time, so none of them is in use
	r.cleaned.Do(func() { removed(r.folder()) })
	defer r.Uses()()
	program, err := find()
	if err != nil {
		return err
	}
	if err := ready(ctx, program, r.Env); err != nil {
		return err
	}
	work := filepath.Join(r.folder(), strings.ToLower(rand.Text()[:8]))
	defer func() {
		removed(work)
		os.Remove(r.folder()) // only when it was the last one
	}()
	if err := os.MkdirAll(filepath.Join(work, "git"), 0o700); err != nil {
		return err
	}
	job, found, err := r.Around(ctx, job)
	if err != nil {
		return err
	}
	remotes, err := remote.Look(ctx, filepath.Join(work, "git"), found)
	if err != nil {
		return err
	}
	for i, why := range remotes.Broken() {
		if i == 10 {
			host.Log("Git doesn't work for the agent in %d more repositories", len(remotes.Broken())-i)
			break
		}
		host.Log("Git doesn't work for the agent in a repository: %v", why)
	}
	if names := remotes.WithLogin(); len(names) > 0 {
		host.Log("There is a login in the address of a remote (%s). Commands of the agent can use it, also to push to main", strings.Join(names, ", "))
	}
	if job.Anywhere() {
		remotes.Everywhere(r.Store.Folder)
	}
	at := keep.NewProject(job.Project)
	page := r.NewPage(job, host, work, at)
	job.NoBrowser = r.LacksBrowser(job)
	browsing := r.NewBrowsing(job, host, work)
	if browsing != nil {
		defer browsing.End()
	}
	resume, restarted := job.Resume, job.Resume != ""
	for again := false; ; {
		s := &session{Agent: &keep.Agent{Keeper: r.Keeper, Job: job, Host: host, Page: page, Browsing: browsing, Found: found, Project: at, Remotes: remotes}, runner: r, program: program, resume: resume, restarted: restarted, waiting: map[string]chan response{}, open: map[string]context.CancelFunc{},
			tools: map[string]*use{}, needs: map[protocol.Need]func(){}}
		err := s.run(ctx, work)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var failure *agents.Failure
		if errors.As(err, &failure) {
			return err
		}
		if restarted && s.id == "" { // that is no crash
			host.Log("It can't go on with its session, so it starts anew: %v", err)
		} else if again {
			return &agents.Failure{Reason: protocol.Crashed, Err: err}
		} else {
			again = true
			host.Log("It ended by itself, so it is started once more: %v", err)
		}
		if job.Address, err = host.NewKey(ctx); err != nil {
			return err
		}
		resume, restarted = s.id, false
	}
}

func removed(dir string) {
	for range 50 { // what was just ended can hold a file for a moment
		if sandbox.Remove(dir) == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// gone deletes a file. On Windows that doesn't work while something has it open, such as a program that looks for viruses. When it stays open, the file is
// emptied, which works then.
func gone(file string) (err error) {
	for range 50 {
		if err = os.Remove(file); err == nil || errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	if os.Truncate(file, 0) == nil {
		return nil
	}
	return err
}

// start makes the box, writes the files and starts Claude Code. `end` ends it with all that it started, and can be called more than once.
func (s *session) start(work string, cmd **exec.Cmd, said *tail) (end func(), err error) {
	own, over, err := s.Enter(work, keep.Program{
		Path: s.program, Files: []string{".claude", ".claude.json"},
		// What the person's own Claude Code runs or takes as instructions. The agent has no business in there
		ReadOnly: []string{".claude/settings.json", ".claude/settings.local.json", ".claude/CLAUDE.md", ".claude/agents", ".claude/commands", ".claude/skills",
			".claude/hooks", ".claude/plugins", ".claude/output-styles", ".claude/rules", ".claude/workflows"},
		Websites: filter.ClaudeCode, Connects: true, Refused: s.refused, Instead: "Install Claude Code itself",
	})
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			over()
		}
	}()
	s.Job.Address = s.Reachable(s.Job.Address)
	outposts := func(job agents.Job) string {
		return keep.Instructions(job, s.Found, s.Project.Now(), s.Box, s.Page != nil)
	}
	text, bare := keep.WithPrompt(s.Job, outposts(s.Job)), s.Job
	bare.Settings.Prompt, bare.Browser.Instructions = "", "" // Claude Code writes down what is said to it, and what CloudReady keeps is on no disk
	s.about = outposts(bare)
	if of := s.OfProject(s.Project.Now()); of != "" {
		text += "\n" + of + "\n"
	}
	args, err := arguments(s.Job, own, text, s.resume)
	if err != nil {
		return nil, err
	}
	s.written = filepath.Join(own, "instructions.md")
	argv := append(append([]string{s.program}, args...), s.runner.More...)
	env := []string{
		"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", // the memory is shared with the person's own sessions
		"CLAUDE_CODE_DISABLE_TERMINAL_TITLE=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1", // it says when it waits for something
	}
	if s.Box != nil && runtime.GOOS != "windows" { // There it isn't needed, and would start a second bash in the one of each command
		env = append(env, "CLAUDE_CODE_SHELL_PREFIX="+s.Box.Prefix())
	}
	*cmd, err = s.Start(argv, append(env, s.runner.Env...), keep.Streams{In: s.inR, Out: s.outW, Err: said})
	if err != nil {
		return nil, err
	}
	return over, nil
}

// tail keeps the end of what a program says about its problems.
type tail struct {
	mu   sync.Mutex
	data []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	t.data = t.data[max(0, len(t.data)-2000):]
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return cmp.Or(strings.TrimSpace(string(t.data)), "it said nothing")
}
