package browser

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// devtools shares the DevTools of a browser with the clients of an agent. The browser is on two pipes that only Outpost has, and each client gets a session of
// its own there, so all that it attached to ends with it. What a client says goes through permit first, and never to the session of another one.
type devtools struct {
	in      io.WriteCloser
	writing sync.Mutex
	stays   bool // the browser goes on without a page

	mu       sync.Mutex
	number   int64
	waiting  map[int64]asked
	sessions map[string]*visitor // whose they are
	targets  map[string]string   // of sessions with a page or a part of one
	kinds    map[string]string   // of targets, also of those that are gone
	pages    map[string]bool     // that are there
	clients  int                 // also those that are about to be connected
	quiet    time.Time           // since when nobody is connected, or asked for the address
	enough   chan struct{}       // closes when the last page is gone, or the browser was given back
	over     chan struct{}
	crowd    crowd
}

// asked is a call that has no answer yet: of a client, or of Outpost.
type asked struct {
	by      *visitor
	id      jsontext.Value
	session string // as the client wrote it
	method  string
	came    chan message
}

type message struct {
	ID      int64          `json:"id,omitzero"`
	Method  string         `json:"method,omitzero"`
	Session string         `json:"sessionId,omitzero"`
	Params  jsontext.Value `json:"params,omitzero"`
	Result  jsontext.Value `json:"result,omitzero"`
	Error   jsontext.Value `json:"error,omitzero"`
}

// said is the same with the number of a client, which can be 0.
type said struct {
	ID      jsontext.Value `json:"id,omitzero"`
	Method  string         `json:"method,omitzero"`
	Session string         `json:"sessionId,omitzero"`
	Params  jsontext.Value `json:"params,omitzero"`
	Result  jsontext.Value `json:"result,omitzero"`
	Error   jsontext.Value `json:"error,omitzero"`
}

const (
	huge      = 256 << 20 // bytes of one message, such as a picture of a long page
	longestID = 20        // characters of the number of a call
	mostOpen  = 10_000    // calls of a client without an answer
)

func newDevtools(in io.WriteCloser, out io.Reader, stays bool) *devtools {
	d := &devtools{in: in, stays: stays, waiting: map[int64]asked{}, sessions: map[string]*visitor{}, kinds: map[string]string{}, targets: map[string]string{}, pages: map[string]bool{}, quiet: time.Now(),
		enough: make(chan struct{}), over: make(chan struct{})}
	go func() {
		defer close(d.over)
		d.read(out)
	}()
	return d
}

func (d *devtools) read(from io.Reader) {
	r := bufio.NewReaderSize(from, 1<<16)
	for {
		var data []byte
		for {
			part, err := r.ReadSlice(0)
			data = append(data, part...)
			if err == nil {
				break
			}
			if !errors.Is(err, bufio.ErrBufferFull) || len(data) > huge {
				return
			}
		}
		var m message
		if json.Unmarshal(data[:len(data)-1], &m, loose) != nil {
			continue
		}
		if m.ID != 0 {
			d.answered(m)
		} else if m.Method != "" {
			d.happened(m)
		}
	}
}

func (d *devtools) answered(m message) {
	d.mu.Lock()
	a, ok := d.settle(m.ID)
	d.mu.Unlock()
	switch {
	case !ok:
	case a.by == nil:
		if a.came != nil {
			a.came <- m
		}
	default:
		if a.method == "Target.getTargets" && len(m.Result) > 0 {
			m.Result = d.known(m.Result)
		}
		a.by.send(said{ID: a.id, Session: a.session, Result: m.Result, Error: m.Error})
	}
}

// known leaves out what an agent can't use.
func (d *devtools) known(result jsontext.Value) jsontext.Value {
	var all struct {
		Infos []jsontext.Value `json:"targetInfos"`
	}
	json.Unmarshal(result, &all, loose)
	all.Infos = slices.DeleteFunc(all.Infos, func(v jsontext.Value) bool {
		var one page
		return json.Unmarshal(v, &one, loose) != nil || !slices.Contains(kinds, one.kind())
	})
	data, err := json.Marshal(all, loose)
	if err != nil {
		return jsontext.Value(`{"targetInfos":[]}`)
	}
	return data
}

func (d *devtools) happened(m message) {
	var about struct {
		Info    page   `json:"targetInfo"`
		ID      string `json:"targetId"`
		Session string `json:"sessionId"`
		Waits   bool   `json:"waitingForDebugger"`
	}
	target := strings.HasPrefix(m.Method, "Target.")
	if target && json.Unmarshal(m.Params, &about, loose) != nil {
		return
	}
	d.mu.Lock()
	if about.Info.ID != "" {
		kind := about.Info.kind()
		d.kinds[about.Info.ID], about.ID = kind, about.Info.ID
		if kind == inner { // such as settings that the person opened in a page
			for session, target := range d.targets {
				if target == about.ID {
					if of := d.sessions[session]; of != nil {
						data, _ := json.Marshal(map[string]any{"sessionId": session, "targetId": target})
						of.send(said{Method: "Target.detachedFromTarget", Params: data})
						of.over(session)
					}
					delete(d.targets, session)
					delete(d.sessions, session)
				}
			}
		}
	}
	if m.Session == "" {
		d.counted(m.Method, about.Info, about.ID)
	}
	to := d.sessions[m.Session]
	open := !target || about.ID == "" || slices.Contains(kinds, d.kinds[about.ID])
	if to != nil && m.Method == "Target.attachedToTarget" {
		if open {
			d.sessions[about.Session], d.targets[about.Session] = to, about.ID
		} else {
			d.mu.Unlock()
			if about.Waits { // or it would never go on
				d.tell(about.Session, "Runtime.runIfWaitingForDebugger", nil)
			}
			d.tell(m.Session, "Target.detachFromTarget", map[string]any{"sessionId": about.Session})
			return
		}
	}
	if m.Method == "Target.detachedFromTarget" {
		if of := d.sessions[about.Session]; of != nil {
			of.over(about.Session)
		}
		delete(d.sessions, about.Session)
		delete(d.targets, about.Session)
	}
	d.mu.Unlock()
	if to == nil || !open || m.Method == "Target.receivedMessageFromTarget" {
		return
	}
	if slices.ContainsFunc(telling, func(p string) bool { return strings.HasPrefix(m.Method, p) }) && mentions(m.Params) {
		var ok bool
		if m.Params, ok = blank(m.Params); !ok {
			return
		}
	}
	if m.Session == to.base {
		m.Session = ""
	}
	to.send(said{Method: m.Method, Session: m.Session, Params: m.Params})
}

// over disconnects a client of one page when that is gone, as Chrome does: nobody answers what it asked, and it hears of nothing else. One of the whole browser
// is told which page it was, and stays. The caller has the lock of devtools.
func (c *visitor) over(session string) {
	if session == c.base {
		c.put(bye, nil)
	}
}

func mentions(params jsontext.Value) bool {
	small := bytes.ToLower(params)
	// An escape could hide a word from this
	return bytes.Contains(small, []byte("cookie")) || bytes.Contains(small, []byte("headerstext")) || bytes.Contains(small, []byte(`\u`))
}

// counted knows which pages there are. The session of Outpost itself hears of all of them.
func (d *devtools) counted(method string, info page, id string) {
	switch method {
	case "Target.targetCreated":
		if info.kind() == "page" {
			d.pages[id] = true
		}
	case "Target.targetDestroyed":
		if !d.pages[id] {
			return
		}
		delete(d.pages, id)
		if len(d.pages) == 0 && !d.stays {
			d.ends()
		}
	}
}

// finish is for a browser that is given back.
func (d *devtools) finish() { d.mu.Lock(); defer d.mu.Unlock(); d.ends() }

func (d *devtools) ends() {
	if !d.isEnough() {
		close(d.enough)
	}
}

func (d *devtools) isEnough() bool {
	select {
	case <-d.enough:
		return true
	default:
		return false
	}
}

func (d *devtools) kindOf(target string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.kinds[target]
}

// write sends a call, and notes who waits for its answer.
func (d *devtools) write(session, method string, params jsontext.Value, a asked) (int64, error) {
	a.method = method
	d.mu.Lock()
	d.number++
	id := d.number
	d.waiting[id] = a
	if a.by != nil {
		a.by.open++
	}
	d.mu.Unlock()
	data, err := json.Marshal(message{ID: id, Method: method, Session: session, Params: params})
	if err == nil {
		d.writing.Lock()
		if f, ok := d.in.(*os.File); ok {
			f.SetWriteDeadline(time.Now().Add(patient))
		}
		_, err = d.in.Write(append(data, 0))
		d.writing.Unlock()
	}
	if err != nil {
		d.forget(id)
	}
	return id, err
}

func (d *devtools) forget(id int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.settle(id)
}

// settle takes a call out of those that wait for their answer. The caller has the lock.
func (d *devtools) settle(id int64) (a asked, ok bool) {
	a, ok = d.waiting[id]
	if a.by != nil {
		a.by.open--
	}
	delete(d.waiting, id)
	return a, ok
}

// tell doesn't wait for the answer.
func (d *devtools) tell(session, method string, params map[string]any) {
	data, _ := json.Marshal(params)
	if params == nil {
		data = nil
	}
	d.write(session, method, data, asked{})
}

// call is for Outpost itself.
func (d *devtools) call(session, method string, params map[string]any, into any) error {
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if params == nil {
		data = nil
	}
	came := make(chan message, 1)
	id, err := d.write(session, method, data, asked{came: came})
	if err != nil {
		return err
	}
	defer d.forget(id)
	select {
	case m := <-came:
		if len(m.Error) > 0 {
			return fmt.Errorf("the browser refused %s: %.200s", method, m.Error)
		}
		if into == nil {
			return nil
		}
		return json.Unmarshal(m.Result, into, loose)
	case <-d.over:
		return errors.New("the browser ended")
	case <-time.After(patient):
		return fmt.Errorf("the browser doesn't answer %s", method)
	}
}

// begin opens the first page. It is what the person sees, and what an agent finds.
func (d *devtools) begin() error {
	if err := d.call("", "Target.setDiscoverTargets", map[string]any{"discover": true, "filter": []any{map[string]any{}}}, nil); err != nil {
		return err
	}
	return d.call("", "Target.createTarget", map[string]any{"url": "about:blank", "newWindow": true, "background": true}, nil)
}

// join gives a new client its session: with the browser, or with one page.
func (d *devtools) join(c *visitor, target string) (err error) {
	if err := d.place(); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.clients--
		}
	}()
	var made struct {
		Session string `json:"sessionId"`
	}
	method, params := "Target.attachToBrowserTarget", map[string]any{}
	if target != "" {
		if !slices.Contains(kinds, d.kindOf(target)) {
			return errors.New("there is no such page")
		}
		method, params = "Target.attachToTarget", map[string]any{"targetId": target, "flatten": true}
	}
	if err := d.call("", method, params, &made); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	c.base = made.Session
	if target != "" {
		d.targets[made.Session] = target
	}
	d.sessions[made.Session] = c
	return nil
}

// place keeps one for a client before the browser is asked, because many can come at once. With it, nobody takes the browser away any more.
func (d *devtools) place() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.isEnough():
		return errors.New("this browser is being closed")
	case d.clients >= mostAtOnce:
		return errors.New("too many programs are connected to this browser. Disconnect one of them first")
	}
	d.clients++
	return nil
}

// leave ends all that a client attached to.
func (d *devtools) leave(c *visitor) {
	d.mu.Lock()
	for id, of := range d.sessions {
		if of == c {
			delete(d.sessions, id)
			delete(d.targets, id)
		}
	}
	for id, a := range d.waiting { // some are never answered, such as for a promise that doesn't end
		if a.by == c {
			delete(d.waiting, id)
		}
	}
	d.clients--
	d.quiet = time.Now()
	d.mu.Unlock()
	d.tell("", "Target.detachFromTarget", map[string]any{"sessionId": c.base})
}

// unused ends the browser when nobody was connected for that long, and says whether it did.
func (d *devtools) unused(most time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.isEnough() || d.clients > 0 || time.Since(d.quiet) < most {
		return false
	}
	d.ends()
	return true
}

// wanted says whether the browser stays, for an agent that asks for it again and is about to connect.
func (d *devtools) wanted() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.isEnough() {
		return false
	}
	d.quiet = time.Now()
	return true
}

func problem(code int, text string) jsontext.Value {
	data, _ := json.Marshal(struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}{code, text})
	return data
}

// hear is one message of a client.
func (d *devtools) hear(c *visitor, data []byte) {
	var m said
	if err := json.Unmarshal(data, &m); err != nil || m.Method == "" || m.ID.Kind() != '0' {
		c.send(said{ID: m.ID, Session: m.Session, Error: problem(-32700, "Outpost doesn't understand this message")})
		return
	}
	if len(m.ID) > longestID { // it is kept until the answer
		c.send(said{Session: m.Session, Error: problem(-32600, "The id of this message is too long")})
		return
	}
	refuse := func(code int, text string) { c.send(said{ID: m.ID, Session: m.Session, Error: problem(code, text)}) }
	session := m.Session
	if session == "" {
		session = c.base
	}
	d.mu.Lock()
	its, full := d.sessions[session] == c, c.open >= mostOpen
	d.mu.Unlock()
	if !its {
		refuse(-32001, "Session with given id not found.")
		return
	}
	if full {
		refuse(-32000, "Too many calls wait for an answer")
		return
	}
	if ignored[m.Method] {
		c.send(said{ID: m.ID, Session: m.Session, Result: jsontext.Value("{}")})
		return
	}
	params, err := permit(m.Method, m.Params, d.kindOf)
	if err != nil {
		refuse(-32000, err.Error())
		return
	}
	if m.Method == "Target.closeTarget" || m.Method == "Page.close" {
		d.another()
	}
	if _, err := d.write(session, m.Method, params, asked{by: c, id: m.ID, session: m.Session}); err != nil {
		refuse(-32000, "the browser ended")
	}
}

// another opens an empty page before an agent closes the last one, because a browser with a window ends with that. So only the person can end it that way.
func (d *devtools) another() {
	d.mu.Lock()
	last := len(d.pages) < 2 && !d.stays
	d.mu.Unlock()
	if last {
		d.call("", "Target.createTarget", map[string]any{"url": "about:blank", "background": true}, nil)
	}
}
