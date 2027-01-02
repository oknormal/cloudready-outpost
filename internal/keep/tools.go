package keep

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/oknormal/cloudready-outpost/internal/memory"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/remote"
)

// The tools that Outpost gives an agent. They are answered over the same pipe as everything else, so they need no port and no other program, and
// they run outside of the sandbox. What comes from the agent is only ever a name, a number or a text.

type property struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum,omitzero"`
}

type tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Input       struct {
		Type       string              `json:"type"`
		Properties map[string]property `json:"properties"`
		Required   []string            `json:"required"`
		More       bool                `json:"additionalProperties"`
	} `json:"inputSchema"`
}

func describe(name, about string, required []string, properties map[string]property) tool {
	properties["folder"] = property{Type: "string", Description: "Full path of any folder in the repository. Leave it out for the project you are in."}
	properties["remote"] = property{Type: "string", Description: "Name of the remote. Leave it out for origin."}
	t := tool{Name: name, Description: about}
	t.Input.Type, t.Input.Properties, t.Input.Required = "object", properties, required
	return t
}

var Tools = []tool{
	describe("push", "Pushes one branch with the login of the person. Use this and not `git push`. It runs no hooks. Then run the command that it gives, so that git knows about it.",
		[]string{"branch"}, map[string]property{
			"branch":  {Type: "string", Description: "Name of the branch, here and on the remote."},
			"replace": {Type: "boolean", Description: "Replace the branch on the remote, such as after a rebase. Only works when you have fetched what is there."},
		}),
	describe("fetch", "Gets all branches and tags of a remote with the login of the person. Only needed when git fetch wants a login. Then run the command that it gives, and merge or rebase as usual.",
		[]string{}, map[string]property{}),
	describe("pull_request", "Creates a pull request on GitHub for a branch that was pushed.",
		[]string{"branch", "title", "body"}, map[string]property{
			"branch": {Type: "string", Description: "Name of the branch. For one in a fork, owner:branch, and remote is the one that it should go into, such as upstream."},
			"base":   {Type: "string", Description: "Name of the branch that it should go into. Leave it out for the default one."},
			"title":  {Type: "string", Description: "Title."},
			"body":   {Type: "string", Description: "Description, in Markdown."},
			"draft":  {Type: "boolean", Description: "As a draft."},
		}),
	describe("merge", "Merges a pull request on GitHub.",
		[]string{"number"}, map[string]property{
			"number": {Type: "integer", Description: "Number of the pull request."},
			"how":    {Type: "string", Description: "How. Leave it out for merge.", Enum: []string{"merge", "squash", "rebase"}},
		}),
	projectTool,
}

// wanted is what any of them can be given.
type wanted struct {
	Folder  string `json:"folder"`
	Remote  string `json:"remote"`
	Branch  string `json:"branch"`
	Base    string `json:"base"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	How     string `json:"how"`
	Number  int    `json:"number"`
	Replace bool   `json:"replace"`
	Draft   bool   `json:"draft"`
}

// check finds out what a call would do, without doing it. A nil action needs no permission.
func (a *Agent) check(ctx context.Context, name string, input jsontext.Value) (w wanted, does *remote.Action, err error) {
	switch name {
	case "push", "pull_request", "merge", "fetch":
	default:
		return w, nil, fmt.Errorf("there is no tool %q", name)
	}
	if len(input) > 0 {
		if err := json.Unmarshal(input, &w, json.RejectUnknownMembers(true)); err != nil {
			return w, nil, errors.New("this call has a field that the tool doesn't have, or a value of another type. Look at its schema, and call it again")
		}
	}
	if w.Remote == "" {
		w.Remote = "origin"
	}
	if at := a.Project.Now(); w.Folder == "" && at != a.Job.Folder {
		w.Folder = at
	}
	switch name {
	case "push":
		does, err = a.Remotes.Push(ctx, w.Folder, w.Remote, w.Branch, w.Replace)
	case "pull_request":
		does, err = a.Remotes.PullRequest(ctx, w.Folder, w.Remote, w.Branch, w.Base, w.Title, w.Body, w.Draft)
	case "merge":
		does, err = a.Remotes.Merge(ctx, w.Folder, w.Remote, w.Number, w.How)
	case "fetch":
		err = a.Remotes.MayFetch(ctx, w.Folder, w.Remote)
	}
	return w, does, err
}

// AllowTool asks for permission. The call itself comes afterwards, and only runs what was allowed here.
func (a *Agent) AllowTool(ctx context.Context, name string, input jsontext.Value) Verdict {
	if name == ShowPage {
		if _, err := a.wantedPage(input); err != nil {
			return No("%v", err)
		}
		return Verdict{Allow: true} // the settings say what the window can reach, and that is all there is to allow
	}
	if name == projectTool.Name {
		if _, err := a.wantedProject(input); err != nil {
			return No("%v", err)
		}
		return Verdict{Allow: true} // the agent can open all of it anyway
	}
	if name == AskAgent {
		if _, err := a.wantedHelp(input); err != nil {
			return No("%v", err)
		}
		return Verdict{Allow: true} // it may no more than this one, and is asked about itself
	}
	if name == memory.Tool {
		if _, _, err := wantedMemory(input); err != nil {
			return No("%v", err)
		}
		return Verdict{Allow: true} // calling it only asks: the person is asked each time, whatever the settings are
	}
	if name == LookAtSettings && a.seesSettings() {
		if err := nothing(input); err != nil {
			return No("%v", err)
		}
		return Verdict{Allow: true} // it only looks
	}
	if name == ProposeSettings && a.seesSettings() {
		if _, err := a.wantedSetting(input); err != nil {
			return No("%v", err)
		}
		return Verdict{Allow: true} // it is a question already
	}
	if isBrowserTool(name) {
		if err := a.wantedBrowser(input); err != nil {
			return No("%v", err)
		}
		return Verdict{Allow: true} // the settings and the mode in CloudReady say whether there is one
	}
	_, does, err := a.check(ctx, name, input)
	if err != nil {
		return No("%v", err)
	}
	if does != nil && does.Permission != "" {
		if !does.Asked {
			if v := a.Permitted(ctx, does.Permission, does.Exact, does.Folder); !v.Allow {
				return v
			}
		}
		a.mu.Lock()
		a.granted = append(a.granted, grantFor(does))
		a.mu.Unlock()
	}
	return Verdict{Allow: true}
}

// grantFor is what the person allowed. Two repositories can have the same address and branch, so which one it is belongs to it, and so does the commit.
func grantFor(does *remote.Action) string {
	return does.Folder + "\n" + does.Exact + "\n" + does.Commit
}

// use runs a tool. It is checked once more: this doesn't rely on Claude Code having asked.
func (a *Agent) use(ctx context.Context, name string, input jsontext.Value) (string, error) {
	if name == ShowPage {
		return a.show(input)
	}
	if name == projectTool.Name {
		return a.goTo(input)
	}
	if name == AskAgent {
		return a.ask(ctx, input)
	}
	if name == memory.Tool {
		return a.moreMemory(ctx, input)
	}
	if name == LookAtSettings && a.seesSettings() { // for all others there is no such tool
		return a.settings(input)
	}
	if name == ProposeSettings && a.seesSettings() {
		return a.propose(ctx, input)
	}
	if isBrowserTool(name) {
		return a.browse(ctx, name, input)
	}
	w, does, err := a.check(ctx, name, input)
	if err != nil {
		return "", err
	}
	var done remote.Done
	if does == nil {
		done, err = a.Remotes.Fetch(ctx, w.Folder, w.Remote)
	} else {
		a.mu.Lock()
		i := slices.Index(a.granted, grantFor(does))
		if i >= 0 {
			a.granted = slices.Delete(a.granted, i, i+1)
		}
		a.mu.Unlock()
		if set := a.Host.May().Of(does.Permission); does.Permission != "" && (set == protocol.Never || i < 0 && set != protocol.Allow) {
			return "", errors.New("this wasn't allowed: there is no yes for this call any more, and nothing was done. If the branch has changed since it was asked about, call it again. When that fails too, say so")
		}
		if does.Exact != "" {
			a.Host.Log("Running for the agent: %s", does.Exact)
		}
		done, err = does.Do(ctx)
	}
	if err != nil {
		a.Host.Log("It failed: %v", err)
		return "", err
	}
	if done.Then == "" {
		return done.Text, nil
	}
	a.mu.Lock()
	powershell := a.powershell
	a.mu.Unlock()
	then, quote := done.Then, func(path string) (string, error) { return syntax.Quote(path, syntax.LangBash) }
	if powershell && done.PowerShell != "" {
		then, quote = done.PowerShell, func(path string) (string, error) { return remote.PowerShell(path), nil }
	}
	if len(done.Files) > 0 {
		a.mu.Lock()
		a.files++
		name := fmt.Sprintf("outpost-%d", a.files)
		a.mu.Unlock()
		if err := done.Put(a.Shared, name); err != nil {
			return "", fmt.Errorf("the files couldn't be given to you: %w", err)
		}
		for file := range done.Files {
			seen, err := quote(filepath.ToSlash(filepath.Join(a.Seen, name, file)))
			if err != nil {
				return "", err
			}
			then = strings.ReplaceAll(then, "{}/"+file, seen)
		}
	}
	a.Hand(then)
	with := ""
	if powershell && listens(a.Job) {
		with = " with the PowerShell tool"
	} else if powershell {
		with = " in PowerShell"
	}
	return fmt.Sprintf("%s\n\nNow run exactly this%s in %s:\n%s", done.Text, with, done.Folder, then), nil
}

// Hand remembers a command that Outpost gave the agent, which needs no permission of its own.
func (a *Agent) Hand(command string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.handed = append(a.handed, command)
}

func (a *Agent) wasHanded(command string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.handed, strings.TrimSpace(command))
}

func (a *Agent) offered() []tool {
	list := slices.Clone(Tools)
	if a.Page != nil {
		list = append(list, pageTool)
	}
	if a.Browsing != nil {
		list = append(list, openTool, closeTool)
	}
	if all := a.helpers(); len(all) > 0 {
		list = append(list, askTool(all))
	}
	if a.asksForMemory() != nil {
		list = append(list, memoryTool)
	}
	if a.seesSettings() {
		list = append(list, settingsTool, proposeTool)
	}
	return list
}

// Offers says whether that is one of its tools.
func (a *Agent) Offers(name string) bool {
	return slices.ContainsFunc(a.offered(), func(t tool) bool { return t.Name == name })
}

// Serve answers one message for the MCP server that has these tools. A notification has no id, and needs no answer.
func (a *Agent) Serve(ctx context.Context, message jsontext.Value) any {
	var m struct {
		ID     jsontext.Value `json:"id"`
		Method string         `json:"method"`
		Params struct {
			Protocol  string         `json:"protocolVersion"`
			Name      string         `json:"name"`
			Arguments jsontext.Value `json:"arguments"`
		} `json:"params"`
	}
	if err := json.Unmarshal(message, &m); err != nil {
		return map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "not understood"}}
	}
	if len(m.ID) == 0 {
		return map[string]any{"jsonrpc": "2.0", "id": 0, "result": map[string]any{}}
	}
	result := func(r any) any { return map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": r} }
	switch m.Method {
	case "initialize":
		return result(map[string]any{"protocolVersion": m.Params.Protocol, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": Own, "version": "1"}})
	case "ping":
		return result(map[string]any{})
	case "tools/list":
		return result(map[string]any{"tools": a.offered()})
	case "tools/call":
		text, err := a.use(ctx, m.Params.Name, m.Params.Arguments)
		if err != nil {
			text = err.Error()
		}
		return result(map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": err != nil})
	}
	return map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "not known"}}
}
