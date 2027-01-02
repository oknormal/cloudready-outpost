package view

import (
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

func TestUpdates(t *testing.T) {
	s := state()
	if Of(s).Settings.Update != nil {
		t.Error("something is said before anything is known")
	}
	const why = "This Outpost was built from its source, so it doesn’t update itself."
	for _, one := range []struct {
		is            update.State
		text          string
		late, offered bool
	}{
		{update.State{Kind: update.Current}, "Outpost looks once a day for a newer one", false, false},
		{update.State{Kind: update.Current, Looked: true}, "Up to date", false, false},
		{update.State{Kind: update.Soon, Latest: "0.7.0"}, "Out of date. Version 0.7.0 is installed soon, while no agent works", true, true},
		{update.State{Kind: update.Waiting, Latest: "0.7.0", Days: 1}, "Out of date for 1 day. Version 0.7.0 is installed when no agent works", true, true},
		{update.State{Kind: update.Off, Latest: "0.7.0", Days: 4}, "Out of date for 4 days. Version 0.7.0 is there.", true, true},
		{update.State{Kind: update.Failed, Latest: "0.7.0", Why: "It failed."}, "Out of date. It failed.", true, true},
		{update.State{Kind: update.Cannot, Latest: "0.7.0", Why: "It can’t."}, "Out of date. Version 0.7.0 is there. It can’t.", true, false},
		{update.State{Kind: update.Cannot, Why: why}, why, false, false},
		{update.State{Kind: update.Current, Looked: true, Check: update.Checking}, "Looking for a newer version …", false, false},
		{update.State{Kind: update.Current, Looked: true, Check: update.None}, "There is no newer version", false, false},
		{update.State{Kind: update.Cannot, Why: "It can’t.", Check: update.None}, "There is no newer version. It can’t.", false, false},
		{update.State{Kind: update.Current, Looked: true, Check: update.Unknown}, "Outpost couldn’t ask github.com for a newer version. Try again later", false, false},
		{update.State{Kind: update.Failed, Latest: "0.7.0", Why: "It failed.", Check: update.Unknown}, "Out of date. It failed. Outpost couldn’t ask github.com for a newer version. Try again later", true, true},
		{update.State{Kind: update.Current, Young: "0.7.0"}, "Out of date. Version 0.7.0 is there. It is new, so it isn’t installed by itself yet", true, true},
		{update.State{Kind: update.Waiting, Latest: "0.7.0", Days: 2, Young: "0.8.0"}, "Out of date for 2 days. Version 0.8.0 is there. It is new, so it isn’t installed by itself yet", true, true},
		{update.State{Kind: update.Current, Young: "0.7.0", YoungWhy: "It failed."}, "Out of date. It failed.", true, true},
		{update.State{Kind: update.Cannot, Young: "0.7.0", Why: "It can’t."}, "Out of date. Version 0.7.0 is there. It can’t.", true, false},
		{update.State{Kind: update.Soon, Latest: "0.7.0", Installing: "0.7.0"}, "Version 0.7.0 is fetched and checked, and then it runs", false, false},
	} {
		s.Update = one.is
		u := Of(s).Settings.Update
		if u.Text != one.text || u.Late != one.late || u.Offered != one.offered || (u.Itself == nil) != (one.is.Kind == update.Cannot) {
			t.Errorf("%+v: %+v", one.is, u)
		}
	}
	for _, one := range []struct {
		is               update.State
		checks, checking bool
	}{
		{update.State{Version: "0.6.0", Kind: update.Current}, true, false},
		{update.State{Version: "0.6.0", Kind: update.Cannot}, true, false},
		{update.State{Version: "0.6.0", Kind: update.Current, Check: update.Checking}, true, true},
		{update.State{Version: "0.6.0", Kind: update.Soon, Installing: "0.7.0"}, false, false},
		{update.State{Version: "0.6.0-dev", Kind: update.Cannot}, false, false},
	} {
		s.Update = one.is
		if u := Of(s).Settings.Update; u.Checks != one.checks || u.Checking != one.checking {
			t.Errorf("%+v: %+v", one.is, u)
		}
	}
	s.Update = update.State{Kind: update.Current}
	for _, value := range []string{settings.On, settings.Off} {
		if err := set(&s.Settings, settings.TheUpdates, value); err != nil || Of(s).Settings.Update.Itself.Value != value {
			t.Errorf("%s: %v", value, err)
		}
	}
}

func TestUpdateActivityReachesWindowAndClearsOnFailure(t *testing.T) {
	s := state()
	for _, phase := range []string{"downloading", "checking", "installing"} {
		s.Update = update.State{Version: "0.6.0", Kind: update.Soon, Latest: "0.7.0", Progress: update.Progress{Phase: phase, File: "program", Downloaded: 4, Total: 8}}
		u := Of(s).Window().Settings.Update
		if u.Phase != phase || u.Downloaded != 4 || u.Total != 8 || u.Offered || u.Checks || u.Text == "" {
			t.Fatalf("%s: %+v", phase, u)
		}
	}
	s.Update = update.State{Version: "0.6.0", Kind: update.Failed, Latest: "0.7.0", Why: "Download failed"}
	u := Of(s).Window().Settings.Update
	if u.Phase != "" || u.Downloaded != 0 || u.Total != 0 || !u.Offered || !u.Checks {
		t.Fatalf("failure left activity or hid retry: %+v", u)
	}
}

func TestUpdateLookupAndHandoffWithoutFilePhase(t *testing.T) {
	s := state()
	for _, tc := range []struct {
		update update.State
		phase  string
	}{
		{update.State{Version: "0.6.0", Kind: update.Soon, Latest: "0.7.0", Check: update.Checking}, "looking"},
		{update.State{Version: "0.6.0", Kind: update.Soon, Latest: "0.7.0", Installing: "0.7.0"}, "installing"},
	} {
		s.Update = tc.update
		u := Of(s).Window().Settings.Update
		if u.Phase != tc.phase || u.Offered || u.Text == "" {
			t.Fatalf("activity missing or repeat update allowed: %+v", u)
		}
	}
}
