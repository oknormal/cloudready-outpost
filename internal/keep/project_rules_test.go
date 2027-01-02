package keep

import (
	"os"
	"strings"
	"testing"
)

func TestInstructionsOfAProject(t *testing.T) {
	folder := t.TempDir()
	if text := InstructionsOf(folder, folder); text != "" {
		t.Error(text)
	}
	os.MkdirAll(folder+"/.claude/rules", 0o700)
	if text := InstructionsOf(folder, folder); !strings.Contains(text, "rules in .claude/rules") {
		t.Error(text)
	}
	for size, goesOn := range map[int]bool{largest: false, largest + 1: true} {
		os.WriteFile(folder+"/CLAUDE.md", []byte(strings.Repeat("x", size)), 0o600)
		if text := InstructionsOf(folder, folder); strings.Contains(text, "This file goes on") != goesOn {
			t.Error(size, text[len(text)-300:])
		}
	}
}
