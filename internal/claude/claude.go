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
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// ports is how many ports of an agent the person can open.
const ports = 10

// Runner is an agents.Runner. main has to call sandbox.Hook, browser.Hook and hold.Hook first.
type Runner struct {
	*keep.Keeper
	Version string // of Outpost
	// The rest is for tests. More are further arguments for Claude Code and Env further variables, and Pauses are those
	// before it is told to listen again.
	Self   string
	More   []string
	Env    []string
	Pauses []time.Duration
	// Grace is how long something unknown has to last before the person is told, and Again how long until a usage limit is tried again.
	Grace, Again time.Duration
}

func (r *Runner) Run(ctx context.Context, job agents.Job, host agents.Host) (err error) {
	if job.PolicyRequired() {
		return agents.PolicyUnsupported(job, "Claude Code cannot yet verify this product model policy")
	}
	defer r.Uses()()
	program, err := find()
	if err != nil {
		return err
	}
	version, err := ready(ctx, program, r.Env)
	if err != nil {
		return err
	}
	place, err := r.NewPlace(ctx, job, host)
	if err != nil {
		return err
	}
	defer place.End()
	address := job.Address
	var cloud *chat.Chat
	var turns *chat.Turns
	if r.Version != "" && job.Helps == "" && !older(version, "2.1.358") {
		cloud = chat.New(host, address, r.Version)
		cloud.Title = "Claude Code"
		probe, cancel := context.WithTimeout(ctx, 15*time.Second)
		turns, err = cloud.EnableTurns(probe)
		cancel()
		if err != nil {
			return err
		}
		if turns == nil { // this key has been used to initialize the Outpost MCP client
			if address, err = host.NewKey(ctx); err != nil {
				return err
			}
		}
	}
	resume, restarted := job.Resume, job.Resume != ""
	for again := false; ; {
		if err := job.CheckLegacy(ctx); err != nil {
			return err
		}
		s := &session{Agent: place.Agent(address), runner: r, program: program, resume: resume, restarted: restarted, waiting: map[string]chan response{}, open: map[string]context.CancelFunc{},
			tools: map[string]*use{}, needs: map[protocol.Need]func(){}}
		if turns != nil {
			s.managed = newManagedChat(cloud, turns)
			s.Agent.HelperStarting = func() {
				if usage := s.managed.meter.Load(); usage != nil {
					usage.Invalidate()
				}
			}
		}
		err := s.run(ctx, place.Work)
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
		if turns == nil {
			if address, err = host.NewKey(ctx); err != nil {
				return err
			}
		}
		resume, restarted = s.id, false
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
func (s *session) start(work string, cmd **exec.Cmd, said *keep.Tail) (end func(), err error) {
	program, err := settings.Program(s.program, "")
	if err != nil {
		return nil, err
	}
	if s.program, err = filepath.EvalSymlinks(program); err != nil {
		return nil, err
	}
	own, over, err := s.Enter(work, keep.Program{
		Path: s.program, Files: []string{".claude", ".claude.json"},
		// What the person's own Claude Code runs or takes as instructions. The agent has no business in there
		ReadOnly: []string{".claude/settings.json", ".claude/settings.local.json", ".claude/CLAUDE.md", ".claude/agents", ".claude/commands", ".claude/skills",
			".claude/hooks", ".claude/plugins", ".claude/output-styles", ".claude/rules", ".claude/workflows"},
		Websites: filter.ClaudeCode, Connects: s.Job.Helps == "" && s.managed == nil, Refused: s.refused, Instead: "Install Claude Code itself",
	})
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			over()
		}
	}()
	if s.Job.Discovery {
		argv := []string{s.program, "--print", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json", "--tools", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources=", "--disable-slash-commands", "--safe-mode", "--restricted", "--no-session-persistence"}
		*cmd, err = s.Start(argv, append([]string{"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"}, s.runner.Env...), keep.Streams{In: s.inR, Out: s.outW, Err: said})
		if err != nil {
			return nil, err
		}
		return over, nil
	}
	if s.managed == nil {
		s.Job.Address = s.Reachable(s.Job.Address)
	}
	outposts := func(job agents.Job) string {
		return keep.InstructionsWithTurns(job, s.Found, s.Project.Now(), s.Box, s.Page != nil, s.managed != nil)
	}
	text, bare := keep.WithPrompt(s.Job, outposts(s.Job)), s.Job
	bare.Settings.Prompt, bare.Browser.Instructions = "", "" // Claude Code writes down what is said to it, and what CloudReady keeps is on no disk
	s.about = outposts(bare)
	if of := s.OfProject(s.Project.Now()); of != "" {
		text += "\n" + of + "\n"
	}
	args, err := arguments(s.Job, own, text, s.resume, s.managed != nil)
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

// Discover asks the native client for its account-scoped model list before work.
func (r *Runner) Discover(ctx context.Context, job agents.Job, host agents.Host) (protocol.Inventory, error) {
	defer r.Uses()()
	program, err := find()
	if err != nil {
		return protocol.Inventory{}, err
	}
	if _, err = ready(ctx, program, r.Env); err != nil {
		return protocol.Inventory{}, err
	}
	job.Policy = nil
	job.Preflight = true
	job.Discovery = true
	job.Resume = ""
	job.Tools = nil
	job.DelegateTools = nil
	place, err := r.NewPlace(ctx, job, host)
	if err != nil {
		return protocol.Inventory{}, err
	}
	defer place.End()
	inv := protocol.Inventory{}
	s := &session{Agent: place.Agent(""), runner: r, program: program, inventory: &inv, waiting: map[string]chan response{}, open: map[string]context.CancelFunc{}, tools: map[string]*use{}, needs: map[protocol.Need]func(){}}
	if err = s.run(ctx, place.Work); err != nil {
		return protocol.Inventory{}, err
	}
	return inv, nil
}
