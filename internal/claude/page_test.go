package claude

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func (r *try) tools() string {
	r.Helper()
	return r.do(map[string]any{"request": map[string]any{"subtype": "mcp_message", "server_name": keep.Own, "message": map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}}})
}

// There is no screen in these, so no window opens. Those of internal/browser open some.
func TestTheToolForAPage(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only on Linux")
	}
	r := computer(t, true)
	r.job.Settings.BrowserLocalhost = settings.OwnPorts
	r.runner.Screen = func() []string { return nil }
	r.start()
	if !strings.Contains(r.tools(), keep.ShowPage) || !strings.Contains(r.starts()[0].Files["--append-system-prompt-file"], keep.ShowPage) {
		t.Error("it doesn't know about the tool")
	}
	port := 0
	fmt.Sscanf(strings.TrimSpace(r.run("echo $OUTPOST_PORTS")), "%d", &port)
	for _, input := range []map[string]any{{}, {"port": "x"}, {"port": port, "url": "http://evil.example"}, {"port": port, "internet": "allow"}, {"port": port, "folder": "/"},
		{"port": fmt.Sprint(port)}, {"port": []int{port}}, {"port": float64(port) + 0.5}, {"port": nil}} {
		if text, ok := r.tool(keep.ShowPage, input); ok || !strings.Contains(text, "and nothing else") {
			t.Error(input, text)
		}
		if got := r.may("mcp__"+keep.Own+"__"+keep.ShowPage, input); got == "yes" {
			t.Error("allowed", input)
		}
	}
	if text, ok := r.tool(keep.ShowPage, map[string]any{"port": 5432}); ok || !strings.Contains(text, "isn't one of your ports") {
		t.Error(text)
	}
	if text, ok := r.tool(keep.ShowPage, map[string]any{"port": port}); ok || !strings.Contains(text, "nothing answers") {
		t.Error(text)
	}
	r.run(fmt.Sprintf("python3 -m http.server --bind 127.0.0.1 %d >/dev/null 2>&1 & sleep 1", port))
	if text, ok := r.tool(keep.ShowPage, map[string]any{"port": port}); ok || !strings.Contains(text, "can't be opened on this computer") {
		t.Error(text, r.logged())
	}
	if len(r.questions()) > 0 {
		t.Error("asked", r.questions())
	}
	r.host.mu.Lock()
	open := r.host.page
	r.host.mu.Unlock()
	if open == nil {
		t.Error("the menu doesn't know about the page")
	}
	r.stop()
	r.ends()
	if r.host.page != nil {
		t.Error("the menu still has the page")
	}
}

func TestNoToolForAPage(t *testing.T) {
	for name, change := range map[string]func(*try){
		"without a sandbox": func(r *try) { r.job.Sandbox = protocol.SandboxOff },
		"never":             func(r *try) { r.job.Settings.BrowserLocalhost = protocol.Never },
		"without a screen":  func(r *try) { r.runner.Screen = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := computer(t, name != "without a sandbox")
			r.job.Settings.BrowserLocalhost = settings.OwnPorts
			r.runner.Screen = func() []string { return nil }
			change(r)
			r.start()
			if strings.Contains(r.tools(), keep.ShowPage) || strings.Contains(r.starts()[0].Files["--append-system-prompt-file"], keep.ShowPage) {
				t.Error("it has the tool")
			}
			if text, ok := r.tool(keep.ShowPage, map[string]any{"port": 40000}); ok {
				t.Error(text)
			}
		})
	}
}
