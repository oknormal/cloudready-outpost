package protocol

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"testing"
)

func TestPreferencesFixtures(t *testing.T) {
	reads(t, "preferences-from-server.json", Preferences, ReadFromServer, "start", "inspect", "apply", "refreshed")
	reads(t, "preferences-from-computer.json", Preferences, ReadFromComputer, "runtime", "impact", "refresh")
}
func TestPolicyCannotDowngrade(t *testing.T) {
	var raw []jsontext.Value
	data, _ := files.ReadFile("examples/preferences-from-server.json")
	json.Unmarshal(data, &raw)
	m, err := ReadFromServer(raw[0], Preferences)
	if err != nil {
		t.Fatal(err)
	}
	for v := Oldest; v < Preferences; v++ {
		if _, err := Write(m, v); err == nil {
			t.Fatalf("policy silently downgraded to %d", v)
		}
		if _, err := ReadFromServer(raw[0], v); err == nil {
			t.Fatalf("policy accepted on %d", v)
		}
	}
}
func TestPolicyStrictNestedObjects(t *testing.T) {
	data, _ := files.ReadFile("examples/preferences-from-server.json")
	var raw []jsontext.Value
	json.Unmarshal(data, &raw)
	base := string(raw[0])
	for _, change := range []struct{ old, new string }{
		{`"revision": 1`, `"revision": 1.5`},
		{`"providers": {}`, `"providers": {"codex":{"chat":{"surprise":true}}}`},
		{`"providers": {}`, `"providers": {"codex":{"chat":null}}`},
		{`"providers": {}`, `"providers": {"constructor":{}}`},
		{`"id": "example-model"`, `"id": "example-model", "tier":"flagship"`},
		{`"id": "example-model"`, `"id": "../example"`},
		{`"role": "chat"`, `"role": "unknown"`},
		{`"policy": {`, `"policy": {"unknown":true,`},
	} {
		made := strings.Replace(base, change.old, change.new, 1)
		if made == base {
			t.Fatal("replacement failed", change.old)
		}
		if _, err := ReadFromServer([]byte(made), Preferences); err == nil {
			t.Fatal("accepted invalid policy", change.new)
		}
	}
}
func TestFamilyBoundaries(t *testing.T) {
	p := &Policy{Blocks: []ModelBlock{{Kind: "family", ID: "model-2"}}}
	for _, v := range []string{"model-2", "model-2-small", "provider/model-2-small"} {
		if !p.Blocked(v) {
			t.Fatal("not blocked", v)
		}
	}
	for _, v := range []string{"model-20", "model-2other", "other-model-2"} {
		if p.Blocked(v) {
			t.Fatal("wrongly blocked", v)
		}
	}
}

func TestPreferredBrowserDoesNotGrantAccessOrLeakIntoLegacy(t *testing.T) {
	var all []jsontext.Value
	data, _ := files.ReadFile("examples/from-computer.json")
	json.Unmarshal(data, &all)
	var h Hello
	for _, raw := range all {
		m, err := ReadFromComputer(raw, Preferences)
		if err == nil {
			if found, ok := m.(Hello); ok && found.Protocol >= Naming {
				h = found
				break
			}
		}
	}
	h.Protocol = Preferences
	h.AgentBrowser = NoAgentBrowser
	h.PreferredBrowser = "debugger"
	data, err := Write(h, Preferences)
	if err != nil {
		t.Fatal(err)
	}
	m, err := ReadFromComputer(data, Preferences)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.(Hello); got.AgentBrowser != NoAgentBrowser || got.PreferredBrowser != "debugger" {
		t.Fatal(got)
	}
	h.Protocol = ProductScoped
	old, err := Write(h, ProductScoped)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(old), "preferredBrowser") {
		t.Fatal("legacy shape changed", string(old))
	}
	if _, err := ReadFromComputer(old, ProductScoped); err != nil {
		t.Fatal(err)
	}
}

func TestNamespacedBlocksMatchCanonicalIDs(t *testing.T) {
	for _, kind := range []string{"exact", "family"} {
		p := &Policy{Blocks: []ModelBlock{{Kind: kind, ID: "provider/model-2"}}}
		if !p.Blocked("model-2") || !p.Blocked("another/model-2") {
			t.Fatal("namespaced rule escaped")
		}
		if p.Blocked("model-20") {
			t.Fatal("family boundary collapsed")
		}
	}
}
