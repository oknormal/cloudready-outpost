package browser

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// The names of the tools with which an agent opens its browser and gives it back. They are in texts here too.
const (
	OpenTool  = "browser"
	CloseTool = "close_browser"
)

// AgentConfig is a browser that an agent uses itself: Outpost starts it in the same kind of sandbox as the window of a page, and the agent connects to it over
// the Chrome DevTools Protocol.
type AgentConfig struct {
	// Dir is an empty folder for each browser. Agents must not get at it.
	Dir string
	// Window is for one that the person sees and signs in to. Otherwise it is headless.
	Window bool
	// Profile is the folder that keeps what the browser keeps. Without it, that is empty each time and only in memory. Only one browser can have it at a time.
	Profile string
	// Sites are the websites that the agent can reach. The browser reaches no others.
	Sites filter.Config
	// Log, Screen, Closed, Helper and Program are as in Config.
	Log             func(format string, values ...any)
	Screen          func() []string
	Closed          []string
	Helper, Program string
	// May says whether the agent may still have it. It is asked again and again while the browser is open.
	May func() bool
	// Begins is asked before each start, and can refuse it. Ended hears that the browser is gone, after all of it is: because of Close or Yield, because nobody used it, or because the person closed its window.
	Begins func() error
	Ended  func()
	// Rests is how long nobody has to be connected before Yield gives it up. It is only for tests: without it, that is `idle`.
	Rests time.Duration
}

// ForAgent is that browser. It is a sandbox.Way: Serve answers what the agent sends to its address, also while no browser is open.
type ForAgent struct {
	config AgentConfig
	http   *http.Server

	opening sync.Mutex
	mu      sync.Mutex
	server  Server
	secret  string
	tools   *devtools
	guarded *guarded
	cleared chan struct{}
	yielded bool // and the agent wasn't told yet
	life    context.Context
	end     context.CancelFunc
}

// kind is what one browser has that others don't.
type kind struct {
	screen  bool
	profile string // a folder of this computer that stays, in place of one in memory
}

// idle is how long a browser stays without a client. Another agent may be waiting for it.
var idle = 30 * time.Minute

// idleWindow is the same for a window that no other agent asks for. An agent disconnects and waits there until the person signed in, and that can take them a
// while.
var idleWindow = 12 * time.Hour

func NewForAgent(c AgentConfig) *ForAgent {
	b := &ForAgent{config: c}
	b.life, b.end = context.WithCancel(context.Background())
	b.http = &http.Server{ReadHeaderTimeout: time.Minute, IdleTimeout: time.Minute, MaxHeaderBytes: 1 << 16, ErrorLog: log.New(io.Discard, "", 0), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		secret, tools := b.secret, b.tools
		b.mu.Unlock()
		answerTo(w, r, secret, tools)
	})}
	return b
}

// Serve answers on a listener until that is closed.
func (b *ForAgent) Serve(l net.Listener) error { return b.http.Serve(l) }

// Attach gives the ports of the agent, which its browser can open too. Without it, no server of this computer can be reached.
func (b *ForAgent) Attach(s Server) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.server = s
}

type nothing struct{}

func (nothing) Ports() []int { return nil }
func (nothing) Dial(context.Context, int) (net.Conn, error) {
	return nil, errors.New("this agent has no ports")
}

// Open starts the browser, unless it is there, and gives what comes after the port in its address.
func (b *ForAgent) Open(ctx context.Context) (path string, was bool, err error) {
	b.opening.Lock()
	defer b.opening.Unlock()
	b.mu.Lock()
	w, tools, cleared := b.guarded, b.tools, b.cleared
	b.mu.Unlock()
	if b.life.Err() != nil {
		return "", false, errors.New("the agent doesn't run")
	}
	if b.config.May != nil && !b.config.May() {
		return "", false, errors.New("agents may not use a browser here any more")
	}
	if w != nil {
		select {
		case <-w.gone():
		default:
			if tools.wanted() {
				b.mu.Lock()
				defer b.mu.Unlock()
				return "/" + b.secret, true, nil
			}
		}
		<-cleared
	}
	if b.config.Begins != nil {
		if err := b.config.Begins(); err != nil {
			return "", false, err
		}
	}
	if err := b.start(ctx); err != nil {
		if b.config.Ended != nil {
			b.config.Ended()
		}
		os.RemoveAll(b.config.Dir)
		b.config.Log("The browser for the agent couldn't be opened: %v", err)
		var p Problem
		if errors.As(err, &p) || errors.Is(err, ErrNone) {
			return "", false, fmt.Errorf("the browser can't be opened on this computer: %w. Tell the person", err)
		}
		return "", false, errors.New("the browser couldn't be opened. The log of Outpost says why")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return "/" + b.secret, false, nil
}

func (b *ForAgent) start(ctx context.Context) (err error) {
	c := b.config
	ctx, done := context.WithTimeout(ctx, 45*time.Second)
	defer done()
	defer context.AfterFunc(b.life, done)()
	if err := os.RemoveAll(c.Dir); err != nil {
		return err
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return err
	}
	if c.Profile != "" {
		if err := os.MkdirAll(c.Profile, 0o700); err != nil {
			return err
		}
		for _, name := range []string{"SingletonLock", "SingletonSocket", "SingletonCookie"} { // of a browser that didn't end by itself
			os.Remove(filepath.Join(c.Profile, name))
		}
	}
	b.mu.Lock()
	server := b.server
	b.mu.Unlock()
	if server == nil {
		server = nothing{}
	}
	sites := c.Sites
	if refused := sites.Refused; refused != nil {
		sites.Refused = func(r filter.Refusal) {
			if !filter.On(itself, r.Name) {
				refused(r)
			}
		}
	}
	w := &guarded{done: make(chan struct{})}
	defer func() {
		if err != nil {
			w.close()
		}
	}()
	if err := w.guardForAgent(ctx, Config{Dir: c.Dir, Localhost: settings.OwnPorts, Log: c.Log, Screen: c.Screen, Closed: c.Closed, Helper: c.Helper, Program: c.Program, sites: &sites}, server,
		kind{screen: c.Window, profile: c.Profile}); err != nil {
		return err
	}
	tools := newDevtools(w.in, w.out, !c.Window)
	if err := tools.begin(); err != nil {
		return w.why(err)
	}
	if c.Window {
		w.appears()
	}
	c.Log("Opened a browser for the agent")
	cleared := make(chan struct{})
	b.mu.Lock()
	b.secret, b.tools, b.guarded, b.cleared = rand.Text(), tools, w, cleared
	b.mu.Unlock()
	go func() {
		most := idle
		if c.Window {
			most = idleWindow
		}
		look := time.NewTicker(min(most, 5*time.Second))
		defer look.Stop()
	open:
		for {
			select {
			case <-w.gone():
				break open
			case <-tools.enough:
				break open
			case <-tools.over:
				break open
			case <-look.C:
				if tools.unused(most) {
					c.Log("The browser of the agent wasn't used for a while")
					break open
				}
				if c.May != nil && !c.May() {
					c.Log("The browser of the agent was taken away in the settings")
					break open
				}
			}
		}
		b.finish(w, tools)
		b.mu.Lock()
		b.secret, b.tools, b.guarded = "", nil, nil
		b.mu.Unlock()
		c.Log("The browser of the agent is closed")
		if c.Ended != nil {
			c.Ended()
		}
		close(cleared)
	}()
	return nil
}

// finish lets a browser with a profile that stays write that first.
func (b *ForAgent) finish(w *guarded, tools *devtools) {
	if b.config.Profile != "" {
		tools.tell("", "Browser.close", nil)
		select {
		case <-w.gone():
		case <-time.After(5 * time.Second):
		}
	}
	w.close()
	os.RemoveAll(b.config.Dir)
}

// Close gives the browser back. It says whether there was one, and returns when nothing of it is left.
func (b *ForAgent) Close() bool {
	b.opening.Lock()
	defer b.opening.Unlock()
	b.mu.Lock()
	w, tools, cleared := b.guarded, b.tools, b.cleared
	b.secret = "" // nobody comes in from now on
	b.mu.Unlock()
	if w == nil {
		return false
	}
	tools.finish()
	<-cleared
	return true
}

// Yield is for another agent that wants the browser: it closes this one when nobody was connected to it for a while. It says whether it did, and returns when
// nothing of it is left. It never waits for an agent that opens or closes the browser right now, which is using it then.
func (b *ForAgent) Yield() bool {
	if !b.opening.TryLock() {
		return false
	}
	defer b.opening.Unlock()
	b.mu.Lock()
	w, tools, cleared := b.guarded, b.tools, b.cleared
	b.mu.Unlock()
	if w == nil || !tools.unused(cmp.Or(b.config.Rests, idle)) {
		return false
	}
	b.mu.Lock()
	b.secret, b.yielded = "", true
	b.mu.Unlock()
	b.config.Log("Another agent needs the browser, and nobody used that of this one for a while")
	<-cleared
	return true
}

// Yielded says once that the browser of this agent went to another one since the last time.
func (b *ForAgent) Yielded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	was := b.yielded
	b.yielded = false
	return was
}

// End is Close for good, because the agent ended.
func (b *ForAgent) End() {
	b.end()
	b.Close()
	b.http.Close()
}
