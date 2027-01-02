// Package paths says how two paths are to each other.
package paths

import "path/filepath"

// Inside says whether path is folder or something in it. It only compares the words: links have to be resolved before, and nothing has to be there.
// To compare the folders themselves, see repositories.In.
func Inside(folder, path string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}
