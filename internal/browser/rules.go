package browser

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
)

// What an agent can say to its browser over the Chrome DevTools Protocol. Everything about a page is open, because an agent can run scripts in it anyway.
// What reads out cookies and passwords, what is about the whole browser or this computer, and what gives a page files is closed.
//
// This isn't what keeps files and other servers away: the sandbox does that. It is about what is in the profile, where the person can be signed in.

// domains are open as a whole, but for what is in shut.
var domains = map[string]bool{
	"Accessibility": true, "Animation": true, "Audits": true, "CSS": true, "CacheStorage": true, "Console": true, "DOM": true, "DOMDebugger": true, "DOMSnapshot": true,
	"DOMStorage": true, "Debugger": true, "DeviceOrientation": true, "Emulation": true, "EventBreakpoints": true, "Fetch": true, "HeapProfiler": true, "IO": true,
	"IndexedDB": true, "Input": true, "Inspector": true, "LayerTree": true, "Log": true, "Media": true, "Network": true, "Overlay": true, "Page": true, "Performance": true,
	"PerformanceTimeline": true, "Profiler": true, "Runtime": true, "Schema": true, "Security": true, "ServiceWorker": true, "WebAudio": true,
}

// single are what is open of the other domains.
var single = map[string]bool{
	"Browser.getVersion": true, "Browser.getWindowForTarget": true, "Browser.getWindowBounds": true, "Browser.setWindowBounds": true, "Browser.setContentsSize": true,
	"Storage.getStorageKey": true, "Storage.getStorageKeyForFrame": true, "Storage.getUsageAndQuota": true,
	"Storage.trackCacheStorageForOrigin": true, "Storage.trackCacheStorageForStorageKey": true, "Storage.trackIndexedDBForOrigin": true, "Storage.trackIndexedDBForStorageKey": true,
	"Storage.untrackCacheStorageForOrigin": true, "Storage.untrackCacheStorageForStorageKey": true, "Storage.untrackIndexedDBForOrigin": true, "Storage.untrackIndexedDBForStorageKey": true,
	"Target.activateTarget": true, "Target.attachToTarget": true, "Target.autoAttachRelated": true, "Target.closeTarget": true, "Target.createBrowserContext": true,
	"Target.createTarget": true, "Target.detachFromTarget": true, "Target.disposeBrowserContext": true, "Target.getBrowserContexts": true, "Target.getTargetInfo": true,
	"Target.getTargets": true, "Target.setAutoAttach": true, "Target.setDiscoverTargets": true,
}

// shut are closed although their domain is open.
var shut = map[string]bool{
	"DOM.setFileInputFiles":                 true, // the profile is a file too
	"Page.setDownloadBehavior":              true,
	"Security.handleCertificateError":       true,
	"Security.setIgnoreCertificateErrors":   true,
	"Security.setOverrideCertificateErrors": true,
}

// ignored get an answer and do nothing, because clients call them at each start and end without that. Downloads are blocked by the policies.
var ignored = map[string]bool{"Browser.setDownloadBehavior": true}

// kinds are the targets that an agent can use. All of them are pages, or belong to one.
var kinds = []string{"page", "iframe", "worker", "service_worker", "shared_worker", "tab"}

// inner is the kind of a page of the browser itself, such as its settings or a menu. Those can do more than a page.
const inner = "browser"

func (p page) kind() string {
	for _, s := range []string{"chrome:", "chrome-untrusted:", "chrome-extension:", "devtools:", "edge:", "brave:", "view-source:"} {
		if strings.HasPrefix(p.URL, s) {
			return inner
		}
	}
	return p.Type
}

var schemes = []string{"http:", "https:", "about:", "data:", "blob:"}

func openAddress(address string) bool {
	return slices.ContainsFunc(schemes, func(s string) bool { return len(address) >= len(s) && strings.EqualFold(address[:len(s)], s) })
}

type fields map[string]jsontext.Value

func (f fields) text(name string) (s string) { json.Unmarshal(f[name], &s); return s }
func (f fields) is(name string) (b bool)     { json.Unmarshal(f[name], &b); return b }

// not come first in each filter for targets. What a client asks for comes after them.
var not = []string{"browser", "background_page", "webview", "other", "auction_worklet", "shared_storage_worklet", "assistive_technology"}

// permit says what is passed on for a call of an agent, or why nothing is. kindOf knows the targets.
func permit(method string, params jsontext.Value, kindOf func(target string) string) (jsontext.Value, error) {
	domain, _, _ := strings.Cut(method, ".")
	if !domains[domain] && !single[method] || shut[method] && !harmless(method, params) || strings.Contains(strings.ToLower(method), "cookie") {
		return nil, errors.New("Outpost doesn't let agents use " + clip(method) + closest(method))
	}
	switch method {
	case "Page.navigate", "Input.dispatchDragEvent":
	case "Fetch.continueRequest", "Network.continueInterceptedRequest":
		f := fields{}
		if len(params) > 0 && json.Unmarshal(params, &f) != nil {
			return nil, errors.New("Outpost doesn't understand the parameters")
		}
		// The answer to such a request has its headers in it, and those have the cookies
		if m := strings.TrimSpace(f.text("method")); strings.EqualFold(m, "TRACE") || strings.EqualFold(m, "TRACK") {
			return nil, errors.New("Outpost doesn't let agents send a request with " + strings.ToUpper(m))
		}
		return params, nil
	case "Input.dispatchKeyEvent", "Input.dispatchMouseEvent", "Input.emulateTouchFromMouseEvent":
		if p, err := pastes(params); err != nil {
			return nil, err
		} else if p {
			return nil, errors.New("Outpost doesn't let agents paste with keys, commands or the middle button, because that reads what the person copied elsewhere." +
				" Enter text with Input.insertText, and open a link in a new tab with Target.createTarget")
		}
		return params, nil
	default:
		if domain != "Target" && method != "Browser.getWindowForTarget" {
			return params, nil // as it is, which can be large
		}
	}
	f := fields{}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &f); err != nil {
			return nil, errors.New("Outpost doesn't understand the parameters")
		}
	}
	if id := f.text("targetId"); id != "" && !slices.Contains(kinds, kindOf(id)) {
		return nil, errors.New("No target with given id found")
	}
	switch method {
	case "Page.navigate", "Target.createTarget":
		if !openAddress(f.text("url")) {
			return nil, errors.New("Outpost only lets agents open addresses that begin with http:// or https://, about:blank, data: and blob:")
		}
		if f.is("hidden") {
			return nil, errors.New("Outpost doesn't let agents open hidden pages")
		}
	case "Input.dispatchDragEvent":
		var data struct {
			Files jsontext.Value `json:"files"`
		}
		if json.Unmarshal(f["data"], &data) != nil || len(data.Files) > 0 && string(data.Files) != "null" && string(data.Files) != "[]" {
			return nil, errors.New("Outpost doesn't let agents give files to a page in this way" + closest("DOM.setFileInputFiles"))
		}
	case "Target.attachToTarget", "Target.setAutoAttach":
		if !f.is("flatten") && (method == "Target.attachToTarget" || f.is("autoAttach")) {
			return nil, errors.New("Outpost only knows sessions with flatten: true")
		}
	}
	switch method {
	case "Target.getTargets", "Target.setAutoAttach", "Target.setDiscoverTargets", "Target.autoAttachRelated":
		filter := []any{}
		for _, kind := range not {
			filter = append(filter, map[string]any{"type": kind, "exclude": true})
		}
		if given := f["filter"]; len(given) > 0 && string(given) != "null" {
			var more []any
			if json.Unmarshal(given, &more) != nil {
				return nil, errors.New("Outpost doesn't understand the filter")
			}
			filter = append(filter, more...)
		} else {
			filter = append(filter, map[string]any{"type": "tab", "exclude": true}, map[string]any{})
		}
		if method != "Target.setDiscoverTargets" || f.is("discover") { // the browser refuses a filter without that
			var err error
			if f["filter"], err = json.Marshal(filter); err != nil {
				return nil, err
			}
		}
	}
	return json.Marshal(f, json.Deterministic(true))
}

// pastes says whether a key or a button makes the browser paste. That reads the clipboard of the whole screen, or what is selected in any program, and the
// setting for the clipboard in policies doesn't count for it. Chrome goes by the number of a key, not by its name.
func pastes(params jsontext.Value) (bool, error) {
	const v, insert = 86, 45
	const control, meta, shift = 2, 4, 8
	var p struct {
		Button    string   `json:"button"`
		Commands  []string `json:"commands"`
		Key       float64  `json:"windowsVirtualKeyCode"`
		Modifiers float64  `json:"modifiers"`
	}
	if len(params) > 0 && json.Unmarshal(params, &p) != nil {
		return false, errors.New("Outpost doesn't understand the parameters")
	}
	with := int(p.Modifiers)
	return p.Button == "middle" || p.Key == v && with&(control|meta) != 0 || p.Key == insert && with&shift != 0 ||
		slices.ContainsFunc(p.Commands, func(c string) bool { return strings.Contains(strings.ToLower(c), "paste") }), nil
}

// harmless is for clients that say what is so anyway.
func harmless(method string, params jsontext.Value) bool {
	f := fields{}
	return method == "Security.setIgnoreCertificateErrors" && json.Unmarshal(params, &f) == nil && string(f["ignore"]) == "false"
}

// closest says what an agent can do in place of something that is closed.
func closest(method string) string {
	switch {
	case method == "Browser.close" || method == "Browser.crash":
		return ". Disconnect, and give the browser back with the tool " + CloseTool
	case method == "DOM.setFileInputFiles":
		return ". Set the files of the field with a script in the page, from their content"
	case strings.HasPrefix(method, "Tracing."), strings.HasPrefix(method, "SystemInfo."):
		return ", which is about the whole browser"
	case strings.Contains(strings.ToLower(method), "cookie"):
		return ". Cookies are for nobody to read out or change. If a page wants a sign-in, the person does that"
	}
	return ""
}

func clip(s string) string { return s[:min(len(s), 80)] }

// Requests have cookies in their headers. A client gets everything else about them.
var telling = []string{"Network.", "Fetch.", "Audits."}

// blank takes cookies out of what the browser says about requests. It is only called for messages that have one of these words in them.
func blank(params jsontext.Value) (jsontext.Value, bool) {
	var all any
	if json.Unmarshal(params, &all, loose) != nil {
		return nil, false
	}
	data, err := json.Marshal(without(all), loose)
	return data, err == nil
}

func isCookie(name string) bool {
	return strings.EqualFold(name, "cookie") || strings.EqualFold(name, "set-cookie") || strings.EqualFold(name, "set-cookie2")
}

func without(v any) any {
	switch v := v.(type) {
	case []any:
		kept := []any{}
		for _, one := range v {
			if o, ok := one.(map[string]any); ok { // as Fetch has headers
				if name, ok := o["name"].(string); ok && isCookie(name) && o["value"] != nil {
					continue
				}
			}
			kept = append(kept, without(one))
		}
		return kept
	case map[string]any:
		for name, one := range v {
			switch {
			case isCookie(name), name == "headersText", name == "requestHeadersText", name == "rawCookieLine":
				delete(v, name)
			case name == "associatedCookies", name == "blockedCookies", name == "exemptedCookies":
				v[name] = []any{}
			default:
				v[name] = without(one)
			}
		}
	}
	return v
}

var loose = json.JoinOptions(jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true))
