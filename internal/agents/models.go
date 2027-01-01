package agents

import (
	"errors"
	"fmt"
	"slices"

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
	PinOnly // Known rolling name. It neither ranks nor obscures stable releases.
)

var missingRelease = errors.New("This provider does not report stable model tiers and release order. Choose a specific model ID")

// Resolve chooses a canonical release for chat startup before any prompt.
// Planning and execution roles are not enforced at launch, and legacy model blocks
// do not prevent startup.
func Resolve(policy *protocol.Policy, provider string, role protocol.Role, catalog []ModelInfo, refine *protocol.RoleChoice) (protocol.RoleChoice, error) {
	if policy == nil {
		return protocol.RoleChoice{}, errors.New("model policy is missing")
	}
	if role != "" && role != protocol.ChatRole {
		return protocol.RoleChoice{}, nil
	}
	choice := policy.Choice(provider, protocol.ChatRole)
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

	id := choice.Model.ID
	if choice.Model.Family != "" && choice.Model.ID == "" {
		var newest int64
		tied := false
		for _, m := range catalog {
			if m.Hidden || m.Stability == PinOnly || m.Family != choice.Model.Family || choice.Model.Provider != "" && m.Provider != choice.Model.Provider || m.Stability == Preview {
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
	if id == "" {
		var newest int64
		tied := false
		for _, m := range catalog {
			if m.Hidden || m.Stability == PinOnly || m.Stability == Preview {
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
		if found || m.Canonical != id {
			return choice, errors.New("The provider did not establish an unambiguous exact canonical model ID")
		}
		if choice.Effort != "" && len(m.Efforts) > 0 && !slices.Contains(m.Efforts, choice.Effort) {
			return choice, errors.New("The selected model does not support this effort")
		}
		found = true
	}
	if !found {
		return choice, fmt.Errorf("Model unavailable in this provider account: %s", id)
	}
	return choice, nil
}
