package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Kaylebor/wirecmd/internal/discovery"
	"github.com/Kaylebor/wirecmd/internal/observations"
)

// Notifications arrive on the SDK connection goroutine, which must never wait
// for a Wirecmd operation. A separate bounded worker coalesces them and only
// lists a retained stdio session with already-authorized matching observations.
func (d *daemon) watchCatalogNotifications() {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-ticker.C:
			d.scheduleCatalogNotifications()
		}
	}
}

func (d *daemon) scheduleCatalogNotifications() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closing {
		return
	}
	for key, entry := range d.pools {
		instance := entry.instance
		if instance == nil || entry.broken || entry.retiring || instance.catalogDirty == nil || !instance.catalogDirty.Swap(false) {
			continue
		}
		instance.active++
		d.wg.Add(1)
		go func() { defer d.wg.Done(); defer d.release(instance); d.refreshNotifiedCatalog(key, entry, instance) }()
	}
}

func (d *daemon) refreshNotifiedCatalog(key string, entry *poolEntry, instance *retainedInstance) {
	if !instance.mu.TryLock() {
		instance.catalogDirty.Store(true)
		return
	}
	defer instance.mu.Unlock()
	if instance.closed || instance.broken || d.ctx.Err() != nil {
		return
	}
	d.mu.Lock()
	if d.pools[key] != entry || entry.retiring || d.closing {
		d.mu.Unlock()
		return
	}
	consumers := make([]poolConsumer, 0, len(entry.consumers))
	for _, consumer := range entry.consumers {
		consumers = append(consumers, consumer)
	}
	d.mu.Unlock()
	type capture struct {
		ticket   *observations.Ticket
		evidence observations.Evidence
	}
	var captures []capture
	seen := map[string]bool{}
	for _, consumer := range consumers {
		request := consumer.admission.invocation
		if !matchingDaemonNamespace(request) {
			continue
		}
		source := configContext{CWD: request.CWD, Configs: request.Configs, Discovered: request.Discovered, TrustedBoundary: request.TrustedBoundary, WorkspaceConfig: request.WorkspaceConfig, WorkspaceDirectory: request.WorkspaceDirectory}
		if source.Discovered {
			fresh, appErr := resolveConfigContext(source.CWD, nil)
			if appErr != nil || fresh.TrustedBoundary != source.TrustedBoundary || !slices.Equal(fresh.Configs, source.Configs) {
				continue
			}
			source = fresh
		}
		scopes := observationScopes(source, "")
		if !source.Discovered && len(source.Configs) == 1 {
			home, e1 := skillBase("global")
			global, e2 := discovery.GlobalConfigPath()
			if e1 == nil && e2 == nil && source.CWD == home && source.Configs[0] == canonicalPath(global) {
				scopes = []string{"global"}
			}
		}
		if len(scopes) == 0 {
			continue
		}
		loaded, appErr := loadSkillConfiguration(source)
		if appErr != nil || daemonConfigurationFingerprint(loaded) != consumer.admission.snapshot.fingerprint {
			continue
		}
		// The pool key contains the selected provider name. Its materialized
		// execution is compared with the current configuration before capture.
		server, ok := findServer(loaded.Config, entryProviderName(key))
		if !ok {
			continue
		}
		invocation := invocationContext{configContext: source, ProjectRoot: daemonExpectedProjectRoot(request, consumer.admission.snapshot), GlobalRoot: request.GlobalRoot}
		runtime, appErr := serverRuntimeContext(server, invocation)
		if appErr != nil {
			continue
		}
		materialized, appErr := materializeServer(server, invocation)
		if appErr != nil {
			continue
		}
		evidence := observations.Evidence{Execution: serverExecutionFingerprint(materialized, nil, runtime.Root, loaded.Config.Secrets), DaemonEpoch: d.observationEpoch, DaemonAuth: instance.observationAuth}
		for _, scope := range scopes {
			observation := observationKey(scope, source, loaded, server)
			if seen[string(observation)] {
				continue
			}
			seen[string(observation)] = true
			ticket, pending, err := observations.BeginMatching(observation, evidence)
			if pending {
				instance.catalogDirty.Store(true)
			}
			if err != nil {
				fmt.Fprintln(d.stderr, "wirecmd warning: could not begin notified tool inventory capture")
				continue
			}
			if ticket != nil {
				captures = append(captures, capture{ticket, evidence})
			}
		}
	}
	if len(captures) == 0 {
		return
	}
	d.mu.Lock()
	current := d.pools[key] == entry && !entry.retiring && !d.closing
	d.mu.Unlock()
	if !current {
		for _, c := range captures {
			_ = c.ticket.Fail("instance_retired", c.evidence)
		}
		return
	}
	ctx, cancel := context.WithTimeout(d.ctx, 5*time.Second)
	defer cancel()
	catalog, appErr := sessionToolCatalog(ctx, instance.session, instance.redactor)
	if appErr != nil {
		d.noteSDKOperation(instance, appErr)
	}
	for _, c := range captures {
		var err error
		if appErr != nil {
			err = c.ticket.Fail(appErr.code, c.evidence)
		} else {
			err = c.ticket.Success(observedCatalog(catalog), c.evidence)
		}
		if err != nil && err != observations.ErrSuperseded {
			fmt.Fprintln(d.stderr, "wirecmd warning: could not persist notified tool inventory")
		}
	}
}

func entryProviderName(key string) string {
	// MCP/LSP pool identity begins with family, then alias.
	_, name, _ := strings.Cut(key, "\x00")
	name, _, _ = strings.Cut(name, "\x00")
	return name
}
