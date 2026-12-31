package protocol

import (
	"fmt"
	"regexp"
)

type Inventory struct {
	Models       []ModelEntry `json:"models"`
	ManualModel  bool         `json:"manualModel"`
	ManualEffort bool         `json:"manualEffort"`
	ModelReason  string       `json:"modelReason,omitzero"`
	EffortReason string       `json:"effortReason,omitzero"`
}
type ModelEntry struct {
	ID        string   `json:"id"`
	Canonical string   `json:"canonical,omitzero"`
	Name      string   `json:"name,omitzero"`
	Provider  string   `json:"provider,omitzero"`
	Family    string   `json:"family,omitzero"`
	Version   string   `json:"version,omitzero"`
	Stability string   `json:"stability,omitzero"`
	Order     int64    `json:"order,omitzero"`
	Aliases   []string `json:"aliases,omitzero"`
	Efforts   []string `json:"efforts,omitzero"`
}

var effortID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+:-]{0,63}$`)

func checkEffort(v string) error { return matches("effort", effortID, v) }
func (i Inventory) Check() error {
	seen := map[string]bool{}
	return first(line("modelReason", i.ModelReason, 0, 300), line("effortReason", i.EffortReason, 0, 300), each("models", i.Models, 0, 512, func(m ModelEntry) error {
		if seen[m.ID] || m.Order < 0 || m.Order > MaxBytes {
			return fmt.Errorf("invalid model order or duplicate model")
		}
		seen[m.ID] = true
		return first(checkModel(m.ID), optional(m.Canonical, checkModel), line("name", m.Name, 0, 128), optional(m.Provider, checkModel), optional(m.Family, checkModel), optional(m.Version, checkModel), optional(m.Stability, func(s string) error { return oneOf("stability", s, "stable", "preview") }), each("aliases", m.Aliases, 0, 32, checkModel), each("efforts", m.Efforts, 0, 32, checkEffort))
	}))
}

type Catalog struct {
	Product    string     `json:"product,omitzero"`
	Stamp      string     `json:"stamp"`
	Agent      string     `json:"agent"`
	Generation int64      `json:"generation"`
	Request    string     `json:"request,omitzero"`
	Status     string     `json:"status"`
	Observed   int64      `json:"observed,omitzero"`
	Inventory  *Inventory `json:"inventory,omitzero"`
	Why        string     `json:"why,omitzero"`
}

func (Catalog) kind() string  { return "catalog" }
func (Catalog) fromComputer() {}

type RefreshModels struct {
	Product string   `json:"product,omitzero"`
	Request string   `json:"request"`
	Agents  []string `json:"agents"`
}

func (RefreshModels) kind() string { return "refresh-models" }
func (RefreshModels) fromServer()  {}

type ValidateChoice struct {
	Product string  `json:"product,omitzero"`
	Request string  `json:"request"`
	Agent   string  `json:"agent"`
	Role    Role    `json:"role"`
	Policy  *Policy `json:"policy"`
}

func (ValidateChoice) kind() string { return "validate-choice" }
func (ValidateChoice) fromServer()  {}

type Validated struct {
	Product string `json:"product,omitzero"`
	Stamp   string `json:"stamp"`
	Request string `json:"request"`
	Agent   string `json:"agent"`
	Role    Role   `json:"role"`
	Valid   bool   `json:"valid"`
	Why     string `json:"why,omitzero"`
}

func (Validated) kind() string  { return "validated" }
func (Validated) fromComputer() {}
func (m Catalog) check() error {
	if m.Generation < 1 || m.Generation > MaxBytes || m.Observed < 0 || m.Observed > MaxBytes || (m.Status == "ready") != (m.Inventory != nil) || (m.Status == "ready") != (m.Observed > 0) {
		return fmt.Errorf("inconsistent catalog result")
	}
	if m.Inventory != nil {
		if err := m.Inventory.Check(); err != nil {
			return err
		}
	}
	return first(hash("stamp", m.Stamp), kindID(m.Agent), optional(m.Request, checkRequest), oneOf("status", m.Status, "ready", "failed", "unsupported", "incomplete"), line("why", m.Why, 0, 300))
}
func (m RefreshModels) check() error {
	return first(checkRequest(m.Request), each("agents", m.Agents, 1, MaxKinds, kindID))
}
func (m ValidateChoice) check() error {
	if m.Policy == nil || m.Policy.Revision < 1 {
		return fmt.Errorf("missing policy")
	}
	return first(checkRequest(m.Request), kindID(m.Agent), checkRole(string(m.Role)), m.Policy.Check())
}
func (m Validated) check() error {
	return first(hash("stamp", m.Stamp), checkRequest(m.Request), kindID(m.Agent), checkRole(string(m.Role)), line("why", m.Why, 0, 300))
}
