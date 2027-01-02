package view

import (
	"fmt"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/memory"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

// NotFixed is what people read where the system doesn't hold agents to the limit.
const NotFixed = "This system can’t hold agents to it. Outpost looks every second, and ends the largest command of an agent that is over. What grows faster than that can still fill the memory."

// memoryOf is the row about the memory of agents.
func memoryOf(s control.State) *window.Memory {
	total := s.Memory.Total
	if total <= 0 {
		return nil
	}
	l := s.Settings.Memory(total)
	m := &window.Memory{Value: "own", Most: int(max(total, memory.GB) / memory.GB)}
	switch s.Settings.MemoryLimit {
	case "":
		m.Value = settings.Automatic
	case settings.Off:
		m.Value = settings.Off
		m.GB = int(settings.Settings{}.Memory(total).All / memory.GB)
		m.Text = "Agents can use all memory of this computer"
		return m
	}
	m.GB = int(l.All / memory.GB)
	m.Text = fmt.Sprintf("All agents and what they run can use %s of %s, and each of them %s", memory.Text(l.All), memory.Text(total), memory.Text(l.Each))
	if !s.Memory.Fixed {
		m.Note = NotFixed
	}
	return m
}
