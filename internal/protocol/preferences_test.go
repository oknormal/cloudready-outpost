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

func TestCatalogFixtures(t *testing.T) {
	reads(t, "catalog-from-server.json", Catalogs, ReadFromServer, "refresh-models", "validate-choice")
	reads(t, "catalog-from-computer.json", Catalogs, ReadFromComputer, "catalog", "validated")
	var raw []jsontext.Value
	example(t, "catalog-from-server.json", &raw)
	for _, one := range raw {
		if _, err := ReadFromServer(one, Preferences); err == nil {
			t.Fatal("accepted discovery on 11")
		}
	}
}

func TestAccountPolicyFixtures(t *testing.T) {
	reads(t, "account-policy-from-server.json", AccountPolicy, ReadFromServer, "answer", "refresh-models", "validate-choice")
	reads(t, "account-policy-from-computer.json", AccountPolicy, ReadFromComputer, "hello", "catalog", "validated")
	for _, file := range []string{"catalog-from-server.json", "catalog-from-computer.json"} {
		var raw []jsontext.Value
		example(t, file, &raw)
		for _, one := range raw {
			var m Message
			var err error
			if strings.Contains(file, "from-server") {
				m, err = ReadFromServer(one, Catalogs)
				if _, err := ReadFromServer(one, AccountPolicy); err == nil {
					t.Fatal("account accepted unscoped request", string(one))
				}
			} else {
				m, err = ReadFromComputer(one, Catalogs)
				if _, err := ReadFromComputer(one, AccountPolicy); err == nil {
					t.Fatal("account accepted unscoped response", string(one))
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Write(m, AccountPolicy); err == nil {
				t.Fatal("account wrote unscoped message")
			}
		}
	}
	for _, file := range []string{"account-policy-from-server.json", "account-policy-from-computer.json"} {
		var raw []jsontext.Value
		example(t, file, &raw)
		for _, one := range raw {
			var fields map[string]jsontext.Value
			if err := json.Unmarshal(one, &fields); err != nil {
				t.Fatal(err)
			}
			if _, scoped := fields["product"]; !scoped {
				continue
			}
			for _, bad := range []string{strings.Replace(string(one), `"prod_w5h9kx3nq7tb2mdz8vfr"`, `null`, 1), strings.Replace(string(one), `"prod_w5h9kx3nq7tb2mdz8vfr"`, `""`, 1)} {
				if strings.Contains(file, "from-server") {
					if _, err := ReadFromServer([]byte(bad), AccountPolicy); err == nil {
						t.Fatal("invalid account product accepted")
					}
				} else {
					if _, err := ReadFromComputer([]byte(bad), AccountPolicy); err == nil {
						t.Fatal("invalid account product accepted")
					}
				}
			}
			if strings.Contains(file, "from-server") {
				m, err := ReadFromServer(one, AccountPolicy)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := ReadFromServer(one, Catalogs); err == nil {
					t.Fatal("paired protocol accepted account product")
				}
				if _, err := Write(m, Catalogs); err == nil {
					t.Fatal("account scope silently downgraded")
				}
			} else {
				m, err := ReadFromComputer(one, AccountPolicy)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := ReadFromComputer(one, Catalogs); err == nil {
					t.Fatal("paired protocol accepted account product")
				}
				if _, err := Write(m, Catalogs); err == nil {
					t.Fatal("account scope silently downgraded")
				}
			}
		}
	}
}

func TestAccountPolicyHasAccountApprovalIdentity(t *testing.T) {
	if _, err := ReadFromServer([]byte(`{"type":"answer","request":"request_a","allow":true,"by":"delegate_a"}`), AccountPolicy); err == nil {
		t.Fatal("account accepted paired delegation")
	}
	if _, err := Write(Answer{Request: "request_a", Allow: true, By: "delegate_a"}, AccountPolicy); err == nil {
		t.Fatal("account wrote paired delegation")
	}
	var all []jsontext.Value
	example(t, "account-policy-from-computer.json", &all)
	m, err := ReadFromComputer(all[0], AccountPolicy)
	if err != nil {
		t.Fatal(err)
	}
	h := m.(Hello)
	h.Operator = "delegate_a"
	if _, err := Write(h, AccountPolicy); err == nil {
		t.Fatal("account wrote paired operator")
	}
	h.Operator = ""
	h.PreferredBrowser = "other"
	if _, err := Write(h, AccountPolicy); err != nil {
		t.Fatal(err)
	}
}

func TestModernPolicyRequiresNegotiation(t *testing.T) {
	var raw []jsontext.Value
	example(t, "catalog-from-server.json", &raw)
	message, err := ReadFromServer(raw[1], Catalogs)
	if err != nil {
		t.Fatal(err)
	}
	policy := message.(ValidateChoice).Policy
	check := Inspect{Start: "chat", Request: "check", Policy: policy}
	encoded, err := Write(check, Catalogs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFromServer(encoded, Preferences); err == nil {
		t.Fatal("accepted modern policy on 11")
	}
	if _, err := Write(check, Preferences); err == nil {
		t.Fatal("sent modern policy on 11")
	}
	policy.Schema = 0
	if policy.Check() == nil {
		t.Fatal("downgraded modern controls")
	}
}

func TestAChoiceIsOnlyForItsOwnAgentAndRole(t *testing.T) {
	roles := []Role{ChatRole, PlanningRole, ExecutionRole}
	for _, chosen := range roles {
		p := &Policy{Schema: 2, Providers: map[string]map[Role]RoleChoice{"codex": {chosen: {Effort: "high"}}}}
		for _, role := range roles {
			if p.HasChoice("codex", role) != (role == chosen) || p.HasChoice("other", role) {
				t.Errorf("chosen for %s, asked for %s", chosen, role)
			}
		}
	}
}
