package bridge

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Only an agent that wants to hear that a tool still works hears it, until the answer.
func TestProgress(t *testing.T) {
	before := breath
	breath = 20 * time.Millisecond
	defer func() { breath = before }()
	socket := filepath.Join(t.TempDir(), "s")
	end, err := Serve(t.Context(), socket, Tools, func(context.Context, jsontext.Value) any {
		time.Sleep(150 * time.Millisecond)
		return map[string]any{"done": true}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	c, err := dial(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := bufio.NewReader(c)
	c.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}` + "\n"))
	if line, err := Line(r); err != nil || !strings.Contains(string(line), "done") {
		t.Fatal(string(line), err)
	}
	c.Write([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"_meta":{"progressToken":"t1"}}}` + "\n"))
	told := 0
	for {
		line, err := Line(r)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(line), "done") {
			break
		}
		if !strings.Contains(string(line), `"notifications/progress"`) || !strings.Contains(string(line), `"progressToken":"t1"`) {
			t.Fatal(string(line))
		}
		told++
	}
	if told < 2 {
		t.Error(told)
	}
	more := make(chan string, 1)
	go func() {
		line, _ := Line(r)
		more <- string(line)
	}()
	select {
	case line := <-more:
		t.Error("it goes on", line)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestHalfAnEmoji(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	end, err := Serve(t.Context(), socket, Tools, func(_ context.Context, message jsontext.Value) any {
		return map[string]any{"got": message, "git": "said \xe4"}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	c, err := dial(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	defer time.AfterFunc(10*time.Second, func() { c.Close() }).Stop()
	c.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"text":"Done \ud83d"}}` + "\n"))
	if line, err := Line(bufio.NewReader(c)); err != nil || !strings.Contains(string(line), "Done \ufffd") || !strings.Contains(string(line), "said \ufffd") {
		t.Fatalf("%q, %v", line, err)
	}
}

// offers serves at a new socket, and gives a way to connect with it.
func offers(t *testing.T, most Most, answer func(context.Context, jsontext.Value) any) (connect func() io.ReadWriteCloser) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "s")
	end, err := Serve(t.Context(), socket, most, answer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(end)
	return func() io.ReadWriteCloser {
		t.Helper()
		c, err := dial(socket)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
}

// writes says when all of it was taken.
func writes(c io.Writer, text string) <-chan error {
	over := make(chan error, 1)
	go func() { _, err := io.WriteString(c, text); over <- err }()
	return over
}

// An agent has any number of connections, and a line counts in the memory of Outpost before it ends.
func TestOneLargeLineAtATime(t *testing.T) {
	connect := offers(t, Tools, func(context.Context, jsontext.Value) any { return "done" })
	start, more, end := `{"id":1,"method":"m","params":{"a":"`, strings.Repeat("x", 4*large), `"}}`+"\n"
	first, second := connect(), connect()
	if err := <-writes(first, start+more); err != nil {
		t.Fatal(err)
	}
	waits := writes(second, start+more+end)
	select {
	case err := <-waits:
		t.Errorf("both were taken: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := connect().Write([]byte(start + end)); err != nil {
		t.Errorf("a short one meanwhile: %v", err)
	}
	if err := <-writes(first, end); err != nil {
		t.Fatal(err)
	}
	for _, c := range []io.Reader{first, second} {
		if line, err := Line(bufio.NewReader(c)); err != nil || string(line) != `"done"`+"\n" {
			t.Errorf("%q, %v", line, err)
		}
	}
	if err := <-waits; err != nil {
		t.Error(err)
	}
}

func TestMoreRequestsWait(t *testing.T) {
	var open atomic.Int32
	goes := make(chan bool)
	connect := offers(t, Tools, func(context.Context, jsontext.Value) any {
		open.Add(1)
		defer open.Add(-1)
		<-goes
		return "done"
	})
	c := connect()
	var text strings.Builder
	for i := range 3 * Tools.Open {
		fmt.Fprintf(&text, `{"id":%d,"method":"m"}`+"\n", i)
	}
	if err := <-writes(c, text.String()); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); int(open.Load()) < Tools.Open; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("only %d are open", open.Load())
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := int(open.Load()); n != Tools.Open {
		t.Errorf("%d are open at once", n)
	}
	close(goes)
	r := bufio.NewReader(c)
	for range 3 * Tools.Open {
		if _, err := Line(r); err != nil {
			t.Fatal(err)
		}
	}
}

// Each agent in the sandbox has the relay, and nobody was asked for that.
func TestTheRelayTakesLittle(t *testing.T) {
	connect := offers(t, Relay, func(ctx context.Context, _ jsontext.Value) any { return "done" })
	idle := make([]io.ReadWriteCloser, Relay.Open)
	for i := range idle {
		idle[i] = connect()
	}
	if line, err := ask(idle[0]); err != nil || line != `"done"`+"\n" {
		t.Fatal(line, err)
	}
	said := make(chan string, 1)
	late := connect()
	go func() { line, _ := ask(late); said <- line }()
	select {
	case line := <-said:
		t.Errorf("one more was answered: %q", line)
	case <-time.After(200 * time.Millisecond):
	}
	writes(idle[1], strings.Repeat("x", 2*Relay.Line))
	if line, err := Line(bufio.NewReader(idle[1])); err == nil {
		t.Errorf("a line that is too long: %q", line)
	}
	if line := <-said; line != `"done"`+"\n" { // the place of that one is free
		t.Errorf("%q", line)
	}
}

func ask(c io.ReadWriter) (string, error) {
	if _, err := io.WriteString(c, `{"id":1,"method":"m","params":{"folder":"`+strings.Repeat("f", 4096)+`"}}`+"\n"); err != nil {
		return "", err
	}
	line, err := Line(bufio.NewReader(c))
	return string(line), err
}
