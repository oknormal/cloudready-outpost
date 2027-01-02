package keep

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestProtectedUnderOtherNames(t *testing.T) {
	more := []string{".codex/config.toml", ".codex/hooks.json", ".tool/class"}
	for _, p := range []string{"/x/.mcp.json", "/x/.MCP.JSON", "/x/.mcp.jſon", "/x/.claude/ſettings.json", "/x/.codex/hoo\u212as.json", "/x/.codex/conﬁg.toml", "/x/.CODEX/CONﬁG.toml", "/x/.tool/claß", "/x/.tool/CLAẞ/a"} {
		if !Protected(p, more...) {
			t.Error("not protected:", p)
		}
	}
	for _, p := range []string{"/x/mcp.json", "/x/ﬁle", "/x/.codex/conﬂg.toml", "/x/.tool/claſ"} {
		if Protected(p, more...) {
			t.Error("protected:", p)
		}
	}
}

// person says yes to everything that they are asked, and may change something before that.
type person struct {
	agents.Host
	may    settings.Settings
	before func()
	asked  []protocol.Asked
}

func (p *person) May() settings.Settings { return p.may }
func (p *person) Log(string, ...any)     {}
func (p *person) Ask(_ context.Context, of protocol.Asked, _, _ string, _ ...protocol.Why) (agents.Answer, error) {
	p.asked = append(p.asked, of)
	if p.before != nil {
		p.before()
	}
	return agents.Answer{Allow: true}, nil
}

// decides is an agent in the sandbox with a folder of its own, which has only what decides in it.
func decides(t *testing.T, p *person) *Agent {
	folder := Resolved(t.TempDir())
	return &Agent{Keeper: &Keeper{Store: settings.Store{Folder: filepath.Join(Resolved(t.TempDir()), "settings")}}, Host: p, Project: NewProject(folder),
		Job: agents.Job{Folder: folder, Project: folder, Settings: p.may}, Box: ahead{}, Shared: Resolved(t.TempDir())}
}

func put(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Whether hooks of Git run was settled at the start of an agent.
func TestCommandsTakenAway(t *testing.T) {
	p := &person{may: settings.Defaults()}
	a := decides(t, p)
	a.Job.By = "Nora Lindqvist"
	for _, one := range []struct {
		is, started protocol.Permission
		allow       bool
		asked       int
	}{{protocol.Allow, protocol.Allow, true, 0}, {protocol.Ask, protocol.Allow, true, 2}, {protocol.Never, protocol.Allow, false, 0}, {protocol.Ask, protocol.Ask, true, 0}, {protocol.Never, protocol.Never, true, 0}} {
		p.may.Permissions.Commands, p.asked = one.is, nil
		a.Job.Settings.Permissions.Commands = one.started
		for _, command := range []string{"git commit -am x", "git add ."} {
			if v := a.Command(t.Context(), Bash, command, false); v.Allow != one.allow {
				t.Errorf("%s, %s since %s: %+v", command, one.is, one.started, v)
			}
		}
		if len(p.asked) != one.asked {
			t.Errorf("%s since %s: asked about %v", one.is, one.started, p.asked)
		}
	}
}
// A folder that git takes for a repository has settings and hooks too, whatever its name is.
func TestProtected(t *testing.T) {
	folder := Resolved(t.TempDir())
	for _, name := range []string{"gd/HEAD", "gd/config", "gd/objects/x", "gd/refs/heads/main", "notes/HEAD", "notes/refs/a.txt"} {
		put(t, filepath.Join(folder, name), "x")
	}
	put(t, filepath.Join(folder, "half", "objects", "x"), "x")
	put(t, filepath.Join(folder, "half", "refs", "x"), "x")
	for path, want := range map[string]bool{
		".git/config": true, "sub/.git/hooks/pre-commit": true, ".GIT/config": true, ".git": true, ".mcp.json": true, ".claude/settings.json": true,
		"gd/config": true, "gd/hooks/pre-commit": true, "gd/hooks/more/x": true, "gd/HEAD": true, "gd/new": true,
		"half/HEAD":  true, // which makes it one
		"notes/HEAD": false, "notes/config": false, "half/config": false, "src/main.go": false, ".github/workflows/test.yml": false, ".gitignore": false, "gd.txt": false,
		"HEAD": false, "objects": false, "refs/x": false,
	} {
		if got := Protected(filepath.Join(folder, filepath.FromSlash(path))); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
	// A worktree inside a bare repository has a .git file of its own, so its files aren't part of the bare repository above it.
	bare := filepath.Join(folder, "shop.git")
	for _, d := range []string{"objects", "refs", "worktrees/main", "main/src"} {
		os.MkdirAll(filepath.Join(bare, d), 0o700)
	}
	put(t, filepath.Join(bare, "HEAD"), "ref: refs/heads/main\n")
	put(t, filepath.Join(bare, "main", ".git"), "gitdir: "+bare+"/worktrees/main\n")
	for path, want := range map[string]bool{
		"main/src/a.go": false, "main/new.go": false, "config": true, "hooks/pre-commit": true, "main/.git": true, "worktrees/main/config.worktree": true,
	} {
		if got := Protected(filepath.Join(bare, filepath.FromSlash(path))); got != want {
			t.Errorf("bare %s: %v", path, got)
		}
	}
}
