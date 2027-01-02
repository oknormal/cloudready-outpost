// Package chat holds the chat of an agent that doesn't connect to CloudReady itself: Outpost does it, listens there, and gives the agent each message as a
// turn. So the key of the chat never reaches such an agent, and it needs to know nothing of `listen`.
//
//	chat.go    the connection, which is an MCP client over HTTP
//	listen.go  waits for the person
//	tools.go   passes on what the agent does with the tools of CloudReady
//	say.go     says what the agent wrote at the end of a turn
//	turns.go   tells CloudReady how the turns go
//	usage.go   how many tokens they used
package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/loose"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

const (
	// speaks is the version of MCP. With a later one CloudReady takes up a listen again in another way, and with one of 2026-07-28 there are no sessions.
	speaks = "2025-06-18"
	// silent is how long nothing can come before the connection counts as lost. CloudReady sends something each 15 seconds while it takes longer.
	silent = 90 * time.Second
	// largest is the most that one answer can have, such as one with pictures in it.
	largest = 64 << 20
)

// Chat is one connection. It connects by itself when it is first used, and again with a new key when CloudReady doesn't know it any more.
type Chat struct {
	Title   string // optional display name of the runtime; set before connecting
	host    agents.Host
	version string // of Outpost
	http    *http.Client
	numbers atomic.Int64
	changes atomic.Uint64
	release atomic.Pointer[string]
	silent  time.Duration
	pauses  []time.Duration
	turns   atomic.Pointer[Turns]

	saying sync.Mutex // held while it says something
	unsaid []unsaid

	mu      sync.Mutex // held while it connects
	address string     // with the key in it, so it is in no log and in no error
	used    bool       // the key in it has connected once, and doesn't again
	session string
	hello   Hello
}

// Hello is what CloudReady said when this connected.
type Hello struct {
	Instructions string         `json:"instructions"`
	Server       jsontext.Value `json:"serverInfo"`
	Capabilities struct {
		Experimental map[string]jsontext.Value `json:"experimental"`
	} `json:"capabilities"`
}

// Error is what CloudReady answered in place of a result.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	if e.Code == 0 { // a tool said it
		return e.Message
	}
	return fmt.Sprintf("%s (%d)", e.Message, e.Code)
}

var (
	// errAway says that a request surely never got to CloudReady, so it can be made again.
	errAway = errors.New("CloudReady can't be reached")
	// errLost says that CloudReady doesn't know this connection any more.
	errLost = errors.New("CloudReady ended this connection")
	// errRefused is about the agent, and no other key helps.
	errRefused = errors.New("CloudReady refused the agent")
)

// New doesn't connect yet.
func New(host agents.Host, address, version string) *Chat {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true // a compressed answer could hold back what comes
	// All requests share one line, also those after one that broke. When the network changed, nothing else tells for many minutes that it is dead
	transport.HTTP2 = &http.HTTP2Config{SendPingTimeout: 30 * time.Second, PingTimeout: 15 * time.Second}
	return &Chat{host: host, address: address, version: version, silent: silent, pauses: pauses, http: &http.Client{
		Transport: transport,
		// The key in the address must not end up elsewhere
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Close releases idle HTTP connections kept by this chat's transport.
func (c *Chat) Close() {
	if c == nil || c.http == nil {
		return
	}
	c.http.CloseIdleConnections()
}

type line struct {
	ID     jsontext.Value `json:"id"`
	Method string         `json:"method"`
	Result jsontext.Value `json:"result"`
	Error  *Error         `json:"error"`
}

// Hello connects when that hasn't happened yet.
func (c *Chat) Hello(ctx context.Context) (Hello, error) {
	_, _, hello, err := c.connect(ctx, "")
	return hello, err
}

// Ready is Hello for the start of an agent: like Listen, it waits while CloudReady can't be reached, and ends when ctx ends, when CloudReady refuses the agent, or after repeated other errors.
func (c *Chat) Ready(ctx context.Context) (Hello, error) {
	for try, other := 0, 0; ; try++ {
		back := c.host.Reconnected()
		hello, err := c.Hello(ctx)
		switch {
		case err == nil || ctx.Err() != nil:
			return hello, err
		case errors.Is(err, errRefused):
			return hello, &agents.Failure{Reason: protocol.Crashed, Err: err}
		case !errors.Is(err, errAway):
			if other++; other >= len(c.pauses) {
				return hello, err
			}
		}
		c.host.Log("The agent can't connect with its chat yet: %v", err)
		select {
		case <-ctx.Done():
			return hello, ctx.Err()
		case <-back:
		case <-time.After(c.pause(try)):
		}
	}
}

// connect gives the connection. With `lost`, that one doesn't count any more.
func (c *Chat) connect(ctx context.Context, lost string) (address, session string, hello Hello, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session != "" && c.session != lost {
		return c.address, c.session, c.hello, nil
	}
	c.session = ""
	for tries := 1; ; tries++ {
		if c.used {
			if c.address, err = c.host.NewKey(ctx); err != nil {
				return "", "", hello, err
			}
			c.used = false
		}
		info := map[string]string{"name": "outpost", "version": c.version}
		if c.Title != "" {
			info["title"] = c.Title
		}
		said, session, err := c.ask(ctx, c.address, "", "initialize", map[string]any{"protocolVersion": speaks, "capabilities": map[string]any{}, "clientInfo": info})
		if err != nil && !errors.Is(err, errLost) {
			return "", "", hello, err // when that never got there, the key is still good
		}
		c.used = true
		if err == nil && json.Unmarshal(said, &hello) != nil {
			return "", "", hello, errors.New("CloudReady answered something that isn't known")
		}
		if session == "" { // whoever is refused gets no session, and the reason in the instructions
			if tries == 2 {
				return "", "", hello, fmt.Errorf("%w: %s", errRefused, hello.Instructions)
			}
			continue
		}
		c.session, c.hello = session, hello
		if response, err := c.post(ctx, c.address, session, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err == nil {
			response.Body.Close()
		}
		return c.address, session, hello, nil
	}
}

// Ask makes one request, and connects before it when that is needed.
func (c *Chat) Ask(ctx context.Context, method string, params any) (jsontext.Value, error) {
	lost := ""
	for {
		address, session, _, err := c.connect(ctx, lost)
		if err != nil {
			return nil, err
		}
		result, _, err := c.ask(ctx, address, session, method, params)
		if !errors.Is(err, errLost) || lost != "" {
			return result, err
		}
		c.host.Log("The agent lost its chat, and continues with a new key")
		lost = session
	}
}

func (c *Chat) ask(ctx context.Context, address, session, method string, params any) (_ jsontext.Value, made string, err error) {
	ctx, over := context.WithCancel(ctx)
	defer over()
	id := c.numbers.Add(1)
	quiet := time.AfterFunc(c.silent, over)
	defer quiet.Stop()
	response, err := c.post(ctx, address, session, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	switch s := response.StatusCode; {
	case s == http.StatusNotFound:
		return nil, "", errLost
	case s == http.StatusBadGateway, s == http.StatusServiceUnavailable, s == http.StatusTooManyRequests:
		return nil, "", fmt.Errorf("%w: it answered %s", errAway, response.Status)
	case s == http.StatusBadRequest, s == http.StatusRequestEntityTooLarge:
		return nil, "", &Error{s, "CloudReady doesn't take it: " + http.StatusText(s)}
	case s != http.StatusOK:
		return nil, "", fmt.Errorf("CloudReady answered %s", response.Status)
	}
	body := bufio.NewReaderSize(io.LimitReader(&watched{response.Body, func() { quiet.Reset(c.silent) }}, largest), 1<<16)
	mine := func(l line) bool { return l.Method == "" && string(l.ID) == fmt.Sprint(id) }
	var l line
	if kind, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type")); kind == "text/event-stream" {
		l, err = c.events(ctx, body, address, session, mine)
	} else {
		var data []byte
		if data, err = io.ReadAll(body); err == nil {
			_, err = loose.Unmarshal(data, &l)
		}
		if err == nil && !mine(l) {
			err = errors.New("CloudReady answered something else")
		}
	}
	if err != nil {
		return nil, "", fmt.Errorf("the answer of CloudReady didn't come: %w", err)
	}
	if l.Error != nil {
		return nil, "", l.Error
	}
	return l.Result, response.Header.Get("Mcp-Session-Id"), nil
}

// watched tells of each piece that comes.
type watched struct {
	io.Reader
	came func()
}

func (w *watched) Read(p []byte) (int, error) {
	n, err := w.Reader.Read(p)
	if n > 0 {
		w.came()
	}
	return n, err
}

// events reads a stream until the answer is there. On the way, CloudReady asks whether anyone is still here.
func (c *Chat) events(ctx context.Context, from *bufio.Reader, address, session string, mine func(line) bool) (line, error) {
	var data []byte
	for {
		text, err := from.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return line{}, err
		}
		text = bytes.TrimRight(text, "\r\n")
		if part, ok := bytes.CutPrefix(text, []byte("data:")); ok {
			data = append(append(data, bytes.TrimPrefix(part, []byte(" "))...), '\n')
			continue
		}
		if len(text) > 0 || len(data) == 0 { // a comment, another field, or the end of nothing
			continue
		}
		var l line
		_, err = loose.Unmarshal(data, &l)
		data = nil
		switch {
		case err != nil:
			continue
		case l.Method == "notifications/tools/list_changed":
			c.changes.Add(1)
		case mine(l):
			return l, nil
		case l.Method == "ping" && len(l.ID) > 0:
			response, err := c.post(ctx, address, session, map[string]any{"jsonrpc": "2.0", "id": l.ID, "result": map[string]any{}})
			if err != nil {
				return line{}, err
			}
			response.Body.Close()
		}
	}
}

func (c *Chat) post(ctx context.Context, address, session string, what any) (*http.Response, error) {
	body, err := loose.Marshal(what)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("the address of the chat isn't one") // without it, because the key is in it
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("User-Agent", "outpost/"+c.version)
	if turns := c.turns.Load(); turns != nil {
		request.Header.Set("X-CloudReady-Turn-Session", turns.session)
	}
	if session != "" {
		request.Header.Set("Mcp-Session-Id", session)
		request.Header.Set("Mcp-Protocol-Version", speaks)
	}
	response, err := c.http.Do(request)
	if err == nil {
		return response, nil
	}
	var why *url.Error // has the address in it
	if errors.As(err, &why) {
		err = why.Err
	}
	var dial *net.OpError
	if errors.As(err, &dial) && dial.Op == "dial" {
		return nil, fmt.Errorf("%w: %s", errAway, strings.TrimPrefix(dial.Error(), "dial "))
	}
	return nil, fmt.Errorf("the connection with CloudReady broke: %w", err)
}
