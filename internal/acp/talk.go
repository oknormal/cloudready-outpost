package acp

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/bridge"
	"github.com/oknormal/cloudready-outpost/internal/loose"
)

// talk is JSON-RPC with the agent: a line for each message, in both directions.
type talk struct {
	out io.Writer

	writing sync.Mutex
	mu      sync.Mutex
	number  int
	waiting map[string]chan Line
	over    bool
	other   strings.Builder // the start of what it wrote that isn't for a program
}

// Line is a message of the agent: a request with an id and a method, a notification without the id, or an answer without the method.
type Line struct {
	ID     jsontext.Value `json:"id"`
	Method string         `json:"method"`
	Params jsontext.Value `json:"params"`
	Result jsontext.Value `json:"result"`
	Error  *Wrong         `json:"error"`
}

// Wrong is what the agent answered in place of a result.
type Wrong struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	Data    jsontext.Value `json:"data"`
	// Limit says that it is a usage limit, and Until when that is over, for a way that knows it. For others the words tell.
	Limit bool      `json:"-"`
	Until time.Time `json:"-"`
	// Printed is what a reply-only agent wrote to stdout before failing; people see it, the log does not.
	Printed string `json:"-"`
}

func (w *Wrong) Error() string {
	if len(w.Data) > 0 && string(w.Data) != "null" {
		return fmt.Sprintf("%s (%d) %.500s", w.Message, w.Code, w.Data)
	}
	return fmt.Sprintf("%s (%d)", w.Message, w.Code)
}

const (
	unknownMethod = -32601
	failed        = -32603
	// NeedsLogin is the code for that nobody is logged in.
	NeedsLogin = -32000
)

var errGone = errors.New("it stopped talking")

func (t *talk) write(what map[string]any) error {
	what["jsonrpc"] = "2.0"
	data, err := loose.Marshal(what)
	if err != nil {
		return err
	}
	t.writing.Lock()
	defer t.writing.Unlock()
	_, err = t.out.Write(append(data, '\n'))
	return err
}

// tell sends something that has no answer.
func (t *talk) tell(method string, params any) error {
	return t.write(map[string]any{"method": method, "params": params})
}

func (t *talk) answer(id jsontext.Value, result any, err *Wrong) error {
	if err != nil {
		return t.write(map[string]any{"id": id, "error": map[string]any{"code": err.Code, "message": err.Message}})
	}
	return t.write(map[string]any{"id": id, "result": result})
}

// ask waits for the answer. A *Wrong is one, too.
func (t *talk) ask(ctx context.Context, method string, params, result any) error {
	came := make(chan Line, 1)
	t.mu.Lock()
	if t.over {
		t.mu.Unlock()
		return errGone
	}
	if t.waiting == nil {
		t.waiting = map[string]chan Line{}
	}
	t.number++
	id := fmt.Sprint(t.number)
	t.waiting[id] = came
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		delete(t.waiting, id)
	}()
	if err := t.write(map[string]any{"id": jsontext.Value(id), "method": method, "params": params}); err != nil {
		return err
	}
	select {
	case l, ok := <-came:
		switch {
		case !ok:
			return errGone
		case l.Error != nil:
			return l.Error
		case result == nil || len(l.Result) == 0:
			return nil
		}
		return json.Unmarshal(l.Result, result)
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// read gives each request and each notification to `got`, one after the other, until the agent closes its output.
func (t *talk) read(from io.Reader, got func(Line)) error {
	defer func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.over = true
		for id, came := range t.waiting {
			delete(t.waiting, id)
			close(came)
		}
	}()
	r := bufio.NewReaderSize(from, 1<<16)
	for {
		text, err := bridge.Line(r)
		if err != nil {
			return err
		}
		var l Line
		if _, err := loose.Unmarshal(text, &l); err != nil {
			if t.other.Len() < 2000 { // some write a text for people on their way to the start
				t.other.Write(text)
				t.other.WriteByte('\n')
			}
			continue
		}
		if l.Method != "" {
			got(l)
			continue
		}
		t.mu.Lock()
		if came := t.waiting[string(l.ID)]; came != nil {
			delete(t.waiting, string(l.ID))
			came <- l
		}
		t.mu.Unlock()
	}
}
