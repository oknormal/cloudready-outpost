package keep

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/browser"
)

func TestWhatThePersonSaid(t *testing.T) {
	p := &Page{seen: map[string]bool{}, window: browser.New(browser.Config{})}
	text := func(s string) jsontext.Value { b, _ := json.Marshal(s); return b }
	for _, one := range []struct {
		content jsontext.Value
		all     int
	}{
		{text("Nothing was said yet."), 0},
		{text(`<sprint id="s1" type="start">x</sprint>`), 0},
		{text(`&lt;message id="m0">`), 0},
		{text(`<message type="text" id="m1" chat="c">hello</message>`), 1},
		{text(`<message type="text" id="m1" chat="c">hello</message>`), 1},
		{jsontext.Value(`[{"type":"text","text":"<message id=\"m2\" type=\"answer\">yes</message>\n<message id=\"m3\">more</message>"}]`), 3},
		{jsontext.Value(`{"other":1}`), 3},
	} {
		if p.Heard(one.content); len(p.seen) != one.all {
			t.Errorf("%s: %v", one.content, p.seen)
		}
	}
}
