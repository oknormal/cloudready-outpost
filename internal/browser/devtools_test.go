package browser

import (
	"fmt"
	"io"
	"strings"
	"testing"
)

type unheard struct{}

func (unheard) Write(p []byte) (int, error) { return len(p), nil }
func (unheard) Close() error                { return nil }

// A browser doesn't answer every call, such as one that waits for a promise. What is kept of these ends with the client.
func TestCallsWithoutAnAnswer(t *testing.T) {
	out, _ := io.Pipe()
	d := newDevtools(unheard{}, out, true)
	kept := func() (n, bytes int) {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, a := range d.waiting {
			if a.by != nil {
				n++
				bytes += len(a.id)
			}
		}
		return n, bytes
	}
	c := d.crowd.enter()
	c.base = "S"
	d.sessions["S"], d.clients = c, 1
	call := func(id string) {
		d.hear(c, []byte(`{"id":`+id+`,"method":"Runtime.evaluate","params":{"expression":"new Promise(() => {})","awaitPromise":true}}`))
	}
	call("1" + strings.Repeat("0", 1<<20))
	if n, _ := kept(); n != 0 {
		t.Errorf("a call with a number of a megabyte is kept")
	}
	if said := strings.Join(queued(c), " "); !strings.Contains(said, "too long") || len(said) > 1000 {
		t.Errorf("it is told %.200q", said)
	}
	for i := range mostOpen + 5 {
		call(fmt.Sprint(i + 1))
	}
	if n, bytes := kept(); n != mostOpen || bytes > mostOpen*longestID {
		t.Errorf("%d calls are kept, with %d bytes", n, bytes)
	}
	d.answered(message{ID: 1, Result: []byte("{}")})
	d.answered(message{ID: 1, Result: []byte("{}")})
	call("7")
	if n, _ := kept(); n != mostOpen {
		t.Errorf("after an answer, %d calls are kept", n)
	}
	d.leave(c)
	if n, _ := kept(); n != 0 {
		t.Errorf("%d calls of a client that is gone are kept", n)
	}
}

func queued(c *visitor) (all []string) {
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	for _, one := range c.queue {
		all = append(all, string(one))
	}
	return all
}
