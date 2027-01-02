package codex

import (
	"encoding/json/jsontext"
	"errors"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/acp"
)

func TestWhatWentWrongInATurn(t *testing.T) {
	w := Speaks(&acp.Session{}).(*way)
	failed := func(info string) turn {
		t := turn{Status: "failed"}
		t.Error = &struct {
			Message string         `json:"message"`
			Info    jsontext.Value `json:"codexErrorInfo"`
			More    string         `json:"additionalDetails"`
		}{Message: "no", Info: jsontext.Value(info)}
		return t
	}
	if err := w.failure(t.Context(), turn{Status: "completed"}); err != nil {
		t.Error(err)
	}
	var no *acp.Wrong
	if err := w.failure(t.Context(), turn{Status: "failed"}); !errors.As(err, &no) || no.Message == "" {
		t.Error("it failed, and nobody hears of it:", err)
	}
	for info, want := range map[string]struct{ login, limit bool }{
		`"unauthorized"`:                      {login: true},
		`"rateLimitExceeded"`:                 {limit: true},
		`{"projectSpendLimitExceeded":{}}`:    {limit: true},
		`{"httpConnectionFailed":{"code":1}}`: {},
		`"somethingNew"`:                      {},
		`null`:                                {},
		``:                                    {},
	} {
		if err := w.failure(t.Context(), failed(info)); !errors.As(err, &no) || no.Message != "no" || (no.Code == acp.NeedsLogin) != want.login || no.Limit != want.limit {
			t.Errorf("%s: %+v", info, err)
		}
	}
}

// An agent goes on by itself when its limit is over, so that time is when nothing is used up any more.
func TestWhenALimitIsOver(t *testing.T) {
	at := func(seconds int64) time.Time { return time.Unix(seconds, 0) }
	for name, c := range map[string]struct {
		is    limits
		until time.Time
		known bool
	}{
		"nothing is known":         {},
		"some is left":             {is: limits{First: &window{Used: 99.9, Resets: 50}, Second: &window{Used: 10, Resets: 900}}, known: true},
		"the short one":            {is: limits{First: &window{Used: 100, Resets: 50}, Second: &window{Used: 10, Resets: 900}}, until: at(50), known: true},
		"both":                     {is: limits{First: &window{Used: 100, Resets: 50}, Second: &window{Used: 120, Resets: 900}}, until: at(900), known: true},
		"both, the other way":      {is: limits{First: &window{Used: 100, Resets: 900}, Second: &window{Used: 100, Resets: 50}}, until: at(900), known: true},
		"it doesn't say when":      {is: limits{First: &window{Used: 100}}},
		"only the second is there": {is: limits{Second: &window{Used: 100, Resets: 900}}, until: at(900), known: true},
	} {
		if got := c.is.until(); !got.Equal(c.until) || c.is.known() != c.known {
			t.Errorf("%s: %s %v", name, got, c.is.known())
		}
	}
}

func TestWhichCodexIsTooOld(t *testing.T) {
	for agent, want := range map[string]string{
		"outpost/0.180.0 (Linux 6.17; x86_64) xterm (outpost; 1)": "0.180.0",
		"outpost/0.181.0-alpha.3 (Mac OS 26)":                     "0.181.0-alpha.3",
		"outpost":                                                 "",
		"outpost/next":                                            "",
	} {
		if got := versionOf(agent); got != want {
			t.Errorf("%s: %q", agent, got)
		}
	}
	for version, want := range map[string]bool{"0.99.9": true, "0.179.12": true, "": true, "0.180.0": false, "0.180.0-alpha.1": false, "0.180.1": false, "0.1000.0": false, "1.0.0": false} {
		if older(version, "0.180.0") != want {
			t.Error(version)
		}
	}
}
