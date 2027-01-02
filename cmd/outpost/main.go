// Outpost starts agents on this computer for chats in CloudReady. PROTOCOL.md has all that CloudReady can ask of it.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/acp"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/app"
	"github.com/oknormal/cloudready-outpost/internal/apps"
	"github.com/oknormal/cloudready-outpost/internal/background"
	"github.com/oknormal/cloudready-outpost/internal/bridge"
	"github.com/oknormal/cloudready-outpost/internal/browser"
	"github.com/oknormal/cloudready-outpost/internal/claude"
	"github.com/oknormal/cloudready-outpost/internal/codex"
	"github.com/oknormal/cloudready-outpost/internal/computer"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/desktop"
	"github.com/oknormal/cloudready-outpost/internal/docker"
	"github.com/oknormal/cloudready-outpost/internal/hold"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/memory"
	"github.com/oknormal/cloudready-outpost/internal/newest"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/replies"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/terminals"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// version is set by the build of a release.
var version = "0.2.0-dev"

// Where new versions are looked for and downloaded. A build to try updates can have another place, with -ldflags. What comes from there is checked all the same.
var (
	list      = newest.List
	downloads = update.Downloads
)

func main() {
	// These have to be first: this program is also what runs in the sandbox of an agent and of a window, and what holds an agent, and what an agent starts to get its tools.
	sandbox.Hook()
	docker.Hook()
	browser.Hook()
	hold.Hook()
	memory.Hook()
	bridge.Hook()
	if err := run(); err != nil {
		if code := app.Ended(0); errors.As(err, &code) {
			os.Exit(int(code))
		}
		fmt.Fprintln(os.Stderr, "outpost:", err)
		os.Exit(1)
	}
}

func run() error {
	store, err := settings.Place()
	if err != nil {
		return err
	}
	folder, err := os.Getwd()
	if err != nil {
		return err
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	kept := os.Getenv(update.Kept) != ""
	os.Unsetenv(update.Kept)
	updates := &app.Updates{
		Find: func(ctx context.Context, own string, now time.Time) (rested, latest string, err error) {
			return newest.Find(ctx, list, own, now)
		},
		Get:   update.Release{Downloads: downloads}.Get,
		Times: update.Usual, Patience: 2 * time.Minute, Settles: 5 * time.Second, Kept: kept,
	}
	lacks := browser.Lately(desktop.Screen)
	person := &desktop.Desktop{Program: program, Version: version, Folder: filepath.Join(store.Folder, "window")}
	guard := memory.New(program, computer.Memory)
	keeper := &keep.Keeper{Store: store, Screen: desktop.Screen, Memory: guard}
	runner := agents.Kinds{
		Own: map[string]agents.Runner{protocol.ClaudeCode: &claude.Runner{Keeper: keeper, Version: version}},
		Ways: map[settings.Way]agents.Runner{
			settings.WayACP:     &acp.Runner{Keeper: keeper, Version: version},
			settings.WayCodex:   &acp.Runner{Keeper: keeper, Version: version, Env: codex.Home(), Speaks: codex.Speaks},
			settings.WayReplies: replies.New(keeper, version),
		},
	}
	return app.App{
		Version: version, Out: os.Stdout, Store: store, Folder: folder, Program: program, Updates: updates, Administrator: private.Administrator(),
		Desktop: person, Icon: person, Open: person.Open, Runner: runner, Look: look, Find: find, Service: background.AtLogin{}, Apps: apps.OfPerson{Icon: desktop.AppIcon, Folder: store.Folder}, Tell: person.Tell, Times: link.Usual, Problems: sandbox.Problems,
		PageProblems:   func() []sandbox.Problem { return browser.Problems(desktop.Screen()) },
		WindowProblems: person.WindowProblems,
		Browser:        func(preferred protocol.Permission) string { return lacks(preferred == settings.Debugger) },
		Repositories:   repositories.Paths, Together: repositories.Together, Pick: person.ChooseFolder, ChooseLimit: person.ChooseLimit,
		Terminals: func(server string) control.Terminals {
			return &terminals.Finder{Server: server, Program: claude.Installed, States: claude.States}
		},
		Graphics: sandbox.Graphics,
		Machine:  &computer.Machine{Docker: hasDocker, Browser: func() bool { return browser.Supported && len(browser.Problems(desktop.Screen())) == 0 }},
		Memory:   guard,
		Newest:   func(ctx context.Context) (string, error) { return newest.Release(ctx, newest.Releases) },
	}.Do(context.Background(), os.Args[1:])
}

// look says whether an agent of this computer can start, and which version it is when that is known without starting it.
func look(ctx context.Context, kind settings.Kind) (version string, err error) {
	if kind.ID == protocol.ClaudeCode {
		return claude.Look(ctx)
	}
	return kind.Version, acp.Look(kind)
}

// find looks which known agents are installed. Where no other one can run yet, there is nothing to offer.
func find(has []settings.Kind) []settings.Kind {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return nil
	}
	return known.Find(has)
}

// hasDocker says whether agents can use Docker. In the sandbox they have one of their own, and without it that of this computer.
func hasDocker(sandboxed bool) bool {
	if sandboxed {
		return docker.Supported()
	}
	_, err := exec.LookPath("docker")
	return err == nil
}
