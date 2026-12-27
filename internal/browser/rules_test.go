package browser

import (
	"encoding/json/jsontext"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// What a real browser does with it is in TestWhatAnAgentCanSay.
func TestPermit(t *testing.T) {
	kindOf := func(id string) string {
		return map[string]string{"P": "page", "B": "browser", "W": "webview", "S": page{Type: "page", URL: "chrome://settings/"}.kind()}[id]
	}
	for _, c := range []struct {
		method, params string
		want           string // what is passed on, or a part of why nothing is
		ok             bool
	}{
		{"Runtime.evaluate", `{"expression":"1"}`, `{"expression":"1"}`, true},
		{"Page.captureScreenshot", ``, ``, true},
		{"Page.navigate", `{"url":"https://example.com"}`, `{"url":"https://example.com"}`, true},
		{"Page.navigate", `{"url":"file:///etc/passwd"}`, "only lets agents open", false},
		{"Page.navigate", `{"url":"https://a","url":"file:///"}`, "doesn't understand", false},
		{"Page.navigate", `[]`, "doesn't understand", false},
		{"Target.createTarget", `{"url":"about:blank","hidden":true}`, "hidden", false},
		{"Target.closeTarget", `{"targetId":"P"}`, `{"targetId":"P"}`, true},
		{"Target.closeTarget", `{"targetId":"B"}`, "No target", false},
		{"Target.attachToTarget", `{"flatten":true,"targetId":"P"}`, `{"flatten":true,"targetId":"P"}`, true},
		{"Target.attachToTarget", `{"targetId":"P"}`, "flatten", false},
		{"Target.attachToTarget", `{"flatten":true,"targetId":"S"}`, "No target", false},
		{"Target.attachToTarget", `{"flatten":true,"targetId":"W"}`, "No target", false},
		{"Target.attachToTarget", `{"flatten":true,"targetId":"gone"}`, "No target", false},
		{"Network.getCookies", ``, "Cookies are for nobody", false},
		{"Network.someNewCookieThing", ``, "Cookies are for nobody", false},
		{"Fetch.continueRequest", `{"requestId":"1","method":"POST"}`, `{"requestId":"1","method":"POST"}`, true},
		{"Fetch.continueRequest", `{"requestId":"1"}`, `{"requestId":"1"}`, true},
		{"Fetch.continueRequest", `{"requestId":"1","method":"trace"}`, "with TRACE", false},
		{"Fetch.continueRequest", `{"method":"GET","method":"TRACE"}`, "doesn't understand", false},
		{"Network.continueInterceptedRequest", `{"method":"TRACE"}`, "with TRACE", false},
		{"Browser.close", ``, "give the browser back with the tool close_browser", false},
		{"Security.setIgnoreCertificateErrors", `{"ignore":false}`, `{"ignore":false}`, true},
		{"Security.setIgnoreCertificateErrors", `{"ignore":true}`, "doesn't let agents use", false},
		{"SomethingNew.do", ``, "doesn't let agents use SomethingNew.do", false},
		{"Browser", ``, "doesn't let", false},
		{"", ``, "doesn't let", false},
	} {
		got, err := permit(c.method, jsontext.Value(c.params), kindOf)
		if err == nil != c.ok || c.ok && string(got) != c.want || !c.ok && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %s: %s, %v", c.method, c.params, got, err)
		}
	}
	// What a client asks for comes after what isn't for agents
	got, err := permit("Target.getTargets", jsontext.Value(`{"filter":[{"type":"browser"},{}]}`), kindOf)
	if err != nil || !strings.HasPrefix(string(got), `{"filter":[{"exclude":true,"type":"browser"}`) && !strings.HasPrefix(string(got), `{"filter":[{"type":"browser","exclude":true}`) || !strings.HasSuffix(string(got), `{"type":"browser"},{}]}`) {
		t.Error(string(got), err)
	}
}

func TestCookiesAreTakenOut(t *testing.T) {
	got, ok := blank(jsontext.Value(`{"headers":{"Accept":"a","cookie":"SECRET","Set-Cookie":"SECRET"},"headersText":"Cookie: SECRET","associatedCookies":[{"cookie":{"value":"SECRET"}}],
		"responseHeaders":[{"name":"SET-COOKIE","value":"SECRET"},{"name":"Server","value":"b"}],"redirectResponse":{"requestHeaders":{"Cookie":"SECRET"},"requestHeadersText":"SECRET"}}`))
	if text := string(got); !ok || strings.Contains(text, "SECRET") || !strings.Contains(text, `"Accept":"a"`) || !strings.Contains(text, `"Server"`) {
		t.Error(text)
	}
	if _, ok := blank(jsontext.Value(`{"headers`)); ok {
		t.Error("something that nobody understands is passed on")
	}
}

// A program that never reads can't fill the memory of Outpost, however many of them there are.
func TestWhatClientsAreBehind(t *testing.T) {
	var all atomic.Int64
	client := func() *visitor {
		c := &visitor{all: &all}
		c.more = sync.NewCond(&c.mu)
		return c
	}
	first, second := client(), client()
	large := make([]byte, mostWaits/2-100)
	first.put(inText, large)
	second.put(inText, large)
	if first.closed || second.closed {
		t.Fatal("dropped too early")
	}
	second.put(inText, large)
	if first.closed || !second.late {
		t.Error("it isn't dropped")
	}
	second.drop()
	second.put(inText, large)
	if all.Load() != first.waits || second.queue != nil {
		t.Error(all.Load(), first.waits)
	}
	first.drop()
	if all.Load() != 0 {
		t.Error(all.Load())
	}
}
