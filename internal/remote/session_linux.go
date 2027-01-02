package remote

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var session struct {
	sync.Mutex
	agent string
	asked time.Time
}

// ofSession is the SSH agent of the person (SSH_AUTH_SOCK), when systemd knows a better one than Outpost. systemd starts Outpost as the first thing of a login,
// before the desktop says which agent it has. With another one, or none, a key with a passphrase can't be used, and nobody can be asked for that here.
func ofSession() string {
	if os.Getenv("INVOCATION_ID") == "" {
		return "" // not started by systemd
	}
	session.Lock()
	defer session.Unlock()
	if time.Since(session.asked) < time.Minute {
		return session.agent
	}
	ctx, done := context.WithTimeout(context.Background(), 3*time.Second)
	defer done()
	said, _ := exec.CommandContext(ctx, "systemctl", "--user", "show-environment").Output()
	session.agent, session.asked = "", time.Now()
	for line := range strings.Lines(string(said)) {
		at, is := strings.CutPrefix(strings.TrimSpace(line), "SSH_AUTH_SOCK=")
		if info, err := os.Stat(at); is && err == nil && info.Mode().Type() == os.ModeSocket {
			session.agent = at
		}
	}
	return session.agent
}
