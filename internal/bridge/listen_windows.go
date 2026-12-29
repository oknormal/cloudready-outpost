package bridge

import (
	"io"
	"net"
	"os"

	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// listen answers at a pipe that only the person can open. The file `socket` has its name. In the sandbox, that is changed to one for the agent: see
// sandbox.PipeFile.
func listen(socket string) (net.Listener, error) {
	l, err := sandbox.ListenPipe()
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(socket, []byte(l.Addr().String()), 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func dial(socket string) (io.ReadWriteCloser, error) {
	name, err := os.ReadFile(socket)
	if err != nil {
		return nil, err
	}
	return sandbox.DialPipe(string(name))
}
