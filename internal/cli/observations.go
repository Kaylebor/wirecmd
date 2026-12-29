package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Kaylebor/wirecmd/internal/config"
	"github.com/Kaylebor/wirecmd/internal/discovery"
	"github.com/Kaylebor/wirecmd/internal/observations"
)

// Catalog metadata is private to the daemon response. It accompanies the
// existing redacted list only when the caller has enabled observation capture.
type catalogMetadata struct {
	ServerVersion string                `json:"server_version,omitempty"`
	Evidence      observations.Evidence `json:"evidence"`
	RevokedOAuth  string                `json:"revoked_oauth,omitempty"`
	Complete      bool                  `json:"complete,omitempty"`
}

func observationKey(scope string, source configContext, loaded *loadedConfiguration, server config.Server) []byte {
	boundary, workspace := source.TrustedBoundary, source.WorkspaceConfig
	if scope == "global" {
		boundary, workspace = "", ""
	}
	// This input is only used to derive a private keyed identifier. Metadata
	// edits and unrelated providers are deliberately excluded.
	key, _ := json.Marshal([]any{scope, source.CWD, source.Configs, boundary, workspace,
		globalWirecmdRoot(), loaded.Config.GitRoot.Enabled,
		serverExecutionFingerprint(server, loaded.DeclaredRoot, source.CWD, loaded.Config.Secrets)})
	return key
}

func observationScopes(source configContext, explicit string) []string {
	if explicit != "" {
		return []string{explicit}
	}
	if !source.Discovered {
		return nil
	}
	scopes := []string{"project"}
	// A global-only discovery at the home anchor is also applicable to an
	// explicitly refreshed global inventory. Project calls elsewhere never are.
	if source.WorkspaceConfig == "" && len(source.Configs) == 1 {
		home, homeErr := skillBase("global")
		path, pathErr := discovery.GlobalConfigPath()
		if homeErr == nil && pathErr == nil && source.CWD == home && source.Configs[0] == canonicalPath(path) {
			scopes = append(scopes, "global")
		}
	}
	return scopes
}

type catalogCapture struct {
	tickets  []*observations.Ticket
	explicit bool
	evidence observations.Evidence
	catalog  *observations.Catalog
}

func beginCatalogCapture(source configContext, loaded *loadedConfiguration, server config.Server, scope string, errOut io.Writer) (*catalogCapture, *appError) {
	capture := &catalogCapture{explicit: scope != ""}
	for _, candidate := range observationScopes(source, scope) {
		ticket, err := observations.Begin(observationKey(candidate, source, loaded, server), capture.explicit, observations.Evidence{})
		if err != nil {
			if capture.explicit {
				return nil, observationError()
			}
			fmt.Fprintln(errOut, "wirecmd warning: could not begin optional tool inventory observation")
			continue
		}
		if ticket != nil {
			capture.tickets = append(capture.tickets, ticket)
		}
	}
	if len(capture.tickets) == 0 {
		return nil, nil
	}
	return capture, nil
}

func observationError() *appError {
	return configurationError("skill_observation_failed", "could not persist the managed tool inventory", "check the private Wirecmd observation state and retry the refresh")
}

func (c *catalogCapture) finish(appErr *appError, errOut io.Writer) *appError {
	if c == nil {
		return appErr
	}
	for _, ticket := range c.tickets {
		var err error
		if appErr != nil {
			err = ticket.Fail(appErr.code, c.evidence)
		} else if c.catalog != nil {
			err = ticket.Success(*c.catalog, c.evidence)
		} else {
			err = ticket.Fail("observation_unavailable", c.evidence)
			if c.explicit && err == nil {
				appErr = observationError()
			}
		}
		if err != nil {
			if errors.Is(err, observations.ErrSuperseded) && !c.explicit {
				continue
			}
			fmt.Fprintln(errOut, "wirecmd warning: could not persist the tool inventory observation")
			if c.explicit && appErr == nil {
				appErr = observationError()
			}
		}
	}
	return appErr
}

func observedCatalog(catalog discoveredToolCatalog) observations.Catalog {
	tools := make([]observations.Tool, 0, len(catalog.summaries))
	for _, tool := range catalog.summaries {
		tools = append(tools, observations.Tool{Name: tool.Name, Title: tool.Title, Description: tool.Description})
	}
	return observations.Catalog{ServerVersion: catalog.version, Tools: tools}
}

func catalogFromDaemon(result any, metadata *catalogMetadata) *observations.Catalog {
	if metadata == nil || !metadata.Complete {
		return nil
	}
	object, ok := result.(map[string]any)
	if !ok {
		return nil
	}
	value, exists := object["tools"]
	if !exists && object["kind"] == nil {
		return nil
	}
	var tools []any
	if value != nil {
		tools, ok = value.([]any)
		if !ok {
			return nil
		}
	}
	catalog := observations.Catalog{ServerVersion: metadata.ServerVersion, Tools: make([]observations.Tool, 0, len(tools))}
	for _, value := range tools {
		tool, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		name, ok := tool["name"].(string)
		if !ok {
			return nil
		}
		catalog.Tools = append(catalog.Tools, observations.Tool{Name: name, Title: stringValue(tool["title"]), Description: stringValue(tool["description"])})
	}
	return &catalog
}

func revokeObservationOAuth(generation string, errOut io.Writer) {
	if generation != "" {
		if err := observations.InvalidateOAuth(generation); err != nil {
			fmt.Fprintln(errOut, "wirecmd warning: could not invalidate historical OAuth inventories")
		}
	}
}

func invalidateContextInventory(source configContext, loaded *loadedConfiguration, server config.Server, errOut io.Writer) {
	for _, scope := range observationScopes(source, "") {
		if err := observations.Invalidate(observationKey(scope, source, loaded, server)); err != nil {
			fmt.Fprintln(errOut, "wirecmd warning: could not invalidate the historical tool inventory")
		}
	}
}

func beginInventoryChecks(source configContext, loaded *loadedConfiguration, server config.Server, errOut io.Writer) []*observations.CheckTicket {
	var checks []*observations.CheckTicket
	for _, scope := range observationScopes(source, "") {
		key := observationKey(scope, source, loaded, server)
		check, err := observations.BeginCheck(key)
		if err != nil {
			fmt.Fprintln(errOut, "wirecmd warning: could not inspect historical tool inventory")
		} else if check != nil {
			checks = append(checks, check)
		}
	}
	return checks
}

func checkInventoryEvidence(checks []*observations.CheckTicket, evidence observations.Evidence, errOut io.Writer) {
	for _, check := range checks {
		if err := check.Apply(evidence); err != nil && !errors.Is(err, observations.ErrSuperseded) {
			fmt.Fprintln(errOut, "wirecmd warning: could not check historical tool inventory identity")
		}
	}
}

func globalSkillSource(base string) (configContext, error) {
	path, err := discovery.GlobalConfigPath()
	if err != nil {
		return configContext{}, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return configContext{}, err
	}
	source := configContext{CallerCWD: base, CWD: base}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return source, nil
	} else if err != nil {
		return configContext{}, err
	}
	source.Configs = []string{canonicalPath(path)}
	return source, nil
}
