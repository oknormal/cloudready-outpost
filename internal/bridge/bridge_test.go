package bridge

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Only an agent that wants to hear that a tool still works hears it, until the answer.
func TestProgress(t *testing.T) {
	before := breath
	breath = 20 * time.Millisecond
	defer func() { breath = before }()
	socket := filepath.Join(t.TempDir(), "s")
	end, err := Serve(t.Context(), socket, func(context.Context, jsontext.Value) any {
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
	end, err := Serve(t.Context(), socket, func(_ context.Context, message jsontext.Value) any {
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
