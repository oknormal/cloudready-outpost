package bridge

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	DeployCommand = "deploy-ref"
	DeployProgram = "OUTPOST_DEPLOY_REF"
	DeploySocket  = "OUTPOST_DEPLOY_REF_SOCKET"
)

type DeployCall struct {
	Folder    string `json:"folder"`
	Operation string `json:"operation"`
	Commit    string `json:"commit,omitempty"`
}

type DeployReply struct {
	Code   int            `json:"code"`
	Error  string         `json:"error,omitempty"`
	Result jsontext.Value `json:"result,omitzero"`
}

func deploy(args []string) (int, error) {
	if len(args) < 1 || len(args) > 2 {
		return 1, errors.New("give a deploy ref operation and, for a write, its full commit ID")
	}
	socket := os.Getenv(DeploySocket)
	if socket == "" {
		return 1, errors.New("this command has no Outpost deployment ref relay")
	}
	folder, err := os.Getwd()
	if err != nil {
		return 1, err
	}
	call := DeployCall{Folder: folder, Operation: args[0]}
	if len(args) == 2 {
		call.Commit = args[1]
	}
	result, err := callDeploy(socket, call)
	if err != nil {
		return 1, err
	}
	if result.Error != "" {
		return result.Code, errors.New(result.Error)
	}
	if result.Code != 0 || len(result.Result) == 0 {
		return 1, errors.New("the Outpost deployment ref relay returned an invalid answer")
	}
	_, err = fmt.Fprintln(os.Stdout, string(result.Result))
	if err != nil {
		return 1, err
	}
	return 0, nil
}

func callDeploy(socket string, call DeployCall) (DeployReply, error) {
	var result DeployReply
	conn, err := dial(socket)
	if err != nil {
		return result, errors.New("the Outpost deployment ref relay is unavailable")
	}
	defer conn.Close()
	request, err := json.Marshal(map[string]any{"id": 1, "method": DeployCommand, "params": call})
	if err != nil {
		return result, err
	}
	if _, err := conn.Write(append(request, '\n')); err != nil {
		return result, errors.New("the Outpost deployment ref relay disconnected")
	}
	line, err := Line(bufio.NewReader(io.LimitReader(conn, 128<<10)))
	if err != nil {
		return result, errors.New("the Outpost deployment ref relay disconnected")
	}
	if err := json.Unmarshal(line, &result); err != nil {
		return result, errors.New("the Outpost deployment ref relay returned an invalid answer")
	}
	return result, nil
}
