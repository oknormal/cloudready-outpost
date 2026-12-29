package acp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestDeployRefRelayIsAvailableToCommands(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		if runtime.GOOS != "linux" && boxed || runtime.GOOS == "windows" {
			t.Skip("this test needs a Linux sandbox or a POSIX shell")
		}
		r := computer(t, boxed)
		server := hub.New(t)
		server.Project(r.folder)
		tree := hub.Git(t, r.folder, "hash-object", "-t", "tree", "-w", os.DevNull)
		oid := hub.Git(t, r.folder, "commit-tree", tree, "-m", `{"host":"this computer"}`)
		r.start()
		if said, asked := r.does("ACQUIRED", `quill run "$OUTPOST_DEPLOY_REF" deploy-ref acquire `+oid); !strings.Contains(said, "{}") || asked != "" {
			t.Fatal(said, asked)
		}
		if said, asked := r.does("HOLDER", `quill run "$OUTPOST_DEPLOY_REF" deploy-ref read-turn`); !strings.Contains(said, oid) || asked != "" {
			t.Fatal(said, asked)
		}
		if said, _ := r.does("RELEASED", `quill run "$OUTPOST_DEPLOY_REF" deploy-ref release `+oid); !strings.Contains(said, "{}") {
			t.Fatal(said)
		}
	})
}

func TestDeployRefRelayChecksBothPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("this test needs a POSIX shell")
	}
	for _, test := range []struct {
		name         string
		deploy, push protocol.Permission
		asked        []string
		ok           bool
	}{
		{name: "no deploy", deploy: protocol.Never, push: protocol.Allow},
		{name: "no push", deploy: protocol.Allow, push: protocol.Never},
		{name: "ask deploy", deploy: protocol.Ask, push: protocol.Allow, asked: []string{"deploy:"}, ok: true},
		{name: "ask for both", deploy: protocol.Ask, push: protocol.Ask, asked: []string{"deploy:", "pushMain:"}, ok: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := computer(t, false)
			server := hub.New(t)
			server.Project(r.folder)
			tree := hub.Git(t, r.folder, "hash-object", "-t", "tree", "-w", os.DevNull)
			oid := hub.Git(t, r.folder, "commit-tree", tree, "-m", "holder")
			r.job.Settings.Permissions.Deploy, r.job.Settings.Permissions.PushMain = test.deploy, test.push
			r.says = "yes"
			r.start()
			said, asked := r.does("RESULT", `quill run "$OUTPOST_DEPLOY_REF" deploy-ref acquire `+oid)
			if strings.Contains(said, "{}") != test.ok {
				t.Fatal(said)
			}
			if test.ok {
				ref := hub.Git(t, filepath.Join(server.Folder, "shop.git"), "rev-parse", "refs/deploys/prod-turn")
				if ref != oid {
					t.Fatal("the turn wasn't written", ref)
				}
			} else {
				refs := hub.Git(t, filepath.Join(server.Folder, "shop.git"), "for-each-ref", "refs/deploys")
				if refs != "" {
					t.Fatal("a deployment ref was written", refs)
				}
			}
			if test.asked == nil && asked != "" {
				t.Fatal("asked about a denied write", asked)
			}
			for _, permission := range test.asked {
				if !strings.Contains(asked, permission+" outpost deploy-ref acquire "+oid+" ("+server.Address+", refs/deploys/prod-turn)") {
					t.Fatalf("permission %q wasn't checked: %s", permission, asked)
				}
			}
		})
	}
}
