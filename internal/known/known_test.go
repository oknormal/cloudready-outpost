package known

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestOf(t *testing.T) {
	for want, commands := range map[string][][]string{
		"opencode": {{"/usr/bin/opencode", "acp"}, {`/x/OpenCode.exe`, "acp"}, {"/usr/bin/npx", "-y", "opencode-ai@1.2.3", "acp"}},
		"gemini":   {{"/usr/bin/npx", "@google/gemini-cli", "--acp"}, {"/usr/bin/npx", "@google/gemini-cli@latest"}},
		"":         {{"/usr/bin/quill", "acp"}, {"/usr/bin/quill", "/home/sam/opencode"}, {}},
	} {
		for _, c := range commands {
			got := ""
			if a := Of(settings.Kind{Command: c}); a != nil {
				got = a.ID
			}
			if got != want {
				t.Errorf("%q is %q, not %q", c, got, want)
			}
		}
	}
}

func TestRuns(t *testing.T) {
	one := settings.Kind{Command: []string{"/usr/bin/opencode"}}
	if got := Runs([]settings.Kind{{}, one, one}); !slices.Equal(got, Agents[0].Runs) {
		t.Error(got)
	}
	ids := []string{}
	for _, a := range Agents {
		if slices.Contains(ids, a.ID) || len(a.Runs) == 0 {
			t.Error(a)
		}
		ids = append(ids, a.ID)
		for _, p := range a.Runs {
			if !filepath.IsLocal(p) || filepath.Clean(p) != filepath.FromSlash(p) {
				t.Error(p)
			}
		}
	}
}
