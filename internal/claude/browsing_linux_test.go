package claude

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/browser"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

var addressOf = regexp.MustCompile(`ws://127\.0\.0\.1:\d+/\w{20,}/devtools/browser`)

// A real browser for an agent, in a real sandbox. Only Claude Code is another one.
func TestAnAgentBrowses(t *testing.T) {
	if !fake.InWorld() {
		if p := sandbox.Problems(t.Context()); len(p) > 0 {
			leaveOut(t, fmt.Sprint(p))
		}
		if !fake.Possible() {
			fake.LeaveOut(t, "bwrap or unshare doesn't work here")
		}
		dir := filepath.Dir(pretend)
		if fake.World([]string{dir, filepath.Dir(self)}, map[string]string{"OUTPOST_TEST_BUILT": dir, "OUTPOST_TEST_SELF": self}, "-test.run=^TestAnAgentBrowses$", "-test.timeout=5m", "-test.v="+fmt.Sprint(testing.Verbose())) != 0 {
			t.Error("it failed in the world of the tests")
		}
		return
	}
	script, err := os.ReadFile("testdata/drive.py")
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1); fmt.Fprint(w, "ANOTHER SERVER") }))
	defer other.Close()
	for _, test := range []struct {
		name      string
		boxed     bool
		preferred protocol.Permission
		internet  protocol.Permission
		by        string
		window    bool
	}{
		{"headless, no internet", true, settings.Headless, protocol.Never, "", false},
		{"headless, a list", true, settings.Headless, protocol.Listed, "", false},
		{"a window", true, settings.Debugger, protocol.Allow, "", true},
		{"a window, for someone else", true, settings.Debugger, protocol.Never, "Nora Lindqvist", false},
		{"headless, without the sandbox", false, settings.Headless, protocol.Never, "", false},
		{"a window, without the sandbox", false, settings.Debugger, protocol.Never, "", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := computer(t, test.boxed)
			screen := fake.Screen(t)
			if lacks := browser.LacksForAgents(true, func() []string { return screen }); lacks != "" {
				fake.LeaveOut(t, lacks)
			}
			r.runner.Screen = func() []string { return screen }
			r.job.Settings.Browser = settings.Browser{Use: protocol.Allow, Preferred: test.preferred}
			r.job.Settings.Permissions.Internet, r.job.By = test.internet, test.by
			r.job.Browser = protocol.ForBrowser{Mode: protocol.BrowserWrite, Instructions: "Always use the English pages."}
			r.start()
			r.write("dev/shop/drive.py", string(script))
			if tools := r.tools(); !strings.Contains(tools, `"browser"`) || !strings.Contains(tools, `"close_browser"`) {
				t.Fatal("it has no tool", tools)
			}
			if text, ok := r.tool("browser", map[string]any{"url": "https://example.com"}); ok {
				t.Error(text)
			}

			// Another agent of the product has it
			which := "prod_shop\n" + test.by
			second := &keep.Holder{Name: "Christmas sale", Yield: func() bool { return false }}
			if err := r.runner.Browsers.Take(which, second); err != nil {
				t.Fatal(err)
			}
			if text, ok := r.tool("browser", nil); ok || !strings.Contains(text, `of the chat "Christmas sale", has the browser now`) {
				t.Error(text)
			}
			r.runner.Browsers.Free(which, second)

			text, ok := r.tool("browser", nil)
			address := addressOf.FindString(text)
			if !ok || address == "" {
				t.Fatal(text, r.logged())
			}
			if strings.Contains(address, fmt.Sprintf(":%d/", sandbox.BrowserPort)) != test.boxed {
				t.Error(address)
			}
			if err := r.runner.Browsers.Take(which, second); err == nil {
				t.Error("two agents have the browser")
			}
			drive := func(page string, script ...string) string {
				all := []string{"python3", "drive.py", address, "'" + page + "'"}
				for _, s := range script {
					all = append(all, `"`+s+`"`)
				}
				return r.run(strings.Join(all, " "))
			}
			// A page of its own server, where it has one
			if test.boxed {
				port := 0
				fmt.Sscanf(strings.TrimSpace(r.run("echo $OUTPOST_PORTS")), "%d", &port)
				r.run(fmt.Sprintf("echo '<title>x</title>hello<button>b</button>' > index.html; python3 -m http.server --bind 127.0.0.1 %d >server.log 2>&1 & sleep 1", port))
				if out := drive(fmt.Sprintf("http://localhost:%d/", port), "document.querySelector('button').onclick = () => document.title = 'clicked'; document.querySelector('button').click(); document.title"); !strings.Contains(out, "text: hello") ||
					!strings.Contains(out, "script: clicked") || !strings.Contains(out, "PNG") {
					t.Error(out)
				}
			} else if out := drive("data:text/html,hello"); !strings.Contains(out, "text: hello") || !strings.Contains(out, "PNG") {
				t.Error(out)
			}
			// Nothing else of this computer
			for _, page := range []string{other.URL, strings.Replace(other.URL, "127.0.0.1", "localhost", 1), "http://192.0.2.1/", "http://169.254.169.254/"} {
				if out := drive(page); strings.Contains(out, "ANOTHER") || strings.Contains(out, "not connected") {
					t.Error(page, out)
				}
			}
			if hits.Load() > 0 {
				t.Error("it reached another server of this computer")
			}
			if out := drive("file:///etc/passwd"); !strings.Contains(out, "refused: Outpost") {
				t.Error(out)
			}
			if test.boxed {
				for _, command := range []string{"ls " + r.runner.Store.Browser(), "pgrep chrome", "curl -sS -f -m 2 http://127.0.0.1:48125/json/version", "curl -sS -f -m 2 http://127.0.0.1:48125/", "curl -sS -f -m 2 http://127.0.0.1:48124/"} {
					if out := r.run(command); !strings.Contains(out, "FAILED") {
						t.Errorf("%s: %s", command, out)
					}
				}
			}
			list := r.windows()
			if len(list) != 1 {
				t.Fatal(len(list), "browsers")
			}
			kept, _ := filepath.Glob(r.runner.Store.Browser() + "/*/Default")
			if (len(kept) == 1) != test.window {
				t.Error("profiles that stay:", kept)
			}

			// It gives the browser back, and gets another address after that
			if text, ok := r.tool("close_browser", nil); !ok || len(r.windows()) != 0 {
				t.Error(text, len(r.windows()))
			}
			if err := r.runner.Browsers.Take(which, second); err != nil {
				t.Error(err)
			}
			r.runner.Browsers.Free(which, second)
			if out := drive("data:text/html,x"); !strings.Contains(out, "not connected") {
				t.Error("the address still works:", out)
			}
			if text, ok := r.tool("browser", nil); !ok || addressOf.FindString(text) == address {
				t.Error(text)
			}

			// What was written in CloudReady is in what it was told, and nowhere else
			gets := r.starts()[0].Files["--append-system-prompt-file"]
			if !strings.Contains(gets, "\n> Always use the English pages.\n") || strings.Contains(r.logged(), "English pages") || strings.Contains(r.logged(), address) {
				t.Error(gets)
			}
			if test.by != "" { // who runs the computer takes it away
				r.change(func(s *settings.Settings) { s.Browser.Use = protocol.Never })
				r.eventually("the browser is taken away", func() bool { return len(r.windows()) == 0 })
				if text, ok := r.tool("browser", nil); ok {
					t.Error(text)
				}
			}
			r.stop()
			r.ends()
			if n := len(r.windows()); n != 0 {
				t.Error(n, "browsers stayed")
			}
			if err := r.runner.Browsers.Take(which, second); err != nil {
				t.Error("it still has the browser:", err)
			}
		})
	}

	// Two agents of one product. The first one waits for the person, who doesn't come
	t.Run("another agent asks for it", func(t *testing.T) {
		r := computer(t, true)
		screen := fake.Screen(t)
		const rests = 5 * time.Second // longer than a slow computer takes to open a browser
		r.runner.Screen, r.runner.Rests = func() []string { return screen }, rests
		r.job.Name, r.job.Settings.Browser, r.job.Browser = "Christmas sale", settings.Browser{Use: protocol.Allow, Preferred: settings.Debugger}, protocol.ForBrowser{Mode: protocol.BrowserWrite}
		r.start()
		if text, ok := r.tool("browser", nil); !ok {
			t.Fatal(text, r.logged())
		}
		r.runner.Rests = 0 // the second one keeps it, however long the rest takes
		job := r.job
		job.Name = "Labels"
		second := r.runner.NewBrowsing(job, r.host, t.TempDir())
		defer second.Browser.End()
		if _, _, err := second.Browser.Open(t.Context()); err == nil || !strings.Contains(err.Error(), `of the chat "Christmas sale", has the browser now`) {
			t.Error("it has it at once:", err)
		}
		time.Sleep(rests + 100*time.Millisecond)
		if _, _, err := second.Browser.Open(t.Context()); err != nil {
			t.Fatal(err, r.logged())
		}
		if n := len(r.windows()); n != 1 {
			t.Error(n, "browsers")
		}
		const told = "Your earlier browser was closed: nothing was connected to it for 30 minutes, and another agent of this product needed it."
		if text, ok := r.tool("browser", nil); ok || !strings.Contains(text, told) || !strings.Contains(text, `of the chat "Labels", has the browser now`) {
			t.Error(text)
		}
		second.Browser.Close()
		if text, ok := r.tool("browser", nil); !ok || strings.Contains(text, told) || !addressOf.MatchString(text) {
			t.Error(text)
		}
		r.stop()
		r.ends()
	})
}
