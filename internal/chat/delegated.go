package chat

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
)

// Delegated serves only workstream operations through the existing authenticated parent session.
// Calls do not consume the parent's queued input, report its turn, or expose credentials.
func (t *Tools) Delegated(run func() string) func(context.Context, jsontext.Value) any {
	allowed := map[string]bool{}
	for _, name := range []string{"read", "read_artifact", "workstreams", "artifacts", "see_result", "system", "component", "view", "simulation", "outposts", "plan_workstream", "thinking", "take_workstream", "take_task", "report_work", "finish_task", "progress", "assume", "need_decision", "report_difference", "report_tokens", "draw_artifact", "draw_spec", "change_artifact", "add_tasks", "change_task", "tell_dependents", "log_decisions", "add_screenshots"} {
		allowed[name] = true
	}
	return func(ctx context.Context, raw jsontext.Value) any {
		var m struct {
			ID     jsontext.Value            `json:"id"`
			Method string                    `json:"method"`
			Params map[string]jsontext.Value `json:"params"`
		}
		json.Unmarshal(raw, &m)
		wrong := func(text string) any {
			return map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": Error{-32602, text}}
		}
		var result any
		switch m.Method {
		case "initialize":
			var version string
			json.Unmarshal(m.Params["protocolVersion"], &version)
			result = map[string]any{"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "CloudReady controlled helper", "version": "1"}, "instructions": "Work only on the delegated workstream. Chat replies, settings, credentials and release actions are unavailable. Your run identity is attached by Outpost."}
		case "notifications/initialized", "ping":
			result = map[string]any{}
		case "tools/list":
			said, err := t.ask(ctx, "tools/list", m.Params)
			if err != nil {
				return wrong("Could not load delegated tools")
			}
			var list map[string]jsontext.Value
			var tools []map[string]jsontext.Value
			if json.Unmarshal(said, &list) != nil || json.Unmarshal(list["tools"], &tools) != nil {
				return wrong("Invalid delegated tool catalog")
			}
			kept := []map[string]jsontext.Value{}
			for _, tool := range tools {
				var name string
				json.Unmarshal(tool["name"], &name)
				if allowed[name] {
					kept = append(kept, tool)
				}
			}
			list["tools"], _ = json.Marshal(kept)
			result = list
		case "tools/call":
			var name string
			json.Unmarshal(m.Params["name"], &name)
			if !allowed[name] {
				return wrong("This tool is not available to a controlled helper")
			}
			id := run()
			if id == "" {
				return wrong("The child runtime has not been verified")
			}
			var args map[string]jsontext.Value
			if json.Unmarshal(m.Params["arguments"], &args) != nil || args == nil {
				return wrong("Invalid tool arguments")
			}
			if name == "plan_workstream" || name == "take_workstream" || name == "take_task" || name == "report_work" {
				args["run"], _ = json.Marshal(id)
			} else if _, present := args["run"]; present {
				return wrong("Run identity is assigned by Outpost")
			}
			m.Params["arguments"], _ = json.Marshal(args)
			said, err := t.ask(ctx, "tools/call", m.Params)
			if err != nil {
				return wrong("The delegated tool failed")
			}
			result = said
		default:
			return wrong("This MCP method is unavailable to a controlled helper")
		}
		return map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}
	}
}
