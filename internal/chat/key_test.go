package chat

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
)

// outpost is what a chat needs from Outpost. What a Host has besides isn't called here.
type outpost struct {
	agents.Host
	address  func(key string) string
	mu       sync.Mutex
	keys     int
	log      []string
	back     chan struct{}
	notified chan struct{}
}

func newOutpost(address func(string) string) *outpost {
	return &outpost{address: address, back: make(chan struct{}), notified: make(chan struct{}, 1)}
}

func (o *outpost) NewKey(context.Context) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.keys++
	return o.address(fmt.Sprintf("SECRET%d", o.keys)), nil
}

func (o *outpost) Log(format string, values ...any) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.log = append(o.log, fmt.Sprintf(format, values...))
}

func (o *outpost) logged() string { o.mu.Lock(); defer o.mu.Unlock(); return strings.Join(o.log, "\n") }
func (o *outpost) news() int      { o.mu.Lock(); defer o.mu.Unlock(); return o.keys }

func (o *outpost) Reconnected() <-chan struct{} { o.mu.Lock(); defer o.mu.Unlock(); return o.back }
func (o *outpost) Notified() <-chan struct{}    { return o.notified }

func (o *outpost) reconnect() {
	o.mu.Lock()
	defer o.mu.Unlock()
	close(o.back)
	o.back = make(chan struct{})
}

// quickly is a chat that doesn't wait long for anything.
func quickly(host agents.Host, address string) *Chat {
	c := New(host, address, "1.2.3")
	c.pauses = []time.Duration{time.Millisecond, 5 * time.Millisecond}
	return c
}

// request is one that came to a server of a test.
type request struct {
	Method string                    `json:"method"`
	ID     jsontext.Value            `json:"id"`
	Params map[string]jsontext.Value `json:"params"`
}

func (r request) tool() (name string) { json.Unmarshal(r.Params["name"], &name); return name }

// answers is a CloudReady that lets everyone in, and does with each other request what the test says.
func answers(t *testing.T, does func(w http.ResponseWriter, r request)) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var is request
		if err := json.UnmarshalRead(r.Body, &is); err != nil {
			t.Error(err)
		}
		switch is.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "a-session")
			givesResult(w, is, map[string]any{})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		default:
			does(w, is)
		}
	}))
	t.Cleanup(func() { server.CloseClientConnections(); server.Close() })
	return server
}

func givesResult(w http.ResponseWriter, r request, result any) {
	w.Header().Set("Content-Type", "application/json")
	json.MarshalWrite(w, map[string]any{"jsonrpc": "2.0", "id": r.ID, "result": result})
}

func breaksOff(w http.ResponseWriter) {
	c, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		c.Close()
	}
}

// Whoever has the key reads and writes the chat of a person. It is in the address, and errors and redirects like to pass that on.
func TestTheKeyStaysHere(t *testing.T) {
	const key = "SECRETKEY"
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("the key went elsewhere: %s %s", r.URL, r.Header)
	}))
	defer elsewhere.Close()
	for name, does := range map[string]http.HandlerFunc{
		"moved for good": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusPermanentRedirect)
		},
		"moved": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
		},
		"broken off":  func(w http.ResponseWriter, _ *http.Request) { breaksOff(w) },
		"an error":    func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		"away":        func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
		"a page":      func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "<html>") },
		"half a word": func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"jsonrpc":"2.0","id":1,"resu`) },
		"another one's": func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, `{"jsonrpc":"2.0","id":99,"result":{}}`)
		},
		"no stream": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: nonsense\n\n: nothing\n\n")
		},
	} {
		server := httptest.NewServer(does)
		host := newOutpost(nil)
		_, err := quickly(host, server.URL+"/mcp/"+key).Hello(t.Context())
		server.Close()
		if err == nil || strings.Contains(err.Error()+host.logged(), key) {
			t.Errorf("%s: %v, %s", name, err, host.logged())
		}
	}
	for _, address := range []string{"http://127.0.0.1:1/mcp/" + key, "http://no.such.host.invalid/mcp/" + key, "http://127.0.0.1:1/mcp/" + key + "\x7f", "ftp://127.0.0.1/" + key} {
		if _, err := quickly(newOutpost(nil), address).Hello(t.Context()); err == nil || strings.Contains(err.Error(), key) {
			t.Errorf("%q: %v", address, err)
		}
	}
}

// A key connects once. One that never got to CloudReady still does.
func TestAKeyForOneConnection(t *testing.T) {
	there := fake.NewChat(t)
	host := newOutpost(there.Address)
	c := quickly(host, there.Address("SECRET"))
	there.Down(true)
	if _, err := c.Hello(t.Context()); !errors.Is(err, errAway) {
		t.Fatal(err)
	}
	there.Down(false)
	c.http.CloseIdleConnections()
	if hello, err := c.Hello(t.Context()); err != nil || hello.Instructions == "" || host.news() != 0 {
		t.Fatal(hello, err, host.news())
	}
	if _, err := c.Hello(t.Context()); err != nil || len(there.Clients) != 1 {
		t.Error("it connected again", err)
	}
	// CloudReady lost the connection: the request is made once more, with a new key
	there.Forget()
	c.http.CloseIdleConnections()
	if said, err := c.Ask(t.Context(), "tools/call", map[string]any{"name": "reply", "arguments": map[string]any{"text": "Hi"}}); err != nil || host.news() != 1 {
		t.Error(string(said), err, host.news())
	}
	if said := there.Said(); len(said) != 1 || said[0] != `reply {"text":"Hi"}` {
		t.Error(said)
	}
	if said := host.logged(); strings.Contains(said, "SECRET") {
		t.Error(said)
	}
}

// Many at once that find out about a lost connection make one new one.
func TestOneNewConnectionForAll(t *testing.T) {
	there := fake.NewChat(t)
	host := newOutpost(there.Address)
	c := quickly(host, there.Address("SECRET"))
	if _, err := c.Hello(t.Context()); err != nil {
		t.Fatal(err)
	}
	there.Forget()
	c.http.CloseIdleConnections()
	var all sync.WaitGroup
	for range 10 {
		all.Go(func() {
			if _, err := c.Ask(t.Context(), "tools/list", map[string]any{}); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if host.news() != 1 {
		t.Errorf("%d new keys", host.news())
	}
}

// When CloudReady lets the agent in with no key, or forgets each connection at once, that ends.
func TestCloudReadyDoesNotWantTheAgent(t *testing.T) {
	there := fake.NewChat(t)
	host := newOutpost(func(string) string { return there.URL + "/mcp/UNKNOWN" })
	c := quickly(host, there.URL+"/mcp/UNKNOWN")
	if _, err := c.Hello(t.Context()); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "This key was used.") || host.news() != 1 {
		t.Error(err, host.news())
	}
	if _, err := c.Listen(t.Context(), nil); !errors.Is(err, errRefused) {
		t.Error(err)
	}

	asked := 0
	server := answers(t, func(w http.ResponseWriter, _ request) { asked++; w.WriteHeader(http.StatusNotFound) })
	host = newOutpost(func(string) string { return server.URL })
	if _, err := quickly(host, server.URL).Ask(t.Context(), "tools/list", nil); !errors.Is(err, errLost) || asked != 2 || host.news() != 1 {
		t.Error(err, asked, host.news())
	}
}

// A connection that says nothing is given up, and one that only says that it is still there isn't.
func TestAQuietConnection(t *testing.T) {
	quiet := make(chan struct{})
	server := answers(t, func(w http.ResponseWriter, r request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if r.Method == "quiet" {
			w.(http.Flusher).Flush()
			<-quiet
			return
		}
		for range 10 {
			io.WriteString(w, ": keep-alive\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
		}
		fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\ndata: \"id\":%s,\"result\":\"late\"}\n\n", r.ID)
	})
	defer close(quiet)
	c := quickly(newOutpost(nil), server.URL)
	c.silent = 300 * time.Millisecond
	if said, err := c.Ask(t.Context(), "slow", nil); err != nil || string(said) != `"late"` {
		t.Error(string(said), err)
	}
	begun := time.Now()
	if said, err := c.Ask(t.Context(), "quiet", nil); err == nil || time.Since(begun) > 5*time.Second {
		t.Error(string(said), err, time.Since(begun))
	}
}
