package bridge

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// asks is what a request of these tests is: how it is called, and what the answer waits for.
type asks struct {
	ID     jsontext.Value `json:"id"`
	Method string         `json:"method"`
}

// served answers "slow" when the test says so or the request ends, and everything else at once.
type served struct {
	socket  string
	end     func()
	more    chan struct{}
	started chan string
	ended   chan string // the ids of slow ones whose ctx ended
}

// serves answers at a socket until the test is over, or until the function that it gives is called.
func serves(t *testing.T, socket string, answer func(context.Context, jsontext.Value) any) (end func()) {
	t.Helper()
	end, err := Serve(t.Context(), socket, Tools, answer)
	if err != nil {
		t.Fatal(err)
	}
	end = sync.OnceFunc(end)
	t.Cleanup(end)
	return end
}

func serving(t *testing.T) *served {
	t.Helper()
	s := &served{socket: filepath.Join(t.TempDir(), "s"), more: make(chan struct{}), started: make(chan string, 10), ended: make(chan string, 10)}
	s.end = serves(t, s.socket, func(ctx context.Context, message jsontext.Value) any {
		var is asks
		if err := json.Unmarshal(message, &is); err != nil {
			t.Error(err)
		}
		if is.Method == "slow" {
			s.started <- string(is.ID)
			select {
			case <-ctx.Done():
				s.ended <- string(is.ID)
			case <-s.more:
			}
		}
		return map[string]any{"id": is.ID, "said": is.Method}
	})
	return s
}

func connected(t *testing.T, socket string) (io.ReadWriteCloser, *bufio.Reader) {
	t.Helper()
	c, err := dial(socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, bufio.NewReader(c)
}

func within[T any](t *testing.T, what string, from <-chan T) (got T) {
	t.Helper()
	select {
	case got = <-from:
	case <-time.After(10 * time.Second):
		t.Fatal("never came:", what)
	}
	return got
}

func hears(t *testing.T, r *bufio.Reader, want string) {
	t.Helper()
	line, err := Line(r)
	if err != nil || !strings.Contains(string(line), want) {
		t.Fatalf("%q, %v and not %s", line, err, want)
	}
}

// What an agent takes back ends, such as a question to the person, and nothing else does.
func TestARequestThatIsTakenBack(t *testing.T) {
	s := serving(t)
	c, r := connected(t, s.socket)
	io.WriteString(c, `{"id":1,"method":"slow"}`+"\n"+`{"id":"1","method":"slow"}`+"\n")
	within(t, "the first", s.started)
	within(t, "the second", s.started)
	for _, other := range []string{`{"method":"notifications/cancelled","params":{"requestId":7}}`, `{"method":"notifications/cancelled"}`, `{"method":"notifications/other","params":{"requestId":1}}`,
		`nonsense`, `{}`, `[]`, `{"id":9}`, `{"method":"notifications/initialized"}`, ""} {
		io.WriteString(c, other+"\n")
	}
	io.WriteString(c, `{"id":2,"method":"quick"}`+"\n")
	hears(t, r, `"quick"`)
	if len(s.ended) != 0 {
		t.Fatal("it ended", <-s.ended)
	}
	io.WriteString(c, `{"method":"notifications/cancelled","params":{"requestId":1}}`+"\n")
	if id := within(t, "its end", s.ended); id != "1" {
		t.Error(id)
	}
	// No answer comes for it any more, and the other one is still there
	close(s.more)
	hears(t, r, `"id":"1"`)
	io.WriteString(c, `{"id":3,"method":"quick"}`+"\n")
	hears(t, r, `"id":3`)
}

// When an agent goes away, what it asked for ends, and that of another one doesn't.
func TestAnAgentGoesAway(t *testing.T) {
	s := serving(t)
	gone, _ := connected(t, s.socket)
	stays, r := connected(t, s.socket)
	io.WriteString(gone, `{"id":1,"method":"slow"}`+"\n")
	io.WriteString(stays, `{"id":2,"method":"slow"}`+"\n")
	within(t, "one", s.started)
	within(t, "the other", s.started)
	gone.Close()
	if id := within(t, "its end", s.ended); id != "1" {
		t.Error(id)
	}
	close(s.more)
	hears(t, r, `"id":2`)
}

// After the end nothing of an agent runs any more: its folder and its box are gone then.
func TestTheEndWaitsForWhatRuns(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	started, done := make(chan struct{}), false
	end := serves(t, socket, func(ctx context.Context, _ jsontext.Value) any {
		close(started)
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		done = true
		return nil
	})
	c, r := connected(t, socket)
	io.WriteString(c, `{"id":1,"method":"slow"}`+"\n")
	within(t, "the request", started)
	end()
	if !done {
		t.Error("it still runs")
	}
	if line, err := Line(r); err == nil {
		t.Errorf("an answer after the end: %q", line)
	}
	if c, err := dial(socket); err == nil {
		c.Close()
		t.Error("the socket still answers")
	}
}

// Answers come from many at once, and each is one line.
func TestManyRequestsAtOnce(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	long := strings.Repeat("x", 100_000)
	serves(t, socket, func(_ context.Context, message jsontext.Value) any {
		var is asks
		json.Unmarshal(message, &is)
		return map[string]any{"id": is.ID, "said": long}
	})
	c, r := connected(t, socket)
	const all = 50
	go func() {
		for i := range all {
			fmt.Fprintf(c, `{"id":%d,"method":"quick"}`+"\n", i)
		}
	}()
	got := map[int]bool{}
	for range all {
		line, err := Line(r)
		var is struct {
			ID   int    `json:"id"`
			Said string `json:"said"`
		}
		if err != nil || json.Unmarshal(line, &is) != nil || is.Said != long || got[is.ID] {
			t.Fatalf("%.100q %v", line, err)
		}
		got[is.ID] = true
	}
}

type endless struct{}

func (endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

// An agent that never ends its line can't fill the memory of Outpost.
func TestALineWithoutAnEnd(t *testing.T) {
	if line, err := Line(bufio.NewReaderSize(endless{}, 1<<20)); err == nil || line != nil {
		t.Error(len(line), err)
	}
	if line, err := Line(bufio.NewReader(strings.NewReader("half a line"))); err == nil || line != nil {
		t.Errorf("%q %v", line, err)
	}
}

// piped has the input and the output of this program for the time of a test.
func piped(t *testing.T) (in *os.File, out *os.File) {
	t.Helper()
	theirs, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, ours, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = theirs, ours
	t.Cleanup(func() {
		os.Stdin, os.Stdout = stdin, stdout
		for _, f := range []*os.File{theirs, in, out, ours} {
			f.Close()
		}
	})
	return in, out
}

// The program in between only passes lines on, and ends with either side.
func TestPassing(t *testing.T) {
	s := serving(t)
	in, out := piped(t)
	over := make(chan error, 1)
	go func() { over <- pass(s.socket) }()
	io.WriteString(in, `{"id":1,"method":"quick"}`+"\n")
	hears(t, bufio.NewReader(out), `"quick"`)
	in.Close()
	if err := within(t, "its end", over); err != nil {
		t.Error(err)
	}
	if err := pass(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("nobody answers there")
	}
}

func TestADuplicateRequestIsSkipped(t *testing.T) {
	s := serving(t)
	c, r := connected(t, s.socket)
	io.WriteString(c, `{"id":1,"method":"slow"}`+"\n"+`{"id":1,"method":"slow"}`+"\n")
	within(t, "the first", s.started)
	select {
	case id := <-s.started:
		t.Fatalf("duplicate request %s started", id)
	case <-time.After(100 * time.Millisecond):
	}
	io.WriteString(c, `{"method":"notifications/cancelled","params":{"requestId":1}}`+"\n")
	if id := within(t, "its end", s.ended); id != "1" {
		t.Error(id)
	}
	io.WriteString(c, `{"id":2,"method":"quick"}`+"\n")
	hears(t, r, `"id":2`)
}
