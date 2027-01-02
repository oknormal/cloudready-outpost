package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/terminals"
)

func TestStopAgentsAndNotOutpost(t *testing.T) {
	r := installed(t)
	runner := r.Runner.(*fake.Runner)
	has(t, r.must("stop", "--agents"), "No agent runs here")
	for i, name := range []string{"Fix the login", "", "fix the login", "2"} {
		id := string(rune('1' + i))
		r.server.Send(protocol.Start{Start: "start_" + id, Chat: "chat_" + id, Name: name, Product: fake.Product, Key: fake.Key, Lasts: 600_000})
		runner.Agent(t, i+1)
	}
	fake.Eventually(t, "all are shown", func() bool { return strings.Contains(r.must("status"), "  4  2, Shop in") })
	has(t, r.must("status"), at("  1  Fix the login, Shop in ~/shop"), "  2  New chat, Shop in")
	for which, says := range map[string]string{"Fix the login": "2 agents are called", "Blog": "no agent here is called", "5": "no agent here is called", "0": "no agent here is called"} {
		if said, err := r.do("stop", "--agent", which); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v\n%s", which, err, said)
		}
	}
	stopped := func() (all string) {
		for n := range 4 {
			if runner.Agent(t, n+1).Ctx.Err() != nil {
				all += string(rune('1' + n))
			}
		}
		return all
	}
	if got := stopped(); got != "" {
		t.Fatal(got, " was stopped by a command that failed")
	}
	has(t, r.must("stop", "--agent", "2"), at("Stopped: 2, Shop in ~/shop")) // a name counts before a number
	fake.Eventually(t, "only that one stops", func() bool { return stopped() == "4" })
	fake.Eventually(t, "it is gone", func() bool { return !strings.Contains(r.must("status"), "  4  ") })
	has(t, r.must("stop", "--agent", "new CHAT"), "Stopped: New chat")
	fake.Eventually(t, "only that one stops", func() bool { return stopped() == "24" })
	has(t, r.must("stop", "--agents"), "Outpost goes on")
	fake.Eventually(t, "all stop", func() bool { return stopped() == "1234" })
	has(t, r.must("status"), "Shop: Connected")
}

func TestCalledAsUsesCalledName(t *testing.T) {
	one := control.Agent{By: "Product", Called: "Claude Code in Shop"}
	if got := calledAs(one); got != "Claude Code in Shop" {
		t.Errorf("calledAs returned %q, want %q", got, "Claude Code in Shop")
	}
	legacy := control.Agent{By: "Nora Lindqvist"}
	if got := calledAs(legacy); got != "Nora Lindqvist's agent" {
		t.Errorf("calledAs returned %q, want %q", got, "Nora Lindqvist's agent")
	}
}

func TestWebsitesThatWereRefused(t *testing.T) {
	r := installed(t)
	has(t, r.must("websites", "--refused"), "No website was refused")
	r.server.Send(protocol.Start{Start: "start_1", Chat: "chat_1", Product: fake.Product, Key: fake.Key, Lasts: 600_000})
	agent := r.Runner.(*fake.Runner).Agent(t, 1)
	agent.Host.Refused("docs.example.com")
	has(t, r.must("websites", "--refused"), "docs.example.com\n", "outpost websites --add")
	has(t, r.must("websites", "--add", "docs.example.com"), "Added docs.example.com")
	r.must("stop")
	if _, err := r.do("websites", "--refused"); err == nil || !strings.Contains(err.Error(), "outpost start") {
		t.Error(err)
	}
}

// finder has one agent in a terminal, which is made up.
type finder struct{ there terminals.Terminal }

func (f finder) Look(context.Context) ([]terminals.Terminal, error) {
	return []terminals.Terminal{f.there}, nil
}
func (finder) Blocked(context.Context) ([]protocol.BlockedTerminal, error) { return nil, nil }
func (finder) End(context.Context, terminals.Terminal) (protocol.How, error) {
	return protocol.Closed, nil
}

func TestMigrateAnAgentFromATerminal(t *testing.T) {
	r := installed(t)
	has(t, r.must("migrate"), "No agent in a terminal was found")

	r = set(t)
	hash := strings.Repeat("a", 64)
	r.service.app.Terminals = func(string) control.Terminals {
		return finder{terminals.Terminal{Hash: hash, Folder: r.Folder}}
	}
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.must("agents", "on", "claude-code")
	r.server.Connected(1)
	fake.Eventually(t, "it is found", func() bool { return strings.Contains(r.must("migrate"), at("  1  ~/shop\n")) })
	for _, wrong := range []string{"0", "2", "shop"} {
		if said, err := r.do("migrate", wrong); err == nil || !strings.Contains(err.Error(), "there is no number") {
			t.Errorf("%s: %v\n%s", wrong, err, said)
		}
	}
	has(t, r.must("migrate", "1"), at("The agent in ~/shop moves to Outpost once it has finished its task"))
	fake.Eventually(t, "CloudReady hears it", func() bool {
		return slices.Contains(r.server.Got(), protocol.FromComputer(protocol.Migrate{Terminal: hash}))
	})
	has(t, r.must("migrate"), at("  1  ~/shop: moves once it has finished its task"))
	has(t, r.must("migrate", "1"), "moves already")
}
