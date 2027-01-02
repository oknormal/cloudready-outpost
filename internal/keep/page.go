package keep

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/browser"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// ShowPage is the tool with which an agent shows a page to the person. All it can say is a port.
const ShowPage = "show_page"

var pageTool = func() tool {
	t := tool{Name: ShowPage, Description: "Shows a page of your server to the person, in a window on their computer. " +
		"There is one window for you: with this again, it shows the page anew. Tell them in the chat what they see."}
	t.Input.Type, t.Input.Required = "object", []string{"port"}
	t.Input.Properties = map[string]property{"port": {Type: "integer", Description: "One of OUTPOST_PORTS, where your server listens."}}
	return t
}()

// Page is the window of an agent. It is the same one after the agent was started again, so that it still counts that the person closed it.
type Page struct {
	host   agents.Host
	window *browser.Browser

	mu   sync.Mutex
	seen map[string]bool // messages of the person
}

// NewPage gives nil when the person doesn't want such a window, or when there can't be one. An agent of someone else has none: it would be on the screen
// of the wrong person.
func (k *Keeper) NewPage(job agents.Job, host agents.Host, work string, at *Project) *Page {
	if !k.shows(job) {
		return nil
	}
	s := job.Settings
	return &Page{host: host, seen: map[string]bool{}, window: browser.New(browser.Config{
		Dir: filepath.Join(work, "window"), Localhost: s.BrowserLocalhost, Internet: s.BrowserInternet, Log: host.Log, Screen: k.Screen, Helper: k.Self,
		Closed: []string{k.Store.Folder, job.Folder},
		Ask: func(ctx context.Context, website string) (bool, error) {
			said, err := host.Ask(ctx, protocol.AskedBrowserInternet, website, at.Now())
			return said.Allow, err
		},
	})}
}

// shows says whether there is one.
func (k *Keeper) shows(job agents.Job) bool {
	is := job.Settings.BrowserLocalhost
	return job.By == "" && job.Helps == "" && k.Screen != nil && browser.Supported && job.Sandbox == protocol.SandboxOn && (is == settings.OwnPorts || is == settings.AllPorts)
}

func (p *Page) Attach(s browser.Server) { p.window.Attach(s) }

func (p *Page) Detach() {
	p.host.Page(nil)
	p.window.Detach()
}

// said finds what the person said in a result of listen. CloudReady writes "<" in their words in another way, and what else comes from there has other
// names, so nothing else looks like this.
var said = regexp.MustCompile(`<message [^<>]*\bid="([^"<>]+)"`)

// Heard looks for new messages of the person. The result of a tool comes from the agent's program itself: neither a command nor the model can make one up.
func (p *Page) Heard(content jsontext.Value) {
	var texts []string
	var blocks []struct {
		Text string `json:"text"`
	}
	var one string
	if json.Unmarshal(content, &one) == nil {
		texts = append(texts, one)
	} else if json.Unmarshal(content, &blocks) == nil {
		for _, b := range blocks {
			texts = append(texts, b.Text)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, text := range texts {
		for _, m := range said.FindAllStringSubmatch(text, -1) {
			if !p.seen[m[1]] {
				p.seen[m[1]] = true
				p.window.Heard()
			}
		}
	}
}

func (a *Agent) wantedPage(input jsontext.Value) (port int, err error) {
	if a.Page == nil {
		return 0, errors.New("there is no window for pages here")
	}
	var w struct {
		Port *int `json:"port"`
	}
	if err := json.Unmarshal(input, &w, json.RejectUnknownMembers(true)); err != nil || w.Port == nil {
		return 0, errors.New("this tool takes the number of a port, and nothing else")
	}
	return *w.Port, nil
}

func (a *Agent) show(input jsontext.Value) (string, error) {
	port, err := a.wantedPage(input)
	if err != nil {
		return "", err
	}
	text, err := a.Page.window.Show(port)
	if a.Page.window.Asked() {
		a.Host.Page(a.Page.window.Open)
	}
	return text, err
}
