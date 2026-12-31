package link

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestPreferencesNegotiateProductScopeOnly(t *testing.T) {
	l := &Link{}
	for _, tc := range []struct {
		speaks  string
		allowed bool
	}{{"[10]", true}, {"[9,10]", true}, {"[9]", false}} {
		r := &http.Response{StatusCode: 409, Body: io.NopCloser(strings.NewReader("{\"speaks\":" + tc.speaks + "}"))}
		err := l.greeted(r, protocol.Preferences)
		if _, ok := err.(olderError); ok != tc.allowed || ok && err != olderError(protocol.ProductScoped) {
			t.Fatal(tc.speaks, err)
		}
	}
}
