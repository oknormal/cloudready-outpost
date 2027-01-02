package keep

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// settled is a Host that has settings to look at, and counts who did.
type settled struct {
	agents.Host
	looked   int
	proposed []settings.Wanted
	answer   chan string
	unseen   bool
}

func (s *settled) Helpers() []settings.Kind { return nil }
func (s *settled) Settings() (string, error) {
	s.looked++
	return "push-main: ask", nil
}

func (s *settled) Propose(all []settings.Wanted) (string, error) {
	s.looked++
	if all[0].Value == "maybe" {
		return "", errors.New("push-main can be allow, ask, never")
	}
	s.proposed = all
	return "proposal_x", nil
}

func (s *settled) Wait(ctx context.Context, id string) (string, bool, error) {
	if id != "proposal_x" {
		return "", false, errors.New("Nothing waits under that name")
	}
	if s.unseen {
		return "", true, nil
	}
	select {
	case said := <-s.answer:
		return said, false, nil
	case <-ctx.Done():
		return "", false, nil
	}
}

func (s *settled) Proposed() string { return "" }

// calls has the agent call a tool, as its program does.
func calls(t *testing.T, a *Agent, name, input string) (text string, wrong bool) {
	t.Helper()
	data, err := json.Marshal(a.Serve(t.Context(), jsontext.Value(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+input+`}}`)))
	if err != nil {
		t.Fatal(err)
	}
	var is struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &is); err != nil || len(is.Result.Content) != 1 {
		t.Fatalf("%s %v", data, err)
	}
	return is.Result.Content[0].Text, is.Result.IsError
}

func TestOnlyAnAgentOfThePersonHasTheSettings(t *testing.T) {
	folder := Resolved(t.TempDir())
	own := agents.Job{Folder: folder, Kind: settings.Kind{Way: settings.WayACP}}
	others, helper, replies := own, own, own
	others.By, helper.Helps, replies.Kind.Way = "Nora Lindqvist", "Claude Code", settings.WayReplies
	helperOfOthers := others
	helperOfOthers.Helps = "Claude Code"
	for name, c := range map[string]struct {
		job  agents.Job
		sees bool
	}{"own": {own, true}, "someone else’s": {others, false}, "a helper": {helper, false}, "a helper of someone else’s": {helperOfOthers, false}, "one that only replies": {replies, false}} {
		t.Run(name, func(t *testing.T) {
			host := &settled{}
			a := &Agent{Job: c.job, Host: host, Project: NewProject(folder)}
			listed := slices.ContainsFunc(a.offered(), func(t tool) bool { return t.Name == LookAtSettings })
			if listed != slices.ContainsFunc(a.offered(), func(t tool) bool { return t.Name == ProposeSettings }) {
				t.Error("it has one of the two")
			}
			verdict := a.AllowTool(t.Context(), LookAtSettings, jsontext.Value(`{}`))
			text, wrong := calls(t, a, LookAtSettings, `{}`)
			if c.sees {
				if !listed || !verdict.Allow || wrong || text != "push-main: ask" || host.looked != 1 {
					t.Error(listed, verdict, wrong, text, host.looked)
				}
				if text, wrong := calls(t, a, LookAtSettings, `{"deploy":"allow"}`); !wrong || text != "this tool takes nothing" || host.looked != 1 {
					t.Error(wrong, text, host.looked)
				}
				return
			}
			if listed || verdict.Allow || !wrong || !strings.Contains(text, `there is no tool "settings"`) || host.looked != 0 {
				t.Error(listed, verdict, wrong, text, host.looked)
			}
			for _, input := range []string{`{"setting":"deploy","value":"allow"}`, `{"wait":"proposal_x"}`} {
				verdict, now := a.AllowTool(t.Context(), ProposeSettings, jsontext.Value(input)), 0
				if text, wrong := calls(t, a, ProposeSettings, input); verdict.Allow || !wrong || !strings.Contains(text, `there is no tool "propose_settings"`) || host.looked != now {
					t.Error(verdict, wrong, text, host.looked)
				}
			}
		})
	}
	// That of a test has no settings
	a := &Agent{Job: own, Host: struct{ agents.Host }{&settled{}}, Project: NewProject(folder)}
	if a.Offers(LookAtSettings) {
		t.Error("a test has the settings")
	}
}

func TestProposingSettings(t *testing.T) {
	folder := Resolved(t.TempDir())
	host := &settled{answer: make(chan string, 1)}
	a := &Agent{Keeper: &Keeper{Waiting: 20 * time.Millisecond}, Job: agents.Job{Folder: folder, Kind: settings.Kind{Way: settings.WayACP}}, Host: host, Project: NewProject(folder)}
	for _, input := range []string{`{}`, `{"setting":"deploy"}`, `{"setting":"deploy","value":" "}`, `{"setting":"websites-add","value":", ,"}`, `{"value":"allow"}`, `{"setting":"deploy","value":"allow","wait":"proposal_x"}`, `{"setting":"deploy","wait":"proposal_x"}`,
		`{"setting":"deploy","value":"allow","reason":"The person wants it"}`, `{"changes":[]}`, `[]`} {
		if text, wrong := calls(t, a, ProposeSettings, input); !wrong || !strings.Contains(text, "this tool takes") || host.looked != 0 {
			t.Error(input, wrong, text)
		}
		if a.AllowTool(t.Context(), ProposeSettings, jsontext.Value(input)).Allow {
			t.Error("allowed:", input)
		}
	}
	if text, wrong := calls(t, a, ProposeSettings, `{"setting":"push-main","value":"maybe"}`); !wrong || text != "push-main can be allow, ask, never" {
		t.Error(wrong, text)
	}
	text, wrong := calls(t, a, ProposeSettings, `{"setting":"push-main","value":"allow"}`)
	if wrong || !strings.Contains(text, "hasn't answered yet") || !strings.Contains(text, `only with wait: "proposal_x"`) || !slices.Equal(host.proposed, []settings.Wanted{{Setting: "push-main", Value: "allow"}}) {
		t.Error(wrong, text, host.proposed)
	}
	host.answer <- "The person changed it"
	if text, wrong := calls(t, a, ProposeSettings, `{"wait":"proposal_x"}`); wrong || text != "The person changed it" {
		t.Error(wrong, text)
	}
	if text, wrong := calls(t, a, ProposeSettings, `{"wait":"proposal_y"}`); !wrong {
		t.Error(text)
	}
	host.unseen = true
	if text, wrong := calls(t, a, ProposeSettings, `{"setting":"websites-add","value":"a.example, b.example  c.example"}`); wrong || !strings.Contains(text, "outpost approve") ||
		!slices.Equal(host.proposed, []settings.Wanted{{Setting: "websites-add", Value: "a.example"}, {Setting: "websites-add", Value: "b.example"}, {Setting: "websites-add", Value: "c.example"}}) {
		t.Error(wrong, text, host.proposed)
	}
}
