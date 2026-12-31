package browser

import (
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// Problems says what a window lacks on this computer, besides what the sandbox of agents does: that one needs the same from bubblewrap and AppArmor,
// since both have a box in a box. screen has the variables of the screen, if there is one now.
func Problems(screen []string) []sandbox.Problem {
	release, _ := os.ReadFile("/etc/os-release")
	_, err := exec.LookPath("xauth")
	return lacks(screen, string(release), runtime.GOARCH, exists, err == nil)
}

func lacks(screen []string, release, arch string, there func(string) bool, xauth bool) (list []sandbox.Problem) {
	install := sandbox.Installer(release)
	if _, err := find("linux", there); err != nil {
		list = append(list, sandbox.Problem{What: capital(err.Error()), Fix: getBrowser(release, install, arch)})
	}
	if !xauth && value(screen, "WAYLAND_DISPLAY") == "" && value(screen, "DISPLAY") != "" {
		p := sandbox.Problem{What: "xauth missing, which gives the window its own access to the screen"}
		if install != "" {
			name := "xauth"
			if strings.Contains(install, "dnf") {
				name = "xorg-x11-xauth"
			} else if strings.Contains(install, "pacman") {
				name = "xorg-xauth"
			}
			p.Fix = install + " " + name
		}
		list = append(list, p)
	}
	return list
}

// getBrowser gives the command for a browser. The package chromium of Ubuntu is the one from Snap, so there it is Google Chrome.
func getBrowser(release, install, arch string) string {
	id, like := "", ""
	for line := range strings.Lines(release) {
		switch name, v, _ := strings.Cut(strings.TrimSpace(line), "="); name {
		case "ID":
			id = strings.Trim(v, `"`)
		case "ID_LIKE":
			like = strings.Trim(v, `"`)
		}
	}
	switch {
	case id == "ubuntu" || strings.Contains(like, "ubuntu") && id != "linuxmint":
		if arch != "amd64" {
			return ""
		}
		const file = "google-chrome-stable_current_amd64.deb"
		return `cd "$(mktemp -d)" && wget https://dl.google.com/linux/direct/` + file + " && sudo apt install ./" + file
	case install == "":
		return ""
	}
	return install + " chromium"
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// LacksForAgents says what is in the way of a browser that agents use, for the person, or nothing. window is for one that the person sees.
func LacksForAgents(window bool, screen func() []string) string {
	if _, err := find("linux", exists); err != nil {
		said := err.Error()
		if !strings.HasPrefix(said, "the browser") {
			said = "there is no Chrome on this computer that Outpost can use. " + wanted
		}
		return strings.TrimSuffix(capital(said), ".") + "."
	}
	if _, err := exec.LookPath("bwrap"); err != nil && !exists("/usr/bin/bwrap") {
		return "Bubblewrap is missing, which makes the sandbox of the browser."
	}
	if !window {
		return ""
	}
	var env []string
	if screen != nil {
		env = screen()
	}
	switch {
	case value(env, "WAYLAND_DISPLAY") != "":
	case value(env, "DISPLAY") == "":
		return "There is no screen for the window of the browser."
	default:
		if _, err := exec.LookPath("xauth"); err != nil {
			return "Xauth is missing, which gives the window of the browser its own access to the screen."
		}
	}
	return ""
}
