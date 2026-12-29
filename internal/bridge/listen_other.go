//go:build !linux

package bridge

import "net"

func listen(socket string) (net.Listener, error) { return net.Listen("unix", socket) }
