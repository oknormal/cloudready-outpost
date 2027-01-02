package filter

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// tunnel gives a connection that the filter let through, before anything is said in it.
func (s *setting) tunnel(to string) net.Conn {
	s.t.Helper()
	c, err := net.Dial("tcp", s.proxy)
	if err != nil {
		s.t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", to, to)
	answer := make([]byte, len("HTTP/1.1 200 Connection established\r\n\r\n"))
	if _, err := io.ReadFull(c, answer); err != nil || !strings.HasPrefix(string(answer), "HTTP/1.1 200") {
		s.t.Fatalf("%q %v", answer, err)
	}
	return c
}

// empties waits until no connection has a place.
func (s *setting) empties() bool {
	for end := time.Now().Add(5 * time.Second); len(s.filter.places) > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// An agent runs for weeks. If one kind of connection kept its place, the internet would be closed for it one day.
func TestEachConnectionGivesItsPlaceBack(t *testing.T) {
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "" {
			fmt.Fprint(w, "a page")
			return
		}
		c, both, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: x\r\n\r\n")
		io.Copy(io.Discard, both)
	})
	plain, secure := httptest.NewServer(page), httptest.NewTLSServer(page)
	defer plain.Close()
	defer secure.Close()
	nobody, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	nobody.Close()
	s := set(t, Config{Allowed: certified})
	s.at("80", plain.Listener.Addr())
	s.at("443", secure.Listener.Addr())
	away := set(t, Config{Allowed: certified})
	away.at("80", nobody.Addr())
	away.at("443", nobody.Addr())
	upgraded := func(c net.Conn, request string) {
		io.WriteString(c, request+"Connection: Upgrade\r\nUpgrade: x\r\n\r\n")
		if res, err := http.ReadResponse(bufio.NewReader(c), nil); err != nil || res.StatusCode != http.StatusSwitchingProtocols {
			t.Error("an upgrade:", res, err)
		}
		io.WriteString(c, "hello")
		c.Close()
	}
	for name, do := range map[string]func(){
		"a page": func() {
			c := s.client(secure.Client())
			defer c.CloseIdleConnections()
			if got := read(c, "https://example.com/") + read(c, "http://good.example/"); got != "200 OK a page200 OK a page" {
				t.Error(got)
			}
		},
		"one that isn't open":         func() { s.talk("CONNECT evil.example:443 HTTP/1.1\r\nHost: x\r\n\r\n") },
		"no request for a proxy":      func() { s.talk("GET / HTTP/1.1\r\nHost: good.example\r\n\r\n") },
		"a website that is away":      func() { away.talk("CONNECT good.example:443 HTTP/1.1\r\nHost: x\r\n\r\n") },
		"a page that is away":         func() { away.talk("GET http://good.example/ HTTP/1.1\r\nHost: good.example\r\n\r\n") },
		"a tunnel without a word":     func() { s.tunnel("good.example:443").Close() },
		"the same without encryption": func() { s.tunnel("good.example:80").Close() },
		"half a hello": func() {
			c := s.tunnel("good.example:443")
			c.Write([]byte{22, 3, 1, 2, 0, 1, 0})
			c.Close()
		},
		"half a request": func() {
			c := s.tunnel("good.example:80")
			io.WriteString(c, "GET / HT")
			c.Close()
		},
		"an upgrade": func() {
			c, err := net.Dial("tcp", s.proxy)
			if err != nil {
				t.Fatal(err)
			}
			c.SetDeadline(time.Now().Add(5 * time.Second))
			upgraded(c, "GET http://good.example/ HTTP/1.1\r\nHost: good.example\r\n")
		},
		"an upgrade in a tunnel": func() {
			upgraded(s.tunnel("good.example:80"), "GET / HTTP/1.1\r\nHost: good.example\r\n")
		},
	} {
		do()
		if !s.empties() || !away.empties() {
			t.Error(name, "keeps its place")
		}
	}
}

func TestWhenAllPlacesAreTaken(t *testing.T) {
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "a page") }))
	defer secure.Close()
	s := set(t, Config{Allowed: certified})
	s.at("443", secure.Listener.Addr())
	for range limit {
		s.filter.places <- struct{}{}
	}
	if got := s.talk("CONNECT example.com:443 HTTP/1.1\r\nHost: x\r\n\r\n"); !strings.HasPrefix(got, "503") || !strings.Contains(got, "too many connections") {
		t.Error("one more:", got)
	}
	<-s.filter.places
	c := s.client(secure.Client())
	defer c.CloseIdleConnections()
	if got := read(c, "https://example.com/"); got != "200 OK a page" {
		t.Error("once there is a place again:", got)
	}
}

// What was open ends with the filter, such as when the agent is gone.
func TestNothingIsOpenWithoutTheFilter(t *testing.T) {
	plain, secure := httptest.NewServer(http.NotFoundHandler()), httptest.NewTLSServer(http.NotFoundHandler())
	defer plain.Close()
	defer secure.Close()
	s := set(t, Config{Allowed: certified})
	s.at("80", plain.Listener.Addr())
	s.at("443", secure.Listener.Addr())
	open := map[string]net.Conn{"encrypted": s.tunnel("good.example:443"), "without a word": s.tunnel("good.example:443"), "not encrypted": s.tunnel("good.example:80")}
	config := s.client(secure.Client()).Transport.(*http.Transport).TLSClientConfig.Clone()
	config.ServerName = "good.example"
	config.InsecureSkipVerify = true // the certificate is for another name
	handshake(open["encrypted"], config)
	s.filter.Close()
	for name, c := range open {
		defer c.Close()
		if _, err := io.Copy(io.Discard, c); isTimeout(err) {
			t.Error(name, "stays open")
		}
	}
	if !s.empties() {
		t.Error("they keep their places")
	}
}

func isTimeout(err error) bool {
	e, ok := err.(net.Error)
	return ok && e.Timeout()
}
