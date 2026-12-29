package bridge

import (
	"net"

	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

func listen(socket string) (net.Listener, error) { return sandbox.Listen(socket) }
