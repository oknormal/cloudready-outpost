package acp

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// Use is one use of a tool, as the agent tells of it. What it says about that is information: the exact command, or the files, count, and not its title.
type Use struct {
	ID        string         `json:"toolCallId"`
	Kind      string         `json:"kind"`
	Title     string         `json:"title"`
	Status    string         `json:"status"`
	Locations []At           `json:"locations"`
	Content   jsontext.Value `json:"content"`
	Input     jsontext.Value `json:"rawInput"`
}

// At is one file.
type At struct {
	Path string `json:"path"`
}

// Command is a use for this command, in this folder.
func Command(id, command, folder string) Use {
	in, _ := json.Marshal(map[string]string{"command": command, "cwd": folder}, json.Deterministic(true))
	return Use{ID: id, Kind: "execute", Title: command, Input: in}
}

// Change is a use for a change of these files.
func Change(id string, paths []string) Use {
	u := Use{ID: id, Kind: "edit", Title: strings.Join(paths, ", ")}
	for _, path := range paths {
		u.Locations = append(u.Locations, At{path})
	}
	return u
}

// with is the same use after the agent said more about it. What isn't in there is as before.
func (u Use) with(more Use) Use {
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
func (u Use) about(project string) string {
	if u.ID == "" { // nobody can tell whether it is the same one
		return ""
	}
	in, about := read(u.Input), ""
	paths := u.paths(in, project)
	writes := u.writes(in, paths)
	if u.runs(in, paths) {
		command, ok := in.command(true)
		if !ok {
			return ""
		}
		folder := in.folder()
		if !filepath.IsAbs(folder) {
			folder = filepath.Join(project, folder)
		}
		if about = u.ID + "\x00" + filepath.Clean(folder) + "\x00" + command; !writes {
			return about
		}
	} else if !writes && u.Kind != "" && u.Kind != "other" { // nobody looked at a file for these
		return ""
	}
	if len(paths) > 0 {
		return about + "\x00" + u.ID + "\x00" + strings.Join(paths, "\x00")
	}
	return about
}

// changes says that it is about files, by its kind.
func (u Use) changes() bool { return slices.Contains([]string{"edit", "delete", "move"}, u.Kind) }

// writes says that it changes files, also when the agent calls it something else: there is a difference in it, or what comes into a file.
func (u Use) writes(in input, paths []string) bool {
	var content []struct {
		Type string `json:"type"`
	}
	json.Unmarshal(u.Content, &content)
	for _, c := range content {
		if c.Type == "diff" {
			return true
		}
	}
	return u.changes() || len(paths) > 0 && (slices.ContainsFunc(contents, func(name string) bool { return len(in[name]) > 0 && string(in[name]) != "null" }) ||
		u.Kind != "execute" && slices.Contains(verbs, in.verb()) && !slices.Contains(looks, in.verb()))
}

// contents are names for what a tool writes. verbs are what editors of files take as a command, next to the path, and looks those that change nothing.
var (
	contents = []string{"file_text", "content", "contents", "new_string", "newString", "new_str", "newText", "new_text", "old_string", "oldString", "old_str", "oldText", "old_text", "insert_line", "insert_text", "patch", "diff", "edits"}
	verbs    = []string{"view", "create", "str_replace", "insert", "undo_edit", "read", "write", "edit", "delete", "rename", "move"}
	looks    = []string{"view", "read"}
)

func (in input) verb() string { return in.text("command", "cmd") }

// runs says that there is a command in it, whatever kind of use the agent calls it.
func (u Use) runs(in input, paths []string) bool {
	if u.Kind == "execute" {
		return true
	}
	if empty(in["command"]) && empty(in["cmd"]) {
		return false
	}
	return !(u.changes() || u.Kind == "read" || len(paths) > 0) || !slices.Contains(verbs, in.verb())
}

// twice says whether this use was just allowed. That counts once.
func (s *Session) twice(about string) bool {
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
	Tool    Use      `json:"toolCall"`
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

// permission answers a request.
func (s protocolOf) permission(ctx context.Context, l Line, working *sync.WaitGroup) {
	cancelled := map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
	var w wants
	if json.Unmarshal(l.Params, &w) != nil {
		s.Answer(l, cancelled)
		return
	}
	s.reading.Lock()
	w.Tool = s.uses[w.Tool.ID].with(w.Tool)
	if w.Tool.ID != "" {
		s.uses[w.Tool.ID] = w.Tool
	}
	s.reading.Unlock()
	s.Question(ctx, working, w.Tool, func(ctx context.Context, allow bool) {
		kind := "reject_once"
		if allow {
			kind = "allow_once"
		}
		chosen, ok := w.choice(kind)
		if ctx.Err() != nil || !ok {
			s.Answer(l, cancelled)
			return
		}
		s.Answer(l, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": chosen}})
	})
}

// Question is what the agent asks about one use of a tool. That can take as long as the person does, so the answer comes on the side. ctx is over there when the
// turn ended meanwhile.
func (s *Session) Question(ctx context.Context, working *sync.WaitGroup, u Use, answer func(ctx context.Context, allow bool)) {
	ctx, over := s.opens(ctx)
	working.Go(func() {
		defer over()
		about, v := u.about(s.Project.Now()), keep.Verdict{Allow: true}
		if !s.twice(about) {
			if v = s.decide(ctx, u); v.Allow && about != "" {
				s.reading.Lock()
				s.allowed[about] = true
				s.reading.Unlock()
			}
		}
		if s.asked != nil {
			s.asked(u)
		}
		if !v.Allow && ctx.Err() == nil {
			s.Host.Log("Refused %q: %s", u.Title, v.Why)
			s.reading.Lock()
			s.nos = append(s.nos, v.Why)
			s.reading.Unlock()
		}
		answer(ctx, v.Allow)
	})
}

// opens is for one question, which ends with its turn.
func (s *Session) opens(ctx context.Context) (context.Context, func()) {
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
func (s *Session) withdraw() {
	s.reading.Lock()
	defer s.reading.Unlock()
	for _, stop := range s.open {
		stop()
	}
	s.Forget()
}

// gate is about a command that comes to the gate of the sandbox. It is a question of this turn too.
func (s *Session) gate(ctx context.Context, is sandbox.Command) sandbox.Answer {
	ctx, over := s.opens(ctx)
	defer over()
	return s.Gate(ctx, is)
}

// decide says whether it may do that. How a tool of the agent is called and what it takes is up to the agent. What isn't understood only goes through where that
// permission is set to Allow, or where the sandbox holds it.
func (s *Session) decide(ctx context.Context, u Use) keep.Verdict {
	yes := keep.Verdict{Allow: true}
	may := s.Host.May().Permissions
	all := may.Edit == protocol.Allow && may.Commands == protocol.Allow && may.Commit == protocol.Allow && may.Deploy == protocol.Allow
	in, project := read(u.Input), s.Project.Now()
	paths := u.paths(in, project)
	writes := u.writes(in, paths)
	if u.runs(in, paths) {
		v := yes
		if command, ok := in.command(s.Box == nil); ok {
			v = s.Asked(ctx, command, in.folder())
		} else if !(s.Box != nil && may.Commands != protocol.Never) && // the gate sees which one it is
			!(may.Commands == protocol.Allow && may.Commit == protocol.Allow && may.Deploy == protocol.Allow) {
			v = keep.No("It isn't clear which command this is about.")
		}
		if !v.Allow || !writes {
			return v
		}
	}
	switch kind := u.Kind; {
	case writes:
		if len(paths) == 0 {
			if may.Edit == protocol.Allow {
				return yes
			}
			return keep.No("It isn't clear which file this is about.")
		}
		return s.Files(ctx, paths, true)
	case kind == "read", kind == "search", len(paths) > 0 && slices.Contains(looks, in.verb()):
		if s.Box != nil { // it opens what is in there, and nothing else
			return yes
		}
		if len(paths) > 0 {
			return s.Files(ctx, paths, false)
		}
		if may.Edit == protocol.Never {
			return s.NotAllowed("read and edit files")
		}
		return yes
	case len(paths) > 0: // such as what it loads into a file
		return s.Files(ctx, paths, true)
	case slices.Contains([]string{"fetch", "think", "switch_mode"}, kind):
		return yes
	}
	if all || s.ours(u.Title) { // Outpost looks at each call of these itself
		return yes
	}
	what := cmp.Or(u.Title, "A tool")
	if !empty(u.Input) {
		what += " " + string(u.Input)
	}
	return s.Permitted(ctx, protocol.AskedCommands, what, project)
}

// served is how agents name a tool of a server, such as "mcp__cloudready__reply" or "outpost: push".
var served = regexp.MustCompile(`^(?:mcp)?[_\-:./ ]*(cloudready(?:-chat)?|` + keep.Own + `)[_\-:./ ]+([a-z][a-z_]*)$`)

// ours says whether a tool is one that the agent has from Outpost, and not one that only begins like it.
func (s *Session) ours(title string) bool {
	is := served.FindStringSubmatch(strings.ToLower(title))
	if is == nil {
		return false
	}
	if is[1] == keep.Own {
		return s.Offers(is[2])
	}
	return s.tools == nil || s.serves != nil || s.tools.Has(is[2])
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

// variables are those that it sets for its command and that the person has to see, as NAME=value.
func (in input) variables() (list []string) {
	for _, name := range []string{"env", "environment"} {
		if empty(in[name]) {
			continue
		}
		var set map[string]jsontext.Value
		var pairs []struct{ Name, Value jsontext.Value }
		var lines []string
		if json.Unmarshal(in[name], &set) == nil {
			for name, value := range set {
				lines = append(lines, name+"="+plain(value))
			}
		} else if json.Unmarshal(in[name], &pairs, json.MatchCaseInsensitiveNames(true)) == nil {
			for _, p := range pairs {
				lines = append(lines, plain(p.Name)+"="+plain(p.Value))
			}
		} else if lines = nil; json.Unmarshal(in[name], &lines) != nil { // it isn't clear what the agent makes of it
			list = append(list, name+"="+string(in[name]))
			continue
		}
		list = append(list, slices.DeleteFunc(lines, func(e string) bool { return !sandbox.Shows(e) })...)
	}
	slices.Sort(list)
	return list
}

// plain is a value as a text, whatever it is.
func plain(v jsontext.Value) string {
	var text string
	if json.Unmarshal(v, &text) == nil {
		return text
	}
	return string(v)
}

// command is a text for a shell, or a program with its arguments. `all` is with the variables that count. Behind the gate of the sandbox none of these reach it.
func (in input) command(all bool) (string, bool) {
	text, ok := in.bare()
	if all {
		text = commands.Having(in.variables(), text)
	}
	return text, ok
}

func (in input) bare() (string, bool) {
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

// paths are all files that it names, wherever it does. Some name one twice, and once from the folder of the project.
func (u Use) paths(in input, project string) (list []string) {
	whole := func(path string) string {
		if !filepath.IsAbs(path) {
			path = filepath.Join(project, path)
		}
		return filepath.Clean(path)
	}
	add := func(path string) {
		if path != "" && !slices.ContainsFunc(list, func(has string) bool { return whole(has) == whole(path) }) {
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
		add(in.text(name))
	}
	if u.Kind == "delete" || u.Kind == "move" { // of a folder too
		return list
	}
	all := slices.Clone(list)
	return slices.DeleteFunc(list, func(folder string) bool { // some name the folder of the file too
		return slices.ContainsFunc(all, func(path string) bool { return filepath.Dir(whole(path)) == whole(folder) })
	})
}
