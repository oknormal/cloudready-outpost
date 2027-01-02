package fake

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Chat is CloudReady as an agent sees it: the MCP server of one chat, whose `listen` waits for what the test says.
type Chat struct {
	*httptest.Server
	mu           sync.Mutex
	keys         map[string]bool   // those that can connect, once
	sessions     map[string]string // with their keys
	said         []string          // each call of a tool but listen: its name and what it was called with
	waiting      []Said
	came         chan struct{}
	listens      int
	listenArgs   string
	open         int // the listens that wait now
	pings        int
	number       int
	Clients      []string // the names of those that connected
	down         bool
	turns        bool
	noBackground bool
	usage        bool
	loseUsage    bool
	deliveries   int
	release      string
	flake        bool
}

// Said is what a listen gives. Words are what it says for an agent without tools, see chat.Said.
type Said struct {
	Gives, Text string
	Words       map[string]any
}

func NewChat(t *testing.T, keys ...string) *Chat {
	c := &Chat{keys: map[string]bool{}, sessions: map[string]string{}, came: make(chan struct{})}
	for _, k := range keys {
		c.keys[k] = true
	}
	c.Server = httptest.NewServer(c)
	t.Cleanup(func() { c.CloseClientConnections(); c.Close() })
	return c
}

// Address is that of the chat with a key, which counts from now on.
func (c *Chat) Address(key string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keys[key] = true
	return c.URL + "/mcp/" + key
}

// ReleaseTools says that the tools of CloudReady are others now, as after a deploy.
func (c *Chat) ReleaseTools(release string, flake bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.release, c.flake = release, flake
}

// Say is a message of the person.
func (c *Chat) Say(text string) {
	c.Tell(map[string]any{"text": text}, "<message id=\"m\" type=\"text\">\n"+text+"\n</message>")
}

// Tell is anything else that is new, with what of it an agent without tools hears.
func (c *Chat) Tell(words map[string]any, text string) { c.give(Said{"message", text, words}) }

func (c *Chat) Give(gives, text string) { c.give(Said{gives, text, nil}) }

func (c *Chat) give(said Said) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waiting = append(c.waiting, said)
	close(c.came)
	c.came = make(chan struct{})
}

// Forget ends all connections, as when the server lost them.
func (c *Chat) Forget() {
	c.mu.Lock()
	clear(c.sessions)
	c.mu.Unlock()
	c.CloseClientConnections()
}

// Down has it answer nothing useful.
func (c *Chat) Down(is bool) {
	c.mu.Lock()
	c.down = is
	c.mu.Unlock()
	c.CloseClientConnections()
}

func (c *Chat) EnableTurns() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.turns = true
}

// NoBackground is a CloudReady that doesn't know yet that subagents can go on after a turn.
func (c *Chat) NoBackground() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.noBackground = true
}

func (c *Chat) EnableUsage() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.turns, c.usage = true, true
}

func (c *Chat) LoseFinalUsageAcknowledgement() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loseUsage = true
}

// Said is each call of a tool, such as `reply {"text":"Done"}`.
func (c *Chat) Said() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string{}, c.said...)
}

func (c *Chat) Listens() int { c.mu.Lock(); defer c.mu.Unlock(); return c.listens }

// ListenArgs are the arguments of the last listen.
func (c *Chat) ListenArgs() string { c.mu.Lock(); defer c.mu.Unlock(); return c.listenArgs }

// Gone waits until nobody listens any more. A listen whose agent has just ended can still take what is said next, and nobody hears it then.
func (c *Chat) Gone(t *testing.T) {
	t.Helper()
	Eventually(t, "nobody listens", func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.open == 0 })
}

func (c *Chat) Pings() int { c.mu.Lock(); defer c.mu.Unlock(); return c.pings }

func (c *Chat) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var m struct {
		ID     jsontext.Value `json:"id"`
		Method string         `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments jsontext.Value `json:"arguments"`
			Client    struct {
				Name string `json:"name"`
			} `json:"clientInfo"`
		} `json:"params"`
	}
	if err := json.UnmarshalRead(r.Body, &m); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	key, session := strings.TrimPrefix(r.URL.Path, "/mcp/"), r.Header.Get("Mcp-Session-Id")
	answer := func(result any) {
		w.Header().Set("Content-Type", "application/json")
		json.MarshalWrite(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
	}
	text := func(text string) map[string]any {
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.down:
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	case m.Method == "initialize":
		if c.keys[key] {
			c.keys[key] = false
			c.number++
			session = fmt.Sprintf("session%d", c.number)
			c.sessions[session] = key
			c.Clients = append(c.Clients, m.Params.Client.Name)
			w.Header().Set("Mcp-Session-Id", session)
			hello := map[string]any{"protocolVersion": "2025-06-18", "serverInfo": map[string]any{"name": "cloudready", "version": "1"}, "instructions": "Call `listen`."}
			if c.turns {
				experimental := map[string]any{"cloudready.dev/turns": map[string]any{"version": 1, "background": !c.noBackground}}
				if c.usage {
					experimental["cloudready.dev/usage"] = map[string]int{"version": 1}
				}
				hello["capabilities"] = map[string]any{"experimental": experimental}
			}
			answer(hello)
			return
		}
		answer(map[string]any{"protocolVersion": "2025-06-18", "serverInfo": map[string]any{"name": "cloudready", "version": "1"}, "instructions": "This key was used."})
		return
	case session == "" || c.sessions[session] != key:
		w.WriteHeader(http.StatusNotFound)
		return
	case len(m.ID) == 0:
		w.WriteHeader(http.StatusAccepted)
		return
	case m.Method == "": // the answer to a ping
		c.pings++
		w.WriteHeader(http.StatusAccepted)
		return
	case m.Method == "tools/list":
		tool := func(name, about string, takes map[string]any) any {
			return map[string]any{"name": name, "description": about, "inputSchema": map[string]any{"type": "object", "properties": takes}}
		}
		tools := []any{tool("listen", "Waits", map[string]any{}), tool("reply", "Says something", map[string]any{"text": map[string]any{"type": "string"}}),
			tool("sent_now", "For a hook", map[string]any{})}
		if c.usage {
			tools = append(tools, tool("report_usage", "For the runtime", map[string]any{}))
		}
		if c.flake {
			c.flake = false
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if c.release != "" {
			fields := map[string]any{"expression": map[string]string{"type": "string"}}
			if c.release != "cron" && c.release != "legacy-cron" {
				for _, key := range []string{"at", "retry", "resume"} {
					fields[key] = map[string]any{}
				}
			}
			tools = append(tools, tool("propose_schedule", c.release, fields))
		}
		answer(map[string]any{"tools": tools})
		return
	case m.Method != "tools/call":
		w.WriteHeader(http.StatusBadRequest)
		return
	case m.Params.Name != "listen":
		var usage struct {
			Session string `json:"session"`
			Final   bool   `json:"final"`
		}
		if m.Params.Name == "report_usage" && (!c.usage || json.Unmarshal(m.Params.Arguments, &usage) != nil ||
			usage.Session == "" || r.Header.Get("X-CloudReady-Turn-Session") != usage.Session) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		c.said = append(c.said, m.Params.Name+" "+string(m.Params.Arguments))
		if m.Params.Name == "simulate" { // as the real one, which can take most of a minute
			c.mu.Unlock()
			time.Sleep(time.Second)
			c.mu.Lock()
		}
		result := text("Done: " + m.Params.Name)
		if m.Params.Name == "report_turn" {
			result["_meta"] = map[string]string{"cloudready.dev/turns": "recorded"}
		}
		if m.Params.Name == "report_usage" {
			if c.loseUsage && usage.Final {
				c.loseUsage = false
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			result["_meta"] = map[string]string{"cloudready.dev/usage": "recorded"}
		}
		answer(result)
		return
	}
	c.listens++
	c.listenArgs = string(m.Params.Arguments)
	c.open++
	defer func() { c.open-- }()
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, ": keep-alive\n\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":\"there-1\",\"method\":\"ping\"}\n\n")
	w.(http.Flusher).Flush()
	for len(c.waiting) == 0 {
		came := c.came
		c.mu.Unlock()
		select {
		case <-came:
		case <-r.Context().Done():
		case <-time.After(time.Minute):
		}
		c.mu.Lock()
		if r.Context().Err() != nil || c.sessions[session] == "" {
			return
		}
	}
	next := c.waiting[0]
	c.waiting = c.waiting[1:]
	result := text(next.Text)
	meta := map[string]any{"cloudready.dev/listen": next.Gives}
	if c.release != "" && c.release != "legacy-cron" { // Legacy server sends no release marker or notification.
		meta["cloudready.dev/tools-release"] = c.release
	}
	if next.Words != nil {
		meta["cloudready.dev/said"] = next.Words
	}
	if c.turns {
		var asked struct {
			TurnSession string `json:"turn_session"`
		}
		if json.Unmarshal(m.Params.Arguments, &asked) == nil && asked.TurnSession != "" {
			c.deliveries++
			meta["cloudready.dev/delivery"] = map[string]string{"id": fmt.Sprintf("delivery-%d", c.deliveries)}
		}
	}
	result["_meta"] = meta
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
	fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)
}
