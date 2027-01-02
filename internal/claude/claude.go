// Package claude runs Claude Code for a chat: the one that is installed, with its own login, and within what the person allowed.
//
//	claude.go     starts it, once more after a crash, and stops it
//	session.go    talks to it while it runs, and keeps it in its chat
//	message.go    the lines that are read from it
//	managed.go    gives it the messages of its chat when Outpost holds that
//	news.go       what it has to hear while it does something else
//	needs.go      says when it can't go on by itself, and has the person choose after its safeguards flagged a message
//	decide.go     what its own tools want to do
//	help.go       has it do one thing for another agent
//	verify.go     checks the chosen model and effort against the models that it reports
//	settings.go   its settings and arguments
//	find.go       where it is, and whether it can start
//	usage.go      how many tokens it used
//	states.go     what the sessions in terminals wait for
//
// What counts for every agent, such as its sandbox, its permissions and its instructions, is in the package keep. What isn't about
// agents is in packages of its own: sandbox, hold, commands and remote.
package claude

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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

// Runner is an agents.Runner. main has to call sandbox.Hook, browser.Hook and hold.Hook first.
type Runner struct {
	*keep.Keeper
	Version string // of Outpost
	// The rest is for tests. Env are further variables for Claude Code, and Pauses are those before it is told to listen again.
	Env    []string
	Pauses []time.Duration
	// Grace is how long something unknown has to last before the person is told, and Again how long until a usage limit is tried again.
	Grace, Again time.Duration
	// Steady is how long after a crash the next one counts as the first again, when it did something for the person meanwhile. Tests also set with it
	// until when an end means that it can't go on with its session.
	Steady time.Duration
}

const steady = 10 * time.Minute

func (r *Runner) Run(ctx context.Context, job agents.Job, host agents.Host) (err error) {
	defer r.Uses(job.Product.ID)()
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
		defer cloud.Close()
		cloud.Title = "Claude Code"
		if turns, err = cloud.EnableTurns(ctx); err != nil {
			return err
		}
		if turns == nil { // this key has been used to initialize the Outpost MCP client
			if address, err = host.NewKey(ctx); err != nil {
				return err
			}
		}
	}
	var refresh *incoming
	resume, restarted := job.Resume, job.Resume != ""
	for again := false; ; {
		s := r.newSession(place.Agent(address), program)
		s.resume, s.restarted = resume, restarted
		if turns != nil {
			s.managed = newManagedChat(cloud, turns)
			s.managed.refresh = refresh
			s.Agent.HelperStarting = func() {
				if usage := s.managed.meter.Load(); usage != nil {
					usage.Invalidate()
				}
			}
		}
		began := time.Now()
		err := s.run(ctx, place.Work)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errToolRefresh) {
			host.Log("Resuming Claude Code with updated CloudReady tools")
			resume, restarted, refresh = s.id, false, s.managed.refresh
			continue
		}
		// A refused resume must not run the delivery against an empty history.
		// Check the original handoff, even if the prompt already reached stdin.
		if refresh != nil && (s.id == "" || s.managed.refresh != nil) {
			return &agents.Failure{Reason: protocol.Crashed, Err: fmt.Errorf("Claude Code could not resume after a tool update: %w", err)}
		}
		if s.managed != nil {
			refresh = s.managed.refresh
		}
		var failure *agents.Failure
		if errors.As(err, &failure) {
			return err
		}
		if restarted && s.id == "" && time.Since(began) < cmp.Or(r.Steady, begins) { // that is no crash
			host.Log("It can't go on with its session, so it starts anew: %v", err)
			resume, restarted = "", false
		} else if again && !(s.managed != nil && s.managed.did && time.Since(began) >= cmp.Or(r.Steady, steady)) { // what ended it can be what it continues with each time
			return &agents.Failure{Reason: protocol.Crashed, Err: err}
		} else {
			again = true
			host.Log("It ended by itself, so it is started once more: %v", err)
			if !restarted || s.id != "" { // Claude Code only says its session after the first message, and until then it is the one from before
				resume, restarted = s.id, false
			}
		}
		if turns == nil {
			if address, err = host.NewKey(ctx); err != nil {
				return err
			}
		}
	}
}

// gone deletes files. On Windows that doesn't work while something has one open, such as a program that looks for viruses. When it stays open, the file is
// emptied, which works then.
func gone(files []string) error {
	var all []error
	for _, file := range files {
		all = append(all, goes(file))
	}
	return errors.Join(all...)
}

func goes(file string) (err error) {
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
	bare.Settings.Prompt, bare.Browser.Instructions = "", "" // it has them from its start, and writes down what it is told
	s.about = outposts(bare)
	its := keep.WithPrompt(s.Job, keep.ForItsAgents(s.Job, s.Found, s.Project.Now(), s.Box, s.Page != nil))
	if of := s.OfProject(s.Project.Now()); of != "" {
		text += "\n" + of + "\n"
		its += "\n" + of + "\n"
	}
	args, err := arguments(s.Job, own, text, its, s.resume, s.managed != nil)
	if err != nil {
		return nil, err
	}
	s.written = []string{filepath.Join(own, forAgent), filepath.Join(own, forItsAgents)}
	argv := append([]string{s.program}, args...)
	env := []string{
		"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", // the memory is shared with the person's own sessions
		"CLAUDE_CODE_DISABLE_TERMINAL_TITLE=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1", // it says when it waits for something
		// The folder of its shell would stay where the command before went, and it doesn't say which one that is: a question would name another than the command runs in
		"CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR=1",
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
	defer r.Uses(job.Product.ID)()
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
	place, err := r.NewPlace(ctx, job, host)
	if err != nil {
		return protocol.Inventory{}, err
	}
	defer place.End()
	inv := protocol.Inventory{}
	s := r.newSession(place.Agent(""), program)
	s.inventory = &inv
	if err = s.run(ctx, place.Work); err != nil {
		return protocol.Inventory{}, err
	}
	return inv, nil
}
