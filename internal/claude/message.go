package claude

import (
	"encoding/json/jsontext"
	"time"
)

// use is a tool that runs now.
type use struct {
	name   string
	main   bool // of the agent itself, and not of a subagent
	begun  time.Time
	before int // how many commands went into the box before this one. -1 when it doesn't matter
}

// message is a line of Claude Code. It has much more in it that doesn't matter here.
type message struct {
	Type    string         `json:"type"`
	Subtype string         `json:"subtype"`
	Session string         `json:"session_id"`
	Model   string         `json:"model"`
	Parent  string         `json:"parent_tool_use_id"` // of a subagent
	Tools   jsontext.Value `json:"tools"`              // that it has, when it begins
	Error   jsontext.Value `json:"error"`
	IsError bool           `json:"is_error"`
	Result  jsontext.Value `json:"result"`
	// Why a turn ended, such as "completed", or "aborted_streaming" and "aborted_tools" when a message for now ended it
	Terminal string `json:"terminal_reason"`
	Servers  []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"mcp_servers"`
	State     string   `json:"state"`           // of the session
	Limit     limit    `json:"rate_limit_info"` // when it changes
	APIError  string   `json:"api_error"`
	Original  string   `json:"original_model"` // before a switch
	Fallback  string   `json:"fallback_model"`
	RequestID string   `json:"request_id"`
	Request   request  `json:"request"`
	Response  response `json:"response"`
	Message   struct {
		ID      string         `json:"id"`
		Content jsontext.Value `json:"content"`
		Usage   jsontext.Value `json:"usage"`
	} `json:"message"`
	// Of a message that it was sent while it worked
	Command string `json:"command_uuid"`
	// Of a command or a subagent, when it takes longer
	Task       string `json:"task_id"`
	Use        string `json:"tool_use_id"`
	Owned      bool   `json:"owned_by_subagent"`
	Background *bool  `json:"is_backgrounded"`
	Kind       string `json:"task_type"` // such as "local_bash" and "local_agent"
	Patch      struct {
		Background bool   `json:"is_backgrounded"`
		Status     string `json:"status"`
	} `json:"patch"`
}

type request struct {
	Subtype string         `json:"subtype"`
	Tool    string         `json:"tool_name"`
	Use     string         `json:"tool_use_id"`
	Input   jsontext.Value `json:"input"`
	Server  string         `json:"server_name"`
	Message jsontext.Value `json:"message"`
	Dialog  string         `json:"dialog_kind"`
	Payload struct {
		Original string `json:"originalModel"`
		Fallback string `json:"fallbackModel"`
	} `json:"payload"`
}

// waits says that Claude Code does nothing until the person or Outpost decided this.
func (r request) waits() bool {
	return r.Subtype == "can_use_tool" || r.Subtype == "request_user_dialog" && r.Dialog == flagged
}

type response struct {
	Subtype   string         `json:"subtype"`
	RequestID string         `json:"request_id"`
	Error     jsontext.Value `json:"error"`
	Response  jsontext.Value `json:"response"`
}

type block struct {
	Type    string         `json:"type"`
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Use     string         `json:"tool_use_id"`
	IsError bool           `json:"is_error"`
	Input   jsontext.Value `json:"input"`
	Content jsontext.Value `json:"content"`
}
