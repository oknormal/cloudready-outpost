package known

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestAntigravityDiscovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("executable fixture uses Unix permissions")
	}
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	fallback := filepath.Join(home, ".local", "bin", "agy")
	if err := os.MkdirAll(filepath.Dir(fallback), 0700); err != nil {
		t.Fatal(err)
	}
	put := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("must never run"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	google := func(has ...settings.Kind) []settings.Kind {
		return slices.DeleteFunc(Find(has), func(k settings.Kind) bool { return k.ID != "antigravity" && k.ID != "gemini" })
	}
	if got := google(); len(got) != 0 {
		t.Fatal(got)
	}
	put(fallback)
	got := google()
	if len(got) != 1 || got[0].ID != "antigravity" || got[0].Name != "Antigravity CLI" || got[0].Way != settings.WayACP || got[0].On || got[0].First || !slices.Equal(got[0].Command, []string{fallback, "acp"}) || got[0].Can != settings.Untried() {
		t.Fatal(got)
	}
	if path, err := Program("agy"); err != nil || path != fallback {
		t.Fatal(path, err)
	}
	put(filepath.Join(bin, "agy"))
	put(filepath.Join(bin, "gemini"))
	got = google()
	if len(got) != 2 || !slices.Equal(got[0].Command, []string{"agy", "acp"}) || got[1].ID != "gemini" {
		t.Fatal(got)
	}
	saved := got[0]
	saved.ID, saved.Name, saved.On, saved.First = "my-google", "My Google", true, true
	if got := google(saved); len(got) != 1 || got[0].ID != "gemini" {
		t.Fatal(got)
	}
	if saved.Command[0] != "agy" || !saved.On || !saved.First {
		t.Fatal("discovery changed saved choice")
	}
	if err := os.Remove(filepath.Join(bin, "agy")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(fallback); err != nil {
		t.Fatal(err)
	}
	if got := google(); len(got) != 1 || got[0].ID != "gemini" {
		t.Fatal(got)
	}
}

func TestAntigravityIdentityAndSandboxFiles(t *testing.T) {
	for _, command := range [][]string{{"agy", "acp"}, {"/opt/bin/agy", "acp"}, {"/opt/bin/AGY.exe", "acp"}, {"/opt/bin/agy.cmd", "acp"}} {
		k := settings.Kind{Command: command, Way: settings.WayACP}
		if a := Of(k); a == nil || a.ID != "antigravity" || !Speaks(k) {
			t.Fatal(command, a)
		}
		login, readOnly := Files(k)
		if NeedsFolder(k) || !slices.Equal(login, []string{".gemini/antigravity-cli"}) || !slices.Contains(readOnly, ".gemini/antigravity-cli/settings.json") {
			t.Fatal(login, readOnly)
		}
		if len(Environment(k, true)) != 0 {
			t.Fatal("unexpected permission or authentication override")
		}
	}
	for _, command := range [][]string{{"agy", "acp", "--custom"}, {"agy", "--acp"}, {"my-agy", "acp"}, {"quill", "gemini", "acp"}} {
		if Speaks(settings.Kind{ID: "antigravity", Name: "Antigravity CLI", Command: command}) {
			t.Fatal(command)
		}
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{".cmd", ".exe"} {
		path := filepath.Join(dir, "agy"+suffix)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if got := whereOnWindows("agy", home); got != path {
			t.Fatal(got, path)
		}
	}
}

func TestKnownProviderWebsitesAllowlists(t *testing.T) {
	agySites := Websites(settings.Kind{Command: []string{"agy", "acp"}, Way: settings.WayACP})
	for _, want := range []string{
		"oauth2.googleapis.com",
		"www.googleapis.com",
		"accounts.google.com",
		"daily-cloudcode-pa.googleapis.com",
		"cloudcode-pa.googleapis.com",
		"generativelanguage.googleapis.com",
	} {
		if !slices.Contains(agySites, want) {
			t.Errorf("antigravity Websites missing %q: %v", want, agySites)
		}
	}
	for _, forbid := range []string{"drive.googleapis.com", "docs.google.com", "*.googleapis.com", "play.googleapis.com"} {
		if slices.Contains(agySites, forbid) {
			t.Errorf("antigravity Websites should not include %q: %v", forbid, agySites)
		}
	}
	codexACP := Websites(settings.Kind{Command: []string{"codex-acp"}, Way: settings.WayACP})
	for _, want := range []string{"chatgpt.com", "api.openai.com", "auth.openai.com"} {
		if !slices.Contains(codexACP, want) {
			t.Errorf("codex-acp Websites missing %q: %v", want, codexACP)
		}
	}
	gemini := Websites(settings.Kind{Command: []string{"gemini", "--acp"}, Way: settings.WayACP})
	for _, want := range []string{"oauth2.googleapis.com", "www.googleapis.com", "accounts.google.com", "cloudcode-pa.googleapis.com", "generativelanguage.googleapis.com"} {
		if !slices.Contains(gemini, want) {
			t.Errorf("gemini Websites missing %q: %v", want, gemini)
		}
	}
}
