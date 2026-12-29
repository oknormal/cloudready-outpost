package acp

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// use is one use of a tool, as the agent tells of it. What it says about that is information: the exact command, or the files, count, and not its title.
type use struct {
	ID        string `json:"toolCallId"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Locations []struct {
		Path string `json:"path"`
	} `json:"locations"`
	Content jsontext.Value `json:"content"`
	Input   jsontext.Value `json:"rawInput"`
}

// with is the same use after the agent said more about it. What isn't in there is as before.
func (u use) with(more use) use {
	if u.Kind != "" && (more.Kind == "" || more.Kind == "other") { // a question about another part of it doesn't make it something else
		more.Kind = u.Kind
	}
	more.Title = cmp.Or(more.Title, u.Title)
	if len(more.Locations) == 0 {
		more.Locations = u.Locations
	}
	if empty(more.Content) {
		more.Content = u.Content
	}
	more.Input = merged(u.Input, more.Input)
	return more
}

// merged has what the agent said last, and from before what it left out, such as the folder of a command.
func merged(before, now jsontext.Value) jsontext.Value {
	if empty(now) || empty(before) {
		if empty(now) {
			return before
		}
		return now
	}
	was, is := read(before), read(now)
	if was == nil || is == nil {
		return now
	}
	for name, v := range is {
		was[name] = v
	}
	both, err := json.Marshal(was, json.Deterministic(true))
	if err != nil {
		return now
	}
	return both
}

// about is what somebody said yes to. Some agents ask twice about one use of a tool: whether it may leave the folder, and whether it may run.
// One of the two can leave out that it is in the folder of the project.
func (u use) about(project string) string {
	if u.ID == "" { // nobody can tell whether it is the same one
		return ""
	}
	in := read(u.Input)
	if command, ok := in.command(); ok {
		folder := in.folder()
		if !filepath.IsAbs(folder) {
			folder = filepath.Join(project, folder)
		}
		return u.ID + "\x00" + filepath.Clean(folder) + "\x00" + command
	}
	if paths := u.paths(in); u.Kind != "read" && len(paths) > 0 {
		return u.ID + "\x00" + strings.Join(paths, "\x00")
	}
	return ""
}

// twice says whether this use was just allowed. That counts once.
func (s *session) twice(about string) bool {
	s.reading.Lock()
	defer s.reading.Unlock()
	if about == "" || !s.allowed[about] {
		return false
	}
	delete(s.allowed, about)
	return true
}

func empty(v jsontext.Value) bool {
	return len(v) == 0 || slices.Contains([]string{"null", "{}", "[]", `""`}, string(v))
}

// wants is what the agent asks permission for.
type wants struct {
	Tool    use      `json:"toolCall"`
	Options []option `json:"options"`
}

type option struct {
	ID   string `json:"optionId"`
	Kind string `json:"kind"`
}

// choice gives the first option of these kinds. An answer for always is never given: the agent would keep it, whatever the person changes later.
func (w wants) choice(kinds ...string) (string, bool) {
	for _, kind := range kinds {
		if i := slices.IndexFunc(w.Options, func(o option) bool { return o.Kind == kind }); i >= 0 {
			return w.Options[i].ID, true
		}
	}
	return "", false
}

// permission answers a request. That can take as long as the person does, so it is on the side.
func (s *session) permission(ctx context.Context, l line, working *sync.WaitGroup) {
	ctx, over := s.opens(ctx)
	working.Go(func() {
		defer over()
		var w wants
		chosen, ok := "", false
		if json.Unmarshal(l.Params, &w) == nil {
			s.reading.Lock()
			w.Tool = s.uses[w.Tool.ID].with(w.Tool)
			if w.Tool.ID != "" {
				s.uses[w.Tool.ID] = w.Tool
			}
			s.reading.Unlock()
			about, v := w.Tool.about(s.Project.Now()), keep.Verdict{Allow: true}
			if !s.twice(about) {
				if v = s.decide(ctx, w.Tool); v.Allow && about != "" {
					s.reading.Lock()
					s.allowed[about] = true
					s.reading.Unlock()
				}
			}
			if s.asked != nil {
				s.asked(w.Tool)
			}
			if v.Allow {
				chosen, ok = w.choice("allow_once")
			} else {
				if ctx.Err() == nil {
					s.Host.Log("Refused %q: %s", w.Tool.Title, v.Why)
					s.reading.Lock()
					s.nos = append(s.nos, v.Why)
					s.reading.Unlock()
				}
				chosen, ok = w.choice("reject_once")
			}
		}
		if ctx.Err() != nil || !ok {
			s.talk.answer(l.ID, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil)
			return
		}
		s.talk.answer(l.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": chosen}}, nil)
	})
}

// opens is for one question, which ends with its turn.
func (s *session) opens(ctx context.Context) (context.Context, func()) {
	ctx, stop := context.WithCancel(ctx)
	s.reading.Lock()
	defer s.reading.Unlock()
	s.number++
	n := s.number
	s.open[n] = stop
	return ctx, func() {
		s.reading.Lock()
		defer s.reading.Unlock()
		delete(s.open, n)
		stop()
	}
}

// withdraw takes back every question that is open, because its turn is over, and all that was allowed in it and didn't happen.
func (s *session) withdraw() {
	s.reading.Lock()
	defer s.reading.Unlock()
	for _, stop := range s.open {
		stop()
	}
	s.Forget()
}

// gate is about a command that comes to the gate of the sandbox. It is a question of this turn too.
func (s *session) gate(ctx context.Context, is sandbox.Command) sandbox.Answer {
	ctx, over := s.opens(ctx)
	defer over()
	return s.Gate(ctx, is)
}

// decide says whether it may do that. How a tool of the agent is called and what it takes is up to the agent. What isn't understood only goes through where that
// permission is set to Allow, or where the sandbox holds it.
func (s *session) decide(ctx context.Context, u use) keep.Verdict {
	yes := keep.Verdict{Allow: true}
	may := s.Host.May().Permissions
	all := may.Edit == protocol.Allow && may.Commands == protocol.Allow && may.Commit == protocol.Allow && may.Deploy == protocol.Allow
	in := read(u.Input)
	switch u.Kind {
	case "execute":
		if command, ok := in.command(); ok {
			return s.Asked(ctx, command, in.folder())
		}
		if s.Box != nil && may.Commands != protocol.Never { // the gate sees which one it is
			return yes
		}
		if may.Commands == protocol.Allow && may.Commit == protocol.Allow && may.Deploy == protocol.Allow {
			return yes
		}
		return keep.No("It isn't clear which command this is about.")
	case "edit", "delete", "move":
		paths := u.paths(in)
		if len(paths) == 0 {
			if may.Edit == protocol.Allow {
				return yes
			}
			return keep.No("It isn't clear which file this is about.")
		}
		return s.Files(ctx, paths, true)
	case "read":
		if s.Box != nil { // it opens what is in there, and nothing else
			return yes
		}
		if paths := u.paths(in); len(paths) > 0 {
			return s.Files(ctx, paths, false)
		}
		if may.Edit == protocol.Never {
			return s.NotAllowed("read and edit files")
		}
		return yes
	case "search", "fetch", "think", "switch_mode":
		return yes
	}
	if command, ok := in.command(); ok {
		return s.Asked(ctx, command, in.folder())
	}
	if paths := u.paths(in); len(paths) > 0 {
		return s.Files(ctx, paths, true)
	}
	if all || ours(u.Title) { // Outpost looks at each call of these itself
		return yes
	}
	what := cmp.Or(u.Title, "A tool")
	if !empty(u.Input) {
		what += " " + string(u.Input)
	}
	return s.Permitted(ctx, protocol.AskedCommands, what, s.Project.Now())
}

// ours says whether a tool is one that the agent has from Outpost. The name of the server is in front, in whatever way the agent writes that.
func ours(title string) bool {
	title = strings.TrimPrefix(strings.ToLower(title), "mcp")
	title = strings.TrimLeft(title, "_-:./ ")
	return strings.HasPrefix(title, "cloudready") || strings.HasPrefix(title, keep.Own)
}

// input is what a tool of the agent takes. The names are those that agents use for the same things.
type input map[string]jsontext.Value

func read(v jsontext.Value) (in input) {
	json.Unmarshal(v, &in)
	return in
}

func (in input) text(names ...string) string {
	for _, name := range names {
		var text string
		if json.Unmarshal(in[name], &text) == nil && text != "" {
			return text
		}
	}
	return ""
}

// command is a text for a shell, or a program with its arguments.
func (in input) command() (string, bool) {
	for _, name := range []string{"command", "cmd"} {
		var argv []string
		if json.Unmarshal(in[name], &argv) == nil && len(argv) > 0 {
			return commands.Started(argv)
		}
	}
	text := in.text("command", "cmd")
	var args []string
	if json.Unmarshal(in["args"], &args) == nil && len(args) > 0 && text != "" {
		return commands.Started(append([]string{text}, args...))
	}
	return text, strings.TrimSpace(text) != ""
}

func (in input) folder() string {
	return in.text("cwd", "workdir", "working_directory", "workingDirectory", "directory", "dir_path")
}

// paths are all files that it names, wherever it does.
func (u use) paths(in input) (list []string) {
	add := func(path string) {
		if path != "" && !slices.Contains(list, path) {
			list = append(list, path)
		}
	}
	for _, at := range u.Locations {
		add(at.Path)
	}
	var content []struct {
		Type string `json:"type"`
		Path string `json:"path"`
	}
	json.Unmarshal(u.Content, &content)
	for _, c := range content {
		if c.Type == "diff" {
			add(c.Path)
		}
	}
	for _, name := range []string{"path", "file_path", "filePath", "absolute_path", "notebook_path", "source", "destination", "old_path", "new_path"} {
		if path := in.text(name); path != "" && !slices.ContainsFunc(list, func(has string) bool {
			return has == path || strings.HasSuffix(filepath.ToSlash(has), "/"+strings.TrimPrefix(filepath.ToSlash(path), "./"))
		}) {
			add(path)
		}
	}
	all := slices.Clone(list)
	return slices.DeleteFunc(list, func(folder string) bool { // some name the folder too
		return slices.ContainsFunc(all, func(path string) bool { return filepath.Dir(path) == filepath.Clean(folder) })
	})
}
