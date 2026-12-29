package cli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type daemonAdmissionKey struct{}

// A context record belongs to an admitted invocation context even before any
// provider is acquired. Its identity changes on revocation or source adoption.
type daemonConfigContext struct {
	source     string
	invocation daemonRequest
}

type daemonAdmission struct {
	source, context string
	snapshot        *daemonConfig
	record          *daemonConfigContext
	invocation      daemonRequest // context metadata only, never request inputs or credentials
}

type poolConsumer struct {
	admission daemonAdmission
	execution string
}

func daemonContextID(request daemonRequest) string {
	if request.Discovered {
		root := request.GlobalRoot
		if root == "" {
			root = globalWirecmdRoot()
		}
		return fingerprint([]any{"discovered", request.CWD, root, request.StateRoot})
	}
	return fingerprint([]any{"explicit", request.CWD, request.Configs, request.GlobalRoot, request.StateRoot})
}

func invocationMetadata(request daemonRequest) daemonRequest {
	return daemonRequest{CWD: request.CWD, GlobalRoot: request.GlobalRoot, StateRoot: request.StateRoot, ProjectRoot: request.ProjectRoot, Configs: append([]string(nil), request.Configs...), Discovered: request.Discovered, TrustedBoundary: request.TrustedBoundary, WorkspaceConfig: request.WorkspaceConfig, WorkspaceDirectory: request.WorkspaceDirectory}
}

func (d *daemon) admissionCurrentLocked(ctx context.Context) bool {
	a, ok := ctx.Value(daemonAdmissionKey{}).(daemonAdmission)
	return !ok || (d.configs[a.source] == a.snapshot && d.configContexts[a.context] == a.record)
}

func (d *daemon) attachConsumerLocked(ctx context.Context, key string, entry *poolEntry) {
	a, ok := ctx.Value(daemonAdmissionKey{}).(daemonAdmission)
	if !ok {
		return
	}
	if entry.consumers == nil {
		entry.consumers = map[string]poolConsumer{}
	}
	entry.consumers[a.context] = poolConsumer{admission: a, execution: consumerExecution(key, a.snapshot, a.invocation)}
}

// A consumer is comparable without resolving secrets or running providers.
// Compare the materialized startup identity plus relevant configured age identities.
func consumerExecution(key string, snapshot *daemonConfig, request daemonRequest) string {
	parts := strings.Split(key, "\x00")
	if len(parts) != 8 {
		return ""
	}
	context := invocationContext{configContext: configContext{CWD: request.CWD}, ProjectRoot: daemonExpectedProjectRoot(request, snapshot), GlobalRoot: request.GlobalRoot}
	switch parts[0] {
	case "mcp":
		server, ok := findServer(snapshot.config, parts[1])
		if !ok {
			return ""
		}
		runtime, err := serverRuntimeContext(server, context)
		if err != nil {
			return ""
		}
		server, err = materializeServer(server, context)
		if err != nil {
			return ""
		}
		return fingerprint([]any{runtime.Owner, serverExecutionFingerprint(server, nil, runtime.Root, snapshot.config.Secrets)})
	case "lsp":
		for _, definition := range snapshot.config.LSPs {
			if definition.Name != parts[1] {
				continue
			}
			runtime, err := lspRuntimeContext(definition, context)
			if err != nil {
				return ""
			}
			definition, err = materializeLSP(definition, context)
			if err != nil {
				return ""
			}
			age := any(nil)
			if len(selectedAgeReferences(lspSecretValues([]lspMatch{{Definition: definition}}))) != 0 {
				age = semanticSecrets(snapshot.config.Secrets)
			}
			return fingerprint([]any{runtime.Owner, lspExecutionFingerprint(definition, nil, runtime.Root), age})
		}
	}
	return ""
}

// adoptDaemonConfig serializes reads and adoption. Explicit reload remains a
// generation boundary and may supersede a read. No credentials enter this state.
func (d *daemon) adoptDaemonConfig(ctx context.Context, request daemonRequest, generation uint64) (*daemonConfig, context.Context, *appError) {
	d.configLoadMu.Lock()
	defer d.configLoadMu.Unlock()
	source := configContext{CWD: request.CWD, Configs: request.Configs, Discovered: request.Discovered, TrustedBoundary: request.TrustedBoundary, WorkspaceConfig: request.WorkspaceConfig, WorkspaceDirectory: request.WorkspaceDirectory}
	if request.Discovered && matchingDaemonNamespace(request) {
		current, appErr := resolveConfigContext(request.CWD, nil)
		if appErr != nil {
			return nil, ctx, appErr
		}
		if !slices.Equal(current.Configs, request.Configs) || current.TrustedBoundary != request.TrustedBoundary || current.WorkspaceConfig != request.WorkspaceConfig || current.WorkspaceDirectory != request.WorkspaceDirectory {
			return nil, ctx, configurationError("config_mismatch", "discovered configuration or trust changed while preparing the request", "retry with the current configuration")
		}
		source = current
	}
	loaded, err := loadRegularContextConfig(source)
	if err != nil {
		return nil, ctx, configurationError("config_invalid", err.Error(), "correct the supplied KDL configuration")
	}
	fresh := &daemonConfig{config: loaded.Config, declaredRoot: loaded.DeclaredRoot, fingerprint: daemonConfigurationFingerprint(loaded)}
	if fresh.fingerprint != request.Fingerprint {
		return nil, ctx, configurationError("config_mismatch", "configuration changed while preparing the request", "retry with the current configuration")
	}
	key := daemonConfigKey(request.Configs, request.Discovered, generation)
	if request.Discovered {
		key += "\x00" + fingerprint([]string{request.GlobalRoot, request.StateRoot})
	}
	contextID := daemonContextID(request)
	d.mu.Lock()
	if d.closing || d.generation != generation {
		d.mu.Unlock()
		return nil, ctx, transportError("instance_retired", "daemon reload superseded configuration adoption", "retry the request")
	}
	old := d.configs[key]
	if old != nil && old.fingerprint == fresh.fingerprint {
		fresh = old
	}
	previous := d.configContexts[contextID]
	previousSource := ""
	invocation := invocationMetadata(request)
	if previous != nil {
		previousSource = previous.source
		if invocation.ProjectRoot == "" {
			invocation.ProjectRoot = previous.invocation.ProjectRoot
		}
	}
	record := previous
	if record == nil || previousSource != key || record.invocation.TrustedBoundary != invocation.TrustedBoundary || record.invocation.WorkspaceDirectory != invocation.WorkspaceDirectory || record.invocation.WorkspaceConfig != invocation.WorkspaceConfig || record.invocation.ProjectRoot != invocation.ProjectRoot {
		record = &daemonConfigContext{source: key, invocation: invocation}
	}
	d.configs[key] = fresh
	d.configContexts[contextID] = record
	if previousSource != key {
		d.pruneConfigLocked(previousSource)
	}
	toClose := d.reconcileConsumersLocked(key, contextID, previousSource, old != fresh, fresh, request)
	d.mu.Unlock()
	d.closeRetired(toClose)
	return fresh, context.WithValue(ctx, daemonAdmissionKey{}, daemonAdmission{source: key, context: contextID, snapshot: fresh, record: record, invocation: invocationMetadata(request)}), nil
}

func (d *daemon) reconcileConsumersLocked(key, contextID, previousSource string, sourceChanged bool, fresh *daemonConfig, request daemonRequest) []*retainedInstance {
	var toClose []*retainedInstance
	displaced := map[string]struct{}{}
	for poolKey, entry := range d.pools {
		changed := false
		for id, consumer := range entry.consumers {
			if id != contextID && (!sourceChanged || consumer.admission.source != key) {
				continue
			}
			previous := consumer.admission.invocation
			if id == contextID && !sourceChanged && previousSource == key && (request.ProjectRoot == "" || request.ProjectRoot == previous.ProjectRoot) && request.TrustedBoundary == previous.TrustedBoundary && request.WorkspaceDirectory == previous.WorkspaceDirectory {
				continue
			}
			invocation := previous
			if id == contextID {
				invocation = invocationMetadata(request)
				if request.ProjectRoot == "" {
					invocation.ProjectRoot = previous.ProjectRoot
				}
			}
			// If the root discovery policy changes and no newly computed root is
			// available for this caller, conservatively end workspace continuity.
			rootChanged := declaredProjectRoot(consumer.admission.snapshot.declaredRoot) != declaredProjectRoot(fresh.declaredRoot) || consumer.admission.snapshot.config.GitRoot.Enabled != fresh.config.GitRoot.Enabled || previous.TrustedBoundary != invocation.TrustedBoundary || previous.WorkspaceDirectory != invocation.WorkspaceDirectory
			if rootChanged && (id != contextID || request.ProjectRoot == "") && fresh.declaredRoot == nil {
				invocation.ProjectRoot = ""
			}
			actual := consumerExecution(poolKey, fresh, invocation)
			if actual == "" || actual != consumer.execution || (id == contextID && previousSource != "" && previousSource != key && hasConsumerAgeReferences(poolKey, fresh)) {
				delete(entry.consumers, id)
				changed = true
				continue
			}
			consumer.admission.snapshot = fresh
			consumer.admission.record = d.configContexts[id]
			consumer.admission.source = key
			consumer.admission.invocation = invocation
			entry.consumers[id] = consumer
		}
		if changed && len(entry.consumers) == 0 {
			d.retirePoolKeyLocked(poolKey, displaced, &toClose)
		}
	}
	return toClose
}

func hasConsumerAgeReferences(key string, snapshot *daemonConfig) bool {
	parts := strings.Split(key, "\x00")
	if len(parts) != 8 {
		return false
	}
	if parts[0] == "mcp" {
		server, ok := findServer(snapshot.config, parts[1])
		return ok && len(selectedAgeReferences(serverSecretValues(server))) != 0
	}
	for _, definition := range snapshot.config.LSPs {
		if definition.Name == parts[1] {
			return len(selectedAgeReferences(lspSecretValues([]lspMatch{{Definition: definition}}))) != 0
		}
	}
	return false
}

func (d *daemon) closeRetired(instances []*retainedInstance) {
	for _, instance := range instances {
		instance.mu.Lock()
		instance.close()
		instance.mu.Unlock()
		d.mu.Lock()
		delete(d.retiring, instance)
		d.mu.Unlock()
	}
}

// reconcileDiscoveredConfig adopts an offline snapshot for a registered
// discovery anchor. The locked loader verifies the caller's snapshot is still
// current before replacing it. This never acquires or launches a provider.
func (d *daemon) reconcileDiscoveredConfig(ctx context.Context, source configContext, loaded *loadedConfiguration) *appError {
	if !source.Discovered {
		return nil
	}
	if len(source.Configs) == 0 {
		d.revokeDiscoveredConfig(source.CWD)
		return nil
	}
	request := daemonRequest{CWD: source.CWD, Configs: source.Configs, Discovered: true, TrustedBoundary: source.TrustedBoundary, WorkspaceConfig: source.WorkspaceConfig, WorkspaceDirectory: source.WorkspaceDirectory, GlobalRoot: globalWirecmdRoot(), StateRoot: daemonStateRoot(), Fingerprint: daemonConfigurationFingerprint(loaded)}
	_, _, err := d.adoptDaemonConfig(ctx, request, d.currentGeneration())
	return err
}

// revokeDiscoveredConfig removes only the revoked discovery anchor's consumers.
// A shared instance stays live while another context still consumes it.
func (d *daemon) revokeDiscoveredConfig(base string) {
	d.revokeDaemonContext(daemonContextID(daemonRequest{CWD: base, Discovered: true, GlobalRoot: globalWirecmdRoot(), StateRoot: daemonStateRoot()}))
}

func (d *daemon) revokeDaemonContext(id string) {
	d.configLoadMu.Lock()
	defer d.configLoadMu.Unlock()
	d.mu.Lock()
	record := d.configContexts[id]
	delete(d.configContexts, id)
	if record != nil {
		d.pruneConfigLocked(record.source)
	}
	var toClose []*retainedInstance
	displaced := map[string]struct{}{}
	for key, entry := range d.pools {
		if _, ok := entry.consumers[id]; !ok {
			continue
		}
		delete(entry.consumers, id)
		if len(entry.consumers) == 0 {
			d.retirePoolKeyLocked(key, displaced, &toClose)
		}
	}
	d.mu.Unlock()
	d.closeRetired(toClose)
}

// pruneConfigLocked discards an old ordered-source snapshot once no current
// invocation context refers to it. Active calls retain their private pointer.
func (d *daemon) pruneConfigLocked(source string) {
	if source == "" {
		return
	}
	for _, record := range d.configContexts {
		if record.source == source {
			return
		}
	}
	delete(d.configs, source)
}

// reconcileGlobalConfig refreshes existing consumers of the daemon's global
// configuration. Each context gets its own fresh source discovery; no provider
// is started and no credential is resolved. Explicit contexts are included
// only when their ordered paths contain this exact global source.
func (d *daemon) reconcileGlobalConfig(ctx context.Context) *appError {
	root := globalWirecmdRoot()
	global := canonicalPath(filepath.Join(root, "config.kdl"))
	if root == "" {
		return nil
	}
	// Admissions may be in the middle of a trusted configuration read when
	// the trust file changes. Serialize the enumeration with those reads so
	// every previously admitted request is visible before revocation begins.
	d.configLoadMu.Lock()
	d.mu.Lock()
	contexts := map[string]daemonRequest{}
	for id, record := range d.configContexts {
		request := record.invocation
		if request.Discovered && matchingDaemonNamespace(request) || !request.Discovered && slices.Contains(request.Configs, global) {
			contexts[id] = request
		}
	}
	d.mu.Unlock()
	d.configLoadMu.Unlock()
	var first *appError
	for _, request := range contexts {
		if ctx.Err() != nil {
			break
		}
		source := configContext{CWD: request.CWD, Configs: request.Configs}
		if request.Discovered {
			fresh, appErr := resolveConfigContext(request.CWD, nil)
			if appErr != nil {
				if appErr.code == "workspace_untrusted" || appErr.code == "config_not_found" {
					d.revokeDiscoveredConfig(request.CWD)
					continue
				}
				if first == nil {
					first = appErr
				}
				continue
			}
			source = fresh
		}
		loaded, err := loadRegularContextConfig(source)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				d.revokeDaemonContext(daemonContextID(request))
				continue
			}
			if first == nil {
				first = configurationError("config_invalid", "cannot load daemon configuration for reconciliation", "correct the supplied KDL configuration")
			}
			continue
		}
		request.Configs = source.Configs
		request.TrustedBoundary = source.TrustedBoundary
		request.WorkspaceConfig = source.WorkspaceConfig
		request.WorkspaceDirectory = source.WorkspaceDirectory
		// Do not probe Git. Retain the old project root when its discovery inputs
		// agree; a changed declaration or boundary is handled by reconciliation.
		request.ProjectRoot = ""
		request.Fingerprint = daemonConfigurationFingerprint(loaded)
		if _, _, appErr := d.adoptDaemonConfig(ctx, request, d.currentGeneration()); appErr != nil && first == nil {
			first = appErr
		}
	}
	return first
}

// The composed root alone cannot distinguish a declaration inherited from the
// global layer from the nearest workspace's own root. That distinction changes
// invocation resolution even when the effective KDL root text is identical.
func daemonConfigurationFingerprint(loaded *loadedConfiguration) string {
	return fingerprint([]any{configFingerprint(loaded.Config), declaredProjectRoot(loaded.DeclaredRoot), loaded.DeclaredRoot != nil})
}

// State roots identify which trust registry and observation store the caller
// used. An alternate client state directory must not be evaluated against the
// daemon's own trust registry or background capture authorization.
func daemonStateRoot() string {
	if base := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(base) {
		return canonicalPath(filepath.Join(base, "wirecmd"))
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	return canonicalPath(filepath.Join(home, ".local", "state", "wirecmd"))
}

func matchingDaemonNamespace(request daemonRequest) bool {
	return request.GlobalRoot == globalWirecmdRoot() && request.StateRoot == daemonStateRoot()
}
