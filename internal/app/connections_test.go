package app

import (
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestConnectionReportsEveryProductState(t *testing.T) {
	state := control.State{
		Link:     link.Status{State: link.Connected},
		Settings: settings.Settings{Account: "private@example.com"},
		Connections: []control.ProductAccess{
			{ID: "prod_b", Name: "Ledger", Active: true, Link: link.Status{State: link.Pausing, Why: "offline"}},
			{ID: "prod_a", Name: "Shop", Active: true, Link: link.Status{State: link.Connected}},
			{ID: "prod_c", Name: "Photos", Active: true, Disconnecting: true, Link: link.Status{State: link.Connected}},
			{ID: "prod_d", Name: "Notes", Upgrading: true, Link: link.Status{State: link.Connecting}},
			{ID: "prod_e", Name: "Retired", Link: link.Status{State: link.LoggedOut}},
		},
	}
	// A single-product client's first binding must not supply the state of another binding.
	state.ProductAccess = &state.Connections[0]
	got := connection(state)
	for _, want := range []string{
		"Ledger: Not connected, trying again: offline", "Shop: Connected",
		"Photos: Disconnecting; waiting for CloudReady", "Notes: Upgrade pending",
		"Retired: Not connected; connect this product in Outpost settings",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q missing from %q", want, got)
		}
	}
	if strings.Contains(got, state.Settings.Account) {
		t.Fatal("reported account as a product")
	}
	if strings.Index(got, "Ledger:") > strings.Index(got, "Shop:") {
		t.Fatal("products aren't sorted")
	}
}

func TestConnectionWithoutProductNeverReportsAccount(t *testing.T) {
	for _, status := range []link.State{link.Connected, link.Connecting, link.LoggedOut, link.Pausing} {
		state := control.State{Legacy: true, Link: link.Status{State: status}, Settings: settings.Settings{Account: "private@example.com"}}
		if got := connection(state); !strings.HasPrefix(got, "No product connection. Open Outpost settings to connect a product") {
			t.Errorf("%s: %q", status, got)
		}
	}
}

func TestConnectionPreservesLegacyProductAndUpgradeReasons(t *testing.T) {
	state := control.State{
		Legacy: true, Link: link.Status{State: link.Connected},
		Settings: settings.Settings{Products: []settings.Product{{ID: "prod_a", Name: "Shop"}}},
		Upgrades: []control.ProductUpgrade{{ID: "prod_a", Name: "Shop", Ready: true}, {ID: "prod_b", Name: "Blog", Why: "Choose a dedicated folder"}},
	}
	got := connection(state)
	if strings.Count(got, "Shop:") != 1 || !strings.Contains(got, "Shop: Connected (shared connection)") ||
		!strings.Contains(got, "Blog: Upgrade pending: Choose a dedicated folder") {
		t.Fatal(got)
	}
}
