package link_test

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/link"
)

// network passes TCP on. After another, the lines that are there swallow everything without a word, and new ones work.
type network struct {
	net.Listener
	mu    sync.Mutex
	lines []*atomic.Bool // whether each is dead
}

func networkTo(t *testing.T, server string) *network {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	n := &network{Listener: l}
	go func() {
		for {
			here, err := l.Accept()
			if err != nil {
				return
			}
			there, err := net.Dial("tcp", server)
			if err != nil {
				here.Close()
				continue
			}
			t.Cleanup(func() { here.Close(); there.Close() })
			dead := &atomic.Bool{}
			n.mu.Lock()
			n.lines = append(n.lines, dead)
			n.mu.Unlock()
			for _, way := range [][2]net.Conn{{here, there}, {there, here}} {
				go func() {
					part := make([]byte, 1<<15)
					for {
						size, err := way[0].Read(part)
						if !dead.Load() {
							way[1].Write(part[:size])
							if err != nil {
								way[1].Close()
							}
						}
						if err != nil {
							return
						}
					}
				}()
			}
		}
	}()
	return n
}

func (n *network) another() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, dead := range n.lines {
		dead.Store(true)
	}
}

// withHTTP2 is a server as CloudReady has it. The clients that are made during the test trust it.
func withHTTP2(t *testing.T, answer http.Handler) *httptest.Server {
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Errorf("it is %s", r.Proto)
		}
		answer.ServeHTTP(w, r)
	}))
	front.EnableHTTP2 = true
	front.StartTLS()
	usual := http.DefaultTransport.(*http.Transport)
	before := usual.TLSClientConfig
	usual.TLSClientConfig = &tls.Config{RootCAs: front.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs, ServerName: "example.com"}
	t.Cleanup(func() { usual.TLSClientConfig = before; front.CloseClientConnections(); front.Close() })
	return front
}

func TestConnectsAgainAfterALineDiedWithoutAWord(t *testing.T) {
	server := fake.NewServer(t)
	server.Know(credential)
	var hellos atomic.Int32
	front := withHTTP2(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/outpost/connection" {
			hellos.Add(1)
		}
		server.Config.Handler.ServeHTTP(w, r)
	}))
	lines := networkTo(t, front.Listener.Addr().String())
	s := &side{out: link.NewOutbox()}
	times := fake.Quick
	times.Request = 300 * time.Millisecond // less than Quiet
	over := make(chan struct{})
	l := link.New(link.NewClient("https://"+lines.Addr().String(), credential, "0.1.0"), s, s.out, times)
	go func() { l.Run(t.Context()); close(over) }()
	t.Cleanup(func() { <-over; server.Drop() })
	connected := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.status.State == link.Connected
	}
	fake.Eventually(t, "connected", connected)
	for range 4 {
		before := hellos.Load()
		lines.another()
		fake.Eventually(t, "another hello", func() bool { return hellos.Load() > before })
		fake.Eventually(t, "connected again", connected)
	}
}

// The chats of agents keep one transport for as long as they are there.
func TestATransportLeavesADeadLine(t *testing.T) {
	front := withHTTP2(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	lines := networkTo(t, front.Listener.Addr().String())
	transport := link.Transport()
	if transport.HTTP2.SendPingTimeout+transport.HTTP2.PingTimeout > time.Minute {
		t.Error("it takes too long")
	}
	transport.HTTP2.SendPingTimeout, transport.HTTP2.PingTimeout = 50*time.Millisecond, 50*time.Millisecond
	client := http.Client{Transport: transport, Timeout: 300 * time.Millisecond}
	get := func() error {
		answer, err := client.Get("https://" + lines.Addr().String())
		if err == nil {
			io.Copy(io.Discard, answer.Body)
			answer.Body.Close()
		}
		return err
	}
	if err := get(); err != nil {
		t.Fatal(err)
	}
	lines.another()
	fake.Eventually(t, "an answer", func() bool { return get() == nil })
}
