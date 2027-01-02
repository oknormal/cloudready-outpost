//go:build !linux

package local

import "net"

// peer is the process at the other end, or 0. Here nobody asks the system for it.
func peer(net.Conn) int { return 0 }
