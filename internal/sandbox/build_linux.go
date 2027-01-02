package sandbox

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/docker"
	"github.com/oknormal/cloudready-outpost/internal/paths"
)

// stand puts this program where the agent looks for shells and git. The inner box is made from what is in the outer one, so
// the real ones are there too, elsewhere, and the inner box gets them back.
func stand(helper string) (outer, inner []mount) {
	seen := map[string]bool{}
	for _, name := range []string{"bash", "sh", "dash", "zsh", "ksh", "fish", "git"} {
		for _, p := range []string{find(name), "/usr/bin/" + name, "/bin/" + name} {
			if p, err := filepath.EvalSymlinks(p); err == nil && filepath.IsAbs(p) && !seen[p] {
				seen[p] = true
				real := fmt.Sprintf("/run/programs/%d", len(seen))
				outer = append(outer, mount{"--ro-bind", p, real}, mount{"--ro-bind", helper, p})
				inner = append(inner, mount{"--ro-bind", real, p})
			}
		}
	}
	return outer, inner
}

type mount struct {
	kind, from, to string // kind is an option of bwrap: --ro-bind, --bind, --tmpfs, --symlink
}

func (b *box) build() (err error) {
	for _, tool := range []struct {
		name string
		path *string
	}{{"bwrap", &b.Bwrap}, {"pasta", &b.pasta}, {"nsenter", &b.Nsenter}, {"ip", &b.IP}, {"bash", &b.bash}} {
		if *tool.path = full(tool.name); *tool.path == "" {
			return fmt.Errorf("%s is missing. \"outpost status\" says how to install it", tool.name)
		}
	}
	c := b.config
	b.only6 = onlyIPv6()
	now := b.namesNow()
	named := now()
	for name, content := range map[string]string{"resolv.conf": named, "box.gob": ""} {
		if err := os.WriteFile(filepath.Join(b.Dir, name), []byte(content), 0o700); err != nil {
			return err
		}
	}
	for _, p := range slices.Concat(c.Agent, c.AgentRead, []string{b.Dir}) {
		if paths.Inside("/tmp", p) && !paths.Inside(b.Home, p) {
			return fmt.Errorf("%s can't be in /tmp, which the agent shares with its commands", p)
		}
	}
	bind := func(kind string, paths ...string) (m []mount) {
		for _, p := range paths {
			m = append(m, mount{kind, p, p})
		}
		return m
	}
	extra := func(kind string, paths ...string) []mount {
		m := bind(kind, paths...)
		for _, p := range paths {
			for _, at := range b.links[p] {
				m = append(m, mount{kind, p, at})
			}
		}
		return m
	}
	b.inside.Prefix = "/run/" + prefixName
	system := []mount{{"--tmpfs", "", "/run"}, {"--ro-bind", c.Helper, self}, {"--ro-bind", c.Helper, b.inside.Prefix}}
	for _, p := range []string{"/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32"} {
		if to, err := os.Readlink(p); err == nil {
			system = append(system, mount{"--symlink", to, p})
		} else if _, err := os.Stat(p); err == nil {
			system = append(system, bind("--ro-bind", p)...)
		}
	}
	for _, p := range []string{"/usr", "/etc", "/opt", "/nix", "/gnu", "/home/linuxbrew/.linuxbrew", "/var/lib/ca-certificates"} { // On openSUSE, the certificates in /etc are links to the last one
		if _, err := os.Stat(p); err == nil {
			system = append(system, bind("--ro-bind", p)...)
		}
	}
	// Scripts and virtual environments have the home folder as it is named, such as /home/ada for /data/home/ada. What is in a folder from above is there already
	if named, err := os.UserHomeDir(); err == nil && filepath.Clean(named) != b.Home && !slices.ContainsFunc(system, func(m mount) bool { return paths.Inside(m.to, named) }) {
		system = append(system, mount{"--symlink", b.Home, filepath.Clean(named)})
	}
	// Whoever reaches the service of Nix can have it download something, with all that is open to that service
	if _, err := os.Stat("/nix/var/nix/daemon-socket"); err == nil {
		system = append(system, mount{"--tmpfs", "", "/nix/var/nix/daemon-socket"})
	}
	// Often a link to somewhere in /run (e.g. systemd-resolved stub-resolv.conf)
	if resolv, err := filepath.EvalSymlinks("/etc/resolv.conf"); err == nil {
		system = append(system, mount{"--ro-bind", filepath.Join(b.Dir, "resolv.conf"), resolv})
	} else if to, err := os.Readlink("/etc/resolv.conf"); err == nil {
		if !filepath.IsAbs(to) {
			to = filepath.Clean(filepath.Join("/etc", to))
		}
		system = append(system, mount{"--ro-bind", filepath.Join(b.Dir, "resolv.conf"), to})
	}
	opened, err := b.forPnpm() // And what is mounted in the home folder. The check at the start takes all else there for something of the person
	if err != nil {
		return err
	}
	devices := []mount{}
	if c.Graphics {
		opened, both := graphics()
		devices, system = opened, append(system, both...)
	}
	shared := []mount{}
	for _, p := range c.Programs {
		versions, err := b.versions(p)
		if err != nil {
			return err
		}
		if versions == nil {
			versions = bind("--ro-bind", p)
		}
		shared = append(shared, versions...)
	}
	places, err := b.gitSettings()
	if err != nil {
		return err
	}
	for _, p := range places {
		shared = append(shared, mount{"--ro-bind", b.gitCopy(p), filepath.Join(b.Home, p)})
	}
	if to, err := filepath.EvalSymlinks(filepath.Join(b.Home, ".config/git/ignore")); err == nil {
		shared = append(shared, mount{"--ro-bind", to, filepath.Join(b.Home, ".config/git/ignore")})
	}
	if b.Mounts, err = b.planned(); err != nil {
		return err
	}
	for _, d := range []string{"fences", "again"} {
		p := filepath.Join(b.Dir, d)
		if d == "again" {
			err = os.WriteFile(p, nil, 0o600)
		} else {
			err = os.Mkdir(p, 0o700)
		}
		if err != nil {
			return err
		}
	}
	// With all that sandbox-net has mounted in them
	kind := "--bind"
	if c.ReadOnly {
		kind = "--ro-bind"
	}
	shared = append(shared, bind(kind, b.Mounts.Shared...)...)
	shared = append(append(shared, extra("--ro-bind", c.Open.Read...)...), extra("--bind", c.Open.Write...)...)

	standing, back := stand(c.Helper)
	ways := []mount{}
	for _, w := range []struct {
		way    Way
		at     string
		direct string
	}{{c.Own, ownWay, ""}, {c.Way, commandsWay, ownServers}} {
		if w.way == nil {
			continue
		}
		file := filepath.Join(b.Dir, filepath.Base(w.at))
		l, err := Listen(file)
		if err != nil {
			return err
		}
		if w.at == commandsWay {
			e := entryOf(l)
			b.way, l = e, e
		}
		b.open(w.way, l)
		ways = append(ways, mount{"--ro-bind", file, w.at})
		if w.at == ownWay {
			b.env = append(b.env, proxy(wayPort, w.direct)...)
			b.Closed = append(b.Closed, ownWay)
		} else {
			b.Proxy = proxy(wayPort, w.direct)
			back = append(back, mount{"--ro-bind", w.at, w.at})
		}
	}
	if c.Browser != nil {
		file := filepath.Join(b.Dir, filepath.Base(browserWay))
		l, err := Listen(file)
		if err != nil {
			return err
		}
		b.open(c.Browser, l)
		ways, back = append(ways, mount{"--ro-bind", file, browserWay}), append(back, mount{"--ro-bind", browserWay, browserWay})
	}
	if !b.alone {
		file := filepath.Join(b.Dir, filepath.Base(lendWay))
		l, err := Listen(file)
		if err != nil {
			return err
		}
		b.lends(l)
		b.inside.Lend = lendWay
		b.Closed = append(b.Closed, lendWay)
		ways = append(ways, mount{"--ro-bind", file, lendWay})
	}
	if c.Gate != nil {
		file := filepath.Join(b.Dir, filepath.Base(gateWay))
		l, err := Listen(file)
		if err != nil {
			return err
		}
		b.open(gate{c.Gate}, l)
		b.inside.Gate = gateWay
		b.Closed = append(b.Closed, gateWay)
		ways = append(ways, mount{"--ro-bind", file, gateWay})
	}
	if c.Docker != nil {
		out, in, err := b.docker()
		if err != nil {
			return err
		}
		ways, back = append(ways, out...), append(back, in...)
	}
	doorOut, doorIn, err := b.openDoor()
	if err != nil {
		return err
	}
	ways, back = append(ways, doorOut...), append(back, doorIn...)
	hidden := []mount{}
	for _, p := range c.AgentHidden {
		hidden = append(hidden, mount{"--tmpfs", "", p})
	}
	outer := slices.Concat(system, devices, []mount{{"--tmpfs", "", b.Home}, {"--bind", b.Dir + "/tmp", "/tmp"}}, bind("--bind", b.Dir),
		bind("--ro-bind", b.Dir+"/box.gob", b.Dir+"/resolv.conf", b.gitCopy("")), []mount{{"--ro-bind", b.Dir + "/box.gob", boxFile}},
		shared, bind("--bind", c.Agent...), bind("--ro-bind", c.AgentRead...), hidden, standing, ways)
	// The inner box is made in the outer one, where this program is elsewhere
	inner := slices.Concat(system, []mount{{"--ro-bind", self, self}, {"--ro-bind", self, b.inside.Prefix}, {"--bind", b.Dir + "/home", b.Home}, {"--bind", b.Dir + "/tmp", "/tmp"}}, shared, back)
	own := []string{"--unshare-user", "--uid", strconv.Itoa(os.Getuid()), "--gid", strconv.Itoa(os.Getgid()), "--unshare-pid", "--unshare-ipc", "--unshare-uts",
		"--die-with-parent", "--new-session", "--proc", "/proc"}
	b.Outer = append(slices.Clone(own), "--dev", "/dev")
	// The one of the outer box, which has little in it. With "--dev", bwrap makes a second user namespace that nobody can enter
	own = append(own, "--dev-bind", "/dev", "/dev")
	if c.Own != nil {
		b.Outer = append(b.Outer, "--unshare-net")
	}
	if b.Net {
		own = append(own, "--unshare-net")
	}
	if b.Inner, err = b.arrange(own, inner); err != nil {
		return err
	}
	if b.Outer, err = b.arrange(b.Outer, outer); err != nil {
		return err
	}
	if b.Unreachable, err = addresses(); err != nil {
		return err
	}
	if err := b.givePorts(); err != nil {
		return err
	}
	run := fmt.Sprintf("/run/user/%d", os.Getuid())
	b.Closed = append(b.Closed, run, "/run/dbus", "/run/systemd/private", "/run/systemd/journal", "/run/docker.sock", "/run/podman", "/run/WSL", "/tmp/.X11-unix", "/mnt", "/media", "/root")
	for _, m := range shared {
		opened = append(opened, m.to)
	}
	b.Closed = slices.DeleteFunc(b.Closed, func(p string) bool {
		return slices.ContainsFunc(opened, func(o string) bool { return paths.Inside(p, o) })
	})
	if c.Own == nil {
		b.followNames(now, named)
	}
	return b.finish(opened)
}

// forPnpm tells pnpm in the home folder of commands where its store is, and gives the files for that. A project remembers the one that it was installed from, and
// pnpm refuses to go on with another one. By itself it takes another one here, because it can't link files from one mount to the next. When it is told, it copies them.
func (b *box) forPnpm() (files []string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	data := cmp.Or(os.Getenv("PNPM_HOME"), filepath.Join(cmp.Or(os.Getenv("XDG_DATA_HOME"), filepath.Join(home, ".local/share")), "pnpm"))
	if !paths.Inside(home, data) { // It isn't writable here
		return nil, nil
	}
	store := filepath.Join(data, "store")
	quoted, err := json.Marshal(store)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(b.Dir, "home/.config/pnpm"), 0o700); err != nil {
		return nil, err
	}
	// The first is for pnpm up to version 10, and the second since 11
	for name, text := range map[string]string{".config/pnpm/rc": "store-dir=" + store, ".config/pnpm/config.yaml": "storeDir: " + string(quoted)} {
		if err := os.WriteFile(filepath.Join(b.Dir, "home", name), []byte(text+"\n"), 0o600); err != nil {
			return nil, err
		}
		files = append(files, filepath.Join(b.Home, name))
	}
	return files, nil
}

// versions are what is in a folder where a project gets another version of a program when it needs one: another Python of uv, or another browser of
// Playwright. So what the person has is there for reading, and the folder itself is that of the box. It is nil for all other folders.
func (b *box) versions(folder string) (found []mount, err error) {
	if folder != filepath.Join(b.Home, ".local/share/uv/python") && folder != filepath.Join(b.Home, ".cache/ms-playwright") {
		return nil, nil
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	found = []mount{}
	for _, e := range entries {
		p := filepath.Join(folder, e.Name())
		if strings.HasPrefix(e.Name(), ".") { // Locks and the like
			continue
		}
		if to, err := os.Readlink(p); err == nil { // uv has one for cpython-3.12, and makes it again for a newer 3.12.x
			found = append(found, mount{"--symlink", to, p})
		} else {
			found = append(found, mount{"--ro-bind", p, p})
		}
	}
	return found, nil
}

// docker puts the command `docker` first in PATH, and in place of the one of the computer, which would only say that nothing answers. The socket of
// the computer's Docker stays closed: see Closed.
func (b *box) docker() (outer, inner []mount, err error) {
	d := b.config.Docker
	b.Docker, b.Asked = true, newName()
	in := docker.Inside{Folder: b.Folder, Push: d.Push, Secret: docker.Sum(b.Asked), Keep: !b.alone}
	if b.alone && in.Push == docker.AskedFirst {
		in.Push = docker.Always
	}
	data, err := json.Marshal(in)
	if err != nil {
		return nil, nil, err
	}
	settings, fetch := filepath.Join(b.Dir, "docker.json"), filepath.Join(b.Dir, "docker-fetch")
	if err := os.WriteFile(settings, data, 0o600); err != nil {
		return nil, nil, err
	}
	l, err := Listen(fetch)
	if err != nil {
		return nil, nil, err
	}
	b.open(d.Fetch, l)
	images := "--bind"
	if b.alone {
		images = "--ro-bind"
	}
	outer = []mount{{"--ro-bind", b.config.Helper, docker.Command}, {"--ro-bind", d.Programs, docker.Programs}, {images, d.Images, docker.Images},
		{"--ro-bind", settings, docker.Settings}, {"--ro-bind", settings, settings}, {"--ro-bind", fetch, docker.Fetch}}
	for _, m := range outer {
		if m.to != settings {
			inner = append(inner, mount{m.kind, m.to, m.to})
		}
	}
	for _, p := range []string{find("docker"), "/usr/bin/docker", "/usr/local/bin/docker"} {
		if p, err := filepath.EvalSymlinks(p); err == nil && filepath.IsAbs(p) && filepath.Base(p) == "docker" && !paths.Inside(b.Home, p) {
			outer = append(outer, mount{"--ro-bind", b.config.Helper, p})
		}
	}
	path := "/usr/local/bin:/usr/bin:/bin"
	b.env = slices.DeleteFunc(b.env, func(e string) bool {
		has, ok := strings.CutPrefix(e, "PATH=")
		if ok {
			path = has
		}
		return ok
	})
	b.env = append(b.env, "PATH="+docker.Folder+":"+path)
	return outer, inner, nil
}

// Listen makes a socket, also where its full path is too long for one.
func Listen(file string) (net.Listener, error) {
	folder, err := os.Open(filepath.Dir(file))
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	l, err := net.Listen("unix", fmt.Sprintf("/proc/self/fd/%d/%s", folder.Fd(), filepath.Base(file)))
	if err == nil {
		l.(*net.UnixListener).SetUnlinkOnClose(false) // Dir goes as a whole
	}
	return l, err
}

// arrange puts the mounts in order, the outer folders first, and gives each folder between two of them a mount of its own.
//
// Without that, an agent could rename such a folder in between, such as .claude above .claude/settings.json, and put another one
// in its place: a mount can't be renamed, but what it is in can.
func (b *box) arrange(args []string, mounts []mount) ([]string, error) {
	at := map[string]mount{}
	for _, m := range mounts {
		at[m.to] = m // A later one counts
	}
	for _, m := range mounts {
		for up := filepath.Dir(m.to); up != "/"; up = filepath.Dir(up) {
			base, ok := at[up]
			if !ok {
				continue
			}
			if base.kind != "--bind" {
				break
			}
			rel, _ := filepath.Rel(up, m.to)
			private := paths.Inside(b.Dir, base.from)
			parts, from, to := strings.Split(rel, "/"), base.from, up
			for i, part := range parts {
				from, to = filepath.Join(from, part), filepath.Join(to, part)
				if i == len(parts)-1 {
					break
				}
				if private {
					if err := os.MkdirAll(from, 0o700); err != nil {
						return nil, err
					}
				}
				if _, ok := at[to]; !ok {
					at[to] = mount{"--bind", from, to}
				}
			}
			if private && m.kind == "--symlink" { // It stays there for the next box, and older versions of bwrap don't make one that is there
				if err := os.Symlink(m.from, from); err != nil && !errors.Is(err, os.ErrExist) {
					return nil, err
				}
				delete(at, m.to)
			} else if private { // Where it goes has to exist
				if info, err := os.Stat(m.from); m.kind != "--tmpfs" && err == nil && !info.IsDir() {
					f, err := os.OpenFile(from, os.O_CREATE|os.O_WRONLY, 0o600)
					if err != nil {
						return nil, err
					}
					f.Close()
				} else if err := os.MkdirAll(from, 0o700); err != nil {
					return nil, err
				}
			}
			break
		}
	}
	order := []string{}
	for to := range at {
		order = append(order, to)
	}
	slices.SortFunc(order, func(a, b string) int {
		return slices.Compare(strings.Split(a, "/"), strings.Split(b, "/"))
	})
	for _, to := range order {
		m := at[to]
		args = append(args, m.kind)
		if m.from != "" {
			args = append(args, m.from)
		}
		args = append(args, m.to)
	}
	return args, nil
}

// addresses of this computer that would lead out of the network of the agent and back to servers of this computer, such as those
// that listen on all addresses. The networks of Docker and of virtual machines are closed as a whole.
func addresses() (list []string, err error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for _, i := range interfaces {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			return nil, err
		}
		_, notBridge := os.Stat("/sys/class/net/" + i.Name + "/bridge")
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.IsLinkLocalUnicast() && n.IP.To4() == nil {
				continue
			}
			if n.IP.To4() != nil {
				list = append(list, n.IP.String()+"/32")
			} else {
				list = append(list, n.IP.String()+"/128")
			}
			if notBridge == nil {
				list = append(list, (&net.IPNet{IP: n.IP.Mask(n.Mask), Mask: n.Mask}).String())
			}
		}
	}
	return list, nil
}
