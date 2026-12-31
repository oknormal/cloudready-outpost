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

func TestAccountPolicySkipsPairedProtocolsOnDowngrade(t *testing.T) {
	l := &Link{}
	for _, tc := range []struct {
		speaks string
		want   int
	}{
		{"[9,10,11,12]", protocol.Naming}, {"[8,10,12]", protocol.Browsing},
		{"[10,11,12]", 0}, {"[13]", 0}, {"[2]", protocol.Oldest},
	} {
		r := &http.Response{StatusCode: 409, Body: io.NopCloser(strings.NewReader(`{"speaks":` + tc.speaks + `}`))}
		err := l.greeted(r, protocol.AccountPolicy)
		older, ok := err.(olderError)
		if ok != (tc.want != 0) || ok && int(older) != tc.want {
			t.Fatalf("%s: %v", tc.speaks, err)
		}
	}
}

func TestProductOnlyNeverDowngradesToPersonalIdentities(t *testing.T) {
	l := &Link{}
	for _, speaks := range []string{"[9,10,11,12,13]", "[12]", "[13]"} {
		r := &http.Response{StatusCode: 409, Body: io.NopCloser(strings.NewReader(`{"speaks":` + speaks + `}`))}
		if err := l.greeted(r, protocol.ProductOnly); err == nil {
			t.Fatal("accepted an older server")
		} else if _, ok := err.(olderError); ok {
			t.Fatal("downgraded product-only work", err)
		}
	}
}
