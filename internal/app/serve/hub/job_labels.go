package hub

import (
	"encoding/json"
	"strings"
)

// DelegationLabel is the trusted label shape the hub writes onto
// delegated jobs. Target jobs-v2 runners use it for chain tracking and for
// making delegated runs visible as recognizable target-node sessions.
type DelegationLabel struct {
	ID     string   `json:"id"`
	Origin string   `json:"origin"`
	Depth  int      `json:"depth"`
	Chain  []string `json:"chain"`
}

func DelegationLabelFromJobLabels(labels json.RawMessage) DelegationLabel {
	if len(labels) == 0 {
		return DelegationLabel{}
	}
	var parsed struct {
		HubDelegation DelegationLabel `json:"hub_delegation"`
	}
	if err := json.Unmarshal(labels, &parsed); err != nil {
		return DelegationLabel{}
	}
	parsed.HubDelegation.ID = strings.TrimSpace(parsed.HubDelegation.ID)
	parsed.HubDelegation.Origin = strings.TrimSpace(parsed.HubDelegation.Origin)
	return parsed.HubDelegation
}

// DelegationIDFromJobLabels extracts the hub_delegation.id label the hub
// writes onto delegated jobs. The jobs-v2 runner feeds it into the tool
// context so chained hub_delegate calls carry a trusted parent_delegation_id
// instead of relying on the model to volunteer one.
func DelegationIDFromJobLabels(labels json.RawMessage) string {
	return DelegationLabelFromJobLabels(labels).ID
}

func DelegationSessionName(labels json.RawMessage) string {
	if label := DelegationLabelFromJobLabels(labels); label.ID != "" {
		origin := label.Origin
		if origin == "" && len(label.Chain) > 0 {
			origin = strings.TrimSpace(label.Chain[0])
		}
		if origin == "" {
			origin = "Hub"
		}
		return "Delegation from " + origin
	}
	return ""
}
