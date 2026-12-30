package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Kaylebor/wirecmd/internal/buildinfo"
	"github.com/Kaylebor/wirecmd/internal/config"
	"github.com/Kaylebor/wirecmd/internal/discovery"
	"github.com/Kaylebor/wirecmd/internal/observations"
	"github.com/Kaylebor/wirecmd/internal/skillinstall"
	"github.com/Kaylebor/wirecmd/skills"
)

const skillHelp = `Managed Wirecmd skills:
  wirecmd skill install global|project [SKILLS_DIR]
  wirecmd skill regenerate global|project [SKILLS_DIR]
  wirecmd skill status global|project [SKILLS_DIR]
  wirecmd [--direct] skill refresh global|project [SERVER]
  wirecmd skill forget global|project [SERVER]
  wirecmd skill sync global|project [SKILLS_DIR] [-- NAME]
  wirecmd skill remove global|project NAME [SKILLS_DIR]

Global installation uses only global configuration and writes the wirecmd
skill under the user home. Project installation uses effective trusted
configuration at the current directory and writes the wirecmd-project skill
under that directory. SKILLS_DIR defaults to .agents/skills; select another
directory within the installation root for a harness with a different layout.

Install creates a managed skill; regenerate updates an intact managed skill.
Successful installations are registered for offline automatic regeneration
while the daemon runs, including after daemon restart.
Status inspects it without writing. Generation is offline and does not start
providers or resolve secrets. Refresh deliberately discovers MCP tools and
enables historical inventory capture in that context, updating registered
guidance. Forget removes and disables capture for the selected
effective providers. Refresh uses the daemon unless --direct is explicit.
Batch refresh attempts providers independently, with a two-minute deadline
per provider and no browser authorization. Select one server for an ordinary
interactive refresh. Use -- SERVER for a server name starting with a hyphen.
Set skill-selection-hint under wirecmd for environment-wide selection
guidance, description inside a provider for its purpose, or tool "NAME"
{ description "..." } inside an MCP provider for an exact upstream tool.
Tool descriptions appear in the generated inventory. Keep detailed local
routing in LOCAL.md beside the generated SKILL.md.

For a provider without a skill, add skill "NAME" { local "PATH"; } inside
its config block. PATH is relative to the declaring config file and must
contain a SKILL.md. Publish with skill sync for the applicable scope.
Sync explicitly acquires configured associated skills; remove unpublishes a
managed link and retains its revisions. Registered guidance is reconciled.
Command sources require explicit -- NAME selection and run in disposable
staging directories with configured environment, without filesystem isolation.
`

func runSkillAdmin(ctx context.Context, opts options, args []string, in io.Reader, errOut io.Writer) (any, *appError) {
	refresh := len(args) > 1 && args[1] == "refresh"
	if (opts.direct && !refresh) || len(opts.configs) != 0 || opts.jsonSet || opts.stdin {
		return nil, invocationError("skill_admin_flags", "skill administration accepts only presentation flags and --direct for refresh", "run wirecmd --help skill")
	}
	if len(args) == 1 {
		return helpText(skillHelp), nil
	}
	command := args[1]
	if command != "install" && command != "regenerate" && command != "status" && command != "refresh" && command != "forget" && command != "sync" && command != "remove" {
		return nil, invocationError("skill_usage", "unknown skill administration command", "run wirecmd --help skill")
	}
	escaped := (command == "refresh" || command == "forget") && len(args) == 5 && args[3] == "--"
	if escaped {
		args = append(append([]string(nil), args[:3]...), args[4])
	}
	selected := ""
	if command == "sync" && len(args) >= 5 && args[len(args)-2] == "--" {
		selected = args[len(args)-1]
		if !config.ValidSkillName(selected) {
			return nil, invocationError("skill_usage", "invalid selected skill name", "run wirecmd --help skill")
		}
		args = args[:len(args)-2]
	}
	if command == "remove" && len(args) >= 4 {
		selected = args[3]
		if !config.ValidSkillName(selected) {
			return nil, invocationError("skill_usage", "invalid selected skill name", "run wirecmd --help skill")
		}
		args = append(append([]string(nil), args[:3]...), args[4:]...)
	}
	if len(args) > 4 || (len(args) >= 3 && args[2] != "global" && args[2] != "project") || (len(args) == 4 && (args[3] == "" || (!escaped && strings.HasPrefix(args[3], "-")))) {
		return nil, invocationError("skill_usage", "expected global or project and an optional command argument", "run wirecmd --help skill")
	}
	if opts.help {
		return helpText(skillHelp), nil
	}
	if len(args) < 3 || (command == "remove" && selected == "") {
		return nil, invocationError("skill_usage", "select global or project installation", "run wirecmd --help skill")
	}
	scope := args[2]
	base, err := skillBase(scope)
	if err != nil {
		return nil, configurationError("skill_root_unavailable", "cannot resolve the selected skill installation root", "check the home or current directory")
	}
	if command == "refresh" || command == "forget" {
		source, loaded, appErr := skillConfiguration(scope, base)
		if appErr != nil {
			return nil, appErr
		}
		server := ""
		if len(args) == 4 {
			server = args[3]
		}
		result, appErr := manageSkillInventory(ctx, command, scope, server, source, loaded, opts, in, errOut)
		reconcileRegisteredScope(ctx, scope, base, "", errOut)
		return result, appErr
	}
	name, projectDirectory := "wirecmd", ""
	if scope == "project" {
		name, projectDirectory = "wirecmd-project", base
	}
	directory := filepath.Join(".agents", "skills")
	if len(args) == 4 {
		directory = args[3]
		if filepath.IsAbs(directory) {
			directory, err = filepath.Rel(base, directory)
			if err != nil {
				return nil, invocationError("skill_path_invalid", "cannot resolve the skills directory", "select a directory within the installation root")
			}
		}
	}
	if !filepath.IsLocal(directory) {
		return nil, invocationError("skill_path_invalid", "skills directory must remain within the installation root", "select a directory within the installation root")
	}
	directory = filepath.Clean(directory)
	if command == "remove" {
		result, appErr := removeAssociatedSkill(base, directory, scope, selected)
		if appErr == nil {
			reconcileRegisteredScope(ctx, scope, base, directory, errOut)
		}
		return result, appErr
	}
	target := filepath.Join(directory, name)
	registration, err := skillRegistration(scope, base, directory, configContext{})
	if err != nil {
		return nil, skillRegistrationError()
	}
	var registered bool
	if command == "install" || command == "regenerate" {
		unlock, err := skillinstall.LockRegistration(registration, true)
		if err != nil {
			return nil, skillRegistrationError()
		}
		defer unlock()
	}
	source, loaded, appErr := skillConfiguration(scope, base)
	if appErr != nil {
		return nil, appErr
	}
	registration.TrustedBoundary = source.TrustedBoundary
	observed, inventory, appErr := readSkillInventory(scope, source, loaded)
	if appErr != nil {
		return nil, appErr
	}
	associations := associatedSkills(scope, base, loaded.Config, observed)
	if command == "sync" {
		result, appErr := syncAssociatedSkills(ctx, base, directory, scope, selected, associations, source, loaded, errOut)
		reconcileRegisteredScope(ctx, scope, base, directory, errOut)
		return result, appErr
	}
	statuses := inspectAssociatedSkills(base, directory, associations)
	version := buildinfo.Version()
	content := skills.Render(loaded.Config, name, version, buildinfo.DocumentationRef(), projectDirectory, observed, associationGuidance(statuses))
	var status string
	currentRegistration, found, registryErr := registeredTarget(registration)
	if registryErr != nil {
		return nil, skillRegistrationError()
	}
	registered = found && currentRegistration.GlobalConfig == registration.GlobalConfig
	if command == "status" {
		status, err = skillinstall.Inspect(base, target, content)
	} else {
		// Record before publication while holding the target lock. Trust
		// revocation can then serialize with the whole publication operation.
		if appErr := recordSkillTarget(registration); appErr != nil {
			return nil, appErr
		}
		succeeded := false
		defer func() {
			if !succeeded {
				if err := restoreSkillRegistration(registration, currentRegistration, found); err != nil {
					fmt.Fprintln(errOut, "wirecmd warning: could not restore previous skill registration")
				}
			}
		}()
		status, err = skillinstall.Publish(base, target, content, command == "regenerate")
		succeeded = err == nil && status == "current"
		registered = succeeded
	}
	if err != nil {
		return nil, configurationError("skill_installation_failed", err.Error(), "check the selected directory and file permissions")
	}
	if command != "status" && status != "current" {
		action := "choose another skills directory or handle the existing files manually"
		switch status {
		case "missing":
			action = "install the skill first"
		case "stale":
			action = "run wirecmd skill regenerate for this installation"
		}
		return nil, userActionError("skill_"+status, fmt.Sprintf("managed skill is %s", status), action)
	}
	return map[string]any{"ok": true, "skill": map[string]any{
		"name": name, "scope": scope, "path": filepath.Join(base, target, "SKILL.md"),
		"status": status, "registered": registered, "wirecmd_version": version, "inventory": inventory, "associated_skills": statuses,
	}}, nil
}

func skillBase(scope string) (string, error) {
	if scope == "global" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(home) {
			return "", errors.New("home directory must be absolute")
		}
		return canonicalDirectory(home)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return canonicalDirectory(cwd)
}

func skillConfiguration(scope, directory string) (configContext, *loadedConfiguration, *appError) {
	var source configContext
	if scope == "global" {
		global, err := globalSkillSource(directory)
		if err != nil {
			return source, nil, configurationError("config_discovery_failed", "cannot locate global configuration", "check the Wirecmd configuration directory")
		}
		source = global
	} else {
		resolved, appErr := resolveConfigContext(directory, nil)
		if appErr != nil {
			if appErr.code == "config_not_found" {
				_, _, boundary, err := discovery.Status(directory)
				if err != nil {
					return source, nil, configurationError("config_discovery_failed", "cannot verify project trust", "check the workspace trust state")
				}
				return configContext{CallerCWD: directory, CWD: directory, Discovered: true, TrustedBoundary: boundary}, &loadedConfiguration{Config: &config.Config{}}, nil
			}
			return source, nil, appErr
		}
		source = resolved
	}
	if len(source.Configs) == 0 {
		return source, &loadedConfiguration{Config: &config.Config{}}, nil
	}
	loaded, appErr := loadSkillConfiguration(source)
	return source, loaded, appErr
}

func loadSkillConfiguration(source configContext) (*loadedConfiguration, *appError) {
	loaded, err := loadRegularContextConfig(source)
	if err != nil {
		return nil, configurationError("config_invalid", err.Error(), "correct the supplied KDL configuration")
	}
	return loaded, nil
}

type skillInventoryStatus struct {
	Server        string `json:"server"`
	Status        string `json:"status"`
	ServerVersion string `json:"server_version,omitempty"`
	ObservedAt    string `json:"observed_at,omitempty"`
	CheckedAt     string `json:"checked_at,omitempty"`
	LastFailure   string `json:"last_failure,omitempty"`
	Tools         int    `json:"observed_tools"`
}

func readSkillInventory(scope string, source configContext, loaded *loadedConfiguration) (map[string]observations.Record, []skillInventoryStatus, *appError) {
	records := make(map[string]observations.Record)
	statuses := make([]skillInventoryStatus, 0, len(loaded.Config.Servers))
	for _, server := range loaded.Config.Servers {
		status := skillInventoryStatus{Server: server.Name, Status: "declared"}
		record, err := observations.Read(observationKey(scope, source, loaded, server))
		if err != nil {
			return nil, nil, observationError()
		}
		if record != nil {
			records[server.Name] = *record
			status.LastFailure = record.LastFailure
			if record.Catalog != nil {
				status.Status = "historical"
				status.ServerVersion = record.Catalog.ServerVersion
				status.ObservedAt = record.ObservedAt.UTC().Format(time.RFC3339)
				status.CheckedAt = record.CheckedAt.UTC().Format(time.RFC3339)
				status.Tools = len(record.Catalog.Tools)
			}
		}
		statuses = append(statuses, status)
	}
	return records, statuses, nil
}

type skillRefreshOutcome struct {
	Server string     `json:"server"`
	Status string     `json:"status"`
	Error  *errorBody `json:"error,omitempty"`
}

// Match the existing multi-provider LSP outcome convention: partial success
// is usable, while a targeted failure or an entirely failed refresh exits
// with the relevant error and details.
func manageSkillInventory(ctx context.Context, command, scope, selected string, source configContext, loaded *loadedConfiguration, opts options, in io.Reader, errOut io.Writer) (any, *appError) {
	servers := loaded.Config.Servers
	if selected != "" {
		server, found := findServer(loaded.Config, selected)
		if !found {
			return nil, configurationError("server_not_found", "configured MCP server was not found", "list configured providers and select a server by name")
		}
		servers = []config.Server{server}
	}
	opts.observationScope = scope
	outcomes := make([]skillRefreshOutcome, 0, len(servers))
	var firstErr *appError
	successes := 0
	for _, server := range servers {
		if ctx.Err() != nil {
			return nil, transportError("skill_refresh_canceled", "inventory operation was canceled", "retry the operation")
		}
		var appErr *appError
		if command == "forget" {
			if err := observations.Forget(observationKey(scope, source, loaded, server)); err != nil {
				appErr = observationError()
			}
		} else {
			providerCtx := ctx
			providerIn := in
			cancel := func() {}
			if selected == "" {
				// Batch refresh cannot let a hung provider or interactive OAuth
				// block all remaining providers. Targeted refresh can interact.
				providerCtx, cancel = context.WithTimeout(ctx, 2*time.Minute)
				providerIn = strings.NewReader("")
			}
			_, appErr = runMCP(providerCtx, opts, request{operation: listTools, server: server.Name}, authAdmin{}, false, source, providerIn, errOut)
			cancel()
		}
		outcome := skillRefreshOutcome{Server: server.Name, Status: "ok"}
		if appErr != nil {
			outcome.Status, outcome.Error = "failed", bodyFromAppError(appErr)
			if firstErr == nil {
				firstErr = appErr
			}
		} else {
			successes++
		}
		outcomes = append(outcomes, outcome)
	}
	if successes == 0 && firstErr != nil {
		firstErr.details = map[string]any{"providers": outcomes}
		return nil, firstErr
	}
	return map[string]any{"ok": true, "skill": map[string]any{"scope": scope, "operation": command, "partial": firstErr != nil, "providers": outcomes}}, nil
}
