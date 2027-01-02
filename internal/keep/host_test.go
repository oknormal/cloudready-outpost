package keep

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// owner is asked what an agent may do, and remembers that. What a Host has besides isn't called in these tests.
type owner struct {
	agents.Host
	mu     sync.Mutex
	now    settings.Settings
	asked  []string
	logged []string
	says   func() (agents.Answer, error) // yes when it is nil
}

func (p *owner) May() settings.Settings { p.mu.Lock(); defer p.mu.Unlock(); return p.now }

// change is what the person does in the settings while the agent is there.
func (p *owner) change(do func(*protocol.Permissions)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	do(&p.now.Permissions)
}

func (p *owner) Ask(_ context.Context, of protocol.Asked, exact, folder string, _ ...protocol.Why) (agents.Answer, error) {
	p.mu.Lock()
	p.asked = append(p.asked, fmt.Sprintf("%s: %s in %s", of, exact, folder))
	says := p.says
	p.mu.Unlock()
	if says == nil {
		return agents.Answer{Allow: true, Logins: true}, nil
	}
	return says()
}

func (p *owner) AskLogins(ctx context.Context, names []string, exact, folder string, why ...protocol.Why) (agents.Answer, error) {
	return p.Ask(ctx, protocol.Asked("login for "+strings.Join(names, " and ")), exact, folder, why...)
}

func (p *owner) Log(format string, values ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.logged = append(p.logged, fmt.Sprintf(format, values...))
}

// heard gives the questions since the last time.
func (p *owner) heard() (asked []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	asked, p.asked = p.asked, nil
	return asked
}

// aBox opens what it is told to, in words.
type aBox struct {
	sandbox.Box
	broken bool
	lent   []string
}

func (b *aBox) Limits() sandbox.Limits { return sandbox.Limits{} }
func (b *aBox) Held() []string         { return nil }

func (b *aBox) Once(command string) (string, error) {
	if b.broken {
		return "", errors.New("the box is gone")
	}
	return "once " + command, nil
}

func (b *aBox) Lend(command, folder string, read []string) (string, error) {
	if b.broken {
		return "", errors.New("the box is gone")
	}
	b.lent = read
	return "lent " + command, nil
}

// one is an agent in a sandbox, with a home folder of its own and the folder "shop" in it. Everything that can be asked about is.
func one(t *testing.T) (*Agent, *owner, *aBox) {
	t.Helper()
	home := Resolved(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	folder := filepath.Join(home, "dev", "shop")
	if err := os.MkdirAll(filepath.Join(folder, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	now := settings.Defaults()
	now.Permissions = protocol.Permissions{Edit: protocol.Ask, Commands: protocol.Ask, Internet: protocol.Allow, Commit: protocol.Ask, PullRequest: protocol.Ask, PushMain: protocol.Ask, Deploy: protocol.Ask}
	p, b := &owner{now: now}, &aBox{}
	return &Agent{
		Keeper: &Keeper{Store: settings.Store{Folder: filepath.Join(home, ".config", "cloudready-outpost")}}, Host: p, Box: b,
		Job: agents.Job{Folder: folder, Settings: now, Sandbox: protocol.SandboxOn}, Project: NewProject(folder), Found: repositories.Found{Folder: folder},
	}, p, b
}
