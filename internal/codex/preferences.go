package codex

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

type availableModel struct {
	Hidden  bool   `json:"hidden"`
	Default bool   `json:"isDefault"`
	Name    string `json:"displayName"`
	ID      string `json:"id"`
	Model   string `json:"model"`
	Efforts []struct {
		Effort string `json:"reasoningEffort"`
	} `json:"supportedReasoningEfforts"`
}

func (w *way) selectChatStartup(ctx context.Context) error {
	if w.Job.Policy == nil {
		return nil
	}
	if w.generation == 0 {
		w.generation = 1
	}
	if w.Job.Role == "" {
		w.Job.Role = protocol.ChatRole
	}
	if w.Job.Role != protocol.ChatRole {
		return nil
	}
	choice := w.Job.Policy.Choice(w.Job.Kind.ID, protocol.ChatRole)
	if over := w.Job.Refine; over != nil {
		if over.Model != nil {
			choice.Model = over.Model
		}
		if over.Effort != "" {
			choice.Effort = over.Effort
		}
	}
	if (choice.Model == nil || choice.Model.ID == "" && choice.Model.Family == "" && choice.Model.Tier == "") && choice.Effort == "" {
		w.selection = nil
		return nil
	}
	if err := w.Job.Policy.Check(); err != nil {
		return errors.New("Invalid product policy")
	}
	w.wanted = &choice
	all, err := w.modelList(ctx)
	if err != nil {
		return err
	}
	w.capture(all)
	for _, m := range all {
		if len(w.models) < 64 && w.suggestion(m, all) {
			w.models = append(w.models, m.Model)
		}
	}
	w.catalog = catalogOf(all)
	resolved, err := agents.Resolve(w.Job.Policy, w.Job.Kind.ID, protocol.ChatRole, w.catalog, w.Job.Refine)
	if err != nil {
		return errors.New(protocol.OneLine(err.Error(), 500))
	}
	w.selection = &resolved
	return nil
}

// supportsDefaultEffort checks whether the selected (or account default) model
// advertises the requested default effort without failing startup on error.
func (w *way) supportsDefaultEffort(ctx context.Context, modelID, effort string) bool {
	if modelID != "" {
		for _, m := range w.catalog {
			if m.ID == modelID || m.Canonical == modelID {
				return slices.Contains(m.Efforts, effort)
			}
		}
		return false
	}
	all, err := w.modelList(ctx)
	if err != nil {
		return false
	}
	w.capture(all)
	w.catalog = catalogOf(all)
	var fallback *availableModel
	for i := range all {
		m := &all[i]
		if m.Hidden {
			continue
		}
		if m.Default {
			for _, e := range m.Efforts {
				if e.Effort == effort {
					return true
				}
			}
			return false
		}
		if fallback == nil {
			fallback = m
		}
	}
	if fallback != nil {
		for _, e := range fallback.Efforts {
			if e.Effort == effort {
				return true
			}
		}
	}
	return false
}
func (w *way) report(state, detail, model string, effort *string) bool {
	if w.Job.Report == nil {
		return true
	}
	if w.generation == 0 {
		w.generation = 1
	}
	role := w.Job.Role
	if role == "" {
		role = protocol.ChatRole
	}
	m := protocol.Runtime{Start: w.Job.Start, Run: w.run, Provider: w.Job.Kind.ID, Role: role, Revision: 0, Generation: w.generation, State: state, Detail: detail, Model: model, Parent: w.Job.Parent, Request: w.Job.Request, Models: w.models}
	if w.Job.Policy != nil {
		m.Revision = w.Job.Policy.Revision
	}
	if effort != nil {
		if (protocol.RoleChoice{Effort: *effort}).CheckOverride() == nil {
			m.Effort = *effort
		} else {
			m.Detail = protocol.OneLine(m.Detail+" Client reported unsupported effort: "+*effort, 500)
		}
	}
	if model != "" {
		if err := (protocol.RoleChoice{Model: &protocol.ModelChoice{ID: model}}).CheckOverride(); err != nil {
			m.Model = ""
			m.Detail = protocol.OneLine(m.Detail+" The client returned an invalid model identifier", 500)
		}
	}
	if asked := cmp.Or(w.selection, w.wanted); asked != nil {
		if asked.Model != nil && (state != "verified" || m.Model == asked.Model.ID) {
			m.RequestedModel = asked.Model.ID
		}
		if asked.Effort != "" && (state != "verified" || m.Effort == asked.Effort) {
			m.RequestedEffort = asked.Effort
		}
	}
	if m.State == "verified" && (m.Model == "" || m.Effort == "") {
		return false
	}
	w.Job.Report(m)
	return m.State == "verified"
}
func (w *way) refused(state, detail, model string, effort *string) error {
	w.report(state, detail, model, effort)
	return &agents.Failure{Reason: protocol.Other, Err: errors.New(detail)}
}

func (w *way) discover(ctx context.Context) {
	var page struct {
		Data []availableModel `json:"data"`
	}
	if w.Ask(ctx, "model/list", map[string]any{"limit": 64, "includeHidden": false}, &page) != nil {
		return
	}
	w.capture(page.Data)
	for _, m := range page.Data {
		if len(w.models) < 64 && w.suggestion(m, page.Data) {
			w.models = append(w.models, m.Model)
		}
	}
}

func (w *way) capture(all []availableModel) {
	if w.Job.Models == nil {
		return
	}
	catalog := catalogOf(all)
	w.Job.Models(catalog)
}
func catalogOf(all []availableModel) []agents.ModelInfo {
	catalog := []agents.ModelInfo{}
	for _, m := range all {
		entry := agents.ModelInfo{ID: m.ID, Canonical: m.Model, Hidden: m.Hidden}
		if m.ID == m.Model {
			entry.Family, entry.ReleaseOrder = codexRelease(m.ID)
			if entry.Family != "" {
				entry.Stability = agents.Stable
				entry.Provider = "openai"
			} else if major := codexMajor.FindStringSubmatch(m.ID); major != nil {
				// A major-only name may be a rolling alias. Keep its version
				// in the picker without ranking it against stable releases.
				entry.Family, entry.Provider, entry.Stability = "gpt"+major[1], "openai", agents.PinOnly
			} else if family, preview := ambiguousCodexFamily(m.ID); family != "" {
				entry.Family, entry.Provider = family, "openai"
				if preview {
					entry.Stability = agents.Preview
				}
			}
		}
		for _, e := range m.Efforts {
			entry.Efforts = append(entry.Efforts, e.Effort)
		}
		catalog = append(catalog, entry)
	}
	return catalog
}

func (w *way) suggestion(m availableModel, _ []availableModel) bool {
	if m.Hidden || m.ID != m.Model || (protocol.RoleChoice{Model: &protocol.ModelChoice{ID: m.ID}}).CheckOverride() != nil {
		return false
	}
	for _, e := range m.Efforts {
		if (protocol.RoleChoice{Effort: e.Effort}).CheckOverride() == nil && e.Effort != "" {
			return true
		}
	}
	return false
}

// Discover reads the account's complete model list without opening a thread.
func (w *way) Discover(ctx context.Context) (protocol.Inventory, error) {
	var init struct {
		Agent string `json:"userAgent"`
	}
	if err := w.Ask(ctx, "initialize", map[string]any{"clientInfo": map[string]any{"name": "outpost", "title": "Outpost", "version": "1"}}, &init); err != nil {
		return protocol.Inventory{}, errors.New("Codex could not initialize model discovery")
	}
	if err := w.Tell("initialized", map[string]any{}); err != nil {
		return protocol.Inventory{}, errors.New("Codex could not initialize model discovery")
	}
	var account struct {
		Account jsontext.Value `json:"account"`
		Needs   bool           `json:"requiresOpenaiAuth"`
	}
	if err := w.Ask(ctx, "account/read", map[string]any{}, &account); err != nil {
		return protocol.Inventory{}, errors.New("Codex could not check its account")
	}
	if account.Needs && (len(account.Account) == 0 || string(account.Account) == "null") {
		return protocol.Inventory{}, errors.New("Codex needs a login")
	}
	all, err := w.modelList(ctx)
	if err != nil {
		return protocol.Inventory{}, err
	}
	result := protocol.Inventory{Models: []protocol.ModelEntry{}, ManualModel: true, ManualEffort: true}
	catalog := catalogOf(all)
	for i, m := range all {
		if m.Hidden || m.ID == "" || m.Model == "" {
			continue
		}
		entry := protocol.ModelEntry{ID: m.ID, Canonical: m.Model, Name: m.Name}
		info := catalog[i]
		entry.Family, entry.Provider, entry.Order = info.Family, info.Provider, info.ReleaseOrder
		// Preserve the exact provider spelling. A major-only ID remains
		// selectable as a pin but never establishes the latest release.
		if m.ID == m.Model && (codexVersion.MatchString(m.ID) || codexMajor.MatchString(m.ID)) {
			entry.Version, _, _ = strings.Cut(strings.TrimPrefix(m.ID, "gpt-"), "-")
		}
		if info.Stability == agents.Stable {
			entry.Stability = "stable"
		}
		if info.Stability == agents.Preview {
			entry.Stability = "preview"
		}
		for _, other := range all {
			if other.Model == m.ID && other.ID != m.ID && other.ID != "" {
				entry.Aliases = append(entry.Aliases, other.ID)
			}
		}
		for _, e := range m.Efforts {
			entry.Efforts = append(entry.Efforts, e.Effort)
		}
		result.Models = append(result.Models, entry)
	}
	if len(result.Models) == 0 {
		result.ModelReason = "Codex reported no available models"
		result.EffortReason = "Codex reported no available efforts"
	}
	return result, nil
}

func (w *way) modelList(ctx context.Context) ([]availableModel, error) {
	all := []availableModel{}
	ask := map[string]any{"limit": 100, "includeHidden": true}
	seen := map[string]bool{}
	for range 20 {
		var page struct {
			Data []availableModel `json:"data"`
			Next string           `json:"nextCursor"`
		}
		if err := w.Ask(ctx, "model/list", ask, &page); err != nil {
			return nil, errors.New("Codex could not report available models")
		}
		all = append(all, page.Data...)
		if len(all) > 2000 {
			return nil, errors.New("Codex model discovery exceeded its limit")
		}
		if page.Next == "" {
			return all, nil
		}
		if seen[page.Next] {
			return nil, errors.New("Codex model discovery was incomplete")
		}
		seen[page.Next] = true
		ask["cursor"] = page.Next
	}
	return nil, errors.New("Codex model discovery was incomplete")
}

// Only complete, versioned IDs in the documented GPT and Codex forms establish ordering.
var codexVersion = regexp.MustCompile(`^gpt-([0-9]{1,6})\.([0-9]{1,6})(-codex|-astra|-sol)?$`)

func codexRelease(id string) (string, int64) {
	parts := codexVersion.FindStringSubmatch(id)
	if parts == nil {
		return "", 0
	}
	major, _ := strconv.ParseInt(parts[1], 10, 64)
	minor, _ := strconv.ParseInt(parts[2], 10, 64)
	order := major*1000000 + minor
	if order == 0 {
		return "", 0
	}
	if parts[3] != "" {
		return "gpt" + parts[3], order
	}
	return "gpt", order
}

// An unrecognized suffix within a known versioned family prevents ordering.
var codexMajor = regexp.MustCompile(`^gpt-[0-9]{1,6}(-astra|-sol)$`)
var codexSuffix = regexp.MustCompile(`^gpt-[0-9]{1,6}\.[0-9]{1,6}(-codex|-astra|-sol)?-(.+)$`)

func ambiguousCodexFamily(id string) (string, bool) {
	parts := codexSuffix.FindStringSubmatch(id)
	if parts == nil {
		return "", false
	}
	family := "gpt"
	if parts[1] != "" {
		family += parts[1]
	}
	suffix := strings.ToLower(parts[2])
	preview := suffix == "preview" || strings.HasPrefix(suffix, "preview-") || suffix == "beta" || strings.HasPrefix(suffix, "beta-") || suffix == "alpha" || strings.HasPrefix(suffix, "alpha-")
	return family, preview
}
