package protocol

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// ReadFromServer reads what CloudReady sent on a connection of this version. An error means that it is refused: nothing of it counts.
func ReadFromServer(data []byte, version int) (FromServer, error) {
	known := []FromServer{Key{}, Name{}, Stop{}, Interrupt{}, Notify{}, End{}, Choose{}}
	if version >= Catalogs {
		known = append(known, RefreshModels{}, ValidateChoice{})
	}
	if version >= Preferences {
		known = append(known, Inspect{}, Apply{}, Refreshed{})
	}
	if version >= ProductScoped && version != AccountPolicy {
		known = append(known, Answer{})
	} else {
		known = append(known, answer9{})
	}
	if version < Sharing {
		return read(data, MaxFromServer, append(known, connected4{}, start4{})...)
	}
	known = append(known, Called{})
	if version < Telling {
		return read(data, MaxFromServer, append(known, connected5{}, products5{}, start5{}, Show{})...)
	}
	known = append(known, Connected{}, Products{})
	if version < Browsing {
		return read(data, MaxFromServer, append(known, start7{})...)
	}
	if version < Naming {
		return read(data, MaxFromServer, append(known, start8{})...)
	}
	if version < Preferences {
		var raw map[string]jsontext.Value
		if json.Unmarshal(data, &raw) == nil {
			if _, ok := raw["policy"]; ok {
				return nil, errors.New("policy requires protocol 11")
			}
			if _, ok := raw["role"]; ok {
				return nil, errors.New("role requires protocol 11")
			}
		}
	}
	m, err := read(data, MaxFromServer, append(known, Start{})...)
	if err != nil {
		return nil, err
	}
	if err = fitsCatalog(m, version); err != nil {
		return nil, err
	}
	if err = fitsProductOnly(m, version); err != nil {
		return nil, err
	}
	return m, nil
}

// ReadFromComputer is the other side, for tests with a server of their own. A Hello says its version by itself.
func ReadFromComputer(data []byte, version int) (FromComputer, error) {
	var hello struct {
		Type     string `json:"type"`
		Protocol int    `json:"protocol"`
	}
	if json.Unmarshal(data, &hello) == nil && hello.Type == (Hello{}).kind() {
		version = hello.Protocol
	}
	known := []FromComputer{Withdraw{}, NewKey{}, Wake{}, Terminals{}, Blocked{}, Ended{}, Alive{}}
	if version >= Catalogs {
		known = append(known, Catalog{}, Validated{})
	}
	if version >= Preferences {
		known = append(known, Runtime{}, Impact{}, Refresh{})
	}
	if version < Preferences {
		var raw map[string]jsontext.Value
		if json.Unmarshal(data, &raw) == nil {
			if _, ok := raw["preferredBrowser"]; ok {
				return nil, errors.New("preferredBrowser requires protocol 11")
			}
		}
	}
	if version < Naming {
		known = append(known, agent8{}, needs8{})
	} else {
		known = append(known, Agent{}, Needs{}, Kinds{})
	}
	if version < Sharing {
		return read(data, MaxFromComputer, append(known, hello4{}, ask4{})...)
	}
	known = append(known, Answered{}, ProductsHere{}, Leave{}, Migrate{})
	if version < Naming {
		known = append(known, ask8{})
	} else {
		known = append(known, AskPerson{})
	}
	if version < Telling {
		return read(data, MaxFromComputer, append(known, hello5{}, Prompt{})...)
	}
	if version >= Updating {
		known = append(known, Update{})
	}
	known = append(known, Usage{})
	if version < Browsing {
		return read(data, MaxFromComputer, append(known, hello7{})...)
	}
	if version < Naming {
		return read(data, MaxFromComputer, append(known, hello8{})...)
	}
	m, err := read(data, MaxFromComputer, append(known, Hello{})...)
	if err != nil {
		return nil, err
	}
	if err = fitsCatalog(m, version); err != nil {
		return nil, err
	}
	if err = fitsProductOnly(m, version); err != nil {
		return nil, err
	}
	return m, nil
}

// Write gives a message as JSON on one line, for a connection of this version. An error means that the other side would refuse it.
func Write(m Message, version int) ([]byte, error) {
	if err := fitsProductOnly(m, version); err != nil {
		return nil, err
	}
	m, err := in(m, version)
	if err != nil {
		return nil, err
	}
	if err := m.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", m.kind(), err)
	}
	fields, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	data := []byte(`{"type":"` + m.kind() + `"`)
	if len(fields) > len("{}") {
		data = append(data, ',')
	}
	data = append(data, fields[1:]...)
	most := MaxFromComputer
	if _, ok := m.(FromServer); ok {
		most = MaxFromServer
	}
	if len(data) > most {
		return nil, fmt.Errorf("%s: more than %d bytes", m.kind(), most)
	}
	return data, nil
}

// Plain is a request or an answer of the setup. Those have no type, because the address says what they are.
type Plain interface {
	Look | Looked | Connect | ConnectedAs | LogIn | LogInCode | LoggedInAs | Speaks |
		PairingLook | PairingProduct | Pairing | PairedAs | MigrationProducts | MigrationClaim
	check() error
}

// ReadPlain reads one, as strictly as a message.
func ReadPlain[T Plain](data []byte) (T, error) {
	var m T
	if len(data) > MaxFromComputer {
		return m, errors.New("too large")
	}
	if err := strictly(data, &m); err != nil {
		return *new(T), err
	}
	if err := m.check(); err != nil {
		return *new(T), err
	}
	return m, nil
}

// WritePlain gives one as JSON.
func WritePlain[T Plain](m T) ([]byte, error) {
	if err := m.check(); err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

// NewCredential makes what this computer proves with that it is itself.
func NewCredential() string { return newCredential("gc_") }

// NewProductCredential is only for one product connection.
func NewProductCredential() string { return newCredential("gcp_") }

func newCredential(prefix string) string {
	random := make([]byte, 32)
	rand.Read(random) // never fails: it ends the program instead
	return prefix + base64.RawURLEncoding.EncodeToString(random)
}

// Line makes text of any origin, such as the name of a folder, fit where a message has one line. What is too long is cut.
func Line(text string, most int) string {
	words := strings.Fields(strings.Map(func(r rune) rune {
		if hidden(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(text, "\uFFFD")))
	runes := []rune(strings.Join(words, " "))
	if len(runes) > most {
		runes = append(runes[:most-1], '…')
	}
	return string(runes)
}

func read[M Message](data []byte, most int, known ...M) (M, error) {
	var none M
	if len(data) > most {
		return none, errors.New("too large")
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(data, &fields); err != nil {
		return none, errors.New("not a JSON object")
	}
	var kind string
	if err := json.Unmarshal(fields["type"], &kind); err != nil {
		return none, errors.New("no type")
	}
	delete(fields, "type")
	rest, err := json.Marshal(fields)
	if err != nil {
		return none, err
	}
	for _, m := range known {
		if m.kind() != kind {
			continue
		}
		made := reflect.New(reflect.TypeOf(m))
		if err := strictly(rest, made.Interface()); err != nil {
			return none, fmt.Errorf("%s: %w", kind, err)
		}
		found := made.Elem().Interface().(M)
		if err := found.check(); err != nil {
			return none, fmt.Errorf("%s: %w", kind, err)
		}
		if old, ok := any(found).(older); ok {
			return old.now().(M), nil
		}
		return found, nil
	}
	return none, fmt.Errorf("unknown message %q", Line(kind, 40))
}

// strictly reads JSON that has every field of `into`, and nothing else. The package itself refuses fields that it doesn't know or that are there
// twice. It takes a missing one, and null, for an empty value.
func strictly(data []byte, into any) error {
	if err := json.Unmarshal(data, into, json.RejectUnknownMembers(true)); err != nil {
		return errors.New("a field is unknown or of another kind") // not what the package says: that can have a key in it
	}
	return complete(data, reflect.TypeOf(into).Elem())
}

func complete(data jsontext.Value, t reflect.Type) error {
	if data.Kind() == 'n' {
		return errors.New("null isn't a value")
	}
	switch t.Kind() {
	case reflect.Pointer:
		return complete(data, t.Elem())
	case reflect.Map:
		var fields map[string]jsontext.Value
		if err := json.Unmarshal(data, &fields); err != nil {
			return err
		}
		for _, value := range fields {
			if err := complete(value, t.Elem()); err != nil {
				return err
			}
		}
	case reflect.Slice:
		var all []jsontext.Value
		if err := json.Unmarshal(data, &all); err != nil {
			return err
		}
		for _, one := range all {
			if err := complete(one, t.Elem()); err != nil {
				return err
			}
		}
	case reflect.Struct:
		var fields map[string]jsontext.Value
		if err := json.Unmarshal(data, &fields); err != nil {
			return err
		}
		for f := range t.Fields() {
			name, option, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			value, there := fields[name]
			if !there {
				if option == "omitzero" {
					continue
				}
				return fmt.Errorf("%s is missing", name)
			}
			if option == "omitzero" && string(value) == `""` { // it is left out then
				return fmt.Errorf("%s is empty", name)
			}
			if err := complete(value, f.Type); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	return nil
}

// Modern product streams carry opaque work references, never a local identity or roster.
func fitsProductOnly(m Message, version int) error {
	if version != ProductOnly {
		return nil
	}
	switch v := m.(type) {
	case Connected:
		if v.Runner != "product_connection" {
			return errors.New("product connection cannot identify a person")
		}
	case Products:
		for _, p := range v.Products {
			if len(p.Users) != 0 || p.People != 0 {
				return errors.New("product connection cannot carry a roster")
			}
		}
	case Start:
		if v.By.ID != v.Start || v.By.Name != "Product" || v.Own || v.Name != "" || v.Takes != "" {
			return errors.New("product start must identify only its work")
		}
	case Answer:
		if v.By != "" {
			return errors.New("product connections use local operator approvals")
		}
	}
	return nil
}
