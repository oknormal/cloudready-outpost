//go:build !linux && !windows

package bridge

import (
	"net"
	"os"
	"path/filepath"
)

// listen answers in a temporary folder that only the person can open, because the path of a socket can't be long. The file `socket` says where that is.
func listen(socket string) (net.Listener, error) {
	dir, err := os.MkdirTemp("", "outpost-")
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err == nil {
		err = os.WriteFile(socket, []byte(filepath.Join(dir, "s")), 0o600)
	}
	if err != nil {
		if l != nil {
			l.Close()
		}
		os.RemoveAll(dir)
		return nil, err
	}
	return &temporary{l, dir}, nil
}

type temporary struct {
	net.Listener
	dir string
}

func (t *temporary) Close() error {
	defer os.RemoveAll(t.dir)
	return t.Listener.Close()
}

func dial(socket string) (net.Conn, error) {
	at, err := os.ReadFile(socket)
	if err != nil {
		return nil, err
	}
	return net.Dial("unix", string(at))
}
