package bridge

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What a command for deploys says with its code is what a script goes by: a mistake here would be a deploy while another one runs.
func TestDeployAnswers(t *testing.T) {
	var asked struct {
		Method string     `json:"method"`
		Params DeployCall `json:"params"`
	}
	for name, c := range map[string]struct {
		args   []string
		answer any
		code   int
		says   string // in the error, or in the output when the code is 0
	}{
		"done":                     {args: []string{"read-turn"}, answer: DeployReply{Result: jsontext.Value(`{"holder":"x"}`)}, says: `{"holder":"x"}`},
		"with a commit":            {args: []string{"acquire", "0a1b"}, answer: DeployReply{Result: jsontext.Value(`{}`)}, says: "{}"},
		"somebody else deploys":    {args: []string{"acquire", "0a1b"}, answer: DeployReply{Code: 2, Error: "held by x"}, code: 2, says: "held by x"},
		"not allowed":              {args: []string{"acquire", "0a1b"}, answer: DeployReply{Code: 1, Error: "no"}, code: 1, says: "no"},
		"a code without a reason":  {args: []string{"acquire", "0a1b"}, answer: DeployReply{Code: 2, Result: jsontext.Value(`{}`)}, code: 1, says: "invalid answer"},
		"nothing in it":            {args: []string{"acquire", "0a1b"}, answer: DeployReply{}, code: 1, says: "invalid answer"},
		"something else":           {args: []string{"acquire", "0a1b"}, answer: []string{"yes"}, code: 1, says: "invalid answer"},
		"no operation":             {answer: DeployReply{Result: jsontext.Value(`{}`)}, code: 1, says: "give a deploy ref operation"},
		"more than it understands": {args: []string{"acquire", "0a1b", "--force"}, answer: DeployReply{Result: jsontext.Value(`{}`)}, code: 1, says: "give a deploy ref operation"},
	} {
		t.Run(name, func(t *testing.T) {
			defer os.Chdir(os.TempDir()) // what it is in now is gone then
			folder := t.TempDir()
			if err := os.Chdir(folder); err != nil {
				t.Fatal(err)
			}
			folder, _ = os.Getwd()
			asked.Method = ""
			socket := filepath.Join(t.TempDir(), "s")
			end := serves(t, socket, func(_ context.Context, message jsontext.Value) any {
				if err := json.Unmarshal(message, &asked); err != nil {
					t.Error(err)
				}
				return c.answer
			})
			defer end()
			t.Setenv(DeploySocket, socket)
			_, out := piped(t)
			code, err := deploy(c.args)
			said := ""
			if err != nil {
				said = err.Error()
			} else {
				line, _ := Line(bufio.NewReader(out))
				said = strings.TrimSpace(string(line))
			}
			if code != c.code || (err == nil) != (code == 0) || !strings.Contains(said, c.says) {
				t.Errorf("%d %q %v", code, said, err)
			}
			if asked.Method == "" {
				return
			}
			if asked.Method != DeployCommand || asked.Params.Folder != folder || asked.Params.Operation != c.args[0] || len(c.args) == 2 && asked.Params.Commit != c.args[1] {
				t.Errorf("%+v", asked)
			}
		})
	}
}

// Without an answer it is never a yes.
func TestDeployWithoutAnAnswer(t *testing.T) {
	if err := os.Chdir(os.TempDir()); err != nil { // on Linux each call goes to the folder of its socket, also that of an earlier test
		t.Fatal(err)
	}
	t.Setenv(DeploySocket, "")
	if code, err := deploy([]string{"acquire", "0a1b"}); code != 1 || err == nil {
		t.Error("no socket:", code, err)
	}
	socket := filepath.Join(t.TempDir(), "s")
	t.Setenv(DeploySocket, socket)
	if code, err := deploy([]string{"acquire", "0a1b"}); code != 1 || err == nil {
		t.Error("nobody there:", code, err)
	}
	for name, says := range map[string]string{"it hangs up": "", "half an answer": `{"code":0,"result":{}}`, "no JSON": "ok\n", "too long": strings.Repeat(" ", 200<<10) + `{"result":{}}` + "\n"} {
		os.Remove(socket)
		l, err := listen(socket)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			Line(bufio.NewReader(c))
			c.Write([]byte(says))
		}()
		if code, err := deploy([]string{"acquire", "0a1b"}); code != 1 || err == nil {
			t.Errorf("%s: %d %v", name, code, err)
		}
		l.Close()
	}
}
