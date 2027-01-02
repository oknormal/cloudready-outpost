package paths

import (
	"path/filepath"
	"testing"
)

func TestInside(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "work")
	for _, tc := range []struct {
		name   string
		folder string
		path   string
		want   bool
	}{
		{"folder itself", folder, folder, true},
		{"inside", folder, filepath.Join(folder, "a", "b"), true},
		{"parent", folder, filepath.Join(folder, ".."), false},
		{"dotdot prefix", folder, filepath.Join(folder, "..name"), true},
		{"sibling with same prefix", folder, folder + "-other", false},
		{"relative path against absolute folder", folder, filepath.Join("work", "a"), false},
		{"relative folder and child", "work", filepath.Join("work", "a"), true},
		{"relative folder and parent", "work", "..", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Inside(tc.folder, tc.path); got != tc.want {
				t.Errorf("Inside(%q, %q) = %v, want %v", tc.folder, tc.path, got, tc.want)
			}
		})
	}
}
