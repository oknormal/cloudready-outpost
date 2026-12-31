package agents

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// ModelInfo describes one accessible model. The adapter supplies the provider's
// canonical identifier. Latest requires trustworthy metadata and a complete
// catalog, never the short list of suggestions sent to the browser.
type ModelInfo struct {
	ID, Canonical string
	Provider      string
	Hidden        bool // Omit from automatic selection, retaining exact IDs and alias links.
	Efforts       []string
	// Empty tier, unknown stability or nonpositive order cannot establish Latest.
	Tier         string
	Stability    Stability
	ReleaseOrder int64
	// Family is optional when all family variants use the canonical ID prefix.
	Family string
}

type Stability uint8

const (
	Unknown Stability = iota
	Stable
	Preview
)

var missingRelease = errors.New("This provider does not report stable model tiers and release order. Choose a specific model ID")

// Resolve chooses a canonical release before any prompt. A newer allowed release
// that lacks the requested effort is an error. Do not silently choose an older one.
func Resolve(policy *protocol.Policy, provider string, role protocol.Role, catalog []ModelInfo, refine *protocol.RoleChoice) (protocol.RoleChoice, error) {
	if policy == nil {
		return protocol.RoleChoice{}, errors.New("model policy is missing")
	}
	choice := policy.Choice(provider, role)
	if refine != nil {
		if refine.Model != nil {
			choice.Model = refine.Model
		}
		if refine.Effort != "" {
			choice.Effort = refine.Effort
		}
	}
	if choice.Model == nil || choice.Model.ID == "" && choice.Model.Tier == "" && choice.Model.Family == "" {
		choice.Model = nil
		return choice, nil
	}
	if choice.Model.Tier != "" && (choice.Model.ID != "" || choice.Model.Family != "") {
		return choice, errors.New("Select an exact model ID or a tier")
	}

	blocked := func(m ModelInfo) bool { return BlockedModel(policy, m, catalog) }

	id := choice.Model.ID
	if choice.Model.Family != "" && choice.Model.ID == "" {
		var newest int64
		tied := false
		for _, m := range catalog {
			if m.Hidden || m.Family != choice.Model.Family || choice.Model.Provider != "" && m.Provider != choice.Model.Provider || blocked(m) || m.Stability == Preview {
				continue
			}
			if m.Stability != Stable || m.ReleaseOrder <= 0 || m.ID == "" || m.Canonical != m.ID {
				return choice, missingRelease
			}
			if m.ReleaseOrder > newest {
				newest, id, tied = m.ReleaseOrder, m.ID, false
			} else if m.ReleaseOrder == newest && m.ID != id {
				tied = true
			}
		}
		if id == "" || tied {
			return choice, missingRelease
		}
		choice.Model = &protocol.ModelChoice{ID: id}
	}
	if id != "" && policy.Blocked(id) {
		return choice, errors.New("The selected model is blocked by your personal preferences")
	}
	if id == "" {
		var newest int64
		tied := false
		for _, m := range catalog {
			if m.Hidden || blocked(m) || m.Stability == Preview {
				continue
			}
			if m.Tier == "" {
				return choice, missingRelease
			}
			if m.Tier != choice.Model.Tier {
				continue
			}
			if m.Stability != Stable || m.ReleaseOrder <= 0 || m.ID == "" || m.Canonical != m.ID {
				return choice, missingRelease
			}
			if m.ReleaseOrder > newest {
				newest, id, tied = m.ReleaseOrder, m.ID, false
			} else if m.ReleaseOrder == newest && m.ID != id {
				tied = true
			}
		}
		if id == "" || tied {
			return choice, missingRelease
		}
		choice.Model = &protocol.ModelChoice{ID: id}
	}
	var found bool
	for _, m := range catalog {
		if m.ID != id {
			continue
		}
		if blocked(m) {
			return choice, errors.New("The canonical model or family is blocked")
		}
		if found || m.Canonical != id {
			return choice, errors.New("The provider did not establish an unambiguous exact canonical model ID")
		}
		if choice.Effort != "" && !slices.Contains(m.Efforts, choice.Effort) {
			return choice, errors.New("The selected model does not support this effort")
		}
		found = true
	}
	if !found {
		return choice, fmt.Errorf("Model unavailable in this provider account: %s", id)
	}
	return choice, nil
}

// BlockedModel follows the provider's alias graph in both directions before checking blocks.
func BlockedModel(policy *protocol.Policy, m ModelInfo, catalog []ModelInfo) bool {
	if policy == nil {
		return false
	}
	normalize := func(id string) string {
		id = strings.ToLower(id)
		if at := strings.LastIndexByte(id, '/'); at >= 0 {
			id = id[at+1:]
		}
		return id
	}
	names := map[string]bool{normalize(m.ID): true, normalize(m.Canonical): true}
	for changed := true; changed; {
		changed = false
		for _, entry := range catalog {
			a, b := normalize(entry.ID), normalize(entry.Canonical)
			if a == "" || b == "" {
				continue
			}
			if names[a] || names[b] {
				if !names[a] || !names[b] {
					changed = true
				}
				names[a], names[b] = true, true
			}
		}
	}
	for name := range names {
		if name != "" && policy.Blocked(name) {
			return true
		}
	}
	for _, entry := range append(append([]ModelInfo{}, catalog...), m) {
		if !names[normalize(entry.ID)] && !names[normalize(entry.Canonical)] {
			continue
		}
		if entry.Family != "" {
			for _, b := range policy.Blocks {
				if b.Kind == "family" && (&protocol.Policy{Blocks: []protocol.ModelBlock{b}}).Blocked(entry.Family) {
					return true
				}
			}
		}
	}
	return false
}
