package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const ofNpm = `@ECHO off
GOTO start
:find_dp0
SET dp0=%~dp0
EXIT /b
:start
SETLOCAL
CALL :find_dp0

IF EXIST "%dp0%\node.exe" (
  SET "_prog=%dp0%\node.exe"
) ELSE (
  SET "_prog=node"
  SET PATHEXT=%PATHEXT:;.JS;=;%
)

endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & "%_prog%"  "%dp0%\node_modules\quill\bin\quill" %*
`

func TestBehind(t *testing.T) {
	folder := t.TempDir()
	at := func(name string) string { return filepath.Join(folder, filepath.FromSlash(name)) }
	for _, name := range []string{"node.exe", "node_modules/quill/bin/quill", "node_modules/quill/quill.exe"} {
		os.MkdirAll(filepath.Dir(at(name)), 0o700)
		if err := os.WriteFile(at(name), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	node, script := at("node.exe"), at("node_modules/quill/bin/quill")
	for name, one := range map[string]struct {
		script string
		want   []string
	}{
		"npm":              {strings.ReplaceAll(ofNpm, "\n", "\r\n"), []string{node, script, "acp"}},
		"npm, a program":   {strings.ReplaceAll(ofNpm, `"%_prog%"  "%dp0%\node_modules\quill\bin\quill" %*`, `"%dp0%\node_modules\quill\quill.exe"   %*`), []string{at("node_modules/quill/quill.exe"), "acp"}},
		"npm, with a flag": {strings.ReplaceAll(ofNpm, `"%_prog%"  `, `"%_prog%" --no-warnings `), []string{node, "--no-warnings", script, "acp"}},
		"pnpm": {"@SETLOCAL\r\n@IF EXIST \"%~dp0\\node.exe\" (\r\n  \"%~dp0\\node.exe\"  \"%~dp0\\node_modules\\quill\\bin\\quill\" %*\r\n) ELSE (\r\n  @SET PATHEXT=%PATHEXT:;.JS;=;%\r\n  node  \"%~dp0\\node_modules\\quill\\bin\\quill\" %*\r\n)\r\n",
			[]string{node, script, "acp"}},
		"Yarn":            {"@\"%~dp0\\node_modules\\quill\\quill.exe\"   %*\r\n", []string{at("node_modules/quill/quill.exe"), "acp"}},
		"nothing there":   {strings.ReplaceAll(ofNpm, `bin\quill`, `bin\other`), nil},
		"a variable":      {"@\"%ELSEWHERE%\\quill.exe\" %*\r\n", nil},
		"another script":  {"@call \"%~dp0\\node_modules\\quill\\quill.exe\" %*\r\n", nil},
		"one of its own":  {"@echo off\r\necho hello\r\n", nil},
		"without its end": {"@\"%~dp0\\node_modules\\quill %*\r\n", nil},
	} {
		if err := os.WriteFile(at("quill.CMD"), []byte(one.script), 0o700); err != nil {
			t.Fatal(err)
		}
		got, err := Behind([]string{at("quill.CMD"), "acp"}, true)
		if !slices.Equal(got, one.want) || (err == nil) != (one.want != nil) {
			t.Errorf("%s: %q %v", name, got, err)
		}
		if one.want == nil {
			if got, err := Behind([]string{at("quill.CMD"), "-p", "Hello there"}, false); err != nil || got[0] != at("quill.CMD") {
				t.Errorf("%s, without the sandbox: %q %v", name, got, err)
			}
			for _, bad := range []string{`a" & calc & "`, "%PATH%", "a\nb", "a|b"} {
				if got, err := Behind([]string{at("quill.CMD"), "-p", bad}, false); err == nil {
					t.Errorf("%s: %q", name, got)
				}
			}
		} else if got, _ := Behind([]string{at("quill.CMD"), `a" & calc`}, false); got[len(got)-1] != `a" & calc` {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got, err := Behind([]string{at("node.exe"), "x"}, true); err != nil || len(got) != 2 {
		t.Error("a program is taken as it is:", got, err)
	}
}
