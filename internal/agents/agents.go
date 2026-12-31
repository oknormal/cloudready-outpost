// Package agents says how Outpost runs an agent. What starts, holds and stops one goes behind Runner, and Kinds knows which Runner that is.
package agents

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Runner runs agents.
type Runner interface {
	// Run runs one agent, and only returns when nothing of it is left.
	//
	// It stops the agent when ctx ends, and what it returns doesn't matter then. Otherwise the error says why it couldn't start or what broke: a
	// *Failure has the reason that CloudReady is told, and any other error is "other". Going back without an error means that the agent ended by
	// itself, which is "crashed". Starting it again once after a crash is up to the Runner.
	Run(ctx context.Context, job Job, host Host) error
	// Told is what Outpost itself tells an agent of this Job first, for the person to read. It is what Run tells it, without Settings.Prompt, and starts nothing.
	Told(ctx context.Context, job Job) (string, error)
}

// Helping is a Runner whose agents can also do something for another agent.
type Helping interface {
	// Help starts an agent, gives it `prompt` as its one message, and comes back with the last thing that it wrote, when nothing of it is left. It ends the
	// agent when ctx ends. The error is as in Run, or a *Said.
	Help(ctx context.Context, job Job, host Host, prompt string) (string, error)
}

// Said is an error in the words of an agent, which are text from outside.
type Said struct{ Text string }

func (s *Said) Error() string { return s.Text }

// Job is one agent for one chat. Nothing in it can change while the agent runs.
type Job struct {
	// TestCheck reports observed test progress, when this job is a capability test.
	TestCheck func(TestCheck)

	Preflight     bool
	Discovery     bool
	Run           string
	Generation    int64
	Tools         func(context.Context, jsontext.Value) any
	DelegateTools func(func() string) func(context.Context, jsontext.Value) any

	Models  func([]ModelInfo)
	Refresh func(context.Context) (*protocol.Policy, error)
	Policy  *protocol.Policy
	Role    protocol.Role
	Parent  string
	Request string
	Refine  *protocol.RoleChoice
	NewRun  func() (string, int64)
	Report  func(protocol.Runtime)

	Start string
	// Kind is the selected, enabled agent. A zero value cannot be routed.
	Kind settings.Kind
	// By is the name of the person whose agent this is, and empty for one of the person who runs this computer. All that says who may what is in Settings
	// already.
	By string
	// Product that the chat is about. Its id is what the project is remembered under.
	Product protocol.Product
	// Name is that of the chat, for other agents of the product. It is empty while nothing was said there, and for an agent of someone else.
	Name string
	// Address is that of the MCP server for this chat. It has the key in it, which connects one agent, once. It never goes in a log, nor in the
	// arguments of a program, where others on this computer can see it.
	Address string
	// Folder is all that the agent can open, as a full path. It is there. With Anywhere, it is only where the agent starts.
	Folder string
	// Only says that the folder was chosen for this one product, so that nothing outside of it is opened: no Git folder that a worktree in it belongs to. With
	// Anywhere it doesn't count.
	Only bool
	// Project is where it starts: a folder in Folder, or Folder itself when none is known.
	Project string
	// Resume is the session to go on with, and empty for a new agent. Another Job had it until now, with other settings: the agent has to know that all that
	// ran there was stopped, and what it may do now. When it can't go on with it, it starts anew.
	Resume string
	// Settings as they were when this agent started: the permissions, and what is still to come. An agent of the runner keeps these. For one of someone else,
	// ask Host.May each time that a permission counts.
	Settings settings.Settings
	// Logins that the person opened for deploying, as full paths. They only count with the sandbox: with Ask, only for a command that was allowed.
	Logins []string
	// Protect is what nobody can change in a project, next to keep.Protect: what says what other agents of this computer run.
	Protect []string
	// Browser is what CloudReady lets this agent use a browser for, and what the person wrote about that. It gives no browser: see Browses. Without a mode, this
	// is only to show what an agent would be told.
	Browser protocol.ForBrowser
	// NoBrowser is what is in the way of that browser on this computer. The Runner sets it.
	NoBrowser string
	// Sandbox is SandboxNone on a system that has none, whatever the settings say.
	Sandbox protocol.Sandbox
	// Helps is the name of the agent that this one does something for, see Helping. It has no chat then, and no Address.
	Helps string
}

// Anywhere says that this agent works in every project of the person on this computer, and not only in Folder: it is their own, and they turned the sandbox
// off. The permissions count everywhere. On a system without a sandbox nobody chose that, so Folder is the limit there, as far as Outpost can tell.
func (j Job) Anywhere() bool { return j.By == "" && j.Sandbox == protocol.SandboxOff }

// Browses gives the browser that this agent has: settings.Headless, settings.Debugger, settings.Other, or nothing. The person has to allow it here, and the mode
// of CloudReady can only take it away. An agent of someone else never gets a window, nor what is signed in there. What the person wrote about a browser of
// their own only works without the sandbox.
func (j Job) Browses() protocol.Permission {
	b := j.Settings.Browser
	switch {
	case b.Use != protocol.Allow || j.Browser.Mode == protocol.BrowserOff:
		return ""
	case b.Preferred == settings.Other && (j.By != "" || j.Sandbox == protocol.SandboxOn):
		return ""
	case b.Preferred == settings.Debugger && j.By != "":
		return settings.Headless
	}
	return b.Preferred
}

// AsksRunner says whether a question about this goes to the person who runs the computer, and not to the one of the chat: it is about their login for Git,
// or theirs for deploying.
func (j Job) AsksRunner(of protocol.Asked) bool { return AsksRunner(j.By, j.Settings, of) }

func AsksRunner(by string, s settings.Settings, of protocol.Asked) bool {
	return by != "" && (of == protocol.AskedPushMain && s.OthersPushMain == protocol.AskRunner || of == protocol.AskedDeploy && s.OthersDeploy == protocol.AskRunner)
}

// Host is what an agent needs from Outpost while it runs.
type Host interface {
	// Running says that the agent is there now, and which session it is in, for the Resume of a later Job. It comes each time that the agent began.
	Running(session string)
	// Working says whether the agent does something now, or listens in its chat. The menu shows it, and CloudReady isn't told. Until it is called,
	// the agent listens.
	Working(working bool)
	// Left says whether something runs that the agent left in the background, such as a command or a subagent. It can listen meanwhile.
	Left(runs bool)
	// May gives the settings that count for the agent right now. For one of the runner, they are Job.Settings. One of someone else can have lost something since,
	// and somebody else can be the one who is asked.
	May() settings.Settings
	// Ask has the person decide in the chat, or who runs this computer when that is what Job.AsksRunner says, and waits, however long that takes. When ctx ends, such as because the turn was interrupted, it takes
	// the request back. The answer is for this one time: never remember it. An error is never a yes. `exact` is the exact command, or the file, and
	// never what the agent says about it. ErrTooLong means that nobody was asked, and ErrNotAllowed that it is set to Never by now. `why` is only for the person to read: the permissions that are set to Ask and
	// that this needs, when there is more to say than that `permission` is.
	Ask(ctx context.Context, permission protocol.Asked, exact, folder string, why ...protocol.Why) (Answer, error)
	// AskLogins is Ask for a command that wants to read logins of this computer. They come by name, from settings.LoginNames, and the person sees which. For an
	// agent of someone else it is always who runs this computer that answers. Only with Answer.Logins may the command have them. ErrLoginsClosed means
	// that the settings don't let an answer in the chat open one, and ErrCantAsk that this CloudReady can't show which logins it is about. Nobody was asked then.
	AskLogins(ctx context.Context, names []string, exact, folder string, why ...protocol.Why) (Answer, error)
	// Choose has the person say in the chat what happens with a message that the safeguards of Claude flagged, and waits, however long that takes. When ctx
	// ends, it takes the question back. An error is never a choice. ErrCantAsk means that nobody was asked.
	Choose(ctx context.Context) (protocol.Choice, error)
	// Needs says in the chat that the agent can't go on by itself, and why. With protocol.UsageLimit, `resets` is when the limit is over, or zero when that
	// isn't known. It is taken back with the function that this gives, which can be called more than once. It isn't for protocol.Safeguard, and there is
	// only one of each kind at a time. `says` is what the agent itself said about it, when the person should read that.
	Needs(kind protocol.Need, resets time.Time, says ...string) (over func())
	// NewKey gives another Address, for an agent that lost its chat or is started again. It waits for the connection if there is none.
	NewKey(ctx context.Context) (string, error)
	// Reconnected is closed the next time that the connection with CloudReady is back. An agent can have lost its chat then. Get it before you
	// need it, and again after each time.
	Reconnected() <-chan struct{}
	// Interrupted gets something when the person sent the agent a message to read now, and the agent isn't listening. It is the same channel each time.
	// The agent gets the message from its chat.
	Interrupted() <-chan struct{}
	// Notified is the same for any other message. It can come again for one that the agent was told of.
	Notified() <-chan struct{}
	// Wake has the agent's listen come back without a message, because something that it left in the background is over. With a CloudReady that doesn't
	// know that yet, it does nothing.
	Wake()
	// Page says that there is a page of the agent that the person can open from the menu, and how. With nil there is none any more.
	Page(open func() error)
	// Refused tells of a website that isn't on the list of the person, so that they can add it. An agent chooses these names.
	Refused(website string)
	// Project says that the agent works in this folder now, which has to be in Job.Folder, but with Job.Anywhere. One in there is remembered for the product,
	// so that the next agent for it starts there.
	Project(folder string) error
	// Helpers are the other agents of this computer that this one can ask to do something.
	Helpers() []settings.Kind
	// Help has one of them do that, in this folder, which the caller has checked, and gives its answer when it is over. It ends when ctx does. An error is for
	// the agent to read.
	Help(ctx context.Context, agent, prompt, folder string) (string, error)
	// Log writes a line in the log on this computer.
	Log(format string, values ...any)
}

// Answer is what somebody said to one question. The zero value is a no.
type Answer struct {
	Allow bool
	// Logins says that the command can get the logins for deploying. Someone can want that only for an answer at this computer.
	Logins bool
}

// ErrTooLong says that a command has more characters than anybody is shown. It is never cut: the agent can put it in a file instead.
var ErrTooLong = errors.New("the command is too long to ask about it")

// ErrCantAsk says that this CloudReady is too old to ask the person what to choose.
var ErrCantAsk = errors.New("this CloudReady can't ask that yet")

// ErrNotAllowed says that who runs this computer took the permission away, before or while it was asked.
var ErrNotAllowed = errors.New("this isn't allowed any more")

// ErrLoginsClosed says that an answer in the chat opens no logins on this computer.
var ErrLoginsClosed = errors.New("answers in the chat don't open logins on this computer")

// Failure is why there is no agent. Err only goes in the log on this computer.
type Failure struct {
	// PolicyConflict marks a locally generated explanation safe to return to the caller.
	PolicyConflict bool
	Reason         protocol.Reason
	Err            error
	// Permission is the one that can't be kept, with protocol.CantKeep.
	Permission protocol.Asked
}

func (f *Failure) Error() string {
	if f.Err == nil {
		return string(f.Reason)
	}
	return fmt.Sprintf("%s: %v", f.Reason, f.Err)
}

func (f *Failure) Unwrap() error { return f.Err }

// None can't run anything. It stands in until there is something that can.
type None struct{}

func (None) Run(context.Context, Job, Host) error {
	return errNone
}

func (None) Told(context.Context, Job) (string, error) { return "", errNone }

var errNone = &Failure{Reason: protocol.Other, Err: errors.New("this version of Outpost can't run agents yet")}

// PolicyRequired says whether this run must enforce a choice or block.
func (job Job) PolicyRequired() bool {
	role := job.Role
	if role == "" {
		role = protocol.ChatRole
	}
	if job.Refine != nil {
		return true
	}
	if job.Policy == nil {
		return false
	}
	// A familiar ID on an arbitrary command cannot establish a closed model
	// namespace. Its explicit role choices still apply under that same ID.
	if job.Kind.ID == "claude-code" && job.Kind.Way != settings.WayOwn && len(job.Policy.Blocks) > 0 {
		return true
	}
	return job.Policy.Required(job.Kind.ID, role)
}

// PolicyUnsupported refuses clients whose effective model and descendants cannot be verified.
func PolicyUnsupported(job Job, detail string) error {
	if !job.PolicyRequired() {
		return nil
	}
	if job.Policy != nil {
		constraints := []string{}
		blocks := job.Policy.ApplicableBlocks(job.Kind.ID)
		if job.Kind.ID == "claude-code" && job.Kind.Way != settings.WayOwn {
			blocks = job.Policy.Blocks
		}
		for _, block := range blocks {
			constraints = append(constraints, "blocked "+block.Kind+" "+block.ID)
		}
		for _, role := range []protocol.Role{protocol.ChatRole, protocol.PlanningRole, protocol.ExecutionRole} {
			if job.Policy.HasChoice(job.Kind.ID, role) {
				constraints = append(constraints, string(role)+" model or effort")
			}
		}
		if len(constraints) > 0 {
			detail += " Conflicts: " + strings.Join(constraints, "; ") + "."
		}
		if len([]rune(detail)) > 500 {
			detail = string([]rune(detail)[:497]) + "..."
		}
	}
	if job.Policy == nil {
		return &Failure{Reason: protocol.Other, Err: errors.New(detail), PolicyConflict: true}
	}
	run, generation := "", int64(1)
	if job.NewRun != nil {
		run, generation = job.NewRun()
	} else {
		var b [16]byte
		rand.Read(b[:])
		run = "run_" + hex.EncodeToString(b[:])
	}
	role := job.Role
	if role == "" {
		role = protocol.ChatRole
	}
	c := job.Policy.Choice(job.Kind.ID, role)
	if job.Report != nil {
		model := ""
		if c.Model != nil {
			model = c.Model.ID
		}
		job.Report(protocol.Runtime{Start: job.Start, Run: run, Generation: generation, Provider: job.Kind.ID, Role: role, Revision: job.Policy.Revision, RequestedModel: model, RequestedEffort: c.Effort, State: "unsupported", Detail: detail, Parent: job.Parent, Request: job.Request})
	}
	return &Failure{Reason: protocol.Other, Err: errors.New(detail), PolicyConflict: true}
}

// HelpRequest carries refinements and an optional locally scoped planning bridge.
type HelpRequest struct {
	Verified              func(string)
	Agent, Prompt, Folder string
	Role                  protocol.Role
	Model, Effort         string
	Parent                string
	Bridge                func(func() string) func(context.Context, jsontext.Value) any
}
type RoleHelping interface {
	HelpWith(context.Context, HelpRequest) (string, error)
}

// Verifier checks a replacement before its current process is interrupted.
type Verifier interface {
	Verify(context.Context, Job, Host) error
}

// CheckLegacy also covers a helper or relaunch following the first Save only.
// Codex refreshes separately before opening each provider thread.
func (job Job) CheckLegacy(ctx context.Context) error {
	if job.Kind.Way == settings.WayCodex {
		return nil
	}
	if job.Refresh != nil {
		p, err := job.Refresh(ctx)
		if err != nil {
			return &Failure{Reason: protocol.Other, Err: err}
		}
		job.Policy = p
	}
	return PolicyUnsupported(job, "This provider cannot verify your product settings. Choose a supported client before retrying.")
}

// Discoverer obtains a bounded local inventory without sending a work prompt.
type Discoverer interface {
	Discover(context.Context, Job, Host) (protocol.Inventory, error)
}
