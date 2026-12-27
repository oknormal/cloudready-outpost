package sandbox

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
)

// answering is what Outpost has for an agent on BrowserPort. The package browser has the real one.
type answering struct{}

func (answering) Serve(l net.Listener) error {
	return http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "the browser") }))
}

func TestTheWayToTheBrowser(t *testing.T) {
	ask := fmt.Sprintf("curl --noproxy '*' -sS -m 5 http://127.0.0.1:%d/", BrowserPort)
	for name, change := range map[string]func(*Config){
		"with the internet": func(*Config) {}, "without": func(c *Config) { c.Internet = Never }, "with a list": func(c *Config) { listed(c, nil, "http://localhost:1") },
	} {
		t.Run(name, func(t *testing.T) {
			_, c := computer(t)
			change(&c)
			none := start(t, c)
			none.fails(ask)

			c.Dir, c.Browser = c.Dir+"-with", answering{}
			a := start(t, c)
			if got := a.works(ask); !strings.HasSuffix(got, "the browser") {
				t.Error(got)
			}
			if got := get(fmt.Sprintf("http://127.0.0.1:%d/", BrowserPort)); got != "" {
				t.Error("it is open for this computer:", got)
			}
			none.fails(ask)
			a.fails(lend(t, a, ask, c.Folder)) // a command with a login has nothing to do in a browser
			a.works("true")
			a.works(ask)
		})
	}
}
