package sandbox

import (
	"os"
	"testing"
	"time"
)

// Outpost writes into resolv.conf in the folder of the box later, from outside of it. The agent itself can write to that folder.
func TestCheckNamesFileIsALink(t *testing.T) {
	home, c := computer(t)
	before := namesFile
	t.Cleanup(func() { namesFile = before })
	namesFile = write(t, t.TempDir()+"/resolv.conf", "nameserver 10.9.9.53\n")
	mine := write(t, home+"/important", "of the person")
	os.Remove(home + "/.config") // Only when empty
	write(t, home+"/.config/git/config", "[init]\n\tdefaultBranch = main\n")
	a := start(t, c)
	out, ok := a.do("agent", "python3|-c|import os, sys; os.remove(sys.argv[1]); os.symlink(sys.argv[2], sys.argv[1])|"+c.Dir+"/resolv.conf|"+mine)
	t.Log("the agent:", ok, out)
	write(t, namesFile, "nameserver 10.9.8.53\n")
	time.Sleep(2*namesWait + time.Second)
	if data, _ := os.ReadFile(mine); string(data) != "of the person" {
		t.Errorf("a file of the person was overwritten: %q", data)
	}
}
