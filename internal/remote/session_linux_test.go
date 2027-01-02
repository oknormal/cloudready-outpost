package remote

import (
	"net"
	"os"
	"slices"
	"testing"
	"time"
)

// Outpost began before the desktop, which has another SSH agent than the one that was there then.
func TestSSHAgentOfTheSession(t *testing.T) {
	tools := t.TempDir()
	at := tools + "/agent"
	l, err := net.Listen("unix", at)
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	t.Setenv("PATH", tools)
	t.Setenv("SSH_AUTH_SOCK", "/the/first")
	is := func(said, want string) {
		t.Helper()
		if err := os.WriteFile(tools+"/systemctl", []byte("#!/bin/sh\necho PATH=/elsewhere\necho "+said+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		session.asked = time.Time{}
		if e := Environment(); !slices.Contains(e, "SSH_AUTH_SOCK="+want) || slices.Contains(e, "PATH=/elsewhere") || want == at && slices.Contains(e, "SSH_AUTH_SOCK=/the/first") {
			t.Errorf("%s: %q", said, e)
		}
	}
	t.Cleanup(func() { session.asked = time.Time{} })
	t.Setenv("INVOCATION_ID", "")
	is("SSH_AUTH_SOCK="+at, "/the/first")
	t.Setenv("INVOCATION_ID", "x")
	is("SSH_AUTH_SOCK="+at, at)
	is("SSH_AUTH_SOCK=/gone", "/the/first")
	is("LANG=C", "/the/first")
}
