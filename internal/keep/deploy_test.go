package keep

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/bridge"
	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// A turn to deploy changes what others get, so it takes the permission to deploy and the one for main, and both have to count when it happens.
func TestTheTurnToDeploy(t *testing.T) {
	a, p, there := withRemote(t)
	turn := func(message string) string {
		tree := hub.Git(t, a.Job.Folder, "hash-object", "-t", "tree", "-w", os.DevNull)
		return hub.Git(t, a.Job.Folder, "commit-tree", tree, "-m", message)
	}
	first, second := turn(`{"host":"first"}`), turn(`{"host":"second"}`)
	relay := func(operation, commit string) bridge.DeployReply {
		t.Helper()
		message, err := json.Marshal(map[string]any{"id": 1, "method": bridge.DeployCommand, "params": bridge.DeployCall{Folder: a.Job.Folder, Operation: operation, Commit: commit}})
		if err != nil {
			t.Fatal(err)
		}
		return a.serveDeploy(t.Context(), message).(bridge.DeployReply)
	}
	has := func() string { return hub.Git(t, a.Job.Folder, "ls-remote", there.Address, "refs/deploys/*") }
	of := func(asked []string) (permissions []protocol.Asked) {
		for _, question := range asked {
			permission, _, _ := strings.Cut(question, ": ")
			permissions = append(permissions, protocol.Asked(permission))
		}
		return permissions
	}
	no := func() (agents.Answer, error) { return agents.Answer{}, nil }
	yes := func() (agents.Answer, error) { return agents.Answer{Allow: true}, nil }

	if got := relay("read-turn", ""); got.Code != 0 || got.Error != "" || got.Result == nil || len(p.heard()) != 0 {
		t.Fatalf("reading asks nobody: %+v", got)
	}

	p.says = no
	if got := relay("acquire", first); got.Code != 1 || got.Error == "" || has() != "" {
		t.Errorf("%+v %s", got, has())
	}
	if asked := of(p.heard()); !slices.Equal(asked, []protocol.Asked{protocol.AskedDeploy}) {
		t.Error("after a no it asks nothing more:", asked)
	}
	questions := 0
	p.says = func() (agents.Answer, error) { questions++; return agents.Answer{Allow: questions == 1}, nil }
	if got := relay("acquire", first); got.Code != 1 || has() != "" {
		t.Errorf("a yes to deploy is none for main: %+v %s", got, has())
	}
	p.heard()

	p.says = func() (agents.Answer, error) {
		p.change(func(may *protocol.Permissions) { may.PushMain = protocol.Never })
		return yes()
	}
	if got := relay("acquire", first); got.Code != 1 || has() != "" {
		t.Errorf("one of the two was taken away while the other was asked: %+v %s", got, has())
	}
	p.says = yes
	p.heard()
	if got := relay("acquire", first); got.Code != 1 || has() != "" || len(p.heard()) != 0 {
		t.Errorf("it asks although one of them is Never: %+v %s", got, has())
	}

	p.change(func(may *protocol.Permissions) { may.PushMain = protocol.Allow })
	p.says = func() (agents.Answer, error) {
		p.change(func(may *protocol.Permissions) { may.PushMain = protocol.Ask })
		return yes()
	}
	if got := relay("acquire", first); got.Code != 0 || got.Error != "" || !strings.HasPrefix(has(), first) {
		t.Errorf("%+v %s", got, has())
	}
	if asked := of(p.heard()); !slices.Equal(asked, []protocol.Asked{protocol.AskedDeploy, protocol.AskedDeploy, protocol.AskedPushMain}) {
		t.Error("what was Allow before has to be asked now:", asked)
	}

	p.says = yes
	if got := relay("acquire", second); got.Code != 2 || !strings.HasPrefix(has(), first) {
		t.Errorf("somebody else has the turn, which is code 2: %+v %s", got, has())
	}
	if got := relay("release", first); got.Code != 0 || has() != "" {
		t.Errorf("%+v %s", got, has())
	}
}

func TestWhatTheDeployRelayTakes(t *testing.T) {
	a, p, _ := withRemote(t)
	folder := string(must(json.Marshal(a.Job.Folder)))
	commit := strings.Repeat("1", 40)
	for name, message := range map[string]string{
		"another method":        `{"id":1,"method":"call","params":{"folder":` + folder + `,"operation":"acquire","commit":"` + commit + `"}}`,
		"no folder":             `{"id":1,"method":"` + bridge.DeployCommand + `","params":{"operation":"acquire","commit":"` + commit + `"}}`,
		"a folder from here":    `{"id":1,"method":"` + bridge.DeployCommand + `","params":{"folder":"shop","operation":"acquire","commit":"` + commit + `"}}`,
		"more than it knows":    `{"id":1,"method":"` + bridge.DeployCommand + `","params":{"folder":` + folder + `,"operation":"acquire","commit":"` + commit + `","force":true}}`,
		"another operation":     `{"id":1,"method":"` + bridge.DeployCommand + `","params":{"folder":` + folder + `,"operation":"delete","commit":"` + commit + `"}}`,
		"a part of a commit":    `{"id":1,"method":"` + bridge.DeployCommand + `","params":{"folder":` + folder + `,"operation":"acquire","commit":"1111111"}}`,
		"a branch":              `{"id":1,"method":"` + bridge.DeployCommand + `","params":{"folder":` + folder + `,"operation":"record","commit":"main"}}`,
		"a write without one":   `{"id":1,"method":"` + bridge.DeployCommand + `","params":{"folder":` + folder + `,"operation":"release"}}`,
		"outside of its folder": `{"id":1,"method":"` + bridge.DeployCommand + `","params":{"folder":"/","operation":"acquire","commit":"` + commit + `"}}`,
		"no JSON":               `acquire`,
	} {
		if got, ok := a.serveDeploy(t.Context(), jsontext.Value(message)).(bridge.DeployReply); !ok || got.Code != 1 || got.Error == "" || got.Result != nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if asked := p.heard(); len(asked) != 0 {
		t.Error("the person was asked for what can't be done", asked)
	}
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}
