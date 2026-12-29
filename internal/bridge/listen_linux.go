package bridge

import (
	"net"
	"os"
	"path/filepath"

	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

func listen(socket string) (net.Listener, error) { return sandbox.Listen(socket) }

func dial(socket string) (net.Conn, error) {
	// The path of a socket can't be long, and that of the folder can
	if err := os.Chdir(filepath.Dir(socket)); err != nil {
		return nil, err
	}
	return net.Dial("unix", filepath.Base(socket))
}
