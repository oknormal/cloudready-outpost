package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestAddAnAgent(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	program := filepath.Join(home, "quill")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if err := os.WriteFile(program, []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(home, ".quill"), 0o700)
	r.secret(".aws/credentials")
	has(t, r.must("agents"), "Claude Code: ready, starts new chats", "agents add NAME")

	add := []string{"agents", "add", "Quill", "--login", "~/.quill", "--", program, "serve", "--acp", "two words", "; rm -rf ~", "a\u202eb"}
	for _, answer := range []ask.Answer{ask.No, ask.None} {
		r.person.Answers <- answer
		if _, err := r.do(add...); err == nil {
			t.Errorf("added after %v", answer)
		}
	}
	desktop := r.Desktop
	r.Desktop = ask.Nobody{}
	if _, err := r.do(add...); err == nil {
		t.Error("added with nobody there")
	}
	r.Desktop = desktop
	if said := r.must("agents"); strings.Contains(said, "Quill") {
		t.Error(said)
	}

	r.person.Answers <- ask.Yes
	r.must(add...)
	asked := r.person.Asked()
	q := asked[len(asked)-1]
	if !q.Exact || !strings.HasPrefix(q.Text, program+" serve --acp 'two words' '; rm -rf ~' ") || strings.Contains(q.Text, "\u202e") {
		t.Errorf("%+v", q)
	}
	has(t, q.Text, filepath.Join("~", ".quill"), "no other login")
	has(t, r.must("agents"), "Quill: ready\n", "serve --acp 'two words'", filepath.Join("~", ".quill"))

	before := len(r.person.Asked())
	for _, bad := range [][]string{
		add, {"agents", "add", "quill", "--", program}, {"agents", "add", "Claude Code", "--", program}, {"agents", "add", "Other"}, {"agents", "add", "Other", "--"}, {"agents", "add", "--", program},
		{"agents", "add", "Other", "--login", "~/.aws", "--", program}, {"agents", "add", "Other", "--login", "~", "--", program}, {"agents", "add", "Other", "--", "there-is-no-such-program"},
		{"agents", "add", "Other", program}, {"agents", "add", "Other", "--", program, strings.Repeat("x", 100_000)}, {"agents", "remove", "Claude Code"}, {"agents", "remove", "nobody"}, {"agents", "off"}, {"agents", "nothing"},
	} {
		if _, err := r.do(bad...); err == nil {
			t.Errorf("%q worked", bad)
		}
	}
	if n := len(r.person.Asked()); n != before {
		t.Errorf("it asked %d times about what can't be", n-before)
	}

	has(t, r.must("agents", "off", "claude-code"), "Claude Code is off")
	has(t, r.must("agents"), "Claude Code: off", "Quill: ready, starts new chats")
	r.must("agents", "on", "Claude Code")
	r.must("agents", "remove", "quill")
	all, err := r.Store.Kinds()
	if err != nil || len(all) != 1 || !settings.KindOf(all, "claude-code").First {
		t.Errorf("%+v %v", all, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".quill")); err != nil {
		t.Error("its folder is gone")
	}
}

func TestAnAgentThatOthersCouldChange(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	now, _ := r.Store.Load()
	now.CommonFolder, now.Sandbox = filepath.Join(r.Folder, "dev"), "on"
	quill := filepath.Join(r.Folder, "dev", "quill", "bin", "quill.js")
	os.MkdirAll(filepath.Dir(quill), 0o700)
	os.WriteFile(quill, []byte("#!/usr/bin/env node\n"), 0o700)
	os.WriteFile(filepath.Join(r.Folder, "dev", "quill", "package.json"), []byte("{}"), 0o600)
	text, err := adding(settings.Kind{Name: "Quill", Command: []string{quill}}, now)
	if err != nil {
		t.Fatal(err)
	}
	has(t, text, "one of them could change it")
}
