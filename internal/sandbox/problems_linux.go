package sandbox

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// --- What has to be installed ---

func find(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		p, _ = filepath.Abs(p)
		return p
	}
	for _, dir := range []string{"/usr/bin", "/usr/sbin", "/sbin", "/bin"} { // A service often has a shorter PATH
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return filepath.Join(dir, name)
		}
	}
	return ""
}

// full is find without the short versions of BusyBox, which lack options that the sandbox needs.
func full(name string) string {
	p := find(name)
	if to, err := filepath.EvalSymlinks(p); err == nil && filepath.Base(to) == "busybox" {
		return ""
	}
	return p
}

// Problems says what is missing for a sandbox. Empty means that nothing is known to be in the way: Start still checks each time.
func Problems(ctx context.Context) []Problem {
	program, _ := os.Executable()
	return problems(ctx, program, hooked)
}

// trying is set for what problems starts. A program that got there without Hook must not start another one.
const trying = "OUTPOST_SANDBOX_TRY"

func problems(ctx context.Context, program string, hooked bool) (list []Problem) {
	if os.Getenv(trying) != "" {
		return []Problem{{What: "main has to call sandbox.Hook first"}}
	}
	release, _ := os.ReadFile("/etc/os-release")
	install := installer(string(release))
	missing, packages := []string{}, []string{}
	for _, t := range [][2]string{{"bwrap", "bubblewrap"}, {"pasta", "passt"}, {"nsenter", "util-linux"}, {"ip", "iproute2"}, {"bash", "bash"}} {
		if full(t[0]) == "" {
			missing = append(missing, t[0])
			if t[1] == "iproute2" && strings.Contains(install, "dnf") {
				t[1] = "iproute"
			} else if t[1] == "util-linux" && strings.Contains(install, "apk") {
				t[1] = "util-linux-misc"
			}
			packages = append(packages, t[1])
		}
	}
	if len(missing) > 0 {
		p := Problem{What: strings.Join(missing, " and ") + " missing"}
		if install != "" {
			p.Fix = install + " " + strings.Join(packages, " ")
		} else {
			p.What += ". Most distributions have them in the packages " + strings.Join(packages, ", ")
		}
		list = append(list, p)
	}
	bwrap, pasta := find("bwrap"), find("pasta")
	if len(missing) > 0 {
		// The setting is known without trying, and people should only have to do this once
		if setting(restricted) == "1" {
			list = append(list, refused(setting, cmp.Or(bwrap, "/usr/bin/bwrap"), cmp.Or(pasta, "/usr/bin/pasta"), program, ""))
		}
		return list
	}
	if f, err := os.OpenFile(fuse, os.O_RDWR, 0); err == nil {
		f.Close()
	} else if errors.Is(err, os.ErrPermission) {
		return append(list, Problem{What: "Only the administrator can use /dev/fuse, which protects the Git folders", Fix: "echo 'KERNEL==\"fuse\", MODE=\"0666\"' | sudo tee /etc/udev/rules.d/60-cloudready-outpost.rules && sudo chmod 666 /dev/fuse"})
	} else {
		return append(list, Problem{What: "/dev/fuse is missing, which protects the Git folders", Fix: "echo fuse | sudo tee /etc/modules-load.d/cloudready-outpost.conf && sudo modprobe fuse"})
	}
	// From this program, as at a start: a profile of AppArmor can count for this program only
	// Without Hook, it would do all that it does again, and that again
	try := func() error {
		if !hooked {
			return insideTry(ctx, bwrap, pasta)
		}
		cmd := exec.CommandContext(ctx, program, "sandbox-try", bwrap, pasta)
		cmd.Env, cmd.WaitDelay = append(os.Environ(), trying+"=1"), time.Second
		out, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			return errors.New("the try didn't end in time")
		}
		if err != nil {
			return errors.New(cmp.Or(strings.TrimPrefix(string(bytes.TrimSpace(out)), said), err.Error()))
		}
		return nil
	}
	err := try()
	// A missing permission stays. Other things can be over in a moment, such as when the computer is out of processes
	if err != nil && !denied(err.Error()) {
		select {
		case <-time.After(time.Second):
			err = try()
		case <-ctx.Done():
		}
	}
	if err != nil {
		return append(list, refused(setting, bwrap, pasta, program, err.Error()))
	}
	return list
}

// tryFor is how long each of the two can take. They mostly need less than a tenth of a second.
const tryFor = 20 * time.Second

// insideTry makes a network, and a box in a box, which is what agents need. Some systems only allow a part of that.
func insideTry(ctx context.Context, bwrap, pasta string) error {
	box := []string{bwrap, "--unshare-user", "--unshare-pid", "--unshare-net", "--dev-bind", "/", "/", "--proc", "/proc", "--"}
	network := []string{pasta, "--config-net", "--quiet", "--foreground", "-t", "none", "-u", "none", "-T", "none", "-U", "none", "--"}
	for _, argv := range [][]string{append(slices.Concat(box, box), find("true")), append(network, find("true"))} {
		ctx, done := context.WithTimeout(ctx, tryFor)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Env, cmd.WaitDelay = clean, time.Second
		out, err := cmd.CombinedOutput()
		late := ctx.Err() != nil
		done()
		if late {
			return fmt.Errorf("%s didn't end", filepath.Base(argv[0]))
		}
		if err != nil {
			if text := bytes.TrimSpace(out); len(text) > 0 {
				return errors.New(string(text))
			}
			return fmt.Errorf("%s: %w", filepath.Base(argv[0]), err)
		}
	}
	return nil
}

const restricted = "kernel/apparmor_restrict_unprivileged_userns"

func setting(name string) string {
	data, _ := os.ReadFile("/proc/sys/" + name)
	return strings.TrimSpace(string(data))
}

// ownProfile is what newer versions of Ubuntu have for bwrap. It allows a box, but not a second one in it, also when the setting is off.
const ownProfile = "/etc/apparmor.d/bwrap-userns-restrict"

// fuse is a variable for the tests, which also run where it is missing, such as in a container.
var fuse = "/dev/fuse"

// ownInstalled is where the command that refused suggests puts the profile.
var ownInstalled = "/etc/apparmor.d/cloudready-outpost"

// denied is whether what bwrap or pasta said means that a permission is missing, and not that something else went wrong.
func denied(why string) bool {
	why = strings.ToLower(why)
	return slices.ContainsFunc([]string{"permission denied", "operation not permitted", "no permissions to create"}, func(s string) bool { return strings.Contains(why, s) })
}

// refused says why no sandbox can be made. why is what the try said, or "" when nothing was tried. The settings of the system are only
// blamed when they can be the reason: AppArmor forbids, so only when a permission is missing.
func refused(setting func(string) string, bwrap, pasta, program, why string) Problem {
	because := ""
	if why != "" {
		because = ": " + why
	}
	text := profile(bwrap, pasta, program)
	appArmor := Problem{"AppArmor doesn't let Outpost make a sandbox",
		"sudo tee /etc/apparmor.d/cloudready-outpost >/dev/null <<'END' && sudo apparmor_parser -r /etc/apparmor.d/cloudready-outpost\n" + text + "END"}
	if data, _ := os.ReadFile(ownInstalled); string(data) == text {
		appArmor.What += ", although its profile is there"
	}
	appArmor.What += because
	forbidden := why == "" || denied(why)
	const system = "This system doesn't let programs make a sandbox"
	switch {
	case forbidden && setting(restricted) == "1":
		return appArmor
	case setting("kernel/unprivileged_userns_clone") == "0":
		return Problem{system + because, "echo kernel.unprivileged_userns_clone=1 | sudo tee /etc/sysctl.d/60-cloudready-outpost.conf && sudo sysctl --system"}
	case setting("user/max_user_namespaces") == "0":
		return Problem{system + because, "echo user.max_user_namespaces=15000 | sudo tee /etc/sysctl.d/60-cloudready-outpost.conf && sudo sysctl --system"}
	case !denied(why):
		return Problem{"The sandbox didn't work when it was tried" + because, ""}
	}
	if enabled, _ := os.ReadFile("/sys/module/apparmor/parameters/enabled"); strings.HasPrefix(string(enabled), "Y") && exists(ownProfile) {
		return appArmor
	}
	return Problem{"The sandbox doesn't work here" + because, ""}
}

// profile is for AppArmor of Ubuntu, which only lets programs with a profile make a sandbox. The one that newer versions have for
// bwrap doesn't let a box be made in another one, and it isn't changed: this one only counts for what Outpost starts.
// It limits nothing by itself. The boxes do that. pasta is in it because older versions have no
// profile for pasta, and with that of newer ones Outpost couldn't end pasta.
func profile(bwrap, pasta, program string) string {
	quoted := func(p string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`, `{`, `\{`, `}`, `\}`, `^`, `\^`, `@`, `\@`).Replace(p) + `"`
	}
	if p, err := filepath.EvalSymlinks(bwrap); err == nil {
		bwrap = p
	}
	if p, err := filepath.EvalSymlinks(pasta); err == nil {
		pasta = p
	}
	const all = `capability, network, mount, remount, umount, pivot_root, signal, ptrace, dbus, unix, mqueue, io_uring, userns, change_profile,`
	return `abi <abi/4.0>,
include <tunables/global>

profile cloudready-outpost ` + quoted(program) + ` flags=(attach_disconnected,mediate_deleted) {
  ` + all + `
  /{,**} rwlkm,
  /** pux,
  ` + quoted(bwrap) + ` cx -> box,
  ` + quoted(pasta) + ` cx -> network,

  profile network flags=(attach_disconnected,mediate_deleted) {
    ` + all + `
    /{,**} rwlkm,
    /** pux,
    ` + quoted(pasta+".avx2") + ` ix,
  }

  profile box flags=(attach_disconnected,mediate_deleted) {
    ` + all + `
    /{,**} rwlkm,
    /** ix,
  }
}
`
}

// Installer gives the start of the command that installs a package, from the content of /etc/os-release, or "" when it isn't known.
func Installer(release string) string { return installer(release) }

func installer(release string) string {
	ids := ""
	for line := range strings.Lines(release) {
		if name, value, _ := strings.Cut(strings.TrimSpace(line), "="); name == "ID" || name == "ID_LIKE" {
			ids += " " + strings.Trim(value, `"`)
		}
	}
	for _, id := range strings.Fields(ids) {
		switch id {
		case "debian", "ubuntu":
			return "sudo apt install"
		case "fedora", "rhel":
			return "sudo dnf install"
		case "arch":
			return "sudo pacman -S"
		case "suse", "opensuse":
			return "sudo zypper install"
		case "alpine":
			return "sudo apk add"
		case "void":
			return "sudo xbps-install"
		}
	}
	return ""
}
