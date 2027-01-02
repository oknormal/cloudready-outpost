package chat

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// CloudReady cuts long texts by their UTF-16 units too, which leaves one half of an emoji.
func TestHalfAnEmojiFromCloudReady(t *testing.T) {
	for kind, line := range map[string]string{"application/json": "%s", "text/event-stream": "event: message\ndata: %s\n\n"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", kind)
			fmt.Fprintf(w, line, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"Look \ud83d"}]}}`)
		}))
		defer server.Close()
		c := &Chat{http: server.Client(), address: server.URL, session: "s", silent: time.Minute}
		heard, _, err := c.listen(t.Context(), nil)
		if err != nil || heard.text() != "Look \ufffd" || !strings.Contains(string(heard.Content), "Look \ufffd") {
			t.Errorf("%s: %q, %v", kind, heard.Content, err)
		}
	}
}
