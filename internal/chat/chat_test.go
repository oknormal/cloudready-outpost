package chat

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/agents"
)

// cloud is a CloudReady without a network, so that the clock of a test can be one that nobody waits for. It answers each call of a tool with a status,
// and what comes after that is the result.
type cloud func(tool string) (status int, result string)

func (c cloud) RoundTrip(r *http.Request) (*http.Response, error) {
	var m struct {
		ID     int `json:"id"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if err := json.UnmarshalRead(r.Body, &m); err != nil {
		return nil, err
	}
	status, result := c(m.Params.Name)
	return &http.Response{StatusCode: status, Status: fmt.Sprint(status), Header: http.Header{"Content-Type": {"application/json"}}, Request: r,
		Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, m.ID, result)))}, nil
}

type host struct{ agents.Host }

func (host) Log(string, ...any)           {}
func (host) Reconnected() <-chan struct{} { return nil }
func (host) Notified() <-chan struct{}    { return nil }

func connected(answers cloud) *Chat {
	c := New(host{}, "https://cloudready.example/mcp/KEY", "1")
	c.http.Transport, c.session = answers, "session"
	return c
}

const recorded = `{"_meta":{"cloudready.dev/turns":"recorded","cloudready.dev/usage":"recorded"}}`
