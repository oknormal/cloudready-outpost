// Package loose reads and writes JSON with texts that aren't quite right. Programs in JavaScript cut a text between the two halves of an emoji and write the
// half that is left, such as \ud83d, and git says what a server sent in any encoding. Go refuses all of a line for that. Here U+FFFD takes its place, as
// everywhere else that shows such a text.
package loose

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
)

// Unmarshal is json.Unmarshal. It gives the data as it was understood, so that whoever gets it after this reads the same.
func Unmarshal(data []byte, into any) ([]byte, error) {
	err := json.Unmarshal(data, into)
	var wrong *jsontext.SyntacticError
	if err == nil || !errors.As(err, &wrong) {
		return data, err
	}
	mended := jsontext.Value(bytes.Clone(data))
	if mended.Format(jsontext.AllowInvalidUTF8(true)) != nil {
		return data, err
	}
	return mended, json.Unmarshal(mended, into)
}

// Marshal is json.Marshal.
func Marshal(what any) ([]byte, error) { return json.Marshal(what, jsontext.AllowInvalidUTF8(true)) }
