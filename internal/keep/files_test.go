package keep

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Which files an agent opens with tools of its own. Without the sandbox, nothing else keeps it from them.
func TestFilesOfAnAgent(t *testing.T) {
	a, p, _ := one(t)
	folder := a.Job.Folder
	home, _ := os.UserHomeDir()
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	own := filepath.Join(a.Keeper.Store.Folder, "settings.json")
	for _, path := range []string{own, filepath.Join(home, ".ssh", "id"), filepath.Join(home, "dev", "other", "code"), filepath.Join(folder, "README.md")} {
		write(path)
	}
	links := os.Symlink(home, filepath.Join(folder, "out")) == nil && os.Symlink(filepath.Join(home, "nowhere"), filepath.Join(folder, "nowhere")) == nil &&
		os.Symlink(filepath.Join(folder, ".git"), filepath.Join(folder, "innocent")) == nil && os.Mkdir(filepath.Join(folder, ".git"), 0o700) == nil
	const open, asks, closed = "open", "asks", "closed"
	for _, c := range []struct {
		path           string
		read, write    string // in its sandbox, with the permission on Ask
		anywhereRead   string // one of the person that works in every project
		anywhereWrites string
		link           bool
	}{
		{path: "README.md", read: open, write: asks, anywhereRead: open, anywhereWrites: asks},
		{path: filepath.Join(folder, "src", "new", "file"), read: open, write: asks, anywhereRead: open, anywhereWrites: asks},
		{path: filepath.Join("src", "..", "README.md"), read: open, write: asks, anywhereRead: open, anywhereWrites: asks},
		{path: filepath.Join(home, "dev", "other", "code"), read: closed, write: closed, anywhereRead: open, anywhereWrites: asks},
		{path: filepath.Join("..", "other", "code"), read: closed, write: closed, anywhereRead: open, anywhereWrites: asks},
		{path: filepath.Join(home, "dev", "shop-of-another", "code"), read: closed, write: closed, anywhereRead: open, anywhereWrites: asks},
		{path: filepath.Join(home, ".ssh", "id"), read: closed, write: closed, anywhereRead: open, anywhereWrites: asks},
		{path: own, read: closed, write: closed, anywhereRead: closed, anywhereWrites: closed},
		{path: filepath.Join("..", "..", ".config", "cloudready-outpost", "settings.json"), read: closed, write: closed, anywhereRead: closed, anywhereWrites: closed},
		{path: filepath.Join(a.Keeper.Store.Folder, "new"), read: closed, write: closed, anywhereRead: closed, anywhereWrites: closed},
		{path: filepath.Join(".git", "hooks", "pre-commit"), read: open, write: closed, anywhereRead: open, anywhereWrites: closed},
		{path: filepath.Join("src", ".GIT", "config"), read: open, write: closed, anywhereRead: open, anywhereWrites: closed},
		{path: filepath.Join(".claude", "settings.json"), read: open, write: closed, anywhereRead: open, anywhereWrites: closed},
		{path: filepath.Join("src", ".Claude", "Settings.Local.json"), read: open, write: closed, anywhereRead: open, anywhereWrites: closed},
		{path: ".mcp.json", read: open, write: closed, anywhereRead: open, anywhereWrites: closed},
		{path: filepath.Join(".claude", "settings.json.md"), read: open, write: asks, anywhereRead: open, anywhereWrites: asks},
		{path: ".gitignore", read: open, write: asks, anywhereRead: open, anywhereWrites: asks},
		{path: filepath.Join("out", ".ssh", "id"), read: closed, write: closed, anywhereRead: open, anywhereWrites: asks, link: true},
		{path: filepath.Join("out", ".config", "cloudready-outpost", "settings.json"), read: closed, write: closed, anywhereRead: closed, anywhereWrites: closed, link: true},
		{path: "nowhere", read: closed, write: closed, anywhereRead: open, anywhereWrites: asks, link: true},
		{path: filepath.Join("innocent", "config"), read: open, write: closed, anywhereRead: open, anywhereWrites: closed, link: true},
		{path: "", read: closed, write: closed, anywhereRead: closed, anywhereWrites: closed},
	} {
		if c.link && !links {
			continue
		}
		for i, want := range []string{c.read, c.write, c.anywhereRead, c.anywhereWrites} {
			a.Job.Sandbox, a.Box = protocol.SandboxOn, &aBox{}
			if i > 1 {
				a.Job.Sandbox, a.Box = protocol.SandboxOff, nil
			}
			v, got := a.File(t.Context(), c.path, i%2 == 1), closed
			if asked := p.heard(); v.Allow && len(asked) == 0 {
				got = open
			} else if v.Allow {
				got = asks
			} else if len(asked) > 0 || v.Why == "" {
				t.Errorf("%s: %+v, asked %q", c.path, v, asked)
			}
			if got != want {
				t.Errorf("%q, %d: %s and not %s: %+v", c.path, i, got, want, v)
			}
		}
	}
}

// Who works for someone else isn't at home in the other projects, whatever the sandbox is.
func TestFilesForSomeoneElse(t *testing.T) {
	a, p, _ := one(t)
	a.Job.Sandbox, a.Box, a.Job.By = protocol.SandboxOff, nil, "Nora Lindqvist"
	if v := a.File(t.Context(), filepath.Join("..", "other"), false); v.Allow || len(p.heard()) != 0 {
		t.Error(v)
	}
	p.change(func(now *protocol.Permissions) { now.Edit = protocol.Never })
	if v := a.File(t.Context(), "README.md", false); v.Allow || strings.Contains(v.Why, "The person") {
		t.Error(v)
	}
}

// One question is about all files of a change, each once, and with one that is closed nobody is asked.
func TestSeveralFilesAtOnce(t *testing.T) {
	a, p, _ := one(t)
	files := []string{"a", "b", filepath.Join("src", "..", "a")}
	shown := settings.Show(filepath.Join(a.Job.Folder, "a")) + "\n" + settings.Show(filepath.Join(a.Job.Folder, "b"))
	if v := a.Files(t.Context(), files, true); !v.Allow {
		t.Error(v)
	}
	if asked := p.heard(); !slices.Equal(asked, []string{"edit: " + shown + " in " + a.Job.Folder}) {
		t.Errorf("%q", asked)
	}
	if v := a.Files(t.Context(), append(files, ".mcp.json"), true); v.Allow || len(p.heard()) != 0 {
		t.Error(v)
	}
	p.says = func() (agents.Answer, error) { return agents.Answer{}, nil }
	if v := a.Files(t.Context(), files, true); v.Allow || len(p.heard()) != 1 {
		t.Error(v)
	}
}
