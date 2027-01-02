package sandbox

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

// This runs itself again in a network that only has IPv6 and leads nowhere, which needs no rights.
func TestOnlyIPv6(t *testing.T) {
	const name = "OUTPOST_TEST_ONLY_IPV6"
	if os.Getenv(name) == "" {
		needs(t)
		const network = `ip link set lo up && ip link add v0 type dummy && ip link set v0 up && ip -6 addr add 2001:db8:9::2/64 dev v0 nodad && ip -6 route add default via 2001:db8:9::1`
		if out, err := exec.Command("unshare", "-rn", "sh", "-c", network).CombinedOutput(); err != nil {
			leaveOut(t, "no such network can be made here: "+string(out))
		}
		cmd := exec.Command("unshare", "-rn", "sh", "-c", network+` && exec unshare -U --map-user="$0" --map-group="$1" "$2" -test.run='^TestOnlyIPv6$' -test.v`,
			strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid()), os.Args[0])
		cmd.Env = append(os.Environ(), name+"=1", "OUTPOST_TEST_HELPER="+helper)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	_, c := computer(t)
	namesFile = write(t, t.TempDir()+"/resolv.conf", "nameserver 10.9.9.53\nnameserver 2001:db8:9::53\n")
	a := start(t, c)
	if got := a.works("cat /etc/resolv.conf"); got != "nameserver 2001:db8:9::53" {
		t.Error("the box asks", got)
	}
	a.works("python3 -m http.server -b 127.0.0.1 ${OUTPOST_PORTS%-*} > /dev/null 2>&1 &")
	port := a.box.Ports()[0]
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		c, err := a.box.Dial(context.Background(), port)
		if err == nil {
			c.Close()
			return
		}
		if time.Now().After(end) {
			t.Fatal("its server can't be reached: ", err)
		}
	}
}
