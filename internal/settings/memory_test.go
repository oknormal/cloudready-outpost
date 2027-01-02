package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/memory"
)

func TestMemoryLimit(t *testing.T) {
	s := Defaults()
	if l := s.Memory(64 * memory.GB); l.All != 46*memory.GB {
		t.Errorf("at first %+v", l)
	}
	for value, want := range map[string]string{"automatic": "", "off": "off", "24": "24 GB", "24 GB": "24 GB", "800MB": "800 MB", "2048 MB": "2 GB"} {
		if err := s.SetMemoryLimit(value); err != nil || s.MemoryLimit != want || s.check() != nil {
			t.Errorf("%s: %q, %v", value, s.MemoryLimit, err)
		}
	}
	s.MemoryLimit = "24 GB"
	for _, wrong := range []string{"", "0", "100 MB", "much", "-1", "1.5"} {
		if s.SetMemoryLimit(wrong) == nil || s.MemoryLimit != "24 GB" {
			t.Errorf("%q can be set", wrong)
		}
	}
	if l := s.Memory(64 * memory.GB); l != memory.Of(24*memory.GB) {
		t.Errorf("%+v", l)
	}
	if l := s.Memory(16 * memory.GB); l.All != 16*memory.GB { // the settings came from a larger computer
		t.Errorf("%+v", l)
	}
	if s.Memory(0).On() {
		t.Error("nobody knows how much there is")
	}
	if s.MemoryLimit = Off; s.Memory(64 * memory.GB).On() {
		t.Error("it isn't off")
	}
}

// An Outpost of before wouldn't read a file with it, so it is only there once somebody chose it.
func TestTheMemoryLimitIsOnlyInTheFileWhenChosen(t *testing.T) {
	store := Store{Folder: t.TempDir()}
	for value, there := range map[string]bool{"24": true, "automatic": false} {
		if _, err := store.Change(func(s *Settings) error { return s.SetMemoryLimit(value) }); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(store.Folder, "settings.json"))
		if err != nil || strings.Contains(string(data), "memoryLimit") != there {
			t.Errorf("%s: %v %s", value, err, data)
		}
	}
}
