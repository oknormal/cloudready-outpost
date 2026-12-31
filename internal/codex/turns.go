package codex

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/acp"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// turn is one that is over.
type turn struct {
	ID     string `json:"id"`
	Status string `json:"status"` // completed, interrupted or failed
	Error  *struct {
		Message string         `json:"message"`
		Info    jsontext.Value `json:"codexErrorInfo"` // a name, or an object with the name as its only key
		More    string         `json:"additionalDetails"`
	} `json:"error"`
}

// input is a message as Codex takes it.
func input(blocks []chat.Block) []any {
	list := []any{}
	for _, b := range blocks {
		var picture struct {
			Data string `json:"data"`
			Mime string `json:"mimeType"`
		}
		if b.Type == "image" && json.Unmarshal(b.Raw, &picture) == nil {
			list = append(list, map[string]any{"type": "image", "url": "data:" + picture.Mime + ";base64," + picture.Data})
			continue
		}
		list = append(list, map[string]any{"type": "text", "text": b.Text, "text_elements": []any{}})
	}
	return list
}

func (w *way) Prompt(ctx context.Context, blocks []chat.Block) (string, error) {
	if err := w.VerifyCurrent(ctx); err != nil {
		return "", err
	}
	over, known := make(chan turn, 10), make(chan struct{})
	usage := w.TurnUsage()
	w.mu.Lock()
	w.begun, w.stopped, w.known, w.over, w.text, w.aside = "", false, known, over, "", nil
	if usage != nil && w.freshUsage {
		w.usage = &runUsage{sink: usage}
	}
	w.freshUsage = false
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.usage = nil
		w.mu.Unlock()
	}()
	var started struct {
		Turn turn `json:"turn"`
	}
	with := map[string]any{"threadId": w.Before(), "input": input(blocks)}
	if w.selection != nil {
		if w.selection.Model != nil {
			with["model"] = w.selection.Model.ID
		}
		if w.selection.Effort != "" {
			with["effort"] = w.selection.Effort
		}
	}
	if err := w.Ask(ctx, "turn/start", with, &started); err != nil {
		close(known)
		return "", err
	}
	if started.Turn.ID == "" {
		close(known)
		return "", errors.New("Codex did not acknowledge the turn")
	}
	w.mu.Lock()
	w.begun = started.Turn.ID
	stopped := w.stopped
	w.mu.Unlock()
	w.TurnStarted(ctx)
	close(known)
	if stopped {
		w.Cancel(ctx)
	}
	for {
		select {
		case <-w.breach:
			w.mu.Lock()
			err := w.violation
			w.mu.Unlock()
			w.Cancel(ctx)
			return "", err
		case <-ctx.Done():
			return "", context.Cause(ctx)
		case t := <-over:
			if t.ID != started.Turn.ID {
				continue
			}
			w.mu.Lock()
			said := strings.TrimSpace(strings.Join(append(w.aside, w.text), "\n\n"))
			if w.usage != nil && w.usage.turn == t.ID && t.Status == "completed" {
				w.usage.sink.Finish(w.usage.tokens())
			}
			w.mu.Unlock()
			w.Wrote(said)
			if t.Status == "interrupted" {
				return "cancelled", nil
			}
			return t.Status, w.failure(ctx, t)
		}
	}
}

func (w *way) NativeTurns() {}

// failure is what went wrong in a turn, or nothing.
func (w *way) failure(ctx context.Context, t turn) error {
	if t.Error == nil {
		if t.Status == "failed" {
			return &acp.Wrong{Message: "it failed without saying why"}
		}
		return nil
	}
	no := &acp.Wrong{Message: t.Error.Message}
	if t.Error.More != "" {
		no.Data, _ = json.Marshal(t.Error.More)
	}
	switch info := name(t.Error.Info); info {
	case "unauthorized":
		no.Code = acp.NeedsLogin
	case "usageLimitExceeded":
		no.Limit, no.Until = true, w.resets(ctx)
	case "apiKeySpendLimitExceeded", "projectSpendLimitExceeded", "organizationSpendLimitExceeded", "gatewaySpendLimitExceeded", "rateLimitExceeded":
		no.Limit = true
	}
	return no
}

// name is what kind of error it is.
func name(info jsontext.Value) (name string) {
	if json.Unmarshal(info, &name) == nil {
		return name
	}
	var with map[string]jsontext.Value
	json.Unmarshal(info, &with)
	for name = range with {
		return name
	}
	return ""
}

// limits is how much of its plan the person used.
type limits struct {
	First  *window `json:"primary"`
	Second *window `json:"secondary"`
}

type window struct {
	Used   float64 `json:"usedPercent"`
	Resets int64   `json:"resetsAt"` // seconds since 1970
}

// until is when all that is used up is there again, or zero.
func (l limits) until() (at time.Time) {
	for _, one := range []*window{l.First, l.Second} {
		if one != nil && one.Used >= 100 && one.Resets > 0 && time.Unix(one.Resets, 0).After(at) {
			at = time.Unix(one.Resets, 0)
		}
	}
	return at
}

func (l limits) known() bool {
	return l.First != nil && l.First.Resets > 0 || l.Second != nil && l.Second.Resets > 0
}

func (w *way) resets(ctx context.Context) time.Time {
	w.mu.Lock()
	said := w.limits
	w.mu.Unlock()
	if now, err := w.used(ctx); err == nil && !now.until().IsZero() {
		return now.until()
	}
	return said.until()
}

func (w *way) used(ctx context.Context) (limits, error) {
	ctx, over := context.WithTimeout(ctx, 10*time.Second)
	defer over()
	var is struct {
		Limits limits `json:"rateLimits"`
	}
	err := w.Ask(ctx, "account/rateLimits/read", nil, &is)
	return is.Limits, err
}

// Limits is that of acp.Limits. With the key of an API there is no plan that says it.
func (w *way) Limits(ctx context.Context) bool {
	is, err := w.used(ctx)
	return err == nil && is.known()
}

// Steer is that of acp.Steers.
func (w *way) Steer(ctx context.Context, blocks []chat.Block) error {
	if err := w.VerifyCurrent(ctx); err != nil {
		w.policyBreach(err)
		return err
	}
	w.mu.Lock()
	known := w.known
	w.mu.Unlock()
	if known != nil { // the turn can use a tool before its beginning was read here
		select {
		case <-known:
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	w.mu.Lock()
	turn := w.begun
	w.mu.Unlock()
	if turn == "" {
		return errors.New("its turn hasn't begun yet")
	}
	return w.Ask(ctx, "turn/steer", map[string]any{"threadId": w.Before(), "expectedTurnId": turn, "input": input(blocks)}, nil)
}

// Cancel ends the turn, and those of the agents that Codex started itself.
func (w *way) Cancel(ctx context.Context) {
	w.mu.Lock()
	turns := map[string]string{}
	for thread, turn := range w.turns {
		turns[thread] = turn
	}
	if w.stopped = true; w.begun != "" {
		turns[w.Before()] = w.begun
	}
	w.mu.Unlock()
	for thread, turn := range turns {
		go func() {
			ctx, over := context.WithTimeout(ctx, 10*time.Second)
			defer over()
			if err := w.Ask(ctx, "turn/interrupt", map[string]any{"threadId": thread, "turnId": turn}, nil); err != nil && ctx.Err() == nil {
				w.Host.Log("Codex didn't end a turn: %v", err)
			}
		}()
	}
}

// item is something in a turn: a text, a command, a change.
type item struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Text     string `json:"text"`
	Delivery string `json:"delivery"` // of a text: "async" when it is for the person while the turn goes on
	Changes  []struct {
		Path string `json:"path"`
		Kind struct {
			To string `json:"move_path"`
		} `json:"kind"`
	} `json:"changes"`
}

// about is what most of its messages have.
type about struct {
	Thread string `json:"threadId"`
	Child  struct {
		ID     string `json:"id"`
		Parent string `json:"parentThreadId"`
	} `json:"thread"`
	TurnID string `json:"turnId"`
	Turn   turn   `json:"turn"`
	Item   item   `json:"item"`
	Limits limits `json:"rateLimits"`
	Usage  struct {
		Total tokenUsage `json:"total"`
	} `json:"tokenUsage"`

	// Of a question.
	ID       string         `json:"itemId"`
	Kind     string         `json:"kind"`
	Command  string         `json:"command"`
	Folder   string         `json:"cwd"`
	Root     string         `json:"grantRoot"`
	Internet jsontext.Value `json:"networkApprovalContext"`
	More     jsontext.Value `json:"additionalPermissions"`
}

func (w *way) Got(ctx context.Context, l acp.Line, working *sync.WaitGroup) {
	var is about
	if err := json.Unmarshal(l.Params, &is); err != nil && len(l.ID) > 0 {
		w.Host.Log("Codex asked something that isn't known: %v", err)
		w.Unknown(l)
		return
	}
	thread := w.Before()
	own := is.Thread == thread
	// The provider announces the opening thread and its status before the
	// start response arrives. A notification by itself is not child activity.
	childStarted := l.Method == "thread/started" && (is.Child.Parent != "" || (thread != "" && is.Child.ID != "" && is.Child.ID != thread))
	foreignTurn := l.Method == "turn/started" && is.Thread != "" && !own
	nativeSpawn := l.Method == "item/started" && is.Item.Type == "collabAgentToolCall"
	if (childStarted || foreignTurn || nativeSpawn) && w.policyRequired() {
		select {
		case <-w.breach:
			return
		default:
		}
		err := w.refused("unsupported", "Codex started an unexpected native descendant; work is on hold", "", nil)
		w.policyBreach(err)
		if l.Method == "turn/started" {
			w.mu.Lock()
			w.turns[is.Thread] = is.Turn.ID
			w.mu.Unlock()
		}
		working.Go(func() { w.Cancel(ctx) })
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	switch l.Method {
	case "turn/started":
		w.turns[is.Thread] = is.Turn.ID
		if w.usage != nil && !own {
			w.usage.incomplete()
		}
	case "turn/completed":
		delete(w.turns, is.Thread)
		if own && w.over != nil {
			select {
			case w.over <- is.Turn:
			default: // nobody waits for so many
			}
		}
	case "item/started":
		if w.usage != nil && own && is.Item.Type == "collabAgentToolCall" {
			w.usage.incomplete()
		}
		if is.Item.Type == "fileChange" {
			for _, c := range is.Item.Changes {
				w.changes[is.Item.ID] = append(w.changes[is.Item.ID], c.Path)
				if c.Kind.To != "" {
					w.changes[is.Item.ID] = append(w.changes[is.Item.ID], c.Kind.To)
				}
			}
		}
	case "item/completed":
		delete(w.changes, is.Item.ID)
		if own && is.Item.Type == "agentMessage" && strings.TrimSpace(is.Item.Text) != "" {
			if is.Item.Delivery != "" {
				w.aside = append(w.aside, is.Item.Text)
			} else {
				w.text = is.Item.Text
			}
		}
	case "account/rateLimits/updated":
		if is.Limits.known() {
			w.limits = is.Limits
		}
	case "thread/tokenUsage/updated":
		if w.usage != nil && own && is.TurnID != "" && (is.TurnID == w.turns[is.Thread] || is.TurnID == w.begun) {
			w.usage.record(is.TurnID, is.Usage.Total)
		}
	case "item/commandExecution/requestApproval":
		if is.Kind != "" && is.Kind != "command" || !empty(is.Internet) || !empty(is.More) { // more than a command, which nobody could look at
			w.Host.Log("Refused %q of Codex, which isn't only a command", is.Kind)
			w.Answer(l, map[string]any{"decision": "decline"})
			return
		}
		w.Question(ctx, working, acp.Command(is.ID, commands.Unwrapped(is.Command), is.Folder), w.decides(l))
	case "item/fileChange/requestApproval":
		if is.Root != "" { // for all that is there, from then on
			w.Answer(l, map[string]any{"decision": "decline"})
			return
		}
		w.Question(ctx, working, acp.Change(is.ID, slices.Clone(w.changes[is.ID])), w.decides(l))
	case "item/permissions/requestApproval":
		w.Answer(l, map[string]any{"permissions": map[string]any{}, "scope": "turn"})
	case "mcpServer/elicitation/request":
		w.Answer(l, map[string]any{"action": "decline", "content": nil, "_meta": nil})
	case "item/tool/requestUserInput":
		w.Answer(l, map[string]any{"answers": map[string]any{}})
	default:
		w.Unknown(l)
	}
}

// decides answers for one time. An answer that Codex would keep is never given: it would count whatever the person changes later.
func (w *way) decides(l acp.Line) func(context.Context, bool) {
	return func(_ context.Context, allow bool) {
		is := "decline"
		if allow {
			is = "accept"
		}
		w.Answer(l, map[string]any{"decision": is})
	}
}

func empty(v jsontext.Value) bool { return len(v) == 0 || string(v) == "null" }

func (w *way) policyBreach(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.violation == nil {
		w.violation = &agents.Failure{Reason: protocol.Other, Err: err}
		if w.breach == nil {
			w.breach = make(chan struct{})
		}
		close(w.breach)
	}
}
