package loose

import (
	"encoding/json/jsontext"
	"testing"
)

func TestHalfAnEmoji(t *testing.T) {
	var got struct {
		Text string         `json:"text"`
		Rest jsontext.Value `json:"rest"`
	}
	for _, line := range []string{`{"text":"a \ud83d","rest":{"b":"c \ude00 1.50"}}`, "{\"text\":\"a \xff\",\"rest\":{\"b\":\"c \xff 1.50\"}}"} {
		data, err := Unmarshal([]byte(line), &got)
		if err != nil || got.Text != "a \ufffd" || string(got.Rest) != `{"b":"c `+"\ufffd"+` 1.50"}` || string(data) != `{"text":"a `+"\ufffd"+`","rest":`+string(got.Rest)+`}` {
			t.Errorf("%q: %q, %q, %v", line, got, data, err)
		}
	}
	whole := `{ "text": "\ud83d\ude00", "rest": 1e3 }`
	if data, err := Unmarshal([]byte(whole), &got); err != nil || got.Text != "😀" || string(data) != whole {
		t.Errorf("%q, %q, %v", got, data, err)
	}
	for _, line := range []string{`{"text":`, `{"text":1}`, `text`, ``} {
		if _, err := Unmarshal([]byte(line), &got); err == nil {
			t.Errorf("%q was understood", line)
		}
	}
	if data, err := Marshal(map[string]any{"a": "b \xe4"}); err != nil || string(data) != `{"a":"b `+"\ufffd"+`"}` {
		t.Errorf("%q, %v", data, err)
	}
}
