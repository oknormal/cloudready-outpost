package acp

import (
	"encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Gemini ACP reads security.auth.selectedType, rather than choosing auth from
// GOOGLE_GENAI_USE_GCA. Its process-only override supplies the subscription
// default only when no settings layer or environment explicitly chooses auth.
// Nothing is written to the person's Gemini settings.
func geminiEnvironment(kind settings.Kind, env []string, project string) []string {
	if a := known.Of(kind); a == nil || a.ID != "gemini" {
		return env
	}
	get := func(name string) string {
		for i := len(env) - 1; i >= 0; i-- {
			if value, ok := strings.CutPrefix(env[i], name+"="); ok {
				return value
			}
		}
		return os.Getenv(name)
	}
	for _, name := range []string{"GEMINI_CLI_AUTH_OVERRIDE", "GOOGLE_GEMINI_BASE_URL"} {
		if get(name) != "" {
			return env
		}
	}
	home := get("GEMINI_CLI_HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return env
	}
	system := get("GEMINI_CLI_SYSTEM_SETTINGS_PATH")
	if system == "" {
		switch runtime.GOOS {
		case "darwin":
			system = "/Library/Application Support/GeminiCli/settings.json"
		case "windows":
			system = `C:\ProgramData\gemini-cli\settings.json`
		default:
			system = "/etc/gemini-cli/settings.json"
		}
	}
	defaults := get("GEMINI_CLI_SYSTEM_DEFAULTS_PATH")
	if defaults == "" {
		defaults = filepath.Join(filepath.Dir(system), "system-defaults.json")
	}
	for _, file := range []string{defaults, system, filepath.Join(home, ".gemini", "settings.json"), filepath.Join(project, ".gemini", "settings.json")} {
		if geminiAuthConfigured(file) {
			return env
		}
	}
	return append(env, "GEMINI_CLI_AUTH_OVERRIDE=oauth-personal")
}

// Gemini settings accept JSON with comments. On unreadable or invalid settings,
// leave authentication to Gemini, which can report the configuration error.
func geminiAuthConfigured(path string) bool {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false
	}
	if err != nil || !info.Mode().IsRegular() {
		return true
	}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return false
	}
	if err != nil {
		return true
	}
	defer file.Close()
	const most = 4 << 20
	data, err := io.ReadAll(io.LimitReader(file, most+1))
	if err != nil || len(data) > most {
		return true
	}
	data = geminiJSON(data)
	var config struct {
		Security struct {
			Auth struct {
				Selected string `json:"selectedType"`
				Enforced string `json:"enforcedType"`
				External bool   `json:"useExternal"`
			} `json:"auth"`
		} `json:"security"`
	}
	if json.Unmarshal(data, &config) != nil {
		return true
	}
	auth := config.Security.Auth
	return auth.Selected != "" || auth.Enforced != "" || auth.External
}

// Replace comments with whitespace, preserving quoted strings and escapes.
func geminiJSON(data []byte) []byte {
	quoted, escaped := false, false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if quoted {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		if c == '"' {
			quoted = true
			continue
		}
		if c != '/' || i+1 >= len(data) {
			continue
		}
		switch data[i+1] {
		case '/':
			for ; i < len(data) && data[i] != '\n'; i++ {
				data[i] = ' '
			}
		case '*':
			data[i], data[i+1] = ' ', ' '
			i += 2
			for ; i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/'); i++ {
				data[i] = ' '
			}
			if i+1 < len(data) {
				data[i], data[i+1] = ' ', ' '
				i++
			} else {
				return nil
			}
		}
	}
	return data
}

// Gemini skips stdio MCP discovery in an unfamiliar folder. Give only the
// disposable trial its own trust file in the agent-private runtime directory.
// Never add the temp root to the user's trust store or change live sessions.
func geminiTrial(kind settings.Kind, env []string, own, folder string) ([]string, error) {
	if a := known.Of(kind); a == nil || a.ID != "gemini" || folder == "" {
		return env, nil
	}
	for _, key := range []string{"GEMINI_CLI_TRUSTED_FOLDERS_PATH", "GEMINI_CLI_TRUST_WORKSPACE", "GEMINI_RESTRICTED_MODE"} {
		if os.Getenv(key) != "" {
			return env, nil
		}
		for _, v := range env {
			if strings.HasPrefix(v, key+"=") {
				return env, nil
			}
		}
	}
	data, err := json.Marshal(map[string]string{folder: "TRUST_FOLDER"})
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(own, "trial-trust-*.json")
	if err != nil {
		return nil, err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	return append(env, "GEMINI_CLI_TRUSTED_FOLDERS_PATH="+f.Name()), nil
}
