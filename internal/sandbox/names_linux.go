package sandbox

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	dns       = "169.254.1.1" // pasta answers here, and asks the nameserver that the computer had when the agent started
	namesWait = 5 * time.Second
)

var namesFile = "/etc/resolv.conf" // Another one in tests

// namesNow says what resolv.conf has in the box at this moment. After a change of network, such as to another Wi-Fi or a VPN, nothing answers where pasta asks. Then
// the box asks the new nameservers itself. It can't ask one that runs on this computer.
func (b *box) namesNow() func() string {
	file := namesFile
	first := nameservers(file)
	return func() string {
		list := nameservers(file)
		if b.only6 { // pasta doesn't answer there
			if len(list) == 0 {
				list = nameservers("/run/systemd/resolve/resolv.conf") // Those that systemd-resolved asks
			}
			list = slices.DeleteFunc(list, func(s string) bool { return !strings.Contains(s, ":") })
		} else if slices.Equal(list, first) {
			list = nil
		}
		if len(list) == 0 {
			list = []string{dns}
		}
		return "nameserver " + strings.Join(list, "\nnameserver ") + "\n"
	}
}

// followNames goes on until the box is closed. It writes into the file that is there, because that one is mounted in the box.
func (b *box) followNames(names func() string, before string) {
	b.gone = make(chan struct{})
	go func(gone <-chan struct{}) {
		for {
			select {
			case <-gone:
				return
			case <-time.After(namesWait):
			}
			if now := names(); now != before && writeNames(filepath.Join(b.Dir, "resolv.conf"), []byte(now)) == nil {
				before = now
			}
		}
	}(b.gone)
}

func writeNames(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o700)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// nameservers are those in a resolv.conf that don't run on this computer.
func nameservers(file string) (list []string) {
	data, _ := os.ReadFile(file)
	for line := range strings.Lines(string(data)) {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "nameserver" {
			continue
		}
		if ip, err := netip.ParseAddr(f[1]); err == nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified() {
			list = append(list, f[1])
		}
	}
	return list
}

// onlyIPv6 says whether that is all that leads out of this computer. Nothing is sent for it.
func onlyIPv6() bool {
	leads := func(network, to string) bool {
		c, err := net.Dial(network, to)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	return !leads("udp4", "192.0.2.1:9") && leads("udp6", "[2001:db8::1]:9")
}
