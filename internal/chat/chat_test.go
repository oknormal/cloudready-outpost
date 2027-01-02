package chat

import (
	"context"
	"encoding/json/v2"
	"errors"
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
	"github.com/oknormal/cloudready-outpost/internal/protocol"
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type reconnectingHost struct {
	host
	mu   sync.Mutex
	back chan struct{}
}

func (h *reconnectingHost) Reconnected() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.back == nil {
		h.back = make(chan struct{})
	}
	return h.back
}

func (h *reconnectingHost) reconnect() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.back != nil {
		close(h.back)
	}
	h.back = make(chan struct{})
}

func TestReady(t *testing.T) {
	answer := func(r *http.Request, status int, session, body string) *http.Response {
		h := http.Header{"Content-Type": {"application/json"}}
		if session != "" {
			h.Set("Mcp-Session-Id", session)
		}
		return &http.Response{StatusCode: status, Status: fmt.Sprint(status), Header: h, Request: r, Body: io.NopCloser(strings.NewReader(body))}
	}
	isInit := func(r *http.Request) (int, bool) {
		var m struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		return m.ID, json.UnmarshalRead(r.Body, &m) == nil && m.Method == "initialize"
	}
	t.Run("waits while away past pause limit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tries := 0
			statuses := []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusTooManyRequests}
			c := New(host{}, "https://cloudready.example/mcp/KEY", "1")
			c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				id, ok := isInit(r)
				if !ok {
					return answer(r, http.StatusAccepted, "", ""), nil
				}
				if tries++; tries <= len(c.pauses)+3 {
					return answer(r, statuses[tries%len(statuses)], "", "{}"), nil
				}
				return answer(r, http.StatusOK, "session1", fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"instructions":"ok"}}`, id)), nil
			})
			if _, err := c.Ready(t.Context()); err != nil || tries != len(c.pauses)+4 {
				t.Errorf("after %d tries: %v", tries, err)
			}
		})
	})
	t.Run("waits on dial error and wakes on reconnect", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tries := 0
			h := &reconnectingHost{}
			c := New(h, "https://cloudready.example/mcp/KEY", "1")
			c.pauses = []time.Duration{time.Minute}
			c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				id, ok := isInit(r)
				if !ok {
					return answer(r, http.StatusAccepted, "", ""), nil
				}
				if tries++; tries == 1 {
					go func() {
						time.Sleep(time.Second)
						h.reconnect()
					}()
					return nil, &net.OpError{Op: "dial", Err: errors.New("connection refused")}
				}
				return answer(r, http.StatusOK, "session1", fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"instructions":"ok"}}`, id)), nil
			})
			begun := time.Now()
			if _, err := c.Ready(t.Context()); err != nil || tries != 2 || time.Since(begun) > 2*time.Second {
				t.Errorf("after %d tries and %v: %v", tries, time.Since(begun), err)
			}
		})
	})
	t.Run("stops at once when canceled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			tries := 0
			c := New(host{}, "https://cloudready.example/mcp/KEY", "1")
			c.pauses = []time.Duration{time.Minute}
			c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				tries++
				go func() {
					time.Sleep(time.Second)
					cancel()
				}()
				return answer(r, http.StatusServiceUnavailable, "", "{}"), nil
			})
			begun := time.Now()
			if _, err := c.Ready(ctx); !errors.Is(err, context.Canceled) || tries != 1 || time.Since(begun) > 2*time.Second {
				t.Errorf("after %d tries and %v: %v", tries, time.Since(begun), err)
			}
		})
	})
	t.Run("stops at once when refused", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tries := 0
			c := New(host{}, "https://cloudready.example/mcp/KEY", "1")
			c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				id, _ := isInit(r)
				tries++
				return answer(r, http.StatusOK, "", fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"instructions":"No room."}}`, id)), nil
			})
			_, err := c.Ready(t.Context())
			var failure *agents.Failure
			if !errors.As(err, &failure) || failure.Reason != protocol.Crashed || tries != 2 {
				t.Errorf("after %d tries: %v", tries, err)
			}
		})
	})
	t.Run("stops after repeated other errors", func(t *testing.T) {
		for _, one := range []struct {
			name   string
			status int
			body   string
			err    error
		}{
			{"500", http.StatusInternalServerError, "{}", nil},
			{"400", http.StatusBadRequest, "{}", nil},
			{"broken", 0, "", io.ErrUnexpectedEOF},
			{"rpc", http.StatusOK, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32000,"message":"boom"}}`, nil},
		} {
			t.Run(one.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					tries := 0
					c := New(host{}, "https://cloudready.example/mcp/KEY", "1")
					c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
						id, _ := isInit(r)
						tries++
						if one.err != nil {
							return nil, one.err
						}
						body := one.body
						if strings.Contains(body, "%d") {
							body = fmt.Sprintf(body, id)
						}
						return answer(r, one.status, "", body), nil
					})
					if _, err := c.Ready(t.Context()); err == nil || tries != len(c.pauses) {
						t.Errorf("after %d tries: %v", tries, err)
					}
				})
			})
		}
	})
}
