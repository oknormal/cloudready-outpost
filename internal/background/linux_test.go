//go:build linux

package background

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// installed says whether something starts Outpost at the next login.
func installed() bool {
	for _, of := range []func() (string, error){unitFile, entryFile} {
		if file, err := of(); err == nil {
			if _, err := os.Lstat(file); err == nil {
				return true
			}
		}
	}
	return false
}

func TestEntry(t *testing.T) {
	got := entry(`/home/sam/my $tools/100%/outpost`, []variable{{"PATH", "/usr/bin:/home/sam/`a` \"b\"\\c\nExec=/bad"}})
	want := "\nExec=env \"PATH=/usr/bin:/home/sam/\\\\`a\\\\` \\\\\"b\\\\\"\\\\\\\\c\\nExec=/bad\" \"/home/sam/my \\\\$tools/100%%/outpost\" run\n"
	if !strings.Contains(got, want) {
		t.Errorf("%s isn't in\n%s", want, got)
	}
}

// An imitation of a system without systemd: this program is started at once, and by the desktop later.
func TestWithoutSystemd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	validate, _ := exec.LookPath("desktop-file-validate")
	t.Setenv("PATH", t.TempDir()) // no systemctl
	program := filepath.Join(home, `ground "control" $1`)
	if err := os.WriteFile(program, []byte("#!/bin/sh\n: > \""+home+"/ran\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, ".config/autostart/cloudready-outpost.desktop")

	t.Setenv("XDG_CURRENT_DESKTOP", "sway")
	if err := (AtLogin{}).Install(program); !errors.Is(err, ErrOnlyNow) {
		t.Errorf("without a desktop that starts it: %v", err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("there is a file that nothing reads")
	}

	started := func() {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if os.Remove(home+"/ran") == nil {
				return
			}
			if time.Now().After(end) {
				t.Fatal("it was never started")
			}
		}
	}
	started()

	t.Setenv("XDG_CURRENT_DESKTOP", "ubuntu:GNOME")
	for range 2 {
		if err := (AtLogin{}).Install(program); err != nil {
			t.Fatal(err)
		}
		started()
	}
	if validate != "" {
		if said, err := exec.Command(validate, file).CombinedOutput(); err != nil {
			t.Errorf("%v: %s", err, said)
		}
	}
	for range 2 { // the second time there is nothing
		if err := (AtLogin{}).Remove(); err != nil {
			t.Error(err)
		}
	}
	if left, _ := os.ReadDir(home + "/.config"); len(left) > 0 {
		t.Errorf("%v is left", left)
	}
}

// An update only replaces the program. The unit is from the version that was installed first, and the person can have changed it.
func TestRenew(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("PATH", home)
	asked := func() string {
		said, _ := os.ReadFile(home + "/asked")
		os.Remove(home + "/asked")
		return string(said)
	}
	if err := os.WriteFile(home+"/systemctl", []byte("#!/bin/sh\necho \"$@\" >> '"+home+"/asked'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	const program = `/home/sam/my $tools/100%/outpost`
	if err := (AtLogin{}).Renew(program); err != nil || asked() != "" {
		t.Errorf("without a unit: %v", err)
	}

	file, elsewhere := home+"/.config/systemd/user/cloudready-outpost.service", home+"/dotfiles.service"
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, file); err != nil {
		t.Fatal(err)
	}
	now := unit(program, []variable{{"PATH", "/usr/bin"}, {"MINE", "1"}})
	earlier := strings.Replace(now, "OOMPolicy=continue\n", "", 1)
	for _, one := range []struct{ what, has, program, want string }{
		{"of an earlier version", earlier, program, now},
		{"of this version", now, program, now},
		{"with a choice of the person", earlier + "\n[Service]\nOOMPolicy=kill\n", program, earlier + "\n[Service]\nOOMPolicy=kill\n"},
		{"for another Outpost", earlier, "/tmp/outpost", earlier},
	} {
		if err := os.WriteFile(elsewhere, []byte(one.has), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := (AtLogin{}).Renew(one.program); err != nil {
			t.Errorf("%s: %v", one.what, err)
		}
		if got, _ := os.ReadFile(file); string(got) != one.want {
			t.Errorf("%s:\n%s", one.what, got)
		}
		want := ""
		if one.has != one.want {
			want = "--user daemon-reload\n"
		}
		if got := asked(); got != want {
			t.Errorf("%s: systemctl was asked for %q", one.what, got)
		}
	}
	if link, err := os.Readlink(file); err != nil || link != elsewhere {
		t.Errorf("the link is gone: %v", err)
	}
}
