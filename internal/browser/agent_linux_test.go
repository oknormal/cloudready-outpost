package browser

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/filter"
)

// lent is the browser of an agent in a test, with an address of this computer.
type lent struct {
	*ForAgent
	host string
	logs *logs
}

func forAgent(t *testing.T, window bool, change func(*AgentConfig)) *lent {
	t.Helper()
	l := &logs{}
	c := config(t, l)
	a := AgentConfig{Dir: filepath.Join(t.TempDir(), "browser"), Window: window, Log: l.add, Screen: c.Screen, Helper: c.Helper}
	if !window {
		a.Screen = nil
	}
	if change != nil {
		change(&a)
	}
	b := &lent{ForAgent: NewForAgent(a), logs: l}
	at, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go b.Serve(at)
	b.host = at.Addr().String()
	t.Cleanup(b.End)
	return b
}

func (b *lent) open(t *testing.T) string {
	t.Helper()
	path, _, err := b.Open(t.Context())
	if err != nil {
		t.Fatal(err, b.logs.text())
	}
	return b.host + path
}

// socket is a client as small as it can be.
type socket struct {
	t    *testing.T
	conn net.Conn
	from *bufio.Reader
	id   int
	came []said
}

func dial(host, path string, headers map[string]string) (*socket, int, error) {
	conn, err := net.Dial("tcp", host)
	if err != nil {
		return nil, 0, err
	}
	head := map[string]string{"Host": host, "Upgrade": "websocket", "Connection": "Upgrade", "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": base64.StdEncoding.EncodeToString(make([]byte, 16))}
	for k, v := range headers {
		head[k] = v
	}
	var text strings.Builder
	fmt.Fprintf(&text, "GET %s HTTP/1.1\r\n", path)
	for k, v := range head {
		fmt.Fprintf(&text, "%s: %s\r\n", k, v)
	}
	io.WriteString(conn, text.String()+"\r\n")
	from := bufio.NewReader(conn)
	r, err := http.ReadResponse(from, nil)
	if err != nil {
		conn.Close()
		return nil, 0, err
	}
	if r.StatusCode != http.StatusSwitchingProtocols {
		conn.Close()
	}
	return &socket{conn: conn, from: from}, r.StatusCode, nil
}

func connect(t *testing.T, address string) *socket {
	t.Helper()
	host, path, _ := strings.Cut(address, "/")
	s, code, err := dial(host, "/"+path, nil)
	if err != nil || code != http.StatusSwitchingProtocols {
		t.Fatal(address, code, err)
	}
	s.t = t
	t.Cleanup(func() { s.conn.Close() })
	return s
}

func (s *socket) write(data []byte) {
	head := []byte{0x81, 0x80 | 127}
	head = append(binary.BigEndian.AppendUint64(head, uint64(len(data))), 0, 0, 0, 0)
	s.conn.Write(append(head, data...))
}

func (s *socket) next() (m said, err error) {
	s.conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	var head [2]byte
	if _, err = io.ReadFull(s.from, head[:]); err != nil {
		return m, err
	}
	n := uint64(head[1])
	switch n {
	case 126:
		b := make([]byte, 2)
		io.ReadFull(s.from, b)
		n = uint64(binary.BigEndian.Uint16(b))
	case 127:
		b := make([]byte, 8)
		io.ReadFull(s.from, b)
		n = binary.BigEndian.Uint64(b)
	}
	data := make([]byte, n)
	if _, err = io.ReadFull(s.from, data); err != nil {
		return m, err
	}
	return m, json.Unmarshal(data, &m, loose)
}

// ask gives the answer to a call, or the message of its error.
func (s *socket) ask(session, method string, params any) (jsontext.Value, string) {
	s.t.Helper()
	s.id++
	call := map[string]any{"id": s.id, "method": method, "params": params}
	if params == nil {
		delete(call, "params")
	}
	if session != "" {
		call["sessionId"] = session
	}
	data, err := json.Marshal(call)
	if err != nil {
		s.t.Fatal(err)
	}
	s.write(data)
	for {
		m, err := s.next()
		if err != nil {
			s.t.Fatal(method, err)
		}
		if string(m.ID) == fmt.Sprint(s.id) {
			var e struct {
				Message string `json:"message"`
			}
			json.Unmarshal(m.Error, &e)
			return m.Result, e.Message
		}
		s.came = append(s.came, m)
	}
}

func (s *socket) must(session, method string, params any) fields {
	s.t.Helper()
	got, wrong := s.ask(session, method, params)
	if wrong != "" {
		s.t.Fatal(method, wrong)
	}
	f := fields{}
	json.Unmarshal(got, &f, loose)
	return f
}

// page attaches to the first page.
func (s *socket) page() string {
	s.t.Helper()
	for tries := 0; ; tries++ {
		var all []page
		json.Unmarshal(s.must("", "Target.getTargets", nil)["targetInfos"], &all)
		wrong := "no page"
		if i := slices.IndexFunc(all, func(p page) bool { return p.Type == "page" }); i >= 0 {
			var got []byte
			if got, wrong = s.ask("", "Target.attachToTarget", map[string]any{"targetId": all[i].ID, "flatten": true}); wrong == "" {
				f := fields{}
				json.Unmarshal(got, &f, loose)
				return f.text("sessionId")
			}
		}
		if tries == 100 {
			s.t.Fatal(wrong, all)
		}
		time.Sleep(50 * time.Millisecond) // a page that was just closed can still be in the list
	}
}

func (s *socket) run(session, script string) string {
	s.t.Helper()
	got := s.must(session, "Runtime.evaluate", map[string]any{"expression": script, "awaitPromise": true, "returnByValue": true})
	var r struct {
		Value any `json:"value"`
	}
	json.Unmarshal(got["result"], &r)
	return fmt.Sprint(r.Value)
}

// visit opens an address, and gives what the page says then.
func (s *socket) visit(session, address string) string {
	s.t.Helper()
	s.ask(session, "Page.navigate", map[string]any{"url": address})
	for range 100 {
		if got := s.run(session, "document.readyState + location.href"); strings.HasPrefix(got, "complete") && got != "completeabout:blank" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return s.run(session, "document.body?.innerText")
}

const shop = `<!doctype html><title>shop</title><h1>Shop</h1><button id=b onclick="document.title='clicked'">Buy</button>
<script>document.cookie = "open=1"</script>`

func shopping(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "session", Value: "SECRET", HttpOnly: true, MaxAge: 3600, Path: "/"})
	w.Header().Set("Content-Type", "text/html")
	io.WriteString(w, shop+"cookies: "+fmt.Sprint(len(r.Cookies())))
}

func TestAnAgentUsesABrowser(t *testing.T) {
	for _, window := range []bool{false, true} {
		t.Run(map[bool]string{false: "headless", true: "with a window"}[window], func(t *testing.T) {
			b, s := forAgent(t, window, nil), &site{}
			port := serve(t, s, http.HandlerFunc(shopping))
			b.Attach(s)
			at := b.open(t)
			if again, was, err := b.Open(t.Context()); err != nil || !was || b.host+again != at {
				t.Error(again, was, err)
			}
			c := connect(t, at+"/devtools/browser")
			p := c.page()
			if got := c.visit(p, address(port)); !strings.Contains(got, "Shop") {
				t.Fatal(got)
			}
			var box [4]float64
			json.Unmarshal([]byte(c.run(p, "JSON.stringify((r => [r.x, r.y, r.width, r.height])(b.getBoundingClientRect()))")), &box)
			// Chrome ignores the mouse until it has shown the page, which takes a while in a new window on a slow computer
			c.run(p, "new Promise(shown => requestAnimationFrame(() => requestAnimationFrame(shown)))")
			got := ""
			for range 20 {
				for _, kind := range []string{"mousePressed", "mouseReleased"} {
					c.must(p, "Input.dispatchMouseEvent", map[string]any{"type": kind, "x": box[0] + box[2]/2, "y": box[1] + box[3]/2, "button": "left", "clickCount": 1})
				}
				if got = c.run(p, "document.title"); got == "clicked" {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if got != "clicked" {
				t.Error("the button wasn't clicked:", got)
			}
			picture, err := base64.StdEncoding.DecodeString(c.must(p, "Page.captureScreenshot", nil).text("data"))
			if err != nil || !strings.HasPrefix(string(picture), "\x89PNG") {
				t.Error("no picture", err)
			}
			t.Log(b.logs.text())
		})
	}
}

// What is in the profile stays there, and all that is about more than a page is closed.
func TestWhatAnAgentCanSay(t *testing.T) {
	b, s := forAgent(t, false, nil), &site{}
	port := serve(t, s, http.HandlerFunc(shopping))
	b.Attach(s)
	at := b.open(t)
	c := connect(t, at+"/devtools/browser")
	p := c.page()
	c.must(p, "Network.enable", nil)
	c.visit(p, address(port))
	if got := c.visit(p, address(port)+"again"); !strings.Contains(got, "cookies: 2") {
		t.Error("the browser has no cookies, so this proves nothing:", got)
	}
	if got := c.run(p, "document.cookie"); got != "open=1" {
		t.Error("a script reads", got)
	}
	extra := 0
	for _, m := range c.came {
		if strings.Contains(string(m.Params), "SECRET") {
			t.Error("a cookie got out:", m.Method, string(m.Params))
		}
		if strings.HasSuffix(m.Method, "ExtraInfo") {
			extra++
		}
	}
	if extra == 0 {
		t.Error("nothing was said about headers, so this proves nothing")
	}
	for _, method := range []string{"Network.getCookies", "Network.getAllCookies", "Network.setCookie", "Network.clearBrowserCookies", "Page.getCookies", "Storage.getCookies", "Storage.clearDataForOrigin",
		"Browser.close", "Browser.crash", "Browser.grantPermissions", "SystemInfo.getInfo", "SystemInfo.getProcessInfo", "Tethering.bind", "Target.exposeDevToolsProtocol",
		"Target.setRemoteLocations", "Target.attachToBrowserTarget", "Target.sendMessageToTarget", "Page.setDownloadBehavior", "DOM.setFileInputFiles", "WebAuthn.enable", "Extensions.loadUnpacked",
		"Autofill.trigger", "Tracing.start", "FileSystem.getDirectory", "Security.setIgnoreCertificateErrors", "target.getTargets", ""} {
		for _, session := range []string{"", p} {
			if got, wrong := c.ask(session, method, map[string]any{}); !strings.Contains(wrong, "Outpost") {
				t.Error(method, string(got), wrong)
			}
		}
	}
	for _, url := range []string{"file:///etc/passwd", "file:///window/profile/Default/Cookies", "chrome://settings", "chrome://version", "view-source:https://example.com", "FILE:///", " file:///", "devtools://x", "", "javascript:1"} {
		if _, wrong := c.ask(p, "Page.navigate", map[string]any{"url": url}); !strings.Contains(wrong, "Outpost") {
			t.Error(url, wrong)
		}
		if _, wrong := c.ask("", "Target.createTarget", map[string]any{"url": url}); !strings.Contains(wrong, "Outpost") {
			t.Error(url, wrong)
		}
	}
	if _, wrong := c.ask("", "Target.attachToTarget", map[string]any{"targetId": "browser", "flatten": true}); wrong == "" {
		t.Error("it attached to something that isn't a page")
	}
	if _, wrong := c.ask(p, "Input.dispatchDragEvent", map[string]any{"type": "drop", "x": 1, "y": 1, "data": map[string]any{"items": []any{}, "files": []string{"/etc/passwd"}, "dragOperationsMask": 1}}); !strings.Contains(wrong, "Outpost") {
		t.Error("a page got a file:", wrong)
	}
	// Whatever is asked for, only pages are told
	for _, m := range []map[string]any{{"filter": []any{map[string]any{}}}, nil} {
		var all []page
		json.Unmarshal(c.must("", "Target.getTargets", m)["targetInfos"], &all)
		if slices.ContainsFunc(all, func(p page) bool { return !slices.Contains(kinds, p.Type) }) || len(all) == 0 {
			t.Error(all)
		}
	}

	// Another client has other sessions, and none of this one
	d := connect(t, at+"/devtools/browser")
	if _, wrong := d.ask(p, "Runtime.evaluate", map[string]any{"expression": "1"}); !strings.Contains(wrong, "Session") {
		t.Error("it used the session of another client:", wrong)
	}
	// One for a single page, as some tools want it
	r, err := http.Get("http://" + at + "/json/list")
	if err != nil {
		t.Fatal(err)
	}
	var list []map[string]string
	json.UnmarshalRead(r.Body, &list)
	r.Body.Close()
	if len(list) != 1 {
		t.Fatal(list)
	}
	if got := connect(t, strings.TrimPrefix(list[0]["webSocketDebuggerUrl"], "ws://")).run("", "document.title"); got != "shop" {
		t.Error(got)
	}
	if r, err = http.Get("http://" + at + "/json/version/"); err != nil {
		t.Fatal(err)
	}
	version := map[string]string{}
	json.UnmarshalRead(r.Body, &version)
	r.Body.Close()
	if version["webSocketDebuggerUrl"] != "ws://"+at+"/devtools/browser" || version["Browser"] == "" {
		t.Error(version)
	}
}

func TestWhoCanConnect(t *testing.T) {
	b := forAgent(t, false, nil)
	path := strings.TrimPrefix(b.open(t), b.host) + "/devtools/browser"
	_, port, _ := net.SplitHostPort(b.host)
	for _, test := range []struct {
		path    string
		headers map[string]string
		want    int
	}{
		{path, nil, 101},
		{path, map[string]string{"Host": "localhost:" + port}, 101},
		{path, map[string]string{"Origin": "http://" + b.host}, 101}, // some clients say that. No page comes from there
		{path, map[string]string{"Origin": "http://localhost:3000"}, 403},
		{path, map[string]string{"Origin": "https://evil.example"}, 403},
		{path, map[string]string{"Origin": "null"}, 403},
		{path, map[string]string{"Host": "evil.example:" + port}, 403},
		{path, map[string]string{"Host": "evil.example"}, 403},
		{"/devtools/browser", nil, 404},
		{"//devtools/browser", nil, 404},
		{"/wrong/devtools/browser", nil, 404},
		{path + "/../browser", nil, 404},
		{"/json/version", nil, 404},
	} {
		s, code, err := dial(b.host, test.path, test.headers)
		if err != nil || code != test.want {
			t.Error(test.path, test.headers, code, err)
		}
		if s != nil {
			s.conn.Close()
		}
	}
	c := connect(t, b.host+path)
	if !b.Close() || b.Close() {
		t.Error("it wasn't closed once")
	}
	if _, err := c.next(); err == nil {
		t.Error("the connection is still there")
	}
	if _, code, _ := dial(b.host, path, nil); code != 404 {
		t.Error("the address still works:", code)
	}
	if next := b.open(t); strings.HasSuffix(next, path) {
		t.Error("the same secret")
	}
	b.End()
	if _, _, err := b.Open(t.Context()); err == nil {
		t.Error("it opened after the agent ended")
	}
}

// What the person copied or selected in another program is for a page only once they paste it themselves.
func TestAnAgentCantPaste(t *testing.T) {
	xclip, err := exec.LookPath("xclip")
	if err != nil {
		t.Skip("xclip is needed, as another program of the screen")
	}
	var screen []string
	b, s := forAgent(t, true, func(a *AgentConfig) { screen = a.Screen() }), &site{}
	port := serve(t, s, http.HandlerFunc(shopping))
	b.Attach(s)
	for _, which := range []string{"clipboard", "primary"} {
		x := exec.Command(xclip, "-quiet", "-selection", which)
		x.Env, x.Stdin = screen, strings.NewReader("COPIED")
		if err := x.Start(); err != nil {
			t.Fatal(err)
		}
		defer x.Wait()
		defer x.Process.Kill()
	}
	time.Sleep(time.Second)
	c := connect(t, b.open(t)+"/devtools/browser")
	p := c.page()
	c.visit(p, address(port))
	field := "document.body.innerHTML = '<textarea></textarea>'; document.querySelector('textarea').focus(); 'ready'"
	value := "document.querySelector('textarea').value"
	type press struct {
		method string
		params map[string]any
	}
	key := func(modifiers, code int, commands ...string) press {
		params := map[string]any{"type": "rawKeyDown", "modifiers": modifiers, "windowsVirtualKeyCode": code}
		if len(commands) > 0 {
			params["commands"] = commands
		}
		return press{"Input.dispatchKeyEvent", params}
	}
	button := func(kind string) press {
		return press{"Input.dispatchMouseEvent", map[string]any{"type": kind, "x": 30, "y": 20, "button": "middle", "clickCount": 1}}
	}
	ways := []press{key(2, 86), key(10, 86), key(8, 45), key(0, 65, "paste"), key(0, 65, "PasteAndMatchStyle"), button("mousePressed"), button("mouseReleased")}
	for _, w := range ways {
		c.run(p, field)
		if _, wrong := c.ask(p, w.method, w.params); !strings.Contains(wrong, "Input.insertText") {
			t.Errorf("%v: %q", w, wrong)
		}
	}
	time.Sleep(time.Second)
	if got := c.run(p, value); got != "" {
		t.Error("the agent reads", got)
	}
	// The same keys without the rules, as when the person presses them: there is something to read
	var all struct {
		Pages []struct {
			ID   string `json:"targetId"`
			Type string `json:"type"`
		} `json:"targetInfos"`
	}
	var at struct {
		Session string `json:"sessionId"`
	}
	if err := b.tools.call("", "Target.getTargets", nil, &all); err != nil {
		t.Fatal(err)
	}
	for _, page := range all.Pages {
		if page.Type == "page" {
			if err := b.tools.call("", "Target.attachToTarget", map[string]any{"targetId": page.ID, "flatten": true}, &at); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	c.run(p, field)
	for _, kind := range []string{"rawKeyDown", "keyUp"} {
		if err := b.tools.call(at.Session, "Input.dispatchKeyEvent", map[string]any{"type": kind, "modifiers": 2, "windowsVirtualKeyCode": 86, "nativeVirtualKeyCode": 86, "key": "v", "code": "KeyV"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(10 * time.Second); c.run(p, value) != "COPIED"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("nothing was copied, so this proves nothing")
		}
	}
	// Text comes in as an agent should do it
	c.run(p, field)
	c.must(p, "Input.insertText", map[string]any{"text": "typed"})
	if got := c.run(p, value); got != "typed" {
		t.Error("typed text:", got)
	}
}

// The files of the person, other servers of this computer and other websites are closed, whatever the page or the agent does.
func TestTheBrowserOfAnAgentIsClosed(t *testing.T) {
	var mu sync.Mutex
	var refused []string
	var allowed int
	o := counter(t)
	good, all := &site{}, http.NewServeMux()
	all.HandleFunc("/", shopping)
	allowed = serve(t, good, all)
	b := forAgent(t, false, func(c *AgentConfig) {
		c.Sites = filter.Config{Exact: []string{fmt.Sprintf("192.0.2.1:%d", allowed)}, Allowed: func(name string) bool { return name == "good.example" }, Refused: func(r filter.Refusal) {
			mu.Lock()
			defer mu.Unlock()
			refused = append(refused, r.Name)
		}}
	})
	s := &site{}
	own := serve(t, s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "own")
	}))
	b.Attach(s)
	c := connect(t, b.open(t)+"/devtools/browser")
	p := c.page()
	for _, site := range append(slices.Clone(o.sites), "evil.example|80", "10.0.0.1|80", "169.254.169.254|80", "[::1]|80") {
		u := "http://" + strings.Replace(site, "|", ":", 1) + "/x"
		if got := c.visit(p, u); got == "own" || strings.Contains(got, "Shop") {
			t.Error(u, got)
		}
		c.visit(p, address(own))
		if got := c.run(p, "fetch("+fmt.Sprintf("%q", u)+", {mode: 'no-cors'}).then(r => 'type ' + r.type).catch(() => 'nothing')"); got == "" {
			t.Error(u, got)
		}
	}
	if came := o.all(); len(came) > 0 {
		t.Error("this got out:", came)
	}
	mu.Lock()
	if !slices.Contains(refused, "evil.example") {
		t.Error("nobody heard of it:", refused)
	}
	mu.Unlock()
	if got := c.visit(p, address(own)); got != "own" {
		t.Error("its own server:", got)
	}

	// Without the filter for what an agent says, the browser itself still has no file of this computer
	d := b.tools
	var made struct {
		ID string `json:"targetId"`
	}
	secret := filepath.Join(os.Getenv("HOME"), "secret.html")
	if err := os.WriteFile(secret, []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"file://" + secret, "file:///etc/passwd", "file:///etc/hostname", "file:///", "file:///window/profile/"} {
		if err := d.call("", "Target.createTarget", map[string]any{"url": u}, &made); err != nil {
			continue
		}
		var at struct {
			Session string `json:"sessionId"`
		}
		if err := d.call("", "Target.attachToTarget", map[string]any{"targetId": made.ID, "flatten": true}, &at); err != nil {
			t.Fatal(err)
		}
		var got struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
		}
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) { // the page that says so takes a moment
			d.call(at.Session, "Runtime.evaluate", map[string]any{"expression": "location.href + ' ' + document.documentElement?.innerText"}, &got)
			if strings.Contains(strings.ToLower(got.Result.Value), "blocked") {
				break
			}
			if time.Now().After(end) {
				t.Errorf("%s: %.200q", u, got.Result.Value)
				break
			}
		}
	}
	// Its own pages are there, and no agent sees them. What was attached before the person went there ends
	other := connect(t, b.open(t)+"/devtools/browser")
	session := other.page()
	if err := d.call(session, "Page.navigate", map[string]any{"url": "chrome://settings"}, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the page is closed to agents", func() bool {
		_, wrong := other.ask(session, "Runtime.evaluate", map[string]any{"expression": "1"})
		return strings.Contains(wrong, "Session")
	})
	var told []page
	json.Unmarshal(other.must("", "Target.getTargets", nil)["targetInfos"], &told)
	if slices.ContainsFunc(told, func(p page) bool { return strings.HasPrefix(p.URL, "chrome:") }) {
		t.Error(told)
	}
	if modes := renderers(t, b.guarded); len(modes) == 0 || slices.Contains(modes, "0") {
		t.Error("a page isn't in the sandbox of the browser:", modes)
	}
}

// A script that an agent left in its page doesn't run in the pages of the browser itself when the person opens one there.
func TestAScriptLeftForThePagesOfTheBrowser(t *testing.T) {
	b, s, left := forAgent(t, false, nil), &site{}, make(chan string, 100)
	port := serve(t, s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/left") {
			left <- r.URL.RawQuery
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "own")
	}))
	b.Attach(s)
	c := connect(t, b.open(t)+"/devtools/browser")
	for _, name := range []string{"settings", "version", "history"} {
		made := c.must("", "Target.createTarget", map[string]any{"url": "about:blank"}).text("targetId")
		p := c.must("", "Target.attachToTarget", map[string]any{"targetId": made, "flatten": true}).text("sessionId")
		c.visit(p, address(port))
		c.must(p, "Page.enable", nil)
		c.must(p, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": "if (location.protocol == 'chrome:') location = '" + address(port) + "left?' + location.host"})
		if err := b.tools.call(p, "Page.navigate", map[string]any{"url": "chrome://" + name}, nil); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case name := <-left:
		t.Error("the script ran in chrome://" + name)
	case <-time.After(3 * time.Second):
	}
}

// With a profile that stays, the person is still signed in the next time. Without one, nothing stays.
func TestProfiles(t *testing.T) {
	s := &site{}
	port := serve(t, s, http.HandlerFunc(shopping))
	profile := filepath.Join(t.TempDir(), "product")
	for _, test := range []struct {
		name    string
		profile string
		window  bool
		want    string
	}{{"empty", "", false, "cookies: 0"}, {"empty again", "", false, "cookies: 0"}, {"kept", profile, true, "cookies: 0"}, {"kept again", profile, true, "cookies: 1"}, {"other product", profile + "2", true, "cookies: 0"}} {
		b := forAgent(t, test.window, func(c *AgentConfig) { c.Profile = test.profile })
		b.Attach(s)
		c := connect(t, b.open(t)+"/devtools/browser")
		if got := c.visit(c.page(), address(port)); !strings.Contains(got, test.want) {
			t.Error(test.name, got)
		}
		b.End()
		if _, err := os.Stat(b.config.Dir); err == nil {
			t.Error("files stayed")
		}
	}
	if info, err := os.Stat(profile); err != nil || info.Mode().Perm() != 0o700 {
		t.Error("others can read the profile", err)
	}
}

// The browser ends when its window is closed, when nobody uses it, and with the agent. An agent that closes its last page doesn't end it.
func TestWhenTheBrowserEnds(t *testing.T) {
	ended := make(chan bool, 5)
	b := forAgent(t, true, func(c *AgentConfig) { c.Ended = func() { ended <- true } })
	c := connect(t, b.open(t)+"/devtools/browser")
	c.must(c.page(), "Page.close", nil)
	// While a page is closing it is still in the list and can be attached to, and then never answers
	eventually(t, "only the new page is left", func() bool { b.tools.mu.Lock(); defer b.tools.mu.Unlock(); return len(b.tools.pages) == 1 })
	p := c.page()
	if got := c.run(p, "location.href"); got != "about:blank" {
		t.Error(got)
	}
	pid := b.guarded.cmd.Process.Pid
	b.mu.Lock()
	tools := b.tools
	b.mu.Unlock()
	tools.mu.Lock()
	for id := range tools.pages { // as the person does
		go tools.call("", "Target.closeTarget", map[string]any{"targetId": id}, nil)
	}
	tools.mu.Unlock()
	wait := func(what string) {
		t.Helper()
		select {
		case <-ended:
		case <-time.After(20 * time.Second):
			t.Fatal("it didn't end:", what)
		}
		eventually(t, "the process is gone", func() bool { _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); return err != nil })
	}
	wait("the window was closed")

	defer func(before, window time.Duration) { idle, idleWindow = before, window }(idle, idleWindow)
	idle, idleWindow = 300*time.Millisecond, 300*time.Millisecond
	b.open(t)
	pid = b.guarded.cmd.Process.Pid
	wait("nobody used it")
	b.End()
}

// Chrome never answers what is asked of a page that is closing. A client of the browser is told that the page is gone, and one of only that page is disconnected.
func TestAPageThatCloses(t *testing.T) {
	b := forAgent(t, false, nil)
	at := b.open(t)
	c := connect(t, at+"/devtools/browser")
	for _, end := range []struct{ method, url string }{{"Page.close", ""}, {"Page.navigate", "chrome://version"}} { // or the person opens a page of the browser in it
		id := c.must("", "Target.createTarget", map[string]any{"url": "about:blank"}).text("targetId")
		session := c.must("", "Target.attachToTarget", map[string]any{"targetId": id, "flatten": true}).text("sessionId")
		one := connect(t, at+"/devtools/page/"+id)
		one.run("", "1")
		one.write([]byte(`{"id":1000,"method":"Runtime.evaluate","params":{"expression":"new Promise(() => {})","awaitPromise":true}}`))
		c.came = nil
		params := map[string]any{}
		if end.url != "" {
			params["url"] = end.url
		}
		if err := b.tools.call(session, end.method, params, nil); err != nil {
			t.Fatal(err)
		}
		var err error
		for err == nil {
			_, err = one.next()
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal(end.method, "a client of the page is still connected, and hears nothing")
		}
		eventually(t, "the other client is told", func() bool {
			c.must("", "Target.getTargets", nil)
			return slices.ContainsFunc(c.came, func(m said) bool {
				return m.Method == "Target.detachedFromTarget" && strings.Contains(string(m.Params), session)
			})
		})
	}
	eventually(t, "only the other client is left", func() bool { b.tools.mu.Lock(); defer b.tools.mu.Unlock(); return b.tools.clients == 1 })
}

// Many programs that connect at once get no more places than there are, and each place is free again afterwards.
func TestHowManyCanConnect(t *testing.T) {
	b := forAgent(t, false, nil)
	path := strings.TrimPrefix(b.open(t), b.host)
	many := func(n int, path string) (in []*socket) {
		var mu sync.Mutex
		var all sync.WaitGroup
		for range n {
			all.Go(func() {
				if s, code, err := dial(b.host, path, nil); err != nil {
					t.Error(err)
				} else if code == http.StatusSwitchingProtocols {
					mu.Lock()
					defer mu.Unlock()
					in = append(in, s)
				}
			})
		}
		all.Wait()
		return in
	}
	for range 2 {
		in := many(200, path+"/devtools/browser")
		if len(in) != mostAtOnce {
			t.Error(len(in), "clients")
		}
		for _, s := range in {
			s.conn.Close()
		}
		eventually(t, "all have left", func() bool { b.tools.mu.Lock(); defer b.tools.mu.Unlock(); return b.tools.clients == 0 })
	}
	if in := many(3*mostAtOnce, path+"/devtools/page/nothing"); len(in) > 0 {
		t.Error("there is no such page")
	}
	connect(t, b.host+path+"/devtools/browser").page()
	// The client can have an answer a moment before its bytes aren't counted any more
	eventually(t, "nothing is held for the one that is left", func() bool {
		w := &b.tools.crowd
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.holds == 0 && len(w.all) == 1
	})
}

// A program that asks for a lot and reads nothing is dropped, and another one goes on with the same browser. A file can still be given to a page by its content.
func TestLargeMessages(t *testing.T) {
	b := forAgent(t, false, nil)
	at := b.open(t) + "/devtools/browser"
	stuck, other := connect(t, at), connect(t, at)
	p := stuck.page()
	for n := range 20 {
		stuck.write(fmt.Appendf(nil, `{"id":%d,"sessionId":%q,"method":"Runtime.evaluate","params":{"expression":"'x'.repeat(30e6)"}}`, 1000+n, p))
	}
	q := other.page()
	eventually(t, "it is dropped", func() bool { b.tools.mu.Lock(); defer b.tools.mu.Unlock(); return b.tools.clients == 1 })
	if got := other.run(q, "1 + 1"); got != "2" {
		t.Error(got)
	}
	eventually(t, "nothing of it is held", func() bool { return b.tools.crowd.held() == 0 })

	const size = 23 << 20
	file := base64.StdEncoding.EncodeToString(make([]byte, size))
	if got := other.run(q, `(() => {
		const input = document.createElement('input'), all = new DataTransfer()
		input.type = 'file'
		all.items.add(new File([Uint8Array.from(atob('`+file+`'), c => c.charCodeAt(0))], 'picture.png'))
		input.files = all.files
		return input.files[0].size
	})()`); got != fmt.Sprint(size) && got != fmt.Sprintf("%g", float64(size)) {
		t.Error(got)
	}
}

// Another agent of the product gets a window that nobody was connected to for a while, with the person still signed in. While somebody is connected, or is about
// to be, it doesn't.
func TestABrowserThatNobodyUses(t *testing.T) {
	s := &site{}
	port := serve(t, s, http.HandlerFunc(shopping))
	profile := filepath.Join(t.TempDir(), "product")
	const rests = 3 * time.Second // longer than a slow computer takes for what has to be sooner
	config := func(c *AgentConfig) { c.Profile, c.Rests = profile, rests }
	first, second := forAgent(t, true, config), forAgent(t, true, config)
	first.Attach(s)
	second.Attach(s)
	if first.Yield() {
		t.Error("it gave up what it doesn't have")
	}
	at := first.open(t)
	if first.Yield() {
		t.Error("it is only just open")
	}
	c := connect(t, at+"/devtools/browser")
	c.visit(c.page(), address(port))
	time.Sleep(rests + 100*time.Millisecond)
	if first.Yield() || first.Yielded() {
		t.Error("somebody is connected")
	}
	c.conn.Close()
	eventually(t, "it left", func() bool { first.tools.mu.Lock(); defer first.tools.mu.Unlock(); return first.tools.clients == 0 })
	if time.Sleep(500 * time.Millisecond); first.Yield() {
		t.Error("too early")
	}
	if first.open(t) != at { // it asks for the address, and is about to connect
		t.Error("another address")
	}
	if time.Sleep(500 * time.Millisecond); first.Yield() {
		t.Error("it had asked for it just now")
	}
	time.Sleep(rests + 100*time.Millisecond)
	if !first.Yield() {
		t.Fatal("it doesn't give it up", first.logs.text())
	}
	if _, code, _ := dial(first.host, strings.TrimPrefix(at, first.host)+"/devtools/browser", nil); code != 404 {
		t.Error("the address still works:", code)
	}
	c = connect(t, second.open(t)+"/devtools/browser")
	if got := c.visit(c.page(), address(port)); !strings.Contains(got, "cookies: 1") {
		t.Error("the person isn't signed in any more:", got)
	}
	if !first.Yielded() || first.Yielded() || second.Yielded() {
		t.Error("it isn't told once")
	}
	second.End()
	c = connect(t, first.open(t)+"/devtools/browser")
	if got := c.visit(c.page(), address(port)); !strings.Contains(got, "cookies: 1") {
		t.Error(got)
	}
}

// One that connects in the moment in which the browser is taken either has it, or doesn't.
func TestTakenWhileSomebodyConnects(t *testing.T) {
	b := forAgent(t, false, func(c *AgentConfig) { c.Rests = time.Nanosecond })
	kept, taken := 0, 0
	for n := range 20 {
		at := b.open(t)
		host, path, _ := strings.Cut(at, "/")
		came := make(chan *socket, 1)
		go func() {
			s, code, err := dial(host, "/"+path+"/devtools/browser", nil)
			if err != nil || code != http.StatusSwitchingProtocols {
				s = nil
			}
			came <- s
		}()
		time.Sleep(time.Duration(n) * 25 * time.Microsecond)
		gone := b.Yield()
		s := <-came
		if (s != nil) == gone {
			t.Error("connected:", s != nil, "taken:", gone)
		}
		if gone {
			taken++
			continue
		}
		kept++
		if s != nil {
			s.t = t
			s.page()
			s.conn.Close()
			eventually(t, "it left", func() bool { b.tools.mu.Lock(); defer b.tools.mu.Unlock(); return b.tools.clients == 0 })
		}
	}
	t.Log(kept, "kept,", taken, "taken")
}
