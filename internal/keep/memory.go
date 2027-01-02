package keep

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/computer"
	"github.com/oknormal/cloudready-outpost/internal/memory"
)

// An agent has a memory limit, together with all that it starts. Here it can ask for a higher one. Only who runs this computer can allow that, at this computer.

// longestReason is how many characters the person gets to read.
const longestReason = 300

var memoryTool = func() tool {
	t := tool{Name: memory.Tool, Description: "Asks the person for a higher memory limit, for you and all that you start, when something was ended for its memory and can't do with less. First try it in smaller parts or with fewer workers. " +
		"Only the person decides, at their computer, and it counts until you end. When they haven't answered yet, this says so: call it again in the same way to wait on."}
	t.Input.Type, t.Input.Required = "object", []string{"gigabytes", "reason"}
	t.Input.Properties = map[string]property{
		"gigabytes": {Type: "number", Description: "The whole limit that you need, and not only what is missing, such as 24."},
		"reason":    {Type: "string", Description: "What needs it and why it can't be smaller, in one or two sentences. The person reads it. At most 300 characters."},
	}
	return t
}()

// asksForMemory is who can be asked, or nil.
func (a *Agent) asksForMemory() agents.Remembering {
	if a.Keeper == nil || a.Keeper.Memory == nil || a.Job.Helps != "" {
		return nil
	}
	host, _ := a.Host.(agents.Remembering)
	return host
}

func wantedMemory(input jsontext.Value) (limit int64, reason string, err error) {
	var w struct {
		Gigabytes float64 `json:"gigabytes"`
		Reason    string  `json:"reason"`
	}
	if err := json.Unmarshal(input, &w, json.RejectUnknownMembers(true)); err != nil {
		return 0, "", errors.New("this tool takes `gigabytes`, a number, and `reason`")
	}
	reason = strings.TrimSpace(w.Reason)
	switch {
	case !(w.Gigabytes > 0 && w.Gigabytes < 1<<20):
		return 0, "", errors.New("`gigabytes` has to be the limit that you need, such as 24")
	case reason == "":
		return 0, "", errors.New("say in `reason` what needs it, because the person decides with that")
	case utf8.RuneCountInString(reason) > longestReason:
		return 0, "", fmt.Errorf("`reason` can have %d characters at most", longestReason)
	}
	return int64(w.Gigabytes * float64(memory.GB)), reason, nil
}

func (a *Agent) moreMemory(ctx context.Context, input jsontext.Value) (string, error) {
	host := a.asksForMemory()
	if host == nil {
		return "", errors.New("you have no memory limit that could be higher")
	}
	limit, reason, err := wantedMemory(input)
	if err != nil {
		return "", err
	}
	patience := waiting
	if listens(a.Job) {
		patience = waitingLong
	}
	if a.Keeper.Waiting > 0 {
		patience = a.Keeper.Waiting
	}
	waits, over := context.WithTimeout(ctx, patience)
	defer over()
	said, err := host.MoreMemory(waits, limit, reason)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, agents.ErrNotAnswered) {
		return fmt.Sprintf("The person hasn't answered yet. The question stays with them, at their computer. Your limit is as before, so go on with what fits into it. To see what they said, call %s again in the same way.", memory.Tool), nil
	}
	return said, err
}

// OutOfMemory has what the agent should hear when something that it runs was ended for its memory. It is nil when nobody can know that.
func (a *Agent) OutOfMemory() <-chan string { return a.place.News() }

// memoryFor is what the agent is told about its limit at the start, or nothing.
func memoryFor(job agents.Job) string {
	total, _, err := computer.Memory()
	l := job.Settings.Memory(total)
	if err != nil || !l.On() {
		return ""
	}
	text := "All agents on this computer share its memory. What you start has a limit together with you, so run large tests and builds in parts and with few workers. When something ends with “Killed” or exit code 137, it was mostly over that limit."
	if job.Helps == "" {
		text += fmt.Sprintf(" When it can't do with less, ask for more with the tool %s of %s. Never try to get around the limit.", memory.Tool, Own)
	}
	return text
}
