package acp

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func geminiHome(t *testing.T) (home, project string) {
	t.Helper()
	home, project = t.TempDir(), t.TempDir()
	for _, name := range []string{"GEMINI_CLI_AUTH_OVERRIDE", "GOOGLE_GEMINI_BASE_URL", "GEMINI_CLI_SYSTEM_DEFAULTS_PATH"} {
		t.Setenv(name, "")
	}
	t.Setenv("GEMINI_CLI_HOME", home)
	t.Setenv("GEMINI_CLI_SYSTEM_SETTINGS_PATH", filepath.Join(home, "system", "settings.json"))
	return
}

func TestGeminiDefaultAuth(t *testing.T) {
	_, project := geminiHome(t)
	for _, command := range [][]string{{"/bin/gemini", "--acp"}, {"/bin/npx", "@google/gemini-cli", "--acp"}} {
		env := []string{"GEMINI_API_KEY=example", "GOOGLE_API_KEY=example"}
		got := geminiEnvironment(settings.Kind{Command: command}, slices.Clone(env), project)
		if !slices.Equal(got, append(env, "GEMINI_CLI_AUTH_OVERRIDE=oauth-personal")) {
			t.Fatal(got)
		}
	}
	if got := geminiEnvironment(settings.Kind{Command: []string{"/bin/quill"}}, nil, project); len(got) != 0 {
		t.Fatal("changed another provider", got)
	}
}

func TestGeminiExplicitAuth(t *testing.T) {
	for _, layer := range []string{"user", "workspace", "system", "defaults", "custom-defaults"} {
		for _, auth := range []string{`"selectedType":"gemini-api-key"`, `"selectedType":"vertex-ai"`, `"selectedType":"oauth-personal"`, `"enforcedType":"vertex-ai"`, `"useExternal":true`} {
			t.Run(layer+"/"+auth, func(t *testing.T) {
				home, project := geminiHome(t)
				file := map[string]string{
					"user":            filepath.Join(home, ".gemini", "settings.json"),
					"workspace":       filepath.Join(project, ".gemini", "settings.json"),
					"system":          filepath.Join(home, "system", "settings.json"),
					"defaults":        filepath.Join(home, "system", "system-defaults.json"),
					"custom-defaults": filepath.Join(home, "custom-defaults.json"),
				}[layer]
				if layer == "custom-defaults" {
					t.Setenv("GEMINI_CLI_SYSTEM_DEFAULTS_PATH", file)
				}
				if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
					t.Fatal(err)
				}
				data := "{/* keep auth */\n\"security\":{\"auth\":{" + auth + "}}} // comment\n"
				if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
					t.Fatal(err)
				}
				env := []string{"GEMINI_API_KEY=example"}
				got := geminiEnvironment(settings.Kind{Command: []string{"/bin/gemini", "--acp"}}, env, project)
				if !slices.Equal(got, env) {
					t.Fatal("overrode explicit auth", got)
				}
				if after, err := os.ReadFile(file); err != nil || string(after) != data {
					t.Fatal("changed settings", err)
				}
			})
		}
	}
	for _, source := range []string{"environment", "runner"} {
		t.Run(source, func(t *testing.T) {
			_, project := geminiHome(t)
			var env []string
			if source == "environment" {
				t.Setenv("GEMINI_CLI_AUTH_OVERRIDE", "gemini-api-key")
			} else {
				env = []string{"GEMINI_CLI_AUTH_OVERRIDE=gemini-api-key"}
			}
			got := geminiEnvironment(settings.Kind{Command: []string{"/bin/gemini", "--acp"}}, env, project)
			if !slices.Equal(got, env) {
				t.Fatal(got)
			}
		})
	}
}

func TestGeminiAuthSettings(t *testing.T) {
	for _, tt := range []struct {
		data       string
		configured bool
	}{
		{`{"model":{"name":"custom"}}`, false},
		{`{/* "selectedType":"gemini-api-key" */ "security":{"auth":{}}}`, false},
		{`{"url":"https://example.com/a//b", "text":"a \"quoted\" value"}`, false},
		{`{"security":{"auth":{"selectedType":"gemini-api-key"}}}`, true},
		{`{"security":`, true},
		{`{/* unclosed`, true},
	} {
		t.Run(tt.data, func(t *testing.T) {
			home, project := geminiHome(t)
			if err := os.MkdirAll(filepath.Join(home, ".gemini"), 0o700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(home, ".gemini", "settings.json")
			if err := os.WriteFile(file, []byte(tt.data), 0o600); err != nil {
				t.Fatal(err)
			}
			got := geminiEnvironment(settings.Kind{Command: []string{"/bin/gemini", "--acp"}}, nil, project)
			if (len(got) == 0) != tt.configured {
				t.Fatalf("configured=%v: %v", tt.configured, got)
			}
		})
	}
}

func TestGeminiRuntimeDefault(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		geminiHome(t)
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
		if got := r.answers("Gemini auth override:"); !strings.Contains(got, "oauth-personal") {
			t.Fatal(got)
		}
	})
}

func TestGeminiTrialTrust(t *testing.T) {
	for _, key := range []string{"GEMINI_CLI_TRUSTED_FOLDERS_PATH", "GEMINI_CLI_TRUST_WORKSPACE", "GEMINI_RESTRICTED_MODE"} {
		t.Setenv(key, "")
	}
	own, folder := t.TempDir(), t.TempDir()
	k := settings.Kind{Command: []string{"gemini", "--acp"}}
	env, err := geminiTrial(k, nil, own, folder)
	if err != nil || len(env) != 1 {
		t.Fatal(err, env)
	}
	path := strings.TrimPrefix(env[0], "GEMINI_CLI_TRUSTED_FOLDERS_PATH=")
	data, err := os.ReadFile(path)
	var paths map[string]string
	if err != nil || filepath.Dir(path) != own || json.Unmarshal(data, &paths) != nil || len(paths) != 1 || paths[folder] != "TRUST_FOLDER" {
		t.Fatal(err, paths)
	}
	for _, v := range []string{"GEMINI_RESTRICTED_MODE=true", "GEMINI_CLI_TRUST_WORKSPACE=false", "GEMINI_CLI_TRUSTED_FOLDERS_PATH=explicit"} {
		got, err := geminiTrial(k, []string{v}, own, folder)
		if err != nil || !slices.Equal(got, []string{v}) {
			t.Fatal(err, got)
		}
	}
}
