package memory

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The groups of the kernel, cgroup v2. Outpost can't divide the group that it is in itself: a group with limits for others in it has no programs of its own, and
// changing its own service would only count after an installation. So systemd makes another one for the agents, next to Outpost, as the person could in a
// terminal. In it is this program once more, the keeper, which divides it:
//
//	outpost-agents-….scope       of systemd, "delegated"
//	  keeper                     has only the keeper
//	  agents      memory.max     all agents
//	    1         memory.max     one of them, with what it starts
//
// Outpost isn't in it, so no limit ever counts for Outpost, and systemd never stops its service because something in there was ended for its memory. The keeper
// waits for the end of Outpost, however that comes, and then ends all that is left.

const word = "memory-keep"

// Hook has to be at the start of main. The program is the keeper when it was started as such, and doesn't return then.
func Hook() {
	if len(os.Args) == 2 && os.Args[1] == word {
		if err := keep(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

// mounted is where the groups are.
const mounted = "/sys/fs/cgroup"

func keep() error {
	in, err := groupOf("self")
	if err != nil {
		return err
	}
	own, agents := filepath.Join(in, "keeper"), filepath.Join(in, "agents")
	for _, dir := range []string{own, agents} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			return err
		}
	}
	for _, do := range [][2]string{{own + "/cgroup.procs", strconv.Itoa(os.Getpid())}, {in + "/cgroup.subtree_control", "+memory"}, {agents + "/cgroup.subtree_control", "+memory"}} {
		if err := write(do[0], do[1]); err != nil {
			return err
		}
	}
	fmt.Println(agents)
	io.Copy(io.Discard, os.Stdin) // until Outpost is gone
	(&folder{agents}).end()
	return nil
}

// groupOf is the folder of the group that a process is in.
func groupOf(pid string) (string, error) {
	data, err := os.ReadFile("/proc/" + pid + "/cgroup")
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		if at, is := strings.CutPrefix(strings.TrimSpace(line), "0::"); is {
			if _, err := os.Stat(filepath.Join(mounted, at, "cgroup.procs")); err != nil {
				return "", errors.New("the system has no cgroup v2")
			}
			return filepath.Join(mounted, at), nil
		}
	}
	return "", errors.New("the system has no cgroup v2")
}

// write changes a file of the kernel. It never makes one.
func write(path, text string) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	return errors.Join(err, file.Close())
}

// groups is the one for all agents.
type groups struct {
	dir   string
	stdin io.Closer
	over  chan struct{} // closes when the keeper is gone
	n     int
	hits  int64
}

// opens is how long systemd can take.
const opens = 15 * time.Second

func open(program string) (*groups, error) {
	if program == "" {
		return nil, errors.New("there is no program that could keep them")
	}
	systemd, err := exec.LookPath("systemd-run")
	if err != nil {
		return nil, errors.New("there is no systemd")
	}
	var g *groups
	// A systemd before 253 doesn't know what a scope should do when something in it is ended for its memory, and does nothing then
	for _, more := range [][]string{{"-p", "OOMPolicy=continue"}, nil} {
		if g, err = openWith(systemd, program, more); err == nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	// Whether this kernel, and where Outpost is itself, lets it start something in there
	try, err := g.folder()
	if err == nil {
		cmd := exec.Command("true")
		file, wrong := try.into(cmd)
		if err = wrong; err == nil {
			err = cmd.Run()
			file.Close()
		}
		try.remove()
	}
	if err != nil {
		g.close()
		return nil, fmt.Errorf("agents can't start in a group: %w", err)
	}
	return g, nil
}

func openWith(systemd, program string, more []string) (*groups, error) {
	arguments := []string{"--user", "--scope", "--quiet", "--collect", fmt.Sprintf("--unit=outpost-agents-%d-%d", os.Getpid(), time.Now().UnixNano()%1e9), "--description=Agents of CloudReady Outpost", "-p", "Delegate=yes",
		"-p", "Before=cloudready-outpost.service"} // so that it ends after Outpost, when the person logs out
	cmd := exec.Command(systemd, append(append(arguments, more...), "--", program, word)...)
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // a Ctrl+C in a terminal is only for Outpost
	wrong := &strings.Builder{}
	cmd.Stderr = wrong
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ctx, heard := context.WithTimeout(context.Background(), opens)
	defer heard()
	context.AfterFunc(ctx, func() {
		if ctx.Err() == context.DeadlineExceeded {
			cmd.Process.Kill()
		}
	})
	line, _ := bufio.NewReader(stdout).ReadString('\n')
	dir := strings.TrimSpace(line)
	if !strings.HasPrefix(dir, mounted+"/") {
		stdin.Close()
		cmd.Process.Kill()
		cmd.Wait()
		why := strings.Join(strings.Fields(wrong.String()), " ")
		if why == "" {
			why = "it didn't answer"
		}
		return nil, fmt.Errorf("systemd made no group for them: %s", why)
	}
	g := &groups{dir: dir, stdin: stdin, over: make(chan struct{})}
	go func() {
		cmd.Wait()
		close(g.over)
	}()
	g.hits = count(dir+"/memory.events.local", "oom")
	return g, nil
}

// close ends all that is in it.
func (g *groups) close() {
	if g == nil {
		return
	}
	g.stdin.Close()
	select {
	case <-g.over:
	case <-time.After(5 * time.Second):
	}
}

func (g *groups) gone() bool {
	select {
	case <-g.over:
		return true
	default:
		return false
	}
}

func (g *groups) limit(bytes int64) { limit(g.dir, bytes) }

// limit sets it when it is another one. Without swap, because a computer that swaps is as slow as one without memory.
func limit(dir string, bytes int64) {
	most, swap := "max", "max"
	if bytes > 0 {
		most, swap = strconv.FormatInt(bytes/4096*4096, 10), "0"
	}
	for _, one := range [][2]string{{"memory.max", most}, {"memory.swap.max", swap}} { // without swap in the kernel, the second isn't there
		if now, err := os.ReadFile(filepath.Join(dir, one[0])); err == nil && strings.TrimSpace(string(now)) != one[1] {
			write(filepath.Join(dir, one[0]), one[1])
		}
	}
}

// overAll says whether the limit of all was reached since the last time.
func (g *groups) overAll() bool {
	if g == nil {
		return false
	}
	now := count(g.dir+"/memory.events.local", "oom")
	before := g.hits
	g.hits = now
	return now > before
}

func (g *groups) has(pid int) bool {
	if g == nil {
		return false
	}
	in, err := groupOf(strconv.Itoa(pid))
	return err == nil && strings.HasPrefix(in+"/", g.dir+"/")
}

// folder is the group of one agent.
type folder struct{ dir string }

func (g *groups) folder() (*folder, error) {
	g.n++
	f := &folder{filepath.Join(g.dir, strconv.Itoa(g.n))}
	if err := os.Mkdir(f.dir, 0o755); err != nil {
		return nil, err
	}
	return f, nil
}

func (f *folder) limit(bytes int64) {
	if f != nil {
		limit(f.dir, bytes)
	}
}

// into has a program begin in there. The file has to be open until it did.
func (f *folder) into(cmd *exec.Cmd) (*os.File, error) {
	file, err := os.Open(f.dir)
	if err != nil {
		return nil, err
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.UseCgroupFD, cmd.SysProcAttr.CgroupFD = true, int(file.Fd())
	return file, nil
}

// end ends all that is in it. Linux before 5.14 can't do that at once.
func (f *folder) end() {
	if write(f.dir+"/cgroup.kill", "1") == nil {
		return
	}
	for range 100 {
		left := f.all()
		if len(left) == 0 {
			return
		}
		for _, pid := range left {
			syscall.Kill(pid, syscall.SIGKILL)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// remove ends what is left in it. The kernel needs a moment until it is empty.
func (f *folder) remove() {
	if f == nil {
		return
	}
	f.end()
	for range 100 {
		var below []string
		filepath.WalkDir(f.dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				below = append(below, path)
			}
			return nil
		})
		for i := len(below) - 1; i >= 0; i-- { // the innermost first
			syscall.Rmdir(below[i])
		}
		if _, err := os.Stat(f.dir); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// use is what it uses, without what the kernel only keeps of files until somebody needs the room.
func (f *folder) use() int64 {
	now, _ := strconv.ParseInt(strings.TrimSpace(read(f.dir+"/memory.current")), 10, 64)
	return max(0, now-count(f.dir+"/memory.stat", "active_file")-count(f.dir+"/memory.stat", "inactive_file"))
}

func (f *folder) counts() counts {
	return counts{over: count(f.dir+"/memory.events", "oom"), ended: count(f.dir+"/memory.events", "oom_kill")}
}

func read(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

// count finds a number by its name, in a file with one on each line.
func count(path, name string) int64 {
	for line := range strings.Lines(read(path)) {
		if value, is := strings.CutPrefix(line, name+" "); is {
			n, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			return n
		}
	}
	return 0
}

// all are the processes in it, also in groups that somebody made in there.
func (f *folder) all() (pids []int) {
	filepath.WalkDir(f.dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			for line := range strings.Lines(read(path + "/cgroup.procs")) {
				if pid, _ := strconv.Atoi(strings.TrimSpace(line)); pid > 0 {
					pids = append(pids, pid)
				}
			}
		}
		return nil
	})
	return pids
}

// first is what a command gets in /proc/…/oom_score_adj. The kernel ends the largest of those with the most, and 1000 would mean all of the memory.
const first = 900

// prefer has the kernel end a command, and not the agent. It can only be raised without an administrator, so this is for the commands.
func (f *folder) prefer(all []process) {
	for _, p := range all {
		path := fmt.Sprintf("/proc/%d/oom_score_adj", p.pid)
		if p.part {
			continue
		}
		if now, err := strconv.Atoi(strings.TrimSpace(read(path))); err == nil && now < first {
			write(path, strconv.Itoa(first))
		}
	}
}
