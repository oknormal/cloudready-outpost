//go:build linux

package systray

import (
	"slices"
	"testing"

	"github.com/godbus/dbus/v5"
)

// shown are the entries as a desktop gets them.
func shown(t *testing.T, of int32) (titles []string) {
	t.Helper()
	_, layout, err := instance.GetLayout(of, -1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range layout.V2 {
		is := v.Value().(*menuLayout)
		title, _ := is.V1["label"].Value().(string)
		titles = append(titles, title)
	}
	return titles
}

func press(items ...*MenuItem) {
	for _, item := range items {
		instance.Event(int32(item.id), "clicked", dbus.MakeVariant(0), 0)
	}
}

func pressed(item *MenuItem) bool {
	select {
	case _, open := <-item.ClickedCh:
		return open
	default:
		return false
	}
}

// A desktop says the number of the entry that was pressed, and can still show a menu from before. So each press is for the entry that the person saw, and never for
// the one that is in its place now.
func TestAPressOnAMenuThatChanges(t *testing.T) {
	push := Insert(nil, nil, Entry{Title: "Push"})
	quit := Insert(nil, nil, Entry{Title: "Quit"})
	defer quit.Remove()
	pause := Insert(nil, quit, Entry{Title: "Pause"})
	defer pause.Remove()
	agents := Insert(nil, pause, Entry{Title: "Agents"})
	defer agents.Remove()
	one, two := Insert(agents, nil, Entry{Title: "One"}), Insert(agents, nil, Entry{Title: "Two"})
	if got := shown(t, 0); !slices.Equal(got, []string{"Push", "Agents", "Pause", "Quit"}) {
		t.Fatal(got)
	}
	shown(t, int32(agents.id)) // a desktop hears of what is in it with the next look
	if got := shown(t, int32(agents.id)); !slices.Equal(got, []string{"One", "Two"}) {
		t.Fatal(got)
	}

	push.Remove()
	allow := Insert(nil, agents, Entry{Title: "Allow"}) // is where the other one was
	defer allow.Remove()
	if got := shown(t, 0); !slices.Equal(got, []string{"Allow", "Agents", "Pause", "Quit"}) {
		t.Fatal(got)
	}
	press(push)
	for _, item := range []*MenuItem{allow, agents, one, two, pause, quit} {
		if pressed(item) {
			t.Error("a press on an entry that is gone came to", item)
		}
	}
	press(pause, two)
	if !pressed(pause) || !pressed(two) || pressed(one) || pressed(quit) || pressed(allow) {
		t.Error("a press came to another entry")
	}
	instance.EventGroup([]struct {
		V0 int32
		V1 string
		V2 dbus.Variant
		V3 uint32
	}{{V0: int32(one.id), V1: "hovered"}, {V0: int32(quit.id), V1: "clicked"}})
	if pressed(one) || !pressed(quit) {
		t.Error("only what was clicked is pressed")
	}

	agents.Remove()
	press(one)
	if _, there := findLayout(int32(one.id)); there || pressed(one) {
		t.Error("an entry is still there without the one that it was in")
	}
}

// Outpost only rebuilds its menu while nobody looks at it.
func TestWhetherTheMenuIsOpen(t *testing.T) {
	before := onOpen
	defer func() { onOpen = before }()
	var said []bool
	SetOnOpen(func(open bool) { said = append(said, open) })
	item := Insert(nil, nil, Entry{Title: "Pause"})
	defer item.Remove()
	event := func(id int32, what string) { instance.Event(id, what, dbus.MakeVariant(0), 0) }
	event(0, "opened")
	event(int32(item.id), "opened") // a submenu
	event(int32(item.id), "closed")
	event(int32(item.id), "clicked")
	event(0, "opened")
	event(0, "closed")
	if !slices.Equal(said, []bool{true, false, true, false}) || !SaysClosed() {
		t.Error(said, SaysClosed())
	}
	pressed(item)
}
