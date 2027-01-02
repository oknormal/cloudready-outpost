package browser

import (
	"encoding/json/jsontext"
	"strings"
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
		// What the person copied in another program
		{"Input.dispatchKeyEvent", `{"type":"rawKeyDown","modifiers":2,"windowsVirtualKeyCode":86,"key":"v","code":"KeyV"}`, "Input.insertText", false},
		{"Input.dispatchKeyEvent", `{"type":"rawKeyDown","modifiers":10,"windowsVirtualKeyCode":86}`, "Input.insertText", false},
		{"Input.dispatchKeyEvent", `{"type":"rawKeyDown","modifiers":2.0,"windowsVirtualKeyCode":8.6e1}`, "Input.insertText", false},
		{"Input.dispatchKeyEvent", `{"type":"keyDown","modifiers":4,"windowsVirtualKeyCode":86}`, "Input.insertText", false},
		{"Input.dispatchKeyEvent", `{"type":"rawKeyDown","modifiers":8,"windowsVirtualKeyCode":45,"key":"Insert"}`, "Input.insertText", false},
		{"Input.dispatchKeyEvent", `{"type":"rawKeyDown","windowsVirtualKeyCode":65,"commands":["selectAll","paste"]}`, "Input.insertText", false},
		{"Input.dispatchKeyEvent", `{"type":"rawKeyDown","commands":["Paste:"]}`, "Input.insertText", false},
		{"Input.dispatchKeyEvent", `{"type":"rawKeyDown","commands":["PasteGlobalSelection"]}`, "Input.insertText", false},
		{"Input.dispatchKeyEvent", `{"type":"rawKeyDown","modifiers":"2","windowsVirtualKeyCode":86}`, "doesn't understand", false},
		{"Input.dispatchKeyEvent", `{"type":"rawKeyDown","modifiers":0,"modifiers":2,"windowsVirtualKeyCode":86}`, "doesn't understand", false},
		{"Input.dispatchMouseEvent", `{"type":"mousePressed","x":1,"y":1,"button":"middle","clickCount":1}`, "Input.insertText", false},
		{"Input.dispatchMouseEvent", `{"type":"mouseReleased","x":1,"y":1,"button":"middle"}`, "Input.insertText", false},
		{"Input.emulateTouchFromMouseEvent", `{"type":"mousePressed","x":1,"y":1,"button":"middle"}`, "Input.insertText", false},
		{"Input.dispatchKeyEvent", `{"type":"keyDown","modifiers":8,"windowsVirtualKeyCode":86,"text":"V"}`, `{"type":"keyDown","modifiers":8,"windowsVirtualKeyCode":86,"text":"V"}`, true},
		{"Input.dispatchKeyEvent", `{"type":"rawKeyDown","modifiers":2,"windowsVirtualKeyCode":67,"commands":["copy"]}`, `{"type":"rawKeyDown","modifiers":2,"windowsVirtualKeyCode":67,"commands":["copy"]}`, true},
		{"Input.dispatchKeyEvent", `{"type":"rawKeyDown","modifiers":2,"windowsVirtualKeyCode":45}`, `{"type":"rawKeyDown","modifiers":2,"windowsVirtualKeyCode":45}`, true},
		{"Input.dispatchMouseEvent", `{"type":"mouseMoved","x":1,"y":1,"button":"none","buttons":4}`, `{"type":"mouseMoved","x":1,"y":1,"button":"none","buttons":4}`, true},
		{"Input.insertText", `{"text":"paste"}`, `{"text":"paste"}`, true},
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
