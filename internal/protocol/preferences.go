package protocol

import (
	"encoding/json/v2"
	"fmt"
	"regexp"
	"strings"
)

type Role string

const (
	ChatRole      Role = "chat"
	PlanningRole  Role = "planning"
	ExecutionRole Role = "execution"
)

type ModelChoice struct {
	Family   string `json:"family,omitzero"`
	Provider string `json:"provider,omitzero"`
	ID       string `json:"id,omitzero"`
	Tier     string `json:"tier,omitzero"`
}
type RoleChoice struct {
	Model  *ModelChoice `json:"model,omitzero"`
	Effort string       `json:"effort,omitzero"`
}
type RoleChoices struct {
	Chat      RoleChoice `json:"chat"`
	Planning  RoleChoice `json:"planning"`
	Execution RoleChoice `json:"execution"`
}
type ModelBlock struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}
type Policy struct {
	Schema    int                            `json:"schema,omitzero"`
	Legacy    bool                           `json:"legacy,omitzero"`
	Revision  int64                          `json:"revision"`
	Roles     RoleChoices                    `json:"roles"`
	Providers map[string]map[Role]RoleChoice `json:"providers"`
	Blocks    []ModelBlock                   `json:"blocks"`
}

var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+:-]*(?:/[A-Za-z0-9][A-Za-z0-9._+:-]*)*$`)
var providerID = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
var runID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var requestID = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

func checkModel(v string) error {
	if len(v) > 128 || !modelID.MatchString(v) || strings.Contains(v, "..") || strings.Contains(v, "::") || !regexp.MustCompile(`[A-Za-z0-9]$`).MatchString(v) {
		return fmt.Errorf("invalid model identifier")
	}
	return nil
}
func checkRole(v string) error    { return oneOf("role", v, "chat", "planning", "execution") }
func legacyEffort(v string) error { return oneOf("effort", v, "low", "medium", "high", "xhigh") }
func (c RoleChoice) check(full, modern bool) error {
	if !modern && c.Model != nil && (c.Model.Family != "" || c.Model.Provider != "") {
		return fmt.Errorf("family requires schema 2")
	}
	if c.Model == nil {
		if full {
			return fmt.Errorf("model is missing")
		}
	} else {
		if (c.Model.ID == "" && c.Model.Family == "") == (c.Model.Tier == "") || (c.Model.Provider != "" && c.Model.Family == "") {
			return fmt.Errorf("model requires exactly one of id or tier")
		}
		if err := first(optional(c.Model.Family, checkModel), optional(c.Model.Provider, checkModel)); err != nil {
			return err
		}
		if c.Model.ID != "" {
			if err := checkModel(c.Model.ID); err != nil {
				return err
			}
		} else if err := oneOf("tier", c.Model.Tier, "flagship", "mid-size", "small"); c.Model.Tier != "" && err != nil {
			return err
		}
	}
	if full || c.Effort != "" {
		if !modern {
			return legacyEffort(c.Effort)
		}
		return checkEffort(c.Effort)
	}
	return nil
}
func (p *Policy) Check() error {
	if p == nil {
		return nil
	}
	if p.Schema != 0 && p.Schema != 2 || p.Legacy && p.Schema != 2 {
		return fmt.Errorf("unknown preference schema")
	}
	if p.Revision < 0 || p.Revision > MaxBytes {
		return fmt.Errorf("invalid revision")
	}
	for _, c := range []RoleChoice{p.Roles.Chat, p.Roles.Planning, p.Roles.Execution} {
		if err := c.check(true, p.Schema == 2); err != nil {
			return err
		}
	}
	if p.Providers == nil || p.Blocks == nil {
		return fmt.Errorf("providers and blocks must be present")
	}
	if len(p.Providers) > 16 || len(p.Blocks) > 32 {
		return fmt.Errorf("policy has too many entries")
	}
	for provider, roles := range p.Providers {
		if !providerID.MatchString(provider) || provider == "constructor" || provider == "prototype" {
			return fmt.Errorf("invalid provider")
		}
		for role, c := range roles {
			if err := checkRole(string(role)); err != nil {
				return err
			}
			if err := c.check(false, p.Schema == 2); err != nil {
				return err
			}
		}
	}
	seen := map[string]bool{}
	for _, b := range p.Blocks {
		if err := oneOf("block kind", b.Kind, "exact", "family"); err != nil {
			return err
		}
		if err := checkModel(b.ID); err != nil {
			return err
		}
		key := strings.ToLower(b.ID)
		if seen[key] {
			return fmt.Errorf("duplicate block")
		}
		seen[key] = true
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(raw) > 16<<10 {
		return fmt.Errorf("policy exceeds 16 KiB")
	}
	return nil
}
func (p *Policy) HasChoice(provider string, role Role) bool {
	if p == nil {
		return false
	}
	v := p.Providers[provider][role]
	return p.Schema == 0 || p.Legacy || v.Model != nil || v.Effort != ""
}

var closedForeignModel = regexp.MustCompile(`(?i)^gpt-[0-9]+(?:[._-][0-9]+)?(?:$|[-._:+])`)

// ApplicableBlocks excludes only a known foreign model family for the closed
// Claude adapter. Unknown IDs, namespaces and legacy policies remain global.
// Keep the original policy on the job: a managed helper may use another adapter.
func (p *Policy) ApplicableBlocks(provider string) []ModelBlock {
	if p == nil {
		return nil
	}
	if provider != "claude-code" || p.Schema != 2 || p.Legacy {
		return p.Blocks
	}
	all := []ModelBlock{}
	for _, b := range p.Blocks {
		if !closedForeignModel.MatchString(b.ID) {
			all = append(all, b)
		}
	}
	return all
}

func (p *Policy) Required(provider string, role Role) bool {
	// Native delegation must also be constrained on ancestors of a managed role.
	// HasChoice stays local so the ancestor keeps its own model and effort.
	return p != nil && (len(p.ApplicableBlocks(provider)) > 0 || p.HasChoice(provider, role) ||
		role == ChatRole && p.HasChoice(provider, PlanningRole) ||
		(role == ChatRole || role == PlanningRole) && p.HasChoice(provider, ExecutionRole))
}
func (p *Policy) Choice(provider string, role Role) RoleChoice {
	c := p.Roles.Chat
	switch role {
	case PlanningRole:
		c = p.Roles.Planning
	case ExecutionRole:
		c = p.Roles.Execution
	}
	if p.Schema == 2 && !p.Legacy {
		c = RoleChoice{Model: &ModelChoice{}}
	}
	if over, ok := p.Providers[provider][role]; ok {
		if over.Model != nil {
			c.Model = over.Model
		}
		if over.Effort != "" {
			c.Effort = over.Effort
		}
	}
	return c
}

var gptFamily = regexp.MustCompile(`^(gpt-[0-9]+)[_-]([0-9]+)($|[-._:+])`)

// Blocked compares canonical IDs and namespace-free IDs. Family suffixes require a boundary.
func (p *Policy) Blocked(candidate string) bool {
	candidate = strings.ToLower(candidate)
	short := candidate
	if at := strings.LastIndexByte(short, '/'); at >= 0 {
		short = short[at+1:]
	}
	for _, b := range p.Blocks {
		id := strings.ToLower(b.ID)
		if at := strings.LastIndexByte(id, '/'); at >= 0 {
			id = id[at+1:]
		}
		for _, v := range []string{candidate, short} {
			if b.Kind == "family" {
				id = gptFamily.ReplaceAllString(id, "${1}.${2}${3}")
				v = gptFamily.ReplaceAllString(v, "${1}.${2}${3}")
			}
			if v == id {
				return true
			}
			if b.Kind == "family" && strings.HasPrefix(v, id) && len(v) > len(id) && strings.ContainsRune("-._:+/", rune(v[len(id)])) {
				return true
			}
		}
	}
	return false
}

type Runtime struct {
	Start           string   `json:"start"`
	Run             string   `json:"run"`
	Provider        string   `json:"provider"`
	Role            Role     `json:"role"`
	Revision        int64    `json:"revision"`
	Generation      int64    `json:"generation"`
	Model           string   `json:"model,omitzero"`
	Effort          string   `json:"effort,omitzero"`
	RequestedModel  string   `json:"requestedModel,omitzero"`
	RequestedEffort string   `json:"requestedEffort,omitzero"`
	State           string   `json:"state"`
	Detail          string   `json:"detail,omitzero"`
	Parent          string   `json:"parent,omitzero"`
	Request         string   `json:"request,omitzero"`
	Replaces        string   `json:"replaces,omitzero"`
	Models          []string `json:"models,omitzero"`
}

func (Runtime) kind() string  { return "runtime" }
func (Runtime) fromComputer() {}
func (m Runtime) check() error {
	if m.Revision < 0 || m.Revision > MaxBytes || m.Generation < 1 || m.Generation > MaxBytes {
		return fmt.Errorf("invalid runtime revision or generation")
	}
	if err := first(id("start", m.Start), matches("run", runID, m.Run), matches("provider", providerID, m.Provider), checkRole(string(m.Role)), optional(m.Model, checkModel), optional(m.Effort, checkEffort), optional(m.RequestedModel, checkModel), optional(m.RequestedEffort, checkEffort), optional(m.Parent, func(v string) error { return matches("parent", runID, v) }), optional(m.Request, checkRequest), optional(m.Replaces, func(v string) error { return matches("replaces", runID, v) }), line("detail", m.Detail, 0, 500), oneOf("state", m.State, "verified", "unsupported", "failed", "mismatched", "waiting", "paused", "ended"), each("models", m.Models, 0, 64, checkModel)); err != nil {
		return err
	}
	if m.State == "verified" && m.Model == "" && m.Effort == "" {
		return fmt.Errorf("verified runtime requires a model or effort")
	}
	return nil
}
func checkRequest(v string) error { return matches("request", requestID, v) }

type Inspect struct {
	Start   string  `json:"start"`
	Request string  `json:"request"`
	Policy  *Policy `json:"policy"`
}

func (Inspect) kind() string { return "inspect" }
func (Inspect) fromServer()  {}
func (m Inspect) check() error {
	if m.Policy == nil {
		return fmt.Errorf("policy is missing")
	}
	return first(id("start", m.Start), checkRequest(m.Request), m.Policy.Check())
}

type RunImpact struct {
	Run     string `json:"run"`
	Role    Role   `json:"role"`
	Changed bool   `json:"changed"`
}
type Impact struct {
	Start   string      `json:"start"`
	Request string      `json:"request"`
	Runs    []RunImpact `json:"runs"`
	Why     string      `json:"why,omitzero"`
	Models  []string    `json:"models,omitzero"`
}

func (Impact) kind() string  { return "impact" }
func (Impact) fromComputer() {}
func (m Impact) check() error {
	return first(id("start", m.Start), checkRequest(m.Request), line("why", m.Why, 0, 500), each("runs", m.Runs, 0, 64, func(r RunImpact) error { return first(matches("run", runID, r.Run), checkRole(string(r.Role))) }), each("models", m.Models, 0, 64, checkModel))
}

type Apply struct {
	Start   string   `json:"start"`
	Request string   `json:"request"`
	Policy  *Policy  `json:"policy"`
	Runs    []string `json:"runs"`
}

func (Apply) kind() string { return "apply" }
func (Apply) fromServer()  {}
func (m Apply) check() error {
	seen := map[string]bool{}
	return first((Inspect{m.Start, m.Request, m.Policy}).check(), each("runs", m.Runs, 1, 64, func(v string) error {
		if seen[v] {
			return fmt.Errorf("duplicate run")
		}
		seen[v] = true
		return matches("run", runID, v)
	}))
}

type Refresh struct {
	Start   string `json:"start"`
	Request string `json:"request"`
}

func (Refresh) kind() string   { return "refresh" }
func (Refresh) fromComputer()  {}
func (m Refresh) check() error { return first(id("start", m.Start), checkRequest(m.Request)) }

type Refreshed struct {
	Start   string  `json:"start"`
	Request string  `json:"request"`
	Policy  *Policy `json:"policy,omitzero"`
}

func (Refreshed) kind() string { return "refreshed" }
func (Refreshed) fromServer()  {}
func (m Refreshed) check() error {
	return first(id("start", m.Start), checkRequest(m.Request), m.Policy.Check())
}

// CheckOverride validates a partial per-launch refinement.
func (c RoleChoice) CheckOverride() error { return c.check(false, true) }
