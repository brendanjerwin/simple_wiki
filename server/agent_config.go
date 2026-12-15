package server

import (
	"encoding/json"
	"os"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
)

// AGUIEndpointSpec describes one AG-UI 1.0 HTTP+SSE agent endpoint configured
// on the wiki server (local ACP→AG-UI adapter, agent-host-ag-ui, or any native
// AG-UI agent).
type AGUIEndpointSpec struct {
	ID          string
	DisplayName string
	Description string
	Endpoint    string
	TokenEnv    string
	IsDefault   bool
}

// aguiAgentEntry is one entry of the server's static AG-UI agent
// configuration file (issue #1276 design, extended for direct AG-UI routing).
type aguiAgentEntry struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Protocol    string `json:"protocol"`
	Description string `json:"description"`
	Endpoint    string `json:"endpoint"`
	TokenEnv    string `json:"token_env"`
	Default     bool   `json:"default"`
}

// aguiAgentsConfig is the on-disk shape of the server's static AG-UI agent
// configuration. Missing file or malformed content yields no entries — the
// inventory simply starts empty of configured agents.
type aguiAgentsConfig struct {
	Agents []aguiAgentEntry `json:"agents"`
}

func isAGUIProtocolValue(protocol string) bool {
	return protocol == "AG_UI_REMOTE" || protocol == "AG_UI" || protocol == ""
}

// LoadConfiguredAGUIEndpoints reads direct AG-UI agent endpoint specifications
// from path. Entries require a non-empty id, non-empty endpoint URL, and an
// AG-UI protocol ("AG_UI_REMOTE", "AG_UI", or omitted).
func LoadConfiguredAGUIEndpoints(path string) []AGUIEndpointSpec {
	if path == "" {
		return nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	var cfg aguiAgentsConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil
	}

	out := make([]AGUIEndpointSpec, 0, len(cfg.Agents))
	for _, a := range cfg.Agents {
		if a.ID == "" || a.Endpoint == "" || !isAGUIProtocolValue(a.Protocol) {
			continue
		}
		displayName := a.DisplayName
		if displayName == "" {
			displayName = a.ID
		}
		out = append(out, AGUIEndpointSpec{
			ID:          a.ID,
			DisplayName: displayName,
			Description: a.Description,
			Endpoint:    a.Endpoint,
			TokenEnv:    a.TokenEnv,
			IsDefault:   a.Default,
		})
	}
	return out
}

// LoadConfiguredAGUIAgents reads AG-UI remote agent entries from the given
// config file path. Empty path, missing file, malformed JSON, and entry-level
// validation failures all yield fewer/no entries rather than failing startup:
// the registry is additive, and the pool agent registers independently.
func LoadConfiguredAGUIAgents(path string) []*apiv1.AgentInfo {
	if path == "" {
		return nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	var cfg aguiAgentsConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil
	}

	out := make([]*apiv1.AgentInfo, 0, len(cfg.Agents))
	for _, a := range cfg.Agents {
		if a.ID == "" || a.Protocol != "AG_UI_REMOTE" {
			continue
		}
		out = append(out, &apiv1.AgentInfo{
			Id:          a.ID,
			DisplayName: a.DisplayName,
			Protocol:    apiv1.AgentProtocol_AG_UI_REMOTE,
			Description: a.Description,
			Route:       a.Endpoint,
			Available:   false, // routing awaits #1275's AG-UI backend
		})
	}
	return out
}
