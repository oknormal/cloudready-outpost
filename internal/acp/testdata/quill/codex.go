package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// With app-server in place of acp, Quill speaks as Codex does there, as far as Outpost uses it. These lines are the ones for that:
//
//	quill say, run, open, edit, tool, wait, turns   as for the other one. It asks before run and edit
//	quill until                               goes on until it gets a message
//	quill limit FILE                          is at a usage limit for as long as there is this file, which says when that is over
//	quill helper COMMAND                      has an agent of its own run it
//	quill more, root, permits                 ask for more than one command or one change, and write the answer
//	quill async TEXT                          says something for the person while it goes on
//
// Flags: --version=V, --never says that it asks for nothing, --typed can't turn off that it types into programs, --other doesn't know what that is, --key has no plan.

var typing = "unified_exec_tty"

type codex struct {
	model, effort string
	readChecks    int
	*quill
	mu       sync.Mutex
	turn     string
	queue    []string
	more     chan struct{}
	limit    int64
	features map[string]bool
}

func flag(name string) string {
	for _, a := range os.Args {
		if value, ok := strings.CutPrefix(a, name+"="); ok {
			return value
		}
	}
	return ""
}

func appServer() {
	c := &codex{quill: &quill{talk: &talk{out: os.Stdout, waiting: map[string]chan line{}}, servers: map[string]*talk{}, hello: map[string]string{}},
		features: map[string]bool{typing: true, "apps": true, "hooks": true, "tried_out": true, "shell": true}}
	if has("--other") {
		delete(c.features, typing)
	}
	c.read(os.Stdin, c.got)
}

var refuses = regexp.MustCompile(`(?m)^quill refuse (.+)$`) // the turn itself

func (c *codex) got(l line) {
	var p struct {
		Model    string `json:"model"`
		Thread   string `json:"threadId"`
		Turn     string `json:"turnId"`
		Expected string `json:"expectedTurnId"`
		Policy   string `json:"approvalPolicy"`
		Reviewer string `json:"approvalsReviewer"`
		Config   struct {
			Effort   string          `json:"model_reasoning_effort"`
			Features map[string]bool `json:"features"`
			Servers  map[string]struct {
				Enabled *bool    `json:"enabled"`
				Command string   `json:"command"`
				Args    []string `json:"args"`
			} `json:"mcp_servers"`
		} `json:"config"`
		Input []struct {
			Text string `json:"text"`
		} `json:"input"`
	}
	json.Unmarshal(l.Params, &p)
	yes := func(what map[string]any) { c.send(map[string]any{"id": l.ID, "result": what}) }
	no := func(text string) {
		c.send(map[string]any{"id": l.ID, "error": map[string]any{"code": -32600, "message": text}})
	}
	text := ""
	for _, i := range p.Input {
		text += i.Text + "\n"
	}
	switch l.Method {
	case "initialize":
		version := flag("--version")
		if version == "" {
			version = "0.180.0"
		}
		yes(map[string]any{"userAgent": "outpost/" + version + " (Quill 1.0; x86_64) quill"})
	case "initialized":
	case "account/read":
		account := any(nil)
		if _, err := os.Stat(filepath.Join(home(), "auth.json")); err == nil {
			account = map[string]any{"type": "chatgpt"}
		}
		yes(map[string]any{"account": account, "requiresOpenaiAuth": true})
	case "account/rateLimits/read":
		if has("--key") {
			no("chatgpt authentication required")
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		first := map[string]any{"usedPercent": 42, "resetsAt": time.Now().Unix() + 9000}
		if c.limit != 0 {
			first = map[string]any{"usedPercent": 100, "resetsAt": c.limit}
		}
		yes(map[string]any{"rateLimits": map[string]any{"primary": first, "secondary": nil}})
	case "experimentalFeature/list":
		list := []any{}
		for name, on := range c.features {
			list = append(list, map[string]any{"name": name, "enabled": on, "defaultEnabled": name != "tried_out"})
		}
		yes(map[string]any{"data": list, "nextCursor": nil})
	case "model/list":
		if has("--versioned-models") {
			yes(map[string]any{"data": []any{
				map[string]any{"id": "gpt-6-astra", "model": "gpt-6-astra"},
				map[string]any{"id": "gpt-6.3-astra", "model": "gpt-6.3-astra"},
				map[string]any{"id": "gpt-6.10-sol", "model": "gpt-6.10-sol"},
				map[string]any{"id": "gpt-6.4-astra", "model": "gpt-6.3-astra"},
			}})
			return
		}
		yes(map[string]any{"data": []any{map[string]any{"id": "test-model", "model": "test-model", "supportedReasoningEfforts": []any{map[string]any{"reasoningEffort": "low"}, map[string]any{"reasoningEffort": "medium"}}}}, "nextCursor": nil})
	case "config/read":
		yes(map[string]any{"config": map[string]any{"mcp_servers": map[string]any{"mine": map[string]any{}, "cloudready": map[string]any{}}}})
	case "thread/start", "thread/resume":
		c.session = p.Thread
		if l.Method == "thread/start" {
			c.session = fmt.Sprintf("thread-%d", time.Now().UnixNano())
		} else if _, err := os.Stat(c.file(p.Thread)); err != nil {
			no("no rollout found for thread id " + p.Thread)
			return
		}
		c.keep("")
		if has("--startup-notifications") {
			c.send(map[string]any{"method": "thread/started", "params": map[string]any{"thread": map[string]any{"id": c.session}}})
			for range 3 {
				c.send(map[string]any{"method": "thread/status/changed", "params": map[string]any{"threadId": c.session}})
			}
		}
		os.WriteFile(filepath.Join(home(), strings.ReplaceAll(l.Method, "/", "-")+".json"), l.Params, 0o600)
		for name, on := range p.Config.Features {
			if name != typing || !has("--typed") {
				c.features[name] = on
			}
		}
		for name, s := range p.Config.Servers {
			if s.Enabled == nil || *s.Enabled {
				c.serve(name, s.Command, s.Args)
			}
		}
		if has("--never") {
			p.Policy = "never"
		}
		result := map[string]any{"thread": map[string]any{"id": c.session}, "approvalPolicy": p.Policy, "approvalsReviewer": p.Reviewer, "sandbox": map[string]any{"type": "dangerFullAccess"}}
		if has("--runtime") {
			result["model"], result["reasoningEffort"] = "gpt-6", nil
			if l.Method == "thread/start" {
				result["reasoningEffort"] = "medium"
			}
		}
		if has("--policy") {
			// Omitted overrides retain the provider's own defaults.
			c.model, c.effort = p.Model, p.Config.Effort
			if c.model == "" {
				c.model = "test-model"
			}
			if c.effort == "" {
				c.effort = "medium"
			}
			result["model"], result["reasoningEffort"] = c.model, c.effort
			if has("--mismatch") {
				result["model"] = "different-model"
			}
			if has("--missing-effort") {
				result["reasoningEffort"] = nil
			}
			if has("--native") {
				c.features["multi_agent"] = true
			}
		}
		if has("--invalid-runtime") {
			result["model"] = "!invalid"
			result["reasoningEffort"] = "max"
		}
		yes(result)
	case "thread/read":
		if p.Thread != "" && p.Thread != c.session {
			if _, err := os.Stat(c.file(p.Thread)); err != nil {
				no("no durable session")
				return
			}
			yes(map[string]any{"thread": map[string]any{"id": p.Thread}})
			return
		}
		c.readChecks++
		model := c.model
		if has("--drift") || has("--steer-drift") && c.readChecks > 1 {
			model = "different-model"
		}
		if has("--feature-drift") {
			c.features["multi_agent"] = true
		}
		yes(map[string]any{"thread": map[string]any{"id": c.session, "model": model, "reasoningEffort": c.effort}})
	case "turn/start":
		os.WriteFile(filepath.Join(home(), "turn-start.json"), l.Params, 0o600)
		if m := refuses.FindStringSubmatch(text); m != nil {
			no(m[1])
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.turn, c.queue, c.more, c.stop = fmt.Sprintf("turn-%d", time.Now().UnixNano()), []string{text}, make(chan struct{}, 10), make(chan struct{})
		c.keep(text)
		turn := map[string]any{"threadId": c.session, "turn": map[string]any{"id": c.turn, "status": "inProgress"}}
		yes(map[string]any{"turn": turn["turn"]})
		c.send(map[string]any{"method": "turn/started", "params": turn})
		if has("--unexpected-child") {
			c.send(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "unexpected-child", "turn": map[string]any{"id": "unexpected-turn"}}})
			return
		}
		go c.works(c.turn, c.stop)
	case "turn/steer":
		os.WriteFile(filepath.Join(home(), "turn-steer.json"), l.Params, 0o600)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.turn == "" || c.turn != p.Expected {
			no("no active turn to steer")
			return
		}
		c.queue = append(c.queue, text)
		c.more <- struct{}{}
		yes(map[string]any{"turnId": c.turn})
	case "turn/interrupt":
		c.mu.Lock()
		defer c.mu.Unlock()
		if p.Turn == c.turn {
			close(c.stop)
		}
		yes(map[string]any{})
	default:
		no("not known")
	}
}

func (c *codex) tells(method string, with map[string]any) {
	with["threadId"], with["turnId"] = c.session, c.turn
	c.send(map[string]any{"method": method, "params": with})
}

func (c *codex) works(turn string, stop chan struct{}) {
	status, failure := "completed", any(nil)
	said := ""
	for {
		c.mu.Lock()
		if len(c.queue) == 0 || status != "completed" {
			c.turn = ""
			c.mu.Unlock()
			break
		}
		text := c.queue[0]
		c.queue = c.queue[1:]
		c.mu.Unlock()
		for _, l := range strings.Split(c.asked(text), "\n") {
			if l, ok := strings.CutPrefix(l, "quill "); ok && status == "completed" {
				var more string
				more, status, failure = c.does(l, stop)
				said += more
			}
		}
	}
	if said != "" {
		c.tells("item/completed", map[string]any{"item": map[string]any{"type": "agentMessage", "id": "text", "text": said}})
	}
	c.tells("turn/completed", map[string]any{"turn": map[string]any{"id": turn, "status": status, "error": failure}})
}

var meanwhile = regexp.MustCompile(`Answer with this word when you are done with the tool, and do nothing else: (\S+)`)

// asked makes lines of the messages of a test.
func (c *codex) asked(text string) string {
	if m := meanwhile.FindStringSubmatch(text); m != nil {
		return "quill say " + m[1]
	}
	return strings.Replace(c.tested(text), "quill asks ", "quill run ", 1)
}

func (c *codex) decided(method string, with map[string]any) (string, bool) {
	with["threadId"], with["turnId"], with["itemId"] = c.session, c.turn, "it"
	said := c.ask(method, with)
	return string(said.Result) + string(said.Error), string(said.Result) == `{"decision":"accept"}`
}

func (c *codex) does(l string, stop chan struct{}) (said, status string, failure any) {
	do, with, _ := strings.Cut(l, " ")
	here, _ := os.Getwd()
	command := func(command string) map[string]any {
		return map[string]any{"command": "/bin/bash -lc '" + command + "'", "cwd": here}
	}
	status = "completed"
	switch do {
	case "say":
		said = with
	case "async":
		c.tells("item/completed", map[string]any{"item": map[string]any{"type": "agentMessage", "id": "aside", "text": with, "delivery": "async"}})
	case "usage":
		var input, output, cached int
		if _, err := fmt.Sscan(with, &input, &output, &cached); err != nil {
			return "", "failed", map[string]any{"message": err.Error()}
		}
		c.tells("thread/tokenUsage/updated", map[string]any{"tokenUsage": map[string]any{
			"total": map[string]int{"inputTokens": input, "outputTokens": output, "cachedInputTokens": cached},
			"last":  map[string]int{"inputTokens": 1, "outputTokens": 1, "cachedInputTokens": 0},
		}})
	case "run", "helper", "access":
		about, method := command(with), "item/commandExecution/requestApproval"
		if do == "helper" {
			c.send(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "side", "turn": map[string]any{"id": "side-turn"}}})
			about["threadId"], about["itemId"] = "side", "side-it"
			if r := c.ask(method, about); string(r.Result) != `{"decision":"accept"}` {
				return "NOT ALLOWED\n", status, nil
			}
		} else if _, ok := c.decided(method, about); !ok {
			return "NOT ALLOWED\n", status, nil
		}
		out, err := exec.Command(bash, "-lc", with).CombinedOutput()
		if do == "access" {
			code := 0
			if err != nil {
				code = 1
			}
			c.tells("item/completed", map[string]any{"item": map[string]any{"id": "access", "type": "commandExecution", "command": with, "status": "completed", "exitCode": code, "aggregatedOutput": string(out)}})
		}
		said = fmt.Sprintf("[%s] %v\n", strings.TrimSpace(string(out)), err)
	case "open":
		data, err := os.ReadFile(with)
		said = fmt.Sprintf("[%s] %v\n", data, err)
	case "edit", "access-edit":
		file, text, _ := strings.Cut(with, " ")
		change := map[string]any{"type": "fileChange", "id": "it", "changes": []any{map[string]any{"path": filepath.Join(here, file), "kind": map[string]any{"type": "add"}}}}
		c.tells("item/started", map[string]any{"item": change})
		_, ok := c.decided("item/fileChange/requestApproval", map[string]any{})
		if ok {
			err := os.WriteFile(file, []byte(text), 0o600)
			said = fmt.Sprintf("[wrote] %v\n", err)
			change["status"] = "completed"
			if err != nil {
				change["status"] = "failed"
			}
		} else {
			said = "NOT ALLOWED\n"
		}
		c.tells("item/completed", map[string]any{"item": change})
	case "more":
		about := command("ls")
		about["additionalPermissions"] = map[string]any{"network": true}
		one, _ := c.decided("item/commandExecution/requestApproval", about)
		about = command("ls")
		about["kind"] = "stdin"
		two, _ := c.decided("item/commandExecution/requestApproval", about)
		said = one + two
	case "root":
		said, _ = c.decided("item/fileChange/requestApproval", map[string]any{"grantRoot": "/"})
	case "permits":
		said, _ = c.decided("item/permissions/requestApproval", map[string]any{"permissions": map[string]any{"network": true}})
	case "tool":
		parts := strings.SplitN(with, " ", 3)
		if c.servers[parts[0]] == nil && c.servers[parts[0]+"-chat"] != nil {
			parts[0] += "-chat"
		}
		said = c.tool(parts[0], parts[1], parts[2]) + "\n"
	case "cached":
		if c.catalog == "" {
			c.catalog = string(c.servers["cloudready-chat"].ask("tools/list", map[string]any{}).Result)
		}
		said = with + " " + c.catalog + "\n"
	case "turns":
		data, err := os.ReadFile(c.file(c.session))
		said = fmt.Sprintf("%d turns %v\n", strings.Count(string(data), "==== turn"), err)
	case "wait":
		<-stop
		return "", "interrupted", nil
	case "until":
		<-c.more
	case "limit":
		data, err := os.ReadFile(with)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.limit = 0; err == nil {
			c.limit, _ = strconv.ParseInt(string(data), 10, 64)
			return "", "failed", map[string]any{"message": "You are at your limit", "codexErrorInfo": "usageLimitExceeded"}
		}
	case "fail":
		return "", "failed", map[string]any{"message": "The stream ended", "codexErrorInfo": map[string]any{"responseStreamDisconnected": map[string]any{"httpStatusCode": 500}}}
	case "logout":
		return "", "failed", map[string]any{"message": "Your session is over", "codexErrorInfo": jsontext.Value(`"unauthorized"`)}
	}
	return said, status, failure
}
