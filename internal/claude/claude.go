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
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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
		s := &session{Agent: place.Agent(address), runner: r, program: program, resume: resume, restarted: restarted, waiting: map[string]chan response{}, open: map[string]context.CancelFunc{},
			tools: map[string]*use{}, needs: map[protocol.Need]func(){}}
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
	argv := append(append([]string{s.program}, args...), s.runner.More...)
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
	s := &session{Agent: place.Agent(""), runner: r, program: program, inventory: &inv, waiting: map[string]chan response{}, open: map[string]context.CancelFunc{}, tools: map[string]*use{}, needs: map[protocol.Need]func(){}}
	if err = s.run(ctx, place.Work); err != nil {
		return protocol.Inventory{}, err
	}
	return inv, nil
}

// Verify checks the requested model and reasoning effort against Claude Code's
// discovered account-scoped catalog without sending a prompt.
func (r *Runner) Verify(ctx context.Context, job agents.Job, host agents.Host) error {
	provider := job.Kind.ID
	if provider == "" {
		provider = protocol.ClaudeCode
	}
	role := job.Role
	if role == "" {
		role = protocol.ChatRole
	}
	var choice protocol.RoleChoice
	if job.Policy != nil {
		if err := job.Policy.Check(); err != nil {
			return err
		}
		choice = job.Policy.Choice(provider, role)
	}
	if job.Refine != nil {
		if job.Refine.Model != nil {
			choice.Model = job.Refine.Model
		}
		if job.Refine.Effort != "" {
			choice.Effort = job.Refine.Effort
		}
	}
	var wantModel string
	if choice.Model != nil {
		if choice.Model.ID == "" && (choice.Model.Family != "" || choice.Model.Tier != "") {
			return errors.New("Claude Code requires a specific model ID")
		}
		wantModel = choice.Model.ID
	}
	wantEffort := choice.Effort
	if wantModel != "" || wantEffort != "" {
		check := protocol.RoleChoice{Effort: wantEffort}
		if wantModel != "" {
			check.Model = &protocol.ModelChoice{ID: wantModel}
		}
		if err := check.CheckOverride(); err != nil {
			return err
		}
	}
	inv, err := r.Discover(ctx, job, host)
	if err != nil {
		return err
	}
	var actualModel, actualEffort string
	if wantModel != "" {
		var matched *protocol.ModelEntry
		for i := range inv.Models {
			m := &inv.Models[i]
			if m.ID == wantModel || (m.Canonical != "" && m.Canonical == wantModel) {
				matched = m
				break
			}
		}
		if matched == nil {
			return fmt.Errorf("Model %q is not available in Claude Code", wantModel)
		}
		actualModel = wantModel
		if wantEffort != "" {
			if len(matched.Efforts) > 0 && !slices.Contains(matched.Efforts, wantEffort) {
				return fmt.Errorf("Claude Code model %q does not support reasoning effort %q", wantModel, wantEffort)
			}
			actualEffort = wantEffort
		} else {
			actualEffort = legacyChatEffort
			if len(matched.Efforts) > 0 && !slices.Contains(matched.Efforts, actualEffort) {
				actualEffort = matched.Efforts[0]
			}
		}
	} else {
		if len(inv.Models) > 0 {
			actualModel = inv.Models[0].ID
		}
		if wantEffort != "" {
			hasAdvertised := false
			supported := false
			for _, m := range inv.Models {
				if len(m.Efforts) > 0 {
					hasAdvertised = true
					if slices.Contains(m.Efforts, wantEffort) {
						supported = true
						actualModel = m.ID
						break
					}
				}
			}
			if hasAdvertised && !supported {
				return fmt.Errorf("Claude Code does not support reasoning effort %q", wantEffort)
			}
			actualEffort = wantEffort
		} else {
			actualEffort = legacyChatEffort
			if len(inv.Models) > 0 && len(inv.Models[0].Efforts) > 0 && !slices.Contains(inv.Models[0].Efforts, actualEffort) {
				actualEffort = inv.Models[0].Efforts[0]
			}
		}
	}
	if job.Report != nil {
		run, gen := job.Run, job.Generation
		if job.NewRun != nil {
			run, gen = job.NewRun()
		}
		if gen < 1 {
			gen = 1
		}
		var rev int64
		if job.Policy != nil {
			rev = job.Policy.Revision
		}
		var modelIDs []string
		for _, m := range inv.Models {
			if len(modelIDs) >= 64 {
				break
			}
			modelIDs = append(modelIDs, m.ID)
		}
		job.Report(protocol.Runtime{
			Start:           job.Start,
			Run:             run,
			Generation:      gen,
			Provider:        provider,
			Role:            role,
			Revision:        rev,
			State:           "verified",
			RequestedModel:  wantModel,
			RequestedEffort: wantEffort,
			Model:           actualModel,
			Effort:          actualEffort,
			Parent:          job.Parent,
			Request:         job.Request,
			Models:          modelIDs,
		})
	}
	return nil
}
