package view

import (
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/memory"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

func TestTheMemoryOfAgentsInTheWindow(t *testing.T) {
	s := state()
	if w := Of(s).Window(); w.Settings.Memory != nil || w.Allows(window.Action{Do: window.SetMemory, Value: "off"}) == nil {
		t.Error("nobody knows how much there is")
	}
	s.Memory = memory.State{Total: 64 * memory.GB, Fixed: true}
	m := Of(s).Window().Settings.Memory
	if *m != (window.Memory{Value: "automatic", GB: 46, Most: 64, Text: "All agents and what they run can use 46 GB of 64 GB, and each of them 16 GB"}) {
		t.Errorf("%+v", m)
	}
	if s.Memory.Fixed = false; Of(s).Window().Settings.Memory.Note != NotFixed {
		t.Error("it claims a limit that isn't there")
	}
	s.Settings.MemoryLimit = "off"
	if m := Of(s).Window().Settings.Memory; m.Value != "off" || m.GB != 46 || m.Note != "" {
		t.Errorf("%+v", m)
	}
	v := Of(s)
	for value, ok := range map[string]bool{"automatic": true, "off": true, "1": true, "64": true, "65": false, "0": false, "": false, "24 GB": false} {
		a := window.Action{Do: window.SetMemory, Value: value}
		if (v.Window().Allows(a) == nil) != ok {
			t.Errorf("%q", value)
		}
		if ok && v.Pressed(a) != (Action{Do: Memory, Value: value}) {
			t.Errorf("%q does %+v", value, v.Pressed(a))
		}
	}
}

func TestWhatAnAgentHasToDoWithMemory(t *testing.T) {
	waits := runs("a", "Shop", func(a *control.Agent) { a.State, a.Waits = protocol.Starting, memory.WaitsForComputer })
	ended := runs("b", "Shop", func(a *control.Agent) { a.Ended = "Ended “tail”, because of something" })
	asks := runs("c", "Shop", func(a *control.Agent) {
		a.Yours = []control.Yours{{Request: "memory_1", Product: "Shop", Folder: "~/shop", Name: "c", Exact: "Six browsers", Permission: control.AskedMemory, Memory: &control.MoreMemory{Limit: 16 * memory.GB, Wants: 24 * memory.GB, Uses: 15 * memory.GB, Free: 31 * memory.GB, Agents: 46 * memory.GB}}}
	})
	v := Of(state(waits, ended, asks))
	if got := text(v); !strings.Contains(got, "a: Waits until more memory is free on this computer") {
		t.Error(got)
	}
	w := v.Window()
	if len(w.Asks) != 1 || w.Asks[0].Title != "Let an agent use up to 24 GB of memory?" || w.Asks[0].Exact != "Six browsers" || w.Asks[0].Note != "" || len(w.Asks[0].Texts) != 4 || !strings.HasPrefix(w.Asks[0].Texts[1], "Its limit is 16 GB now, and it uses 15 GB.") {
		t.Errorf("%+v", w.Asks)
	}
	if got := v.Pressed(window.Action{Do: window.Answer, ID: w.Asks[0].ID, Value: Yes}); got != (Action{Do: Answer, ID: "memory_1", Value: Yes}) {
		t.Errorf("%+v", got)
	}
	found := false
	for _, a := range w.Products[0].Agents {
		found = found || a.Note == "Ended “tail”, because of something"
	}
	if !found {
		t.Errorf("%+v", w.Products)
	}
}
