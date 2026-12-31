package acp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeminiRuntimePreservesAuth(t *testing.T) {
	for _, auth := range []string{"", "gemini-api-key"} {
		t.Run("auth="+auth, func(t *testing.T) {
			both(t, func(t *testing.T, boxed bool) {
				r := computer(t, boxed)
				t.Setenv("GEMINI_CLI_AUTH_OVERRIDE", "")
				t.Setenv("GEMINI_CLI_TRUSTED_FOLDERS_PATH", "")
				r.runner.Env = []string{"GEMINI_CLI_AUTH_OVERRIDE=" + auth}
				program, err := os.ReadFile(quill)
				if err != nil {
					t.Fatal(err)
				}
				r.write("apps/gemini"+ending, string(program))
				r.job.Kind.Command = []string{filepath.Join(r.home, "apps/gemini"+ending), "--acp"}
				if err := os.Chmod(r.job.Kind.Command[0], 0o700); err != nil {
					t.Fatal(err)
				}
				r.start()
				r.Say("quill gemini-auth")
				if got := r.answers("Gemini auth override:"); !strings.Contains(got, fmt.Sprintf("Gemini auth override: <%s>; trial trust: <%s>", auth, "")) {
					t.Fatal(got)
				}
			})
		})
	}
}
