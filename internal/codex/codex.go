// Package codex talks to Codex over its app-server, which can more than what it has for the Agent Client Protocol: it takes a message while it works, and says when
// a usage limit is over. Everything else is as for any other agent, and in internal/acp.
//
//	codex.go        starts a thread that asks Outpost about everything, and looks whether Codex does it that way
//	turns.go        its turns, and what it asks
//	preferences.go  which model and effort it starts with, and which there are
//	usage.go        how many tokens it used
//
// app-server is for programs like this one, and still changes. So this only starts what it said yes to, see Begin. Tried is the version that this was made with.
package codex

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/acp"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Tried is the version of Codex that this was tried with, and the oldest one that it works with.
const Tried = "0.180.0"

// Home is where Codex has its login and its settings. It is always the usual place, because that is what the sandbox opens and Outpost looks at.
func Home() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{"CODEX_HOME=" + filepath.Join(home, ".codex")}
}

// Speaks is for acp.Runner.
func Speaks(s *acp.Session) acp.Way {
	return &way{Session: s, turns: map[string]string{}, changes: map[string][]string{}}
}

type way struct {
	*acp.Session

	mu            sync.Mutex
	turns         map[string]string   // those that run, by their threads: Codex has agents of its own
	changes       map[string][]string // the files of each change that it is about to make, by its id
	begun         string              // the turn of the last Prompt, once it is known
	stopped       bool                // before it was
	known         chan struct{}       // closed once begun is, or once that turn couldn't begin
	over          chan turn
	text          string   // what it wrote last
	aside         []string // what it wrote for the person while it went on
	limits        limits   // as it said last
	selection     *protocol.RoleChoice
	wanted        *protocol.RoleChoice // what was chosen, also when Codex can't do that
	fallback      bool
	defaultEffort bool
	catalog       []agents.ModelInfo
	run           string
	generation    int64
	models        []string
	freshUsage    bool
	usage         *runUsage
}

// off are what this session doesn't need, or must not have. The settings of the person stay as they are: it is only said for this thread.
var off = []string{
	// What was typed into a program that runs isn't asked about
	terminal,
	// What the person added to Codex for themselves: the connectors of their account, plugins, and commands at each step
	apps, "plugins", "remote_plugin", "hooks", "tool_suggest", "skill_mcp_dependency_install",
	// Browsers and the screen. Outpost has its own for that
	"browser_use", "browser_use_external", "browser_use_full_cdp_access", "computer_use", "in_app_browser",
	// What goes on by itself, or is for a person at the screen
	"goals", "memories", "shell_snapshot",
}

const (
	terminal = "unified_exec_tty"
	apps     = "apps"
)

// It asks before each command and each change, always and with every setting of Outpost, which answers most of that itself. Its own sandbox is off: the one of
// Outpost is around it, or none is, and it shouldn't tell its model otherwise.
const (
	policy   = "untrusted"
	reviewer = "user"
	box      = "danger-full-access"
	boxed    = "dangerFullAccess"
)

type feature struct {
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	Defaults bool   `json:"defaultEnabled"`
}

func (w *way) Begin(ctx context.Context) error {
	if w.Job.Role == "" {
		w.Job.Role = protocol.ChatRole
	}
	if w.Job.Refresh != nil {
		p, err := w.Job.Refresh(ctx)
		if err != nil {
			return err
		}
		if p != nil && w.Job.Policy != nil && p.Revision > w.Job.Policy.Revision {
			w.Job.Request = ""
		}
		w.Job.Policy = p
	}
	if w.Job.NewRun != nil {
		w.run, w.generation = w.Job.NewRun()
	}

	var is struct {
		Agent string `json:"userAgent"`
	}
	if err := w.Ask(ctx, "initialize", map[string]any{"clientInfo": map[string]any{"name": keep.Own, "title": "Outpost", "version": "1"}}, &is); err != nil {
		return err
	}
	version := versionOf(is.Agent)
	if older(version, Tried) {
		return &agents.Failure{Reason: protocol.Outdated, Err: fmt.Errorf("Codex is version %q, and has to be %s or newer. Run \"codex update\"", version, Tried)}
	}
	w.Is(version, true)
	if err := w.Tell("initialized", map[string]any{}); err != nil {
		return err
	}
	var account struct {
		Account jsontext.Value `json:"account"`
		Needs   bool           `json:"requiresOpenaiAuth"`
	}
	switch err := w.Ask(ctx, "account/read", map[string]any{}, &account); {
	case err != nil && !answered(err):
		return err
	case err != nil: // a turn says it
		w.Host.Log("Codex doesn't say whether it is logged in: %v", err)
	case account.Needs && (len(account.Account) == 0 || string(account.Account) == "null"):
		return &acp.Wrong{Code: acp.NeedsLogin, Message: "nobody is logged in"}
	}
	config, err := w.config(ctx)
	if err != nil {
		return w.odd(version, err)
	}
	w.fallback = false
	w.defaultEffort = false
	w.wanted = nil
	if w.hasChatStartup() {
		if err := w.selectChatStartup(ctx); err != nil {
			if w.Job.Preflight {
				return err
			}
			w.Host.Log("Codex could not apply chat startup preferences (%v); continuing with provider default", err)
			w.selection = nil
			w.fallback = true
		}
		if w.selection != nil && w.selection.Effort != "" {
			config["model_reasoning_effort"] = w.selection.Effort
		}
	}
	if w.isChatStartup() && !w.Job.Preflight && !w.fallback && (w.selection == nil || w.selection.Effort == "") {
		selectedModel := ""
		if w.selection != nil && w.selection.Model != nil {
			selectedModel = w.selection.Model.ID
		}
		if w.supportsDefaultEffort(ctx, selectedModel, "medium") {
			config["model_reasoning_effort"] = "medium"
			w.defaultEffort = true
		}
	}
	thread := map[string]any{"cwd": w.Project.Now(), "approvalPolicy": policy, "approvalsReviewer": reviewer, "sandbox": box, "config": config, "developerInstructions": w.Instructions()}
	if w.Job.Preflight {
		thread["ephemeral"] = true
	}
	if w.selection != nil && w.selection.Model != nil {
		thread["model"] = w.selection.Model.ID
	}
	if before := w.Before(); before != "" {
		thread["threadId"], thread["excludeTurns"] = before, true
		id, err := w.thread(ctx, "thread/resume", thread, version)
		if err == nil {
			w.Opened(id, false)
			return nil
		}
		if !answered(err) {
			return err
		}
		w.Host.Log("Codex can't go on with its session, so it starts anew: %v", err)
		delete(thread, "threadId")
		delete(thread, "excludeTurns")
	}
	id, err := w.thread(ctx, "thread/start", thread, version)
	if err != nil {
		return err
	}
	w.Opened(id, true)
	w.freshUsage = true
	return nil
}

// answered says that Codex said no, and didn't go away.
func answered(err error) bool {
	no := (*acp.Wrong)(nil)
	return errors.As(err, &no)
}

// odd is why this version can't be used, when it isn't one that this was made for.
func (w *way) odd(version string, err error) error {
	var failure *agents.Failure
	if !answered(err) && !errors.Is(err, errOther) || errors.As(err, &failure) {
		return err
	}
	return &agents.Failure{Reason: protocol.Other, Err: fmt.Errorf("Codex %s doesn't work as %s does, which this Outpost was made for, so it can't be held to what you allow. Update Outpost, or add codex-acp in place of it: %w", version, Tried, err)}
}

var errOther = errors.New("it answered something else")

// config is what this thread has in place of the person's own settings.
func (w *way) config(ctx context.Context) (map[string]any, error) {
	features, err := w.features(ctx, "")
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(features, func(f feature) bool { return f.Name == terminal }) {
		return nil, fmt.Errorf("%w: it doesn't know %q", errOther, terminal)
	}
	use := map[string]any{}
	for _, f := range features {
		if slices.Contains(off, f.Name) || f.Name == "view_image" && w.Host.May().Permissions.Edit == protocol.Never { // which opens a file without a question
			use[f.Name] = false
		} else if f.Enabled != f.Defaults { // some that are tried out run commands in another way
			use[f.Name] = f.Defaults
		}
	}
	// Those of the person only, from a folder that is no project: the ones of this project don't count here, and can't be named then
	var now struct {
		Config struct {
			Servers map[string]jsontext.Value `json:"mcp_servers"`
		} `json:"config"`
	}
	if err := w.Ask(ctx, "config/read", map[string]any{"cwd": nowhere(), "excludeOrigins": true}, &now); err != nil {
		return nil, err
	}
	servers := map[string]any{}
	for name := range now.Config.Servers {
		servers[name] = map[string]any{"enabled": false}
	}
	ours, err := w.Servers()
	if err != nil {
		return nil, err
	}
	for _, s := range ours {
		name := s.Name
		for servers[name] != nil { // what the person's has would be in it
			name += "-chat"
		}
		servers[name] = map[string]any{
			"command": s.Command, "args": s.Args, "required": true,
			"default_tools_approval_mode": "approve", // Outpost looks at each call itself
			"tool_timeout_sec":            3600,      // the person can take long to answer
			"omit_tools_from":             []string{"deferred"},
			"tool_input_schema_max_bytes": 1 << 20,
		}
	}
	projects := map[string]any{}
	for folder := w.Project.Now(); ; folder = filepath.Dir(folder) { // one in between can have its own settings
		projects[folder] = map[string]any{"trust_level": "untrusted"}
		if folder == filepath.Dir(folder) {
			break
		}
	}
	config := map[string]any{
		"features": use, "mcp_servers": servers, "projects": projects, "notify": []string{},
		"project_doc_max_bytes":            0, // Outpost gives it those of the project
		"include_permissions_instructions": false,
	}
	if !keep.Internet(w.Job) {
		config["web_search"] = "disabled"
	}
	if of := w.OfGit(); len(of) > 0 { // it has them, but the person's own settings can keep some of its variables from commands
		set := map[string]any{}
		for _, one := range of {
			name, value, _ := strings.Cut(one, "=")
			set[name] = value
		}
		config["shell_environment_policy"] = map[string]any{"set": set}
	}
	return config, nil
}

// nowhere is a folder that is in no project.
func nowhere() string {
	if runtime.GOOS == "windows" {
		return filepath.VolumeName(os.Getenv("SystemRoot")) + `\`
	}
	return "/"
}

func (w *way) features(ctx context.Context, thread string) (all []feature, err error) {
	ask := map[string]any{"limit": 1000}
	if thread != "" {
		ask["threadId"] = thread
	}
	for range 20 {
		var some struct {
			Data []feature `json:"data"`
			Next string    `json:"nextCursor"`
		}
		if err := w.Ask(ctx, "experimentalFeature/list", ask, &some); err != nil {
			return nil, err
		}
		if all = append(all, some.Data...); some.Next == "" {
			return all, nil
		}
		ask["cursor"] = some.Next
	}
	return nil, errors.New("Codex feature discovery was incomplete")
}

// thread starts one or goes on with it, and looks whether it is as it was asked for. What manages this computer can want it otherwise, and so can a later version.
func (w *way) thread(ctx context.Context, how string, with map[string]any, version string) (id string, err error) {
	var is struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		Model    string         `json:"model"`
		Effort   *string        `json:"reasoningEffort"`
		Policy   jsontext.Value `json:"approvalPolicy"`
		Reviewer string         `json:"approvalsReviewer"`
		Sandbox  struct {
			Type string `json:"type"`
		} `json:"sandbox"`
	}
	if err := w.Ask(ctx, how, with, &is); err != nil {
		if w.selection != nil || w.defaultEffort {
			if w.Job.Preflight {
				return "", w.refused("failed", "Could not start the selected model; check its availability and retry", "", nil)
			}
			if how == "thread/start" && answered(err) {
				if w.selection != nil {
					w.Host.Log("Codex could not start with the requested model or effort (%v); continuing with provider default", err)
					w.wanted, w.selection = w.selection, nil
					w.fallback = true
					delete(with, "model")
				}
				w.defaultEffort = false
				if cfg, ok := with["config"].(map[string]any); ok {
					delete(cfg, "model_reasoning_effort")
				}
				if retryErr := w.Ask(ctx, how, with, &is); retryErr != nil {
					return "", retryErr
				}
			} else {
				return "", err
			}
		} else {
			return "", err
		}
	}
	var asks string
	json.Unmarshal(is.Policy, &asks)
	if is.Thread.ID == "" || asks != policy || is.Reviewer != reviewer || is.Sandbox.Type != boxed {
		return "", w.odd(version, fmt.Errorf("%w: approvals %s by %q, with the sandbox %q", errOther, is.Policy, is.Reviewer, is.Sandbox.Type))
	}
	features, err := w.features(ctx, is.Thread.ID)
	if err != nil {
		return "", w.odd(version, err)
	}
	for _, f := range features {
		if !f.Enabled || !slices.Contains(off, f.Name) {
			continue
		}
		if f.Name == terminal || f.Name == apps {
			return "", w.odd(version, fmt.Errorf("%w: %q can't be turned off", errOther, f.Name))
		}
		w.Host.Log("Codex keeps %q on, which was turned off for this agent", f.Name)
	}
	actualEffort := ""
	if is.Effort != nil {
		actualEffort = *is.Effort
	}
	matched := !w.fallback
	if matched && w.selection != nil {
		if w.selection.Model != nil && w.selection.Model.ID != "" && is.Model != w.selection.Model.ID {
			matched = false
		}
		if w.selection.Effort != "" && actualEffort != w.selection.Effort {
			matched = false
		}
	}
	if w.Job.Preflight && !matched {
		return "", w.refused("failed", "Codex did not accept the requested chat startup setting", is.Model, is.Effort)
	}
	if w.Job.Report != nil {
		if len(w.models) == 0 {
			w.discover(ctx)
		}
		switch {
		case !matched: // without a word, the chat would say for good that this is being checked
			w.report("unsupported", "This Codex can't use the chosen model or effort, so it runs with another", is.Model, is.Effort)
		case is.Model != "" && is.Effort != nil:
			w.SetRun(w.run)
			if !w.report("verified", "", is.Model, is.Effort) {
				is.Model, is.Effort, actualEffort = "", nil, ""
			}
		}
	}
	runtime := chat.Runtime{Model: is.Model, Effort: actualEffort}
	w.RunsWith(runtime)
	return is.Thread.ID, nil
}

var number = regexp.MustCompile(`/(\d+\.\d+\.\d+[\w.+-]*)`)

// versionOf reads it from how Codex calls itself, such as "outpost/0.180.0 (Linux …) …".
func versionOf(agent string) string {
	if m := number.FindStringSubmatch(agent); m != nil {
		return m[1]
	}
	return ""
}

// older compares the three numbers of two versions. One that isn't known is.
func older(version, than string) bool {
	numbers := func(version string) (n [3]int) {
		version, _, _ = strings.Cut(version, "-")
		for i, part := range strings.SplitN(version, ".", 3) {
			n[i], _ = strconv.Atoi(part)
		}
		return n
	}
	a, b := numbers(version), numbers(than)
	return slices.Compare(a[:], b[:]) < 0
}

func (w *way) isChatStartup() bool {
	if w.Job.Helps != "" {
		return false
	}
	return w.Job.Role == "" || w.Job.Role == protocol.ChatRole
}

func (w *way) hasChatStartup() bool {
	if !w.isChatStartup() {
		return false
	}
	return w.Job.Policy != nil && w.Job.Policy.HasChoice(w.Job.Kind.ID, protocol.ChatRole)
}
