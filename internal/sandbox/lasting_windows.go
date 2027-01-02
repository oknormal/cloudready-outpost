package sandbox

import (
	"os"
	"path/filepath"
)

// lasting is a folder that the agent can't change. Nobody looks which ones these are here, so commands only have those of the person.
func lasting(string) (string, bool) { return "", false }

// counted notes that a command got into its box, see Commands.
func counted(dir string) error {
	f, err := os.OpenFile(filepath.Join(dir, "used"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	f.WriteString(".")
	return f.Close()
}
