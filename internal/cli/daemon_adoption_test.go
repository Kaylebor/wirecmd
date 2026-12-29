package cli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDaemonAdoptionSharedConsumerKeepsUnchangedSession(t *testing.T) {
	t.Setenv("GO_WIRECMD_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	startTestDaemon(t)
	a, b := filepath.Join(t.TempDir(), "config.kdl"), filepath.Join(t.TempDir(), "config.kdl")
	for _, path := range []string{a, b} {
		writeSource(t, path, helperSource(""))
	}
	call := func(path string, args ...string) string {
		t.Helper()
		code, out, errOut := invoke(t, append([]string{"--config", path}, args...))
		if code != exitOK || errOut != "" {
			t.Fatalf("%d %s %s", code, out, errOut)
		}
		return out
	}
	call(a, "--json", `{"value":"shared"}`, "helper", "remember")
	if got := callValue(t, call(b, "helper", "recall")); got != "shared" {
		t.Fatal("identical execution was not shared")
	}
	writeSource(t, a, helperSource(`env MARKER="changed"`))
	if got := callValue(t, call(a, "helper", "recall")); got != "" {
		t.Fatal("changed execution reused previous session")
	}
	if got := callValue(t, call(b, "helper", "recall")); got != "shared" {
		t.Fatal("unrelated consumer was retired")
	}
	writeSource(t, b, helperSource(`env MARKER="changed"`))
	if got := callValue(t, call(b, "helper", "recall")); got != "" {
		t.Fatal("changed execution still holds old session")
	}
	code, out, errOut := invoke(t, []string{"daemon", "status"})
	if code != exitOK || errOut != "" {
		t.Fatalf("status %d %s %s", code, out, errOut)
	}
	if !strings.Contains(out, `"active_instances":1`) {
		t.Fatalf("obsolete shared instance not retired: %s", out)
	}
}

func TestDaemonAdoptionRejectsStaleRequest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.kdl")
	writeSource(t, path, helperSource(""))
	source := configContext{CWD: filepath.Dir(path), Configs: []string{path}}
	loaded, err := loadContextConfig(source)
	if err != nil {
		t.Fatal(err)
	}
	request := daemonRequestFromConfig(request{operation: listServers}, loaded, source)
	d := &daemon{configs: map[string]*daemonConfig{}, configContexts: map[string]*daemonConfigContext{}, pools: map[string]*poolEntry{}}
	writeSource(t, path, helperSource(`env MARKER="changed"`))
	if _, _, appErr := d.adoptDaemonConfig(context.Background(), request, 0); appErr == nil || appErr.code != "config_mismatch" {
		t.Fatalf("accepted stale request: %#v", appErr)
	}
	if len(d.configs) != 0 {
		t.Fatal("stale request changed config cache")
	}
}

func TestDaemonDiscoveryChainAdoptionAndRevocation(t *testing.T) {
	t.Setenv("GO_WIRECMD_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	discoveryEnvironment(t)
	workspace := t.TempDir()
	child := filepath.Join(workspace, "child")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(child)
	fixture := helperConfig(t, "", "")
	copyConfig(t, fixture, filepath.Join(workspace, ".wirecmd", "config.kdl"))
	if code, out, _ := invoke(t, []string{"config", "trust", workspace}); code != exitOK {
		t.Fatal(out)
	}
	d := startTestDaemon(t)
	if code, out, errOut := invoke(t, []string{"--json", `{"value":"before"}`, "helper", "remember"}); code != exitOK || errOut != "" {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	configFile := filepath.Join(child, ".wirecmd", "config.kdl")
	copyConfig(t, fixture, configFile)
	writeSource(t, configFile, helperSource(`env MARKER="nested"`))
	if code, out, errOut := invoke(t, []string{"helper", "recall"}); code != exitOK || errOut != "" || callValue(t, out) != "" {
		t.Fatalf("nested adoption %d %s %s", code, out, errOut)
	}
	d.mu.Lock()
	active := len(d.pools)
	contexts := len(d.configs)
	d.mu.Unlock()
	if active != 1 || contexts != 1 {
		t.Fatalf("obsolete source context retained: pools %d contexts %d", active, contexts)
	}
	source, appErr := resolveConfigContext(child, nil)
	if appErr != nil {
		t.Fatal(appErr)
	}
	loaded, err := loadContextConfig(source)
	if err != nil {
		t.Fatal(err)
	}
	stale := daemonRequestFromConfig(request{operation: listServers}, loaded, source)
	if code, out, _ := invoke(t, []string{"config", "untrust", workspace}); code != exitOK {
		t.Fatal(out)
	}
	d.revokeDiscoveredConfig(source.CWD)
	if _, _, appErr = d.adoptDaemonConfig(context.Background(), stale, d.currentGeneration()); appErr == nil || appErr.code != "workspace_untrusted" {
		t.Fatalf("revoked stale request accepted: %#v", appErr)
	}
	d.mu.Lock()
	active = len(d.pools)
	d.mu.Unlock()
	if active != 0 {
		t.Fatal("revoked pool retained")
	}
}

func TestDaemonOfflineGlobalAdoptionOnlyRetiresAffectedConsumers(t *testing.T) {
	t.Setenv("GO_WIRECMD_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	configHome, _ := discoveryEnvironment(t)
	t.Chdir(t.TempDir())
	path := filepath.Join(configHome, "wirecmd", "config.kdl")
	fixture := helperConfig(t, "", "")
	copyConfig(t, fixture, path)
	d := startTestDaemon(t)
	if code, out, errOut := invoke(t, []string{"--json", `{"value":"old"}`, "helper", "remember"}); code != exitOK || errOut != "" {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	unrelated := filepath.Join(t.TempDir(), "config.kdl")
	writeSource(t, unrelated, helperSource(`env MARKER="isolated"`))
	if code, out, errOut := invoke(t, []string{"--config", unrelated, "--json", `{"value":"keep"}`, "helper", "remember"}); code != exitOK || errOut != "" {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	writeSource(t, path, helperSource(`env MARKER="new"`))
	if appErr := d.reconcileGlobalConfig(context.Background()); appErr != nil {
		t.Fatalf("reconcile: %#v", appErr)
	}
	d.mu.Lock()
	active := len(d.pools)
	d.mu.Unlock()
	if active != 1 {
		t.Fatalf("offline reconcile launched or retained obsolete process: %d", active)
	}
	if code, out, _ := invoke(t, []string{"--config", unrelated, "helper", "recall"}); code != exitOK || callValue(t, out) != "keep" {
		t.Fatal("unrelated retained state lost")
	}
	if code, out, _ := invoke(t, []string{"helper", "recall"}); code != exitOK || callValue(t, out) != "" {
		t.Fatal("updated provider reused old session")
	}
}

func TestDaemonAdoptionRejectsReplacedFIFOWithoutBlockingOtherContexts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.kdl")
	writeSource(t, path, helperSource(""))
	source := configContext{CWD: filepath.Dir(path), Configs: []string{path}}
	loaded, err := loadContextConfig(source)
	if err != nil {
		t.Fatal(err)
	}
	stale := daemonRequestFromConfig(request{operation: listServers}, loaded, source)
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	d := &daemon{configs: map[string]*daemonConfig{}, configContexts: map[string]*daemonConfigContext{}, pools: map[string]*poolEntry{}}
	rejected := make(chan *appError, 1)
	go func() { _, _, appErr := d.adoptDaemonConfig(context.Background(), stale, 0); rejected <- appErr }()
	select {
	case appErr := <-rejected:
		if appErr == nil || appErr.code != "config_invalid" {
			t.Fatalf("FIFO was accepted: %#v", appErr)
		}
	case <-time.After(time.Second):
		t.Fatal("configuration adoption blocked on FIFO")
	}
	other := filepath.Join(t.TempDir(), "config.kdl")
	writeSource(t, other, helperSource(""))
	otherSource := configContext{CWD: filepath.Dir(other), Configs: []string{other}}
	otherLoaded, err := loadContextConfig(otherSource)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, appErr := d.adoptDaemonConfig(context.Background(), daemonRequestFromConfig(request{operation: listServers}, otherLoaded, otherSource), 0); appErr != nil {
		t.Fatalf("subsequent config rejected: %#v", appErr)
	}
}

func TestDaemonAdoptionNearestRootDeclarationChangesWithSameComposedRoot(t *testing.T) {
	t.Setenv("GO_WIRECMD_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	configHome, _ := discoveryEnvironment(t)
	workspace := t.TempDir()
	t.Chdir(workspace)
	declared := canonicalPath(t.TempDir())
	global := filepath.Join(configHome, "wirecmd", "config.kdl")
	if err := os.MkdirAll(filepath.Dir(global), 0700); err != nil {
		t.Fatal(err)
	}
	writeSource(t, global, helperSourceWithRoot(declared))
	workspaceConfig := filepath.Join(workspace, ".wirecmd", "config.kdl")
	if err := os.MkdirAll(filepath.Dir(workspaceConfig), 0700); err != nil {
		t.Fatal(err)
	}
	writeSource(t, workspaceConfig, "wirecmd { root "+strconv.Quote(declared)+"; git-root #false; }")
	if code, out, _ := invoke(t, []string{"config", "trust", workspace}); code != exitOK {
		t.Fatal(out)
	}
	d := startTestDaemon(t)
	source, appErr := resolveConfigContext(workspace, nil)
	if appErr != nil {
		t.Fatal(appErr)
	}
	before, err := loadContextConfig(source)
	if err != nil {
		t.Fatal(err)
	}
	stale := daemonRequestFromConfig(request{operation: listServers}, before, source)
	if code, out, errOut := invoke(t, []string{"helper", "working_directory"}); code != exitOK || errOut != "" || canonicalPath(callCWD(t, out)) != declared {
		t.Fatalf("before %d %s %s", code, out, errOut)
	}
	writeSource(t, workspaceConfig, "wirecmd { git-root #false; }")
	after, err := loadContextConfig(source)
	if err != nil {
		t.Fatal(err)
	}
	if configFingerprint(before.Config) != configFingerprint(after.Config) || daemonConfigurationFingerprint(before) == daemonConfigurationFingerprint(after) {
		t.Fatal("fixture did not distinguish declaration identity")
	}
	if _, _, appErr := d.adoptDaemonConfig(context.Background(), stale, d.currentGeneration()); appErr == nil || appErr.code != "config_mismatch" {
		t.Fatalf("stale nearest root accepted: %#v", appErr)
	}
	if code, out, errOut := invoke(t, []string{"helper", "working_directory"}); code != exitOK || errOut != "" || canonicalPath(callCWD(t, out)) != canonicalPath(workspace) {
		t.Fatalf("after %d %s %s", code, out, errOut)
	}
}

func TestDaemonDiscoveryKeepsAlternateTrustNamespaceSeparate(t *testing.T) {
	discoveryEnvironment(t)
	workspace := t.TempDir()
	configPath := filepath.Join(workspace, ".wirecmd", "config.kdl")
	if err := os.MkdirAll(filepath.Dir(configPath), 0700); err != nil {
		t.Fatal(err)
	}
	writeSource(t, configPath, helperSource(""))
	if code, out, _ := invoke(t, []string{"config", "trust", workspace}); code != exitOK {
		t.Fatal(out)
	}
	source, appErr := resolveConfigContext(workspace, nil)
	if appErr != nil {
		t.Fatal(appErr)
	}
	loaded, err := loadContextConfig(source)
	if err != nil {
		t.Fatal(err)
	}
	alternate := daemonRequestFromConfig(request{operation: listServers}, loaded, source)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	d := &daemon{configs: map[string]*daemonConfig{}, configContexts: map[string]*daemonConfigContext{}, pools: map[string]*poolEntry{}}
	if matchingDaemonNamespace(alternate) {
		t.Fatal("different state namespace was treated as matching")
	}
	if _, _, appErr = d.adoptDaemonConfig(context.Background(), alternate, 0); appErr != nil {
		t.Fatalf("alternate caller trust rejected: %#v", appErr)
	}
	current := alternate
	current.StateRoot = daemonStateRoot()
	if daemonContextID(alternate) == daemonContextID(current) {
		t.Fatal("state namespaces collapsed")
	}
	if _, _, appErr = d.adoptDaemonConfig(context.Background(), current, 0); appErr == nil || appErr.code != "workspace_untrusted" {
		t.Fatalf("local untrusted request accepted: %#v", appErr)
	}
}

func TestDaemonTrustReconciliationRevokesAdmissionBeforeProviderAcquisition(t *testing.T) {
	discoveryEnvironment(t)
	workspace := t.TempDir()
	configPath := filepath.Join(workspace, ".wirecmd", "config.kdl")
	if err := os.MkdirAll(filepath.Dir(configPath), 0700); err != nil {
		t.Fatal(err)
	}
	writeSource(t, configPath, helperSource(""))
	if code, out, _ := invoke(t, []string{"config", "trust", workspace}); code != exitOK {
		t.Fatal(out)
	}
	source, appErr := resolveConfigContext(workspace, nil)
	if appErr != nil {
		t.Fatal(appErr)
	}
	loaded, err := loadContextConfig(source)
	if err != nil {
		t.Fatal(err)
	}
	request := daemonRequestFromConfig(request{operation: listTools, server: "helper"}, loaded, source)
	request.ProjectRoot = canonicalPath(workspace)
	d := &daemon{configs: map[string]*daemonConfig{}, configContexts: map[string]*daemonConfigContext{}, pools: map[string]*poolEntry{}}
	_, admitted, appErr := d.adoptDaemonConfig(context.Background(), request, 0)
	if appErr != nil {
		t.Fatal(appErr)
	}
	// The request may now be blocked resolving a selected secret. There is no
	// retained provider and the context still has to participate in revocation.
	if len(d.pools) != 0 || !d.admissionCurrentLocked(admitted) {
		t.Fatal("fixture did not establish a pre-acquisition admission")
	}
	if code, out, _ := invoke(t, []string{"config", "untrust", workspace}); code != exitOK {
		t.Fatal(out)
	}
	if appErr = d.reconcileGlobalConfig(context.Background()); appErr != nil {
		t.Fatal(appErr)
	}
	if d.admissionCurrentLocked(admitted) || len(d.configContexts) != 0 {
		t.Fatal("pre-acquisition admission survived trust revocation")
	}
	server, _ := findServer(loaded.Config, "helper")
	if _, appErr = d.acquire(admitted, server, request.ProjectRoot, nil, request.ProjectRoot, resolvedSecretSet{}, 0, false, nil); appErr == nil || appErr.code != "instance_retired" {
		t.Fatalf("revoked request could acquire provider: %#v", appErr)
	}
	// Re-trusting creates a new context admission, even when the static config
	// is unchanged. An older request cannot regain its previous authority.
	if code, out, _ := invoke(t, []string{"config", "trust", workspace}); code != exitOK {
		t.Fatal(out)
	}
	_, fresh, appErr := d.adoptDaemonConfig(context.Background(), request, 0)
	if appErr != nil {
		t.Fatal(appErr)
	}
	if d.admissionCurrentLocked(admitted) || !d.admissionCurrentLocked(fresh) {
		t.Fatal("re-trusting resurrected a revoked admission")
	}
}
