package local

import (
	"net"

	"golang.org/x/sys/unix"
)

// peer is the process at the other end, or 0.
func peer(line net.Conn) (pid int) {
	socket, is := line.(*net.UnixConn)
	if !is {
		return 0
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return 0
	}
	raw.Control(func(fd uintptr) {
		if who, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED); err == nil {
			pid = int(who.Pid)
		}
	})
	return pid
}
