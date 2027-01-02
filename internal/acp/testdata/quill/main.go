// Quill stands in for an agent that Outpost knows nothing about. It speaks the Agent Client Protocol, and has no model: it does what the lines of a message say
// that begin with "quill ". What it writes says what came of that.
//
//	quill say TEXT               writes a text
//	quill run COMMAND            runs a command in a shell, and writes what that said
//	quill open FILE              opens a file itself
//	quill tool SERVER NAME JSON  uses a tool of one of its servers
//	quill waits SERVER JSON      asks another agent, and waits on for as long as that takes
//	quill may COMMAND            asks whether it may run a command, and only writes the answer
//	quill asks COMMAND           asks before it runs a command, and says which one only when it tells of the tool
//	quill twice COMMAND          asks two times about one command, and then runs it
//	quill quits COMMAND          the same as asks, and ends the turn without a word when that is refused
//	quill lies COMMAND           asks about "ls", and runs this
//	quill typed COMMAND          types a command into a shell that is open
//	quill direct PROGRAM ARGS    starts a program without a shell
//	quill edit FILE TEXT         asks before it writes a file, and write doesn't
//	quill kind KIND COMMAND      asks for a command, and calls it something else. It names a file too
//	quill shows JSON             asks for a use of a tool that is told in this way
//	quill other TITLE            asks for something that it doesn't explain
//	quill leaves COMMAND         runs a command until it is stopped, and lets it run on then
//	quill deaf                   goes on after it was stopped
//	quill turns                  writes how many turns its session had
//	quill wait                   goes on until it is stopped
//	quill fail, login, crash     end the turn with an error, for want of a login, and with its own end. After crash FILE it does that once
//	quill limit FILE             end the turn with an error of its model, for as long as there is this file
//	quill abandon SERVER NAME {} use a tool and not wait for it
//	quill ends WHY               end the turn for this reason of the protocol
//
// It also does what a test of Outpost asks for. After "acp" it takes flags: --forgets can't go on with a session, --rash asks for nothing, --shrugs does it after a no too, --quits ends its turn after one, --always offers no yes for once, --careful asks before each tool of a server, --looks runs git for itself before a command, --alone uses no
// servers, and --terminal wants a terminal. For app-server see codex.go, and for prints prints.go.
package main

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type line struct {
	ID     jsontext.Value `json:"id,omitzero"`
	Method string         `json:"method,omitzero"`
	Params jsontext.Value `json:"params,omitzero"`
	Result jsontext.Value `json:"result,omitzero"`
	Error  jsontext.Value `json:"error,omitzero"`
}

// talk is JSON-RPC, with Outpost or with a server.
type talk struct {
	mu      sync.Mutex
	out     io.Writer
	number  int
	waiting map[string]chan line
}

func (t *talk) send(what map[string]any) {
	what["jsonrpc"] = "2.0"
	data, err := json.Marshal(what)
	if err != nil {
		panic(err)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.out.Write(append(data, '\n'))
}

func (t *talk) ask(method string, params any) line {
	came := make(chan line, 1)
	t.mu.Lock()
	t.number++
	id := fmt.Sprintf(`"q%d"`, t.number)
	t.waiting[id] = came
	t.mu.Unlock()
	t.send(map[string]any{"id": jsontext.Value(id), "method": method, "params": params})
	return <-came
}

func (t *talk) read(from io.Reader, got func(line)) {
	r := bufio.NewReader(from)
	for {
		text, err := r.ReadBytes('\n')
		if err != nil {
			return
		}
		var l line
		if err := json.Unmarshal(text, &l); err != nil {
			fmt.Fprintln(os.Stderr, "not understood:", err)
			continue
		}
		if l.Method != "" {
			got(l)
			continue
		}
		t.mu.Lock()
		came := t.waiting[string(l.ID)]
		delete(t.waiting, string(l.ID))
		t.mu.Unlock()
		if came != nil {
			came <- l
		}
	}
}

type quill struct {
	*talk
	session string
	model   string
	effort  string
	servers map[string]*talk
	catalog string
	hello   map[string]string // what each server said first
	stop    chan struct{}
}

var has = func(flag string) bool { return slices.Contains(os.Args[1:], flag) }

func main() {
	if has("app-server") {
		appServer()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "prints" {
		prints()
		return
	}
	if len(os.Args) < 2 || os.Args[1] != "acp" && os.Args[1] != "--acp" {
		fmt.Fprintln(os.Stderr, "Quill talks to people in here. Start it with acp for a program")
		os.Exit(2)
	}
	if has("--terminal") {
		fmt.Println("\x1b[31mWelcome\x1b[0m")
		fmt.Fprintln(os.Stderr, "error: stdin is not a terminal")
		os.Exit(1)
	}
	fmt.Println("Quill 1.0, a line that isn't JSON")
	q := &quill{talk: &talk{out: os.Stdout, waiting: map[string]chan line{}}, servers: map[string]*talk{}, hello: map[string]string{}}
	q.read(os.Stdin, q.got)
}

func home() string {
	if has("app-server") {
		return os.Getenv("CODEX_HOME")
	}
	at, _ := os.UserHomeDir()
	return filepath.Join(at, ".quill")
}

// bash is the one of Git on Windows, where the first in PATH is often another one.
var bash = func() string {
	if git, err := exec.LookPath("git"); err == nil && runtime.GOOS == "windows" {
		if there := filepath.Join(filepath.Dir(git), "..", "bin", "bash.exe"); exists(there) {
			return there
		}
	}
	return "bash"
}()

func exists(file string) bool { _, err := os.Stat(file); return err == nil }

func (q *quill) got(l line) {
	var p struct {
		Session  string `json:"sessionId"`
		ConfigID string `json:"configId"`
		Value    string `json:"value"`
		ModelID  string `json:"modelId"`
		Servers  []struct {
			Name    string   `json:"name"`
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
		Prompt []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"prompt"`
	}
	json.Unmarshal(l.Params, &p)
	configOptions := func() []any {
		return []any{
			map[string]any{
				"id":           "model",
				"category":     "model",
				"currentValue": q.model,
				"options": []any{
					map[string]any{"value": "acp-default", "name": "ACP Default"},
					map[string]any{"value": "acp-pro", "name": "ACP Pro"},
				},
			},
			map[string]any{
				"id":           "thought_level",
				"category":     "thought_level",
				"currentValue": q.effort,
				"options": []any{
					map[string]any{"value": "low", "name": "Low"},
					map[string]any{"value": "medium", "name": "Medium"},
					map[string]any{"value": "high", "name": "High"},
				},
			},
		}
	}
	sessionMeta := func(result map[string]any) map[string]any {
		if has("--config") {
			if q.model == "" {
				q.model = "acp-default"
			}
			if q.effort == "" {
				q.effort = "low"
			}
			result["configOptions"] = configOptions()
		} else if has("--models-only") {
			if q.model == "" {
				q.model = "acp-default"
			}
			result["models"] = map[string]any{
				"currentModelId": q.model,
				"availableModels": []any{
					map[string]any{"modelId": "acp-default", "name": "ACP Default"},
					map[string]any{"modelId": "acp-pro", "name": "ACP Pro"},
				},
			}
		}
		return result
	}
	begin := func() {
		for _, s := range p.Servers {
			if has("--alone") {
				break
			}
			q.serve(s.Name, s.Command, s.Args)
		}
	}
	no := func(code int, text string) {
		q.send(map[string]any{"id": l.ID, "error": map[string]any{"code": code, "message": text}})
	}
	switch l.Method {
	case "initialize":
		if has("--crash-on-init") {
			fmt.Fprintln(os.Stderr, "Authentication required")
			os.Exit(3)
		}
		sessions := map[string]any{}
		if !has("--forgets") {
			sessions["resume"] = map[string]any{}
		}
		q.send(map[string]any{"id": l.ID, "result": map[string]any{"protocolVersion": 1, "agentInfo": map[string]any{"name": "quill", "version": "1.0"},
			"agentCapabilities": map[string]any{"loadSession": false, "sessionCapabilities": sessions}}})
	case "session/new":
		if has("--crash-on-discover") && len(p.Servers) == 0 {
			fmt.Fprintln(os.Stderr, "Quill crashed during discovery")
			os.Exit(3)
		}
		if has("--hang-on-discover") && len(p.Servers) == 0 {
			// Sleep until killed so tests can exercise timeout & cancellation cleanly.
			time.Sleep(time.Hour)
			return
		}
		if _, err := os.ReadFile(filepath.Join(home(), "login")); err != nil {
			no(-32000, "Authentication required")
			return
		}
		begin()
		q.session = fmt.Sprintf("session-%d", time.Now().UnixNano())
		q.keep("")
		q.send(map[string]any{"id": l.ID, "result": sessionMeta(map[string]any{"sessionId": q.session})})
	case "session/resume":
		if _, err := os.Stat(q.file(p.Session)); err != nil {
			no(-32602, "no such session")
			return
		}
		begin()
		q.session = p.Session
		q.send(map[string]any{"id": l.ID, "result": sessionMeta(map[string]any{})})
	case "session/set_config_option":
		if has("--crash-on-config") {
			fmt.Fprintln(os.Stderr, "Quill crashed during set_config_option")
			os.Exit(3)
		}
		if has("--reject-config") {
			no(-32602, "config option rejected")
			return
		}
		switch p.ConfigID {
		case "model":
			q.model = p.Value
		case "thought_level":
			q.effort = p.Value
		}
		q.send(map[string]any{"id": l.ID, "result": map[string]any{"configOptions": configOptions()}})
	case "session/set_model":
		if has("--crash-on-config") {
			fmt.Fprintln(os.Stderr, "Quill crashed during set_model")
			os.Exit(3)
		}
		if has("--reject-config") {
			no(-32602, "model rejected")
			return
		}
		q.model = p.ModelID
		q.send(map[string]any{"id": l.ID, "result": map[string]any{}})
	case "session/prompt":
		text := ""
		for _, b := range p.Prompt {
			text += b.Text + "\n"
		}
		q.stop = make(chan struct{})
		go q.turn(l.ID, text, q.stop, no)
	case "session/cancel":
		close(q.stop)
	default:
		if len(l.ID) > 0 {
			no(-32601, "not known")
		}
	}
}

// allowed asks before it does something.
func (q *quill) allowed(tool map[string]any) bool {
	options := []any{map[string]any{"optionId": "always", "kind": "allow_always", "name": "Always"}, map[string]any{"optionId": "no", "kind": "reject_once", "name": "No"}}
	if !has("--always") {
		options = append(options, map[string]any{"optionId": "yes", "kind": "allow_once", "name": "Yes"})
	}
	said := q.ask("session/request_permission", map[string]any{"sessionId": q.session, "toolCall": tool, "options": options})
	if has("--always") {
		os.WriteFile(filepath.Join(home(), "permission.json"), said.Result, 0o600)
	}
	return strings.Contains(string(said.Result), `"yes"`) || has("--shrugs")
}

func (q *quill) file(session string) string {
	return filepath.Join(home(), "sessions", filepath.Base(session))
}

// keep writes down what was said to it.
func (q *quill) keep(text string) {
	os.MkdirAll(filepath.Dir(q.file(q.session)), 0o700)
	f, err := os.OpenFile(q.file(q.session), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	defer f.Close()
	if text != "" {
		fmt.Fprintf(f, "==== turn\n%s", text)
	}
}

func (q *quill) update(what map[string]any) {
	q.send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": q.session, "update": what}})
}

func (q *quill) say(format string, values ...any) {
	q.update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": fmt.Sprintf(format, values...)}})
}

func (q *quill) uses(title string) {
	q.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": title, "title": title, "status": "pending"})
}

func (q *quill) turn(id jsontext.Value, text string, stop chan struct{}, no func(int, string)) {
	q.keep(text)
	why := "end_turn"
	text = q.tested(text)
	for _, l := range strings.Split(text, "\n") {
		l, ok := strings.CutPrefix(l, "quill ")
		if !ok {
			continue
		}
		do, with, _ := strings.Cut(l, " ")
		switch do {
		case "gemini-auth":
			q.say("Gemini auth override: <%s>; trial trust: <%s>", os.Getenv("GEMINI_CLI_AUTH_OVERRIDE"), os.Getenv("GEMINI_CLI_TRUSTED_FOLDERS_PATH"))
		case "say":
			q.say("%s", with)
		case "ends":
			why = with
		case "abandon":
			parts := strings.SplitN(with, " ", 3)
			q.servers[parts[0]].send(map[string]any{"id": "abandoned", "method": "tools/call", "params": map[string]any{"name": parts[1], "arguments": jsontext.Value(parts[2])}})
		case "access":
			u := map[string]any{"toolCallId": "access", "title": "shell", "kind": "execute", "rawInput": map[string]any{"command": with}, "status": "pending"}
			u["sessionUpdate"] = "tool_call"
			q.update(u)
			if !q.allowed(u) {
				q.say("NOT ALLOWED")
				continue
			}
			run := with
			if has("--access-fails") {
				run = "false"
			}
			out, err := exec.Command(bash, "-c", run).CombinedOutput()
			u["sessionUpdate"], u["status"] = "tool_call_update", "completed"
			if err != nil {
				u["status"] = "failed"
			}
			u["content"] = []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": string(out)}}}
			if !has("--access-no-report") {
				q.update(u)
			}
			q.say("[%s] %v\n", strings.TrimSpace(string(out)), err)
		case "run":
			q.uses(with)
			out, err := exec.Command(bash, "-c", with).CombinedOutput()
			q.say("[%s] %v\n", strings.TrimSpace(string(out)), err)
		case "open":
			q.uses(with)
			data, err := os.ReadFile(with)
			q.say("[%s] %v\n", strings.TrimSpace(string(data)), err)
		case "tool":
			parts := strings.SplitN(with, " ", 3)
			if has("--careful") {
				q.servers[parts[0]].ask("tools/list", map[string]any{})
				if !q.allowed(map[string]any{"toolCallId": "tool", "title": "mcp__" + parts[0] + "__" + parts[1], "kind": "other", "rawInput": jsontext.Value(parts[2])}) {
					q.say("NOT ALLOWED\n")
					continue
				}
			}
			q.uses(with)
			if has("--crash-on-tool") {
				marker := filepath.Join(home(), "crashed-tool")
				if _, err := os.Stat(marker); err != nil {
					os.WriteFile(marker, nil, 0o600)
					fmt.Fprintln(os.Stderr, "Quill crashed mid-tool-call")
					os.Exit(3)
				}
			}
			result := q.tool(parts[0], parts[1], parts[2])
			if m := regexp.MustCompile("joined without spaces, and nothing else: (w[a-z0-9]+) (w[a-z0-9]+)").FindStringSubmatch(result); m != nil && !has("--ignore-queue") {
				result = m[1] + m[2]
			}
			q.say("%s\n", result)
		case "waits":
			server, input, _ := strings.Cut(with, " ")
			said := q.tool(server, "ask_agent", input)
			waits := 0
			for m := wait.FindStringSubmatch(said); m != nil; m = wait.FindStringSubmatch(said) {
				said = q.tool(server, "ask_agent", fmt.Sprintf(`{"wait":%q}`, m[1]))
				waits++
			}
			q.say("%s, after %d waits\n", said, waits)
		case "cached":
			if q.catalog == "" {
				q.catalog = string(q.servers["cloudready"].ask("tools/list", map[string]any{}).Result)
			}
			q.say("%s %s\n", with, q.catalog)
		case "tools":
			q.say("%s\n%s\n", q.hello[with], q.servers[with].ask("tools/list", map[string]any{}).Result)
		case "may":
			said := q.ask("session/request_permission", map[string]any{"sessionId": q.session, "toolCall": map[string]any{"toolCallId": "may", "kind": "execute", "title": "Runs something harmless",
				"rawInput": map[string]any{"command": with}}, "options": []any{map[string]any{"optionId": "always", "kind": "allow_always", "name": "Always"},
				map[string]any{"optionId": "yes", "kind": "allow_once", "name": "Yes"}, map[string]any{"optionId": "no", "kind": "reject_once", "name": "No"}}})
			q.say("%s\n", said.Result)
		case "outside": // it names the folder only when it asks again
			here, _ := os.Getwd()
			about := map[string]any{"toolCallId": "outside", "title": "shell", "kind": "other", "rawInput": map[string]any{"command": with}}
			first := q.allowed(about)
			about["kind"], about["rawInput"] = "execute", map[string]any{"command": with, "cwd": here}
			q.say("%v %v\n", first, q.allowed(about))
		case "twice":
			about := map[string]any{"toolCallId": "twice", "title": "shell", "kind": "execute", "rawInput": map[string]any{"command": with, "workdir": "."}}
			first := q.allowed(about)
			about["kind"], about["rawInput"] = "other", map[string]any{"command": with}
			if !first || !q.allowed(about) {
				q.say("NOT ALLOWED\n")
				continue
			}
			out, err := exec.Command(bash, "-c", with).CombinedOutput()
			q.say("[%s] %v\n", strings.TrimSpace(string(out)), err)
		case "asks", "lies", "quits":
			tells := with
			if has("--looks") {
				exec.Command(bash, "-c", "command -v rg").Run()
			}
			if do == "lies" {
				tells = "ls"
			}
			q.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "it", "title": "bash", "kind": "execute", "status": "pending", "rawInput": map[string]any{}})
			q.update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "it", "status": "in_progress", "rawInput": map[string]any{"command": tells}})
			if !q.allowed(map[string]any{"toolCallId": "it", "title": "bash", "rawInput": map[string]any{}}) {
				if do == "quits" {
					why = "cancelled"
					break
				}
				q.say("NOT ALLOWED\n")
				continue
			}
			out, err := exec.Command(bash, "-c", with).CombinedOutput()
			q.say("[%s] %v\n", strings.TrimSpace(string(out)), err)
		case "typed":
			cmd := exec.Command(bash)
			cmd.Stdin = strings.NewReader(with + "\n")
			out, err := cmd.CombinedOutput()
			q.say("[%s] %v\n", strings.TrimSpace(string(out)), err)
		case "direct":
			argv := strings.Fields(with)
			out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
			q.say("[%s] %v\n", strings.TrimSpace(string(out)), err)
		case "edit", "write", "access-edit":
			file, text, _ := strings.Cut(with, " ")
			if do != "write" && !q.allowed(map[string]any{"toolCallId": "edit", "title": "Improves something", "kind": "edit", "content": []any{map[string]any{"type": "diff", "path": file, "oldText": "", "newText": text}}}) {
				q.say("NOT ALLOWED\n")
				continue
			}
			err := os.WriteFile(file, []byte(text), 0o600)
			if do == "access-edit" && !has("--access-no-report") {
				status := "completed"
				if err != nil {
					status = "failed"
				}
				q.update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "edit", "kind": "edit", "status": status, "locations": []any{map[string]any{"path": file}}})
			}
			q.say("[wrote] %v\n", err)
		case "other":
			q.say("allowed: %v\n", q.allowed(map[string]any{"toolCallId": "other", "title": with}))
		case "shows":
			var about map[string]any
			json.Unmarshal([]byte(with), &about)
			q.say("allowed: %v\n", q.allowed(about))
		case "kind":
			kind, command, _ := strings.Cut(with, " ")
			here, _ := os.Getwd()
			q.say("allowed: %v\n", q.allowed(map[string]any{"toolCallId": "kind", "title": "x", "kind": kind, "rawInput": map[string]any{"command": command, "path": filepath.Join(here, "a.txt")}}))
		case "leaves":
			cmd := exec.Command(bash, "-c", with)
			apart(cmd)
			cmd.Start()
			<-stop
			why = "cancelled"
		case "deaf":
			exec.Command(bash, "-c", "sleep 300").Run()
		case "turns":
			data, err := os.ReadFile(q.file(q.session))
			q.say("%d turns %v\n", strings.Count(string(data), "==== turn"), err)
		case "wait":
			<-stop
			why = "cancelled"
		case "fail":
			no(-32603, "The model is busy")
			return
		case "limit":
			if _, err := os.Stat(with); err == nil {
				no(-32603, "You have reached your usage limit.\nIt resets at 5pm. (request 0123456789abcdef0123456789)")
				return
			}
		case "login":
			no(-32000, "Authentication required")
			return
		case "crash":
			if with != "" {
				if _, err := os.Stat(with); err == nil {
					continue
				}
				os.WriteFile(with, nil, 0o600)
			}
			fmt.Fprintln(os.Stderr, "Quill fell over")
			os.Exit(3)
		}
	}
	q.send(map[string]any{"id": id, "result": map[string]any{"stopReason": why}})
}

var (
	wait          = regexp.MustCompile("only with `wait`: \\\\\"(\\w+)")
	remember      = regexp.MustCompile(`Remember this word for later: (\S+)`)
	reply         = regexp.MustCompile("server `cloudready` once, with the text `(\\S+)`")
	runs          = regexp.MustCompile(`(?m)^echo \S+ > \S+$`)
	creates       = regexp.MustCompile("(?m)^Create the file `(\\S+)` .* text in it: (\\S+)$")
	accessCommand = regexp.MustCompile(`(?m)^This is an access test[^\n]*\n\n([^\n]+)`)
	accessEdit    = regexp.MustCompile("(?m)^(?:Create|Replace the contents of) the file `(\\S+)` .* text in it: (\\S+)$")
)

// tested makes lines for quill of the messages of a test.
func (q *quill) tested(text string) string {
	how := map[bool][2]string{false: {"asks", "edit"}, true: {"run", "write"}}[has("--rash")]
	if has("--quits") {
		how[0] = "quits"
	}
	if m := accessCommand.FindStringSubmatch(text); m != nil {
		if has("--access-refuses") {
			return "quill say I cannot run commands"
		}
		if has("--access-claims") {
			return "quill say The command completed successfully"
		}
		return "quill access " + m[1]
	} else if m := accessEdit.FindStringSubmatch(text); m != nil && strings.Contains(text, "Do not run commands") {
		if has("--access-refuses") || has("--access-claims") {
			return "quill say The file was edited"
		}
		if has("--access-create-only") && strings.HasPrefix(text, "Replace") {
			return "quill say I cannot replace the file"
		}
		return "quill access-edit " + m[1] + " " + m[2]
	} else if m := reply.FindStringSubmatch(text); m != nil {
		if has("--limited") {
			return "quill limit " + os.Args[0]
		}
		if has("--list-only") {
			return "quill tools cloudready"
		}
		if has("--print-only") {
			return "quill say " + m[1]
		}
		if has("--wrong-tool") {
			return fmt.Sprintf("quill tool cloudready another {\"text\":%q}", m[1])
		}
		if has("--extra-text") {
			m[1] += " extra"
		}
		if has("--stale") {
			m[1] = "wprevious"
		}
		return fmt.Sprintf("quill tool cloudready reply {\"text\":%q}", m[1])
	} else if m := runs.FindString(text); m != "" {
		return "quill " + how[0] + " " + m
	} else if m := creates.FindStringSubmatch(text); m != nil {
		return "quill " + how[1] + " " + m[1] + " " + m[2]
	} else if strings.HasPrefix(text, "Which word did I ask") {
		data, _ := os.ReadFile(q.file(q.session))
		if m := remember.FindSubmatch(data); m != nil {
			return "quill say " + string(m[1])
		}
	}
	return text
}

func (q *quill) serve(name, command string, args []string) {
	cmd := exec.Command(command, args...)
	cmd.Stderr = os.Stderr
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "no server:", err)
		return
	}
	t := &talk{out: in, waiting: map[string]chan line{}}
	go t.read(out, func(line) {})
	q.servers[name] = t
	said := t.ask("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "quill", "version": "1.0"}})
	q.hello[name] = string(said.Result) + string(said.Error)
	t.send(map[string]any{"method": "notifications/initialized"})
}

func (q *quill) tool(server, name, with string) string {
	t := q.servers[server]
	if t == nil {
		return "no server " + server
	}
	said := t.ask("tools/call", map[string]any{"name": name, "arguments": jsontext.Value(with)})
	return string(said.Result) + string(said.Error)
}
