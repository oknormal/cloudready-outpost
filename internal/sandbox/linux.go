//go:build linux

package sandbox

import (
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// How it fits together. Each line runs in the one above it:
//
//	pasta                          a network for this agent
//	  sandbox-net                  closes the addresses of this computer, as the only one with rights on that network, and protects the projects
//	    sandbox-keep               answers for that as long as the agent runs. See mounts.go
//	    bwrap: the outer box       the folder with the projects, programs, and what only the agent may have
//	      sandbox-outer            starts the inner box, checks it, and then starts the agent
//	        bwrap: the inner box   the same without what only the agent may have. It stays for as long as the agent does
//	          sandbox-hold         keeps it open
//	        the agent
//	          bash, sh, git …      are this program for the agent: it enters the inner box, and starts the real one there.
//	                               After Box.Once and Box.Lend, Outpost makes all of this once more for the command.
//	                               See lend.go
//
// So it doesn't depend on the agent that commands are in the inner box, as long as it starts them with a shell. A variable such as
// CLAUDE_CODE_SHELL_PREFIX isn't enough: the settings of a project can switch it off, and a command can write those. git is there
// because agents use it by themselves, and a repository can make it run something.
//
// With a filter ("only these websites"), the boxes have no network besides localhost of their own. Outpost answers on a Unix socket for each
// box, which is mounted there, and sandbox-hold and sandbox-outer pass on to it from a port. So it is the only way out, and it ends with Outpost.
//
// All commands share one inner box, so a server goes on when its command has ended, and a later one can reach or stop it.

func New(c Config) (Box, error) {
	if f, err := elf.Open(orSelf(c.Helper)); err != nil {
		return nil, err
	} else {
		defer f.Close()
		for _, p := range f.Progs {
			if p.Type == elf.PT_INTERP {
				return nil, errors.New("Outpost has to be compiled with CGO_ENABLED=0 for its sandbox")
			}
		}
	}
	b, err := newBox(c)
	if err != nil {
		return nil, err
	}
	if err := b.build(); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

func orSelf(p string) string {
	if p == "" {
		p, _ = os.Executable()
	}
	return p
}

func (b *box) Limits() Limits { return Limits{} }
func (b *box) Self() string   { return self }

// Where the filters are in the boxes. The port is the same in both, because each has a network of its own.
const (
	ownWay      = "/run/cloudready-outpost-own"
	commandsWay = "/run/cloudready-outpost-way"
	lendWay     = "/run/cloudready-outpost-lend" // For commands of Box.Lend, only in the box of the agent
	gateWay     = "/run/cloudready-outpost-gate" // For Config.Gate, only in the box of the agent
	browserWay  = "/run/cloudready-outpost-browser"
	wayPort     = 48123
)

const startIt = `exec "$0" "$@"`

func (b *box) Agent(argv ...string) *exec.Cmd {
	ports := "none"
	if len(b.ports) > 0 && !b.Net && !b.only6 { // pasta ends when it should open an IPv4 address and has none itself
		// Never "auto": that opens each port of the agent to the whole local network
		ports = fmt.Sprintf("127.0.0.1/%d-%d", b.ports[0], b.ports[len(b.ports)-1])
	}
	local := "none" // and never "auto", which opens every server on this computer
	if b.config.Local > 0 {
		local = strconv.Itoa(b.config.Local)
	}
	args := []string{"--config-net", "--quiet", "--foreground", "--no-map-gw", "--dns-forward", dns, "-t", ports, "-u", "none", "-T", local, "-U", "none", "--",
		// The AppArmor profile that comes with pasta only lets it start what is in the folders for programs, so bash starts this
		// program. With -p, no variable makes it run something else first
		b.bash, "-p", "-c", startIt, b.config.Helper, "sandbox-net", b.Dir}
	cmd := exec.Command(b.pasta, append(args, argv...)...)
	cmd.Dir = b.Dir
	cmd.Env = append(slices.Clone(b.env), append([]string{"TMPDIR=/tmp"}, b.config.AgentEnv...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	return cmd
}

// Pdeathsig counts for the thread that started something, and Go ends threads. This one stays for as long as the program does.
var starter = func() chan func() {
	c := make(chan func())
	go func() {
		runtime.LockOSThread()
		for f := range c {
			f()
		}
	}()
	return c
}()

func (b *box) Start(cmd *exec.Cmd) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := filepath.Join(b.Dir, "state")
	os.Remove(state)
	last := &tail{} // What pasta or bwrap says when it fails
	if cmd.Stderr == nil {
		cmd.Stderr = last
	} else {
		cmd.Stderr = io.MultiWriter(&pastaFilter{dst: cmd.Stderr}, last)
	}
	b.letGo()
	result := make(chan error)
	starter <- func() { result <- cmd.Start() }
	if err := <-result; err != nil {
		return err
	}
	if err := b.watch(cmd.Process.Pid); err != nil {
		kill(cmd)
		cmd.Wait()
		return err
	}
	for end := time.Now().Add(40 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		data, err := os.ReadFile(state)
		if err == nil && string(data) == "ok" {
			b.started = append(b.started, cmd)
			return nil
		}
		// Not Wait, which is for the caller: this only looks
		var info [128]byte
		_, _, e := syscall.Syscall6(syscall.SYS_WAITID, 1 /* P_PID */, uintptr(cmd.Process.Pid), uintptr(unsafe.Pointer(&info)), syscall.WEXITED|syscall.WNOHANG|syscall.WNOWAIT, 0, 0)
		ended := e == 0 && info[0] == byte(syscall.SIGCHLD)
		select {
		case <-b.quit:
			ended = true
		default:
		}
		if ended || time.Now().After(end) {
			kill(cmd)
			cmd.Wait()
			if why := stripPastaNoise(last.String()); why != "" {
				if len(b.ports) > 0 && strings.Contains(why, "Address already in use") { // pasta says it
					b.ports = nil // never given back, so that the next box gets others
					return fmt.Errorf("%w: %s", ErrPortTaken, why)
				}
				return fmt.Errorf("the sandbox doesn't work, so the agent wasn't started: %s", why)
			}
			return errors.New("the sandbox doesn't work, so the agent wasn't started")
		}
	}
}

// Its group has pasta and what it starts first. All others end with them.
// watch ends an agent when Outpost is gone, however that ended. Pdeathsig alone isn't enough: Linux forgets it when a program
// starts under another AppArmor profile, and pasta has one on some systems.
func (b *box) watch(pid int) error {
	fd, _, e := syscall.Syscall(434 /* pidfd_open */, uintptr(pid), 0, 0)
	if e != 0 {
		return e
	}
	process := os.NewFile(fd, "process")
	defer process.Close()
	watcher := exec.Command(b.config.Helper, "sandbox-watch", "-")
	watcher.Env, watcher.Dir = clean, "/"
	watcher.ExtraFiles = []*os.File{process}
	watcher.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // Ctrl+C in a terminal is for Outpost, and not for this
	// Nothing is ever written to it. It closes with this program
	if _, err := watcher.StdinPipe(); err != nil {
		return err
	}
	if err := watcher.Start(); err != nil {
		return err
	}
	go watcher.Wait()
	return nil
}

func kill(cmd *exec.Cmd) { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
func hidden(*exec.Cmd)   {} // Only for Windows

// only is the start of a command that has this box for itself. All that is left of it ends with the box, which ends with the command.
func (b *box) only(command string, out []*os.File) (cmd *exec.Cmd, started func() error, end func(), err error) {
	cmd = b.Agent(b.Prefix(), command)
	// What pasta says about the network, older versions also with --quiet, isn't what the command says. So pasta has the place for that as its input, and
	// what it starts turns that around. The command has no input: nobody saw what would come from there
	i := slices.Index(cmd.Args, startIt)
	cmd.Args[i] = startIt + " 2>&0 </dev/null"
	cmd.Stdin, cmd.Stdout = out[1], out[0]
	return cmd, func() error { return nil }, func() {
		if cmd.Process != nil {
			kill(cmd)
		}
	}, nil
}
