package acp

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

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
	if s.uses == nil {
		s.uses = map[string]Use{}
	}
	w.Tool = s.uses[w.Tool.ID].with(w.Tool)
	if w.Tool.ID != "" {
		s.uses[w.Tool.ID] = w.Tool
	}
	s.reading.Unlock()
	s.Question(ctx, working, w.Tool.named(), func(ctx context.Context, allow bool) {
		kind := "reject_once"
		if allow {
			kind = "allow_once"
		}
		chosen, ok := w.choice(kind)
		if allow && !ok && ctx.Err() == nil {
			s.refuses(w.Tool, "It was allowed once, and the agent only takes a yes for always.")
			chosen, ok = w.choice("reject_once")
		}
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
				if s.allowed == nil {
					s.allowed = map[string]bool{}
				}
				s.allowed[about] = true
				s.reading.Unlock()
			}
		}
		if s.asked != nil {
			s.asked(u)
		}
		if !v.Allow && ctx.Err() == nil {
			s.refuses(u, v.Why)
		}
		answer(ctx, v.Allow)
	})
}

func (s *Session) refuses(u Use, why string) {
	s.Host.Log("Refused %q: %s", u.Title, why)
	s.reading.Lock()
	defer s.reading.Unlock()
	s.nos = append(s.nos, why)
}

// opens is for one question, which ends with its turn.
func (s *Session) opens(ctx context.Context) (context.Context, func()) {
	ctx, stop := context.WithCancel(ctx)
	s.reading.Lock()
	defer s.reading.Unlock()
	if s.open == nil {
		s.open = map[int]context.CancelFunc{}
	}
	s.number++
	n := s.number
	if s.open[n] = stop; s.stopped { // what the agent asks before it hears of that
		stop()
	}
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
	for _, stop := range s.open {
		stop()
	}
	clear(s.open)
	s.reading.Unlock()
	if s.Agent != nil {
		s.Forget()
	}
}

// gate is about a command that comes to the gate of the sandbox. It is a question of this turn too.
func (s *Session) gate(ctx context.Context, is sandbox.Command) sandbox.Answer {
	ctx, over := s.opens(ctx)
	defer over()
	answer := s.Gate(ctx, is)
	if t, ok := s.Host.(*tester); ok && answer.Allow {
		if text, clear := commands.Started(is.Argv); clear && text == "outpost status" {
			t.mu.Lock()
			defer t.mu.Unlock()
			if t.allowCommand != "outpost status" || t.isolatedStatus || is.Folder != t.folder || s.Box == nil || s.Box.Self() != "/run/cloudready-outpost" || answer.Run != "" {
				return sandbox.Answer{Why: "No isolated status probe available."}
			}
			// The Linux sandbox mounts this exact executable in the command
			// namespace. Bypass PATH, login scripts and the user's store.
			t.isolatedStatus = true
			answer.Run = `home=$(/usr/bin/mktemp -d /tmp/outpost-status.XXXXXXXX) || exit 1
trap '/usr/bin/rmdir "$home"' EXIT
OUTPOST_HOME="$home" OUTPOST_TRIAL_STATUS=1 /run/cloudready-outpost status`
		}
	}
	return answer
}

// decide says whether it may do that. How a tool of the agent is called and what it takes is up to the agent. What isn't understood only goes through where that
// permission is set to Allow, or where the sandbox holds it.
func (s *Session) decide(ctx context.Context, u Use) keep.Verdict {
	yes := keep.Verdict{Allow: true}
	may := s.Host.May().Permissions
	in, project := read(u.Input), s.Project.Now()
	paths := u.paths(in, project)
	writes := u.writes(in, paths)
	if u.runs(in, paths) {
		v := yes
		command, ok := in.command()
		var set []string
		if ok && s.Box != nil { // the gate sees all of it once it runs
			set = slices.DeleteFunc(in.variables(command), func(e string) bool { return !sandbox.Reaches(e, command) })
		} else if ok {
			var more []string
			more, ok = in.others(command)
			set = append(in.variables(command), more...)
		}
		if ok && s.Box == nil && commands.Lone(command) && !commands.Look(command).Has(u.titled()) {
			ok = false
		}
		if ok {
			v = s.Asked(ctx, command, in.folder(), set...)
		} else if !(s.Box != nil && may.Commands != protocol.Never) && // the gate sees which one it is
			!(may.Commands == protocol.Allow && may.Commit == protocol.Allow && may.Deploy == protocol.Allow) {
			v = keep.No("It isn't clear which command this is about.")
		}
		if !v.Allow || !writes {
			return v
		}
	}
	for _, path := range paths {
		if _, clear := keep.Where(project, path); !clear {
			return keep.No("It isn't clear where %s leads, because it goes through a link and up again.", path)
		}
	}
	what := cmp.Or(u.Title, "A tool")
	if !empty(u.Input) {
		what += " " + string(u.Input)
	}
	kind, known := u.Kind, u.plainUse(in)
	switch {
	case writes:
		for _, of := range needsOf(u.onGitHub()) {
			if v := s.Permitted(ctx, of, what, project); !v.Allow {
				return v
			}
		}
		if len(paths) == 0 {
			if may.Edit == protocol.Allow {
				return yes
			}
			return keep.No("It isn't clear which file this is about.")
		}
		return s.Files(ctx, paths, true)
	case known && (kind == "read" || kind == "search" || len(paths) > 0 && slices.Contains(looks, in.verb())):
		if s.Box != nil { // it opens what is in there, and nothing else
			if s.Job.By != "" { // also its login, and what its program keeps of the chats of who runs the computer
				for _, path := range paths {
					if v := s.Place(path); !v.Allow {
						return v
					}
				}
			}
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
		needs, runs := u.hidden()
		for _, of := range needs { // so that nobody is asked about the file first
			if now := s.Host.May().Of(of); now != protocol.Allow && now != protocol.Ask {
				return s.Permitted(ctx, of, what, project)
			}
		}
		if v := s.Files(ctx, paths, true); !v.Allow || known || (u.Kind == "" || u.Kind == "other") && !runs && len(needs) == 0 {
			return v
		}
	case known && slices.Contains([]string{"fetch", "think", "switch_mode"}, kind):
		return yes
	}
	if s.ours(u.Title) { // Outpost looks at each call of these itself
		return yes
	}
	needs, _ := u.hidden()
	needs = append(needs, protocol.AskedCommands)
	for _, of := range needs {
		if now := s.Host.May().Of(of); now != protocol.Allow && now != protocol.Ask {
			return s.Permitted(ctx, of, what, project)
		}
	}
	for _, of := range needs {
		if s.Host.May().Of(of) != protocol.Allow {
			return s.Permitted(ctx, of, what, project)
		}
	}
	return yes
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
