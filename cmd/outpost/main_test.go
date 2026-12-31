package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestSupportedDesktopAndSSHDiscoveryOnlyOffersAgents(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("additional agent integrations are not supported on this platform")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	if err := os.WriteFile(filepath.Join(home, "codex"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	found := find(nil)
	at := slices.IndexFunc(found, func(k settings.Kind) bool { return k.ID == "codex" })
	if at < 0 {
		t.Fatal("installed Codex was not offered")
	}
	if found[at].On || found[at].First {
		t.Fatal("discovery enabled or selected an agent")
	}
	if got := find([]settings.Kind{found[at]}); slices.ContainsFunc(got, func(k settings.Kind) bool { return k.ID == "codex" }) {
		t.Fatal("discovery replaced an existing agent choice")
	}
}
