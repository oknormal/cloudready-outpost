package keep

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/oknormal/cloudready-outpost/internal/bridge"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/remote"
)

const deployRelaySocket = "deploy-ref"

func deployRelayEnv(self, shared string) []string {
	socket := ""
	if shared != "" {
		socket = filepath.Join(shared, deployRelaySocket)
	}
	return []string{bridge.DeployProgram + "=" + self, bridge.DeploySocket + "=" + socket}
}

func (a *Agent) deploymentRelay() []string {
	if a.Box != nil && runtime.GOOS != "linux" {
		// makeBox already gave the agent its environment without a socket.
		return nil
	}
	self, err := a.Itself()
	if err != nil {
		a.Host.Log("The deployment ref relay couldn't find Outpost: %v", err)
		return deployRelayEnv("", "")
	}
	socket := filepath.Join(a.Shared, deployRelaySocket)
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		a.Host.Log("The deployment ref relay couldn't clear its socket: %v", err)
		return deployRelayEnv(self, "")
	}
	stop, err := bridge.Serve(context.Background(), socket, bridge.Relay, a.serveDeploy)
	if err != nil {
		a.Host.Log("The deployment ref relay couldn't start: %v", err)
		return deployRelayEnv(self, "")
	}
	a.closing = append(a.closing, stop)
	return deployRelayEnv(self, a.Seen)
}

func (a *Agent) serveDeploy(ctx context.Context, message jsontext.Value) any {
	fail := func(err error) bridge.DeployReply {
		code := 1
		if errors.Is(err, remote.ErrDeployConflict) {
			code = 2
		}
		return bridge.DeployReply{Code: code, Error: err.Error()}
	}
	var request struct {
		ID     int               `json:"id"`
		Method string            `json:"method"`
		Params bridge.DeployCall `json:"params"`
	}
	if err := json.Unmarshal(message, &request, json.RejectUnknownMembers(true)); err != nil || request.Method != bridge.DeployCommand || !filepath.IsAbs(request.Params.Folder) {
		return fail(errors.New("invalid deployment ref request"))
	}
	call := request.Params
	action, err := a.Remotes.Deploy(ctx, call.Folder, call.Operation, call.Commit)
	if err != nil {
		return fail(err)
	}
	if action.Write {
		if err := a.allowDeployRef(ctx, action); err != nil {
			return fail(err)
		}
		a.Host.Log("Running for the agent: %s", action.Exact)
	}
	result, err := action.Do(ctx)
	if err != nil {
		return fail(err)
	}
	data, err := json.Marshal(result)
	if err != nil {
		return fail(err)
	}
	return bridge.DeployReply{Result: data}
}

func (a *Agent) allowDeployRef(ctx context.Context, action remote.DeployRef) error {
	permissions := [...]protocol.Asked{protocol.AskedDeploy, protocol.AskedPushMain}
	for ctx.Err() == nil {
		before := a.Host.May()
		for _, permission := range permissions {
			if set := before.Of(permission); set != protocol.Allow && set != protocol.Ask {
				return errors.New(a.NotAllowed(label(permission)).Why)
			}
		}
		same := true
		for _, permission := range permissions {
			if v := a.Permitted(ctx, permission, action.Exact, action.Folder); !v.Allow {
				return errors.New(v.Why)
			}
			after := a.Host.May()
			for _, check := range permissions {
				same = same && before.Of(check) == after.Of(check)
			}
			if !same {
				break
			}
		}
		if same {
			return ctx.Err()
		}
	}
	return ctx.Err()
}
