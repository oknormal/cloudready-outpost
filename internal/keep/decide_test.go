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

type heldBox struct {
	ahead
	held []string
}

func (b heldBox) Held() []string { return b.held }

func TestHeldUnderOtherNames(t *testing.T) {
	p := &asker{may: settings.Defaults()}
	a := decides(t, p)
	config := filepath.Join(a.Job.Folder, "config")
	put(t, config, "x")
	a.Box = heldBox{held: []string{config}}
	ligature := filepath.Join(a.Job.Folder, "con\ufb01g")
	if v := a.File(t.Context(), ligature, true); v.Allow {
		t.Errorf("held path bypassed with ligature: %+v", v)
	}
	if v := a.File(t.Context(), strings.ToUpper(config), true); v.Allow {
		t.Errorf("held path bypassed with case: %+v", v)
	}
}

// asker says yes to everything that they are asked, and may change something before that.
type asker struct {
	agents.Host
	may    settings.Settings
	before func()
	asked  []protocol.Asked
}

func (p *asker) May() settings.Settings { return p.may }
func (p *asker) Log(string, ...any)     {}
func (p *asker) Ask(_ context.Context, of protocol.Asked, _, _ string, _ ...protocol.Why) (agents.Answer, error) {
	p.asked = append(p.asked, of)
	if p.before != nil {
		p.before()
	}
	return agents.Answer{Allow: true}, nil
}

// decides is an agent in the sandbox with a folder of its own, which has only what decides in it.
func decides(t *testing.T, p *asker) *Agent {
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

// The sandbox of an agent is as it was at its start, so a command could still change files.
func TestFilesTakenAway(t *testing.T) {
	p := &asker{may: settings.Defaults()}
	a := decides(t, p)
	a.Job.By = "Nora Lindqvist"
	changing := []string{"echo changed > README.md", "rm -f AGENTS.md", "npm test", "git commit -am x", "git add .", "npm publish"}
	for _, command := range changing {
		if v := a.Command(t.Context(), Bash, command, false); !v.Allow {
			t.Errorf("%s before: %+v", command, v)
		}
	}
	p.may.Permissions.Edit, p.asked = protocol.Never, nil
	for _, command := range changing {
		if v := a.Command(t.Context(), Bash, command, false); v.Allow || !strings.Contains(v.Why, "restarted") {
			t.Errorf("%s: %+v", command, v)
		}
	}
	for _, command := range []string{"ls", "cat README.md | head -5", "git status", "git log --oneline -5"} {
		if v := a.Command(t.Context(), Bash, command, false); !v.Allow {
			t.Errorf("%s: %+v", command, v)
		}
	}
	if v := a.gate(t.Context(), sandbox.Command{Argv: []string{"bash"}}); v.Allow {
		t.Error("a shell that reads its commands from somewhere")
	}
	if len(p.asked) > 0 {
		t.Error("asked about", p.asked)
	}

	// While somebody is asked
	p.may.Permissions.Edit, p.may.Permissions.Commands = protocol.Allow, protocol.Ask
	p.before = func() { p.may.Permissions.Edit = protocol.Never }
	if v := a.Command(t.Context(), Bash, "npm test", false); v.Allow || !strings.Contains(v.Why, "restarted") || len(p.asked) != 1 {
		t.Errorf("%+v, asked about %v", v, p.asked)
	}

	// The sandbox of one that started without them holds that, and its commands go on
	p = &asker{may: settings.Defaults()}
	p.may.Permissions.Edit = protocol.Never
	if v := decides(t, p).Command(t.Context(), Bash, "npm test", false); !v.Allow {
		t.Errorf("without files from the start: %+v", v)
	}
}

// Whether hooks of Git run was settled at the start of an agent.
func TestCommandsTakenAway(t *testing.T) {
	p := &asker{may: settings.Defaults()}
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

// /tmp is a folder of its own for an agent on Linux, so a link in there leads somewhere that isn't seen from outside of the sandbox.
func TestLinksInTheTemporaryFolder(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only on Linux, /tmp of an agent is another one than that of the computer")
	}
	home := Resolved(t.TempDir())
	t.Setenv("HOME", home)
	p := &asker{may: settings.Defaults()}
	a := decides(t, p)
	put(t, filepath.Join(home, ".quill", "login"), "SECRET")
	put(t, filepath.Join(a.Shared, "own", "notes.txt"), "mine")
	for name, to := range map[string]string{"q": home + "/.quill", "own/up": "..", "l": home + "/.quill/login", "t": "/tmp/own"} {
		if err := os.Symlink(to, filepath.Join(a.Shared, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/tmp", filepath.Join(a.Job.Folder, "link")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/tmp/q/login", "/tmp/q/new", "/tmp/l", "/tmp/q", "/tmp/./q/login", "/tmp//q/login", "/tmp/own/../q/login", "/tmp/q/../own/notes.txt", "/tmp/own/up/q/login", "/tmp/t/notes.txt",
		"link/q/login", a.Job.Folder + "/link/l", "/var/../tmp/q/login", "/tmp/q/../.quill/login", "link/q/../.quill/login"} {
		for _, change := range []bool{false, true} {
			if v := a.File(t.Context(), path, change); v.Allow || !strings.Contains(v.Why, "link in /tmp") {
				t.Errorf("%s, change %v: %+v", path, change, v)
			}
		}
	}
	// A link in the project pointing to a link that exists only in a.Shared (not host /tmp) must not collapse past "..".
	if err := os.Symlink(filepath.Join(home, ".quill"), filepath.Join(a.Shared, "q_check_final")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/tmp/q_check_final", filepath.Join(a.Job.Folder, "link_to_tmp_q")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"link_to_tmp_q/../quill/login",
		a.Job.Folder + "/link_to_tmp_q/../quill/login",
		"link_to_tmp_q/sub/../../quill/login",
		"link_to_tmp_q/../.quill/login",
	} {
		for _, change := range []bool{false, true} {
			if v := a.File(t.Context(), path, change); v.Allow || !strings.Contains(v.Why, "link in /tmp") {
				t.Errorf("%s, change %v: %+v", path, change, v)
			}
		}
	}
	direct := filepath.Join(a.Job.Folder, "direct")
	if err := os.Symlink(filepath.Join(home, ".quill"), direct); err != nil {
		t.Fatal(err)
	}
	for _, change := range []bool{false, true} {
		if v := a.File(t.Context(), "direct/../.quill/login", change); v.Allow {
			t.Errorf("direct/../.quill/login, change %v: %+v", change, v)
		}
	}
	for _, path := range []string{"/tmp/own/notes.txt", "/tmp/new/file.txt", "/tmp/file.txt", "link/own/notes.txt", "README.md"} {
		if v := a.File(t.Context(), path, true); !v.Allow {
			t.Errorf("%s: %+v", path, v)
		}
	}
	a.Box = nil // then it is the one of the computer
	if v := a.File(t.Context(), "/tmp/q/login", true); strings.Contains(v.Why, "link in /tmp") {
		t.Errorf("without the sandbox: %+v", v)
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
	// A .git directory created inside a bare repository's hooks is not a worktree boundary.
	if err := os.MkdirAll(filepath.Join(folder, "gd", "hooks", ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !Protected(filepath.Join(folder, "gd", "hooks", "pre-commit")) {
		t.Error("gd/hooks/pre-commit stopped being protected after mkdir gd/hooks/.git")
	}
}
