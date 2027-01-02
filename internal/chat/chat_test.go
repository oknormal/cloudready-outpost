package chat

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
)

// cloud is a CloudReady without a network, so that the clock of a test can be one that nobody waits for. It answers each call of a tool with a status,
// and what comes after that is the result. With 0 the connection breaks. Without a tool it is another request, such as the first one.
type cloud func(tool string) (status int, result string)

func (c cloud) RoundTrip(r *http.Request) (*http.Response, error) {
	var m struct {
		ID     int `json:"id"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if err := json.UnmarshalRead(r.Body, &m); err != nil {
		return nil, err
	}
	status, result := c(m.Params.Name)
	if status == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	return &http.Response{StatusCode: status, Status: fmt.Sprint(status), Header: http.Header{"Content-Type": {"application/json"}}, Request: r,
		Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, m.ID, result)))}, nil
}

type host struct {
	agents.Host
	log *[]string
}

func (h host) Log(f string, v ...any) {
	if h.log != nil {
		*h.log = append(*h.log, fmt.Sprintf(f, v...))
	}
}
func (host) Reconnected() <-chan struct{} { return nil }
func (host) Notified() <-chan struct{}    { return nil }
func (host) NewKey(context.Context) (string, error) {
	return "https://cloudready.example/mcp/NEXT", nil
}

func connected(answers cloud) *Chat {
	c := New(host{}, "https://cloudready.example/mcp/KEY", "1")
	c.http.Transport, c.session = answers, "session"
	return c
}

const recorded = `{"_meta":{"cloudready.dev/turns":"recorded","cloudready.dev/usage":"recorded"}}`

// network is one in memory. What is sent on a line from before it changed gets nowhere, and no end is heard of it.
type network struct {
	lines   chan net.Conn
	over    chan struct{}
	ends    sync.Once
	changed *atomic.Bool
}

type wire struct {
	net.Conn
	dead *atomic.Bool
}

func (w wire) Read(p []byte) (int, error) {
	for {
		if n, err := w.Conn.Read(p); err != nil || !w.dead.Load() {
			return n, err
		}
	}
}

func (w wire) Write(p []byte) (int, error) {
	if w.dead.Load() {
		return len(p), nil
	}
	return w.Conn.Write(p)
}

func (n *network) dial(context.Context, string, string) (net.Conn, error) {
	here, there := net.Pipe()
	n.changed = &atomic.Bool{}
	n.lines <- there
	return wire{here, n.changed}, nil
}

func (n *network) Accept() (net.Conn, error) {
	select {
	case line := <-n.lines:
		return line, nil
	case <-n.over:
		return nil, net.ErrClosed
	}
}
func (n *network) Close() error   { n.ends.Do(func() { close(n.over) }); return nil }
func (n *network) Addr() net.Addr { return &net.TCPAddr{} }

func TestHearsAgainAfterTheNetworkChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &network{lines: make(chan net.Conn), over: make(chan struct{})}
		answers := cloud(func(string) (int, string) {
			return http.StatusOK, `{"content":[],"_meta":{"cloudready.dev/listen":"message"}}`
		})
		server := http.Server{Protocols: &http.Protocols{}, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			response, err := answers.RoundTrip(r)
			if err != nil || r.ProtoMajor != 2 {
				t.Errorf("%s: %v", r.Proto, err)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.Copy(w, response.Body)
		})}
		server.Protocols.SetUnencryptedHTTP2(true)
		go server.Serve(n)
		defer server.Close()
		c := New(host{}, "http://cloudready.example/mcp/KEY", "1")
		c.session = "session"
		transport := c.http.Transport.(*http.Transport)
		transport.Protocols, transport.DialContext, transport.Proxy = server.Protocols, n.dial, nil
		defer transport.CloseIdleConnections()
		ctx, over := context.WithTimeout(t.Context(), 15*time.Minute)
		defer over()
		if _, err := c.Listen(ctx, nil); err != nil {
			t.Fatal(err)
		}
		n.changed.Store(true)
		begun := time.Now()
		if _, err := c.Listen(ctx, nil); err != nil || time.Since(begun) > time.Minute {
			t.Errorf("after %v: %v", time.Since(begun), err)
		}
	})
}
