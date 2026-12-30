package config

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestParseAndComposeOneSource(t *testing.T) {
	sourceText, err := os.ReadFile(filepath.Join("testdata", "valid.kdl"))
	if err != nil {
		t.Fatal(err)
	}

	source, err := ParseString("testdata/valid.kdl", string(sourceText))
	if err != nil {
		t.Fatalf("ParseString() error = %v", err)
	}
	config, err := Compose(source)
	if err != nil {
		t.Fatalf("Compose() error = %v", err)
	}
	if config.Root == nil || config.Root.Path != "/workspace" || config.Root.Provenance != (Provenance{File: "testdata/valid.kdl", Path: "wirecmd.root"}) {
		t.Fatalf("root = %#v", config.Root)
	}
	if len(config.Servers) != 1 {
		t.Fatalf("server count = %d, want 1", len(config.Servers))
	}

	server := config.Servers[0]
	if server.Name != "memory" || server.Scope != ScopeWorkspace {
		t.Fatalf("server = %#v", server)
	}
	if server.ScopeProvenance != (Provenance{File: "testdata/valid.kdl", Path: `wirecmd.mcp["memory"].scope`}) {
		t.Fatalf("scope provenance = %#v", server.ScopeProvenance)
	}
	if server.Stdio.Command.Text != "go" || server.Stdio.CommandProvenance != (Provenance{File: "testdata/valid.kdl", Path: `wirecmd.mcp["memory"].stdio`}) {
		t.Fatalf("command = %#v", server.Stdio)
	}
	if got, want := valueTexts(server.Stdio.Args), []string{"run", "./cmd/memory"}; !sameStrings(got, want) {
		t.Fatalf("arguments = %#v, want %#v", got, want)
	}
	if got, want := envNames(server.Stdio.Env), []string{"PLAIN", "TOKEN"}; !sameStrings(got, want) {
		t.Fatalf("environment order = %#v, want %#v", got, want)
	}
	if plain := server.Stdio.Env[0].Value; plain.Kind != ValueLiteral || plain.Text != "literal" || plain.IsSecret() {
		t.Fatalf("plain value = %#v", plain)
	}
	secret := server.Stdio.Env[1].Value
	if secret.Kind != ValueSecretReference || secret.Text != "env://MEMORY_TOKEN" || !secret.IsSecret() {
		t.Fatalf("secret value = %#v", secret)
	}
	if secret.Provenance != (Provenance{File: "testdata/valid.kdl", Path: `wirecmd.mcp["memory"].stdio.env["TOKEN"]`}) {
		t.Fatalf("secret provenance = %#v", secret.Provenance)
	}
}

func TestComposeAcceptsGlobalScopeForMCPAndLSP(t *testing.T) {
	source, err := ParseString("global.kdl", `wirecmd {
		mcp "shared" { scope "global"; http "https://example.test/mcp" }
		lsp "shared" { scope "global"; selector language-id="go"; stdio "gopls" }
	}`)
	if err != nil {
		t.Fatal(err)
	}
	effective, err := Compose(source)
	if err != nil {
		t.Fatal(err)
	}
	if effective.Servers[0].Scope != ScopeGlobal || effective.LSPs[0].Scope != ScopeGlobal {
		t.Fatalf("global scopes were not preserved: MCP=%q LSP=%q", effective.Servers[0].Scope, effective.LSPs[0].Scope)
	}
}

func TestParseAllowsPartialSources(t *testing.T) {
	tests := []struct {
		name   string
		source string
	}{
		{name: "root only", source: `wirecmd { root "/workspace" }`},
		{name: "server only", source: `wirecmd { mcp "memory" }`},
		{name: "scope only", source: `wirecmd { mcp "memory" { scope "workspace"; } }`},
		{name: "stdio only", source: `wirecmd { mcp "memory" { stdio { env FLAG="" } } }`},
		{name: "http only", source: `wirecmd { mcp "remote" { http } }`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ParseString("partial.kdl", test.source); err != nil {
				t.Fatalf("ParseString() error = %v", err)
			}
		})
	}
}

func TestComposeMergesPartialSourcesAndRetainsProvenance(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd {
        root "/base"
        mcp "memory" {
            scope "workspace"
            stdio "go" {
                arg "run"
                arg "./memory"
                env BASE="base"
                env SHARED="base"
            }
        }
		mcp "keep" { scope "workspace"; stdio "keep" }
    }`)
	if err != nil {
		t.Fatal(err)
	}
	local, err := ParseString("local.kdl", `wirecmd {
        root "/local"
        mcp "memory" {
            stdio "memory-local" {
                arg "serve"
                env SHARED="local"
                env EMPTY=""
            }
        }
		mcp "added" { scope "workspace"; stdio "added" { env FIRST="one" } }
    }`)
	if err != nil {
		t.Fatal(err)
	}

	config, err := Compose(base, local)
	if err != nil {
		t.Fatalf("Compose() error = %v", err)
	}
	if config.Root == nil || config.Root.Path != "/local" || config.Root.File != "local.kdl" {
		t.Fatalf("root = %#v", config.Root)
	}
	if got, want := serverNames(config.Servers), []string{"memory", "keep", "added"}; !sameStrings(got, want) {
		t.Fatalf("server order = %#v, want %#v", got, want)
	}

	memory := config.Servers[0]
	if memory.Scope != ScopeWorkspace || memory.ScopeProvenance.File != "base.kdl" {
		t.Fatalf("scope = %#v", memory)
	}
	if memory.Stdio.Command.Text != "memory-local" || memory.Stdio.CommandProvenance.File != "local.kdl" {
		t.Fatalf("command = %#v", memory.Stdio)
	}
	if got, want := valueTexts(memory.Stdio.Args), []string{"serve"}; !sameStrings(got, want) {
		t.Fatalf("arguments = %#v, want %#v", got, want)
	}
	if memory.Stdio.Args[0].File != "local.kdl" || memory.Stdio.Args[0].Path != `wirecmd.mcp["memory"].stdio.arg[0]` {
		t.Fatalf("argument provenance = %#v", memory.Stdio.Args[0].Provenance)
	}
	if got, want := envNames(memory.Stdio.Env), []string{"BASE", "SHARED", "EMPTY"}; !sameStrings(got, want) {
		t.Fatalf("environment order = %#v, want %#v", got, want)
	}
	if memory.Stdio.Env[0].Value.File != "base.kdl" || memory.Stdio.Env[1].Value.File != "local.kdl" || memory.Stdio.Env[2].Value.Text != "" {
		t.Fatalf("environment values = %#v", memory.Stdio.Env)
	}
}

func TestComposeGitRootDefaultsAndUsesStrongestValue(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd {
        git-root #false
        mcp "memory" { stdio "memory" }
    }`)
	if err != nil {
		t.Fatal(err)
	}
	local, err := ParseString("local.kdl", `wirecmd { git-root #true }`)
	if err != nil {
		t.Fatal(err)
	}

	defaultSource, err := ParseString("default.kdl", `wirecmd { mcp "memory" { stdio "memory" } }`)
	if err != nil {
		t.Fatal(err)
	}
	defaulted, err := Compose(defaultSource)
	if err != nil {
		t.Fatal(err)
	}
	if !defaulted.GitRoot.Enabled || defaulted.GitRoot.Provenance != (Provenance{}) {
		t.Fatalf("default git root = %#v", defaulted.GitRoot)
	}
	disabled, err := Compose(base)
	if err != nil {
		t.Fatal(err)
	}
	if disabled.GitRoot.Enabled || disabled.GitRoot.Provenance != (Provenance{File: "base.kdl", Path: "wirecmd.git-root"}) {
		t.Fatalf("disabled git root = %#v", disabled.GitRoot)
	}

	config, err := Compose(base, local)
	if err != nil {
		t.Fatal(err)
	}
	if !config.GitRoot.Enabled || config.GitRoot.Provenance != (Provenance{File: "local.kdl", Path: "wirecmd.git-root"}) {
		t.Fatalf("effective git root = %#v", config.GitRoot)
	}
}

func TestParseGitRootRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{name: "text", source: `wirecmd { git-root "true" }`, want: "expected a boolean value"},
		{name: "annotation", source: `wirecmd { git-root (flag)#true }`, want: "value annotation"},
		{name: "duplicate", source: `wirecmd { git-root #true; git-root #false }`, want: "duplicate git-root"},
		{name: "children", source: `wirecmd { git-root #true { child } }`, want: "expected one boolean"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ParseString("test.kdl", test.source); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ParseString() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestComposeUsesSameOrderForExplicitAndDiscoverySources(t *testing.T) {
	global, err := ParseString("global.kdl", `wirecmd { mcp "memory" { scope "workspace"; stdio "global" } }`)
	if err != nil {
		t.Fatal(err)
	}
	project, err := ParseString("project.kdl", `wirecmd { mcp "memory" { stdio "project" } }`)
	if err != nil {
		t.Fatal(err)
	}

	explicit, err := Compose(global, project)
	if err != nil {
		t.Fatal(err)
	}
	discoveryShaped, err := Compose(global, project)
	if err != nil {
		t.Fatal(err)
	}
	if explicit.Servers[0].Stdio.Command != discoveryShaped.Servers[0].Stdio.Command || explicit.Servers[0].Stdio.CommandProvenance != discoveryShaped.Servers[0].Stdio.CommandProvenance {
		t.Fatalf("composition differs: explicit=%#v discovery=%#v", explicit, discoveryShaped)
	}
}

func TestComposeValidatesOnlyEffectiveConfiguration(t *testing.T) {
	rootOnly, err := ParseString("root.kdl", `wirecmd { root "/workspace" }`)
	if err != nil {
		t.Fatal(err)
	}
	serverOnly, err := ParseString("server.kdl", `wirecmd { mcp "memory" }`)
	if err != nil {
		t.Fatal(err)
	}
	stdioOnly, err := ParseString("stdio.kdl", `wirecmd { mcp "memory" { stdio "memory" } }`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compose(rootOnly, serverOnly, stdioOnly); err != nil {
		t.Fatalf("Compose() error = %v", err)
	}

	tests := []struct {
		name   string
		source string
		want   string
	}{
		{name: "no server", source: `wirecmd { root "/workspace" }`, want: "expected at least one server"},
		{name: "missing transport", source: `wirecmd { mcp "memory" { scope "workspace"; } }`, want: `mcp["memory"].stdio: stdio, http, or sse is required`},
		{name: "missing executable", source: `wirecmd { mcp "memory" { scope "workspace"; stdio { env FLAG="one" } } }`, want: `mcp["memory"].stdio: executable is required`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source, err := ParseString("partial.kdl", test.source)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Compose(source)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Compose() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestComposeDefaultsMCPScopeToWorkspace(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd { mcp "memory" { stdio "base" } }`)
	if err != nil {
		t.Fatal(err)
	}
	local, err := ParseString("local.kdl", `wirecmd { mcp "memory" { stdio "local" } }`)
	if err != nil {
		t.Fatal(err)
	}
	config, err := Compose(base, local)
	if err != nil {
		t.Fatalf("Compose() error = %v", err)
	}
	server := config.Servers[0]
	if server.Scope != ScopeWorkspace || server.ScopeProvenance != (Provenance{File: "local.kdl", Path: `wirecmd.mcp["memory"]`}) {
		t.Fatalf("default scope = %#v", server)
	}
}

func TestComposeAllowsInvalidWeakerScalarsToBeOverridden(t *testing.T) {
	weaker, err := ParseString("weaker.kdl", `wirecmd {
        root ""
        mcp "memory" { scope "unsupported"; stdio "memory" }
    }`)
	if err != nil {
		t.Fatalf("ParseString(weaker) error = %v", err)
	}
	stronger, err := ParseString("stronger.kdl", `wirecmd {
        root "/workspace"
        mcp "memory" { scope "workspace" }
    }`)
	if err != nil {
		t.Fatalf("ParseString(stronger) error = %v", err)
	}
	if _, err := Compose(weaker, stronger); err != nil {
		t.Fatalf("Compose() error = %v", err)
	}

	_, err = Compose(weaker)
	if err == nil || !strings.Contains(err.Error(), `weaker.kdl: wirecmd.root: path must not be empty`) {
		t.Fatalf("Compose(weaker) error = %v", err)
	}
	invalidScope, err := ParseString("invalid-scope.kdl", `wirecmd { mcp "memory" { scope "unsupported"; stdio "memory" } }`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compose(invalidScope); err == nil || !strings.Contains(err.Error(), `invalid-scope.kdl: wirecmd.mcp["memory"].scope: unsupported scope "unsupported"`) {
		t.Fatalf("Compose(invalidScope) error = %v", err)
	}
}

func TestLoadEffectiveUsesOrderedPathsAndIdentifiesFailures(t *testing.T) {
	directory := t.TempDir()
	basePath := filepath.Join(directory, "base.kdl")
	localPath := filepath.Join(directory, "local.kdl")
	if err := os.WriteFile(basePath, []byte(`wirecmd { mcp "memory" { scope "workspace"; stdio "base" } }`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localPath, []byte(`wirecmd { mcp "memory" { stdio "local" } }`), 0o600); err != nil {
		t.Fatal(err)
	}

	config, err := LoadEffective([]string{basePath, localPath})
	if err != nil {
		t.Fatalf("LoadEffective() error = %v", err)
	}
	if got := config.Servers[0].Stdio.Command.Text; got != "local" {
		t.Fatalf("command = %q, want local", got)
	}
	if _, err := LoadEffective(nil); err == nil || !strings.Contains(err.Error(), "at least one config file") {
		t.Fatalf("LoadEffective(nil) error = %v", err)
	}
	missingPath := filepath.Join(directory, "missing.kdl")
	if _, err := LoadEffective([]string{basePath, missingPath}); err == nil || !strings.Contains(err.Error(), missingPath) {
		t.Fatalf("LoadEffective(missing) error = %v, want source path", err)
	}
	invalidPath := filepath.Join(directory, "invalid.kdl")
	if err := os.WriteFile(invalidPath, []byte(`wirecmd {`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadEffective([]string{basePath, invalidPath}); err == nil || !strings.Contains(err.Error(), invalidPath) {
		t.Fatalf("LoadEffective(invalid) error = %v, want source path", err)
	}
}

func TestDiscoveredWorkspaceLoadRejectsSymlinkWithoutChangingExplicitLoad(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.kdl")
	link := filepath.Join(dir, ".wirecmd", "config.kdl")
	source := `wirecmd { mcp "helper" { scope "workspace"; stdio "helper" } }`
	if err := os.WriteFile(target, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadEffectiveDiscovered([]string{link}); err == nil {
		t.Fatalf("LoadEffectiveDiscovered() error = %v", err)
	}
	if _, err := LoadEffective([]string{link}); err != nil {
		t.Fatalf("explicit LoadEffective() changed behavior: %v", err)
	}
}

func TestLoadDiscoveredReturnsSourceWithoutComposition(t *testing.T) {
	workspace := t.TempDir()
	path := filepath.Join(workspace, ".wirecmd", "config.kdl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`wirecmd { root "/configured-root"; git-root #false }`), 0o600); err != nil {
		t.Fatal(err)
	}

	source, err := LoadDiscovered(path)
	if err != nil {
		t.Fatal(err)
	}
	if source.Root == nil || source.Root.Path != "/configured-root" || source.Root.Provenance != (Provenance{File: path, Path: "wirecmd.root"}) {
		t.Fatalf("discovered root = %#v", source.Root)
	}
	if source.GitRoot == nil || source.GitRoot.Enabled || source.GitRoot.Provenance != (Provenance{File: path, Path: "wirecmd.git-root"}) {
		t.Fatalf("discovered git root = %#v", source.GitRoot)
	}
}

func TestDiscoveredWorkspaceLoadRejectsFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".wirecmd", "config.kdl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadEffectiveDiscovered([]string{path}); err == nil || !strings.Contains(err.Error(), "regular non-symlink") {
		t.Fatalf("LoadEffectiveDiscovered() error = %v", err)
	}
}

func TestDiscoveredWorkspaceLoadRejectsMetadataDirectoryReplacement(t *testing.T) {
	workspace := t.TempDir()
	directory := filepath.Join(workspace, ".wirecmd")
	path := filepath.Join(directory, "config.kdl")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`wirecmd { mcp "helper" { scope "workspace"; stdio "helper" } }`), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "config.kdl"), []byte(`wirecmd { mcp "outside" { scope "workspace"; stdio "outside" } }`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(directory); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, directory); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := LoadEffectiveDiscovered([]string{path}); err == nil {
		t.Fatal("LoadEffectiveDiscovered() accepted a replaced workspace metadata directory")
	}
}

func TestParseRejectsMalformedAndUnknownStructure(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{name: "unknown root child", source: `wirecmd { transport "http" }`, want: `unknown child node "transport"`},
		{name: "duplicate configured root", source: `wirecmd { root "/one"; root "/two" }`, want: "duplicate root"},
		{name: "unknown server child", source: `wirecmd { mcp "memory" { websocket "wss://example.test" } }`, want: `unknown child node "websocket"`},
		{name: "duplicate environment", source: `wirecmd { mcp "memory" { stdio "go" { env TOKEN="one"; env TOKEN="two" } } }`, want: "duplicate environment name"},
		{name: "invalid KDL 2", source: `wirecmd {`, want: "parse KDL 2:"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseString("test.kdl", test.source)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ParseString() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestComposeHTTPTransportAndProvenance(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd { mcp "remote" { scope "workspace"; http "https://example.test/mcp?tenant=base" } }`)
	if err != nil {
		t.Fatal(err)
	}
	partial, err := ParseString("partial.kdl", `wirecmd { mcp "remote" { http } }`)
	if err != nil {
		t.Fatal(err)
	}
	config, err := Compose(base, partial)
	if err != nil {
		t.Fatal(err)
	}
	remote := config.Servers[0]
	if remote.HTTP == nil || remote.HTTP.Endpoint.Text != "https://example.test/mcp?tenant=base" {
		t.Fatalf("HTTP = %#v", remote.HTTP)
	}
	if remote.HTTP.Provenance.File != "partial.kdl" || remote.HTTP.EndpointProvenance.File != "base.kdl" {
		t.Fatalf("HTTP provenance = %#v", remote.HTTP)
	}

	stdio, err := ParseString("stdio.kdl", `wirecmd { mcp "remote" { stdio "replacement" } }`)
	if err != nil {
		t.Fatal(err)
	}
	config, err = Compose(base, stdio)
	if err != nil {
		t.Fatal(err)
	}
	if config.Servers[0].HTTP != nil || config.Servers[0].Stdio.Command.Text != "replacement" {
		t.Fatalf("stdio replacement = %#v", config.Servers[0])
	}

	http, err := ParseString("http.kdl", `wirecmd { mcp "remote" { http "https://example.test/replacement" } }`)
	if err != nil {
		t.Fatal(err)
	}
	config, err = Compose(base, stdio, http)
	if err != nil {
		t.Fatal(err)
	}
	if config.Servers[0].HTTP == nil || config.Servers[0].HTTP.Endpoint.Text != "https://example.test/replacement" || config.Servers[0].Stdio.Provenance != (Provenance{}) {
		t.Fatalf("http replacement = %#v", config.Servers[0])
	}
}

func TestHTTPConfigurationValidation(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{name: "missing endpoint", source: `wirecmd { mcp "remote" { scope "workspace"; http } }`, want: "endpoint is required"},
		{name: "relative", source: `wirecmd { mcp "remote" { scope "workspace"; http "/mcp" } }`, want: "absolute http or https"},
		{name: "user info", source: `wirecmd { mcp "remote" { scope "workspace"; http "https://user:pass@example.test/mcp" } }`, want: "must not contain URL user information"},
		{name: "fragment", source: `wirecmd { mcp "remote" { scope "workspace"; http "https://example.test/mcp#section" } }`, want: "must not contain a fragment"},
		{name: "same source exclusive", source: `wirecmd { mcp "remote" { scope "workspace"; stdio "one"; http "https://example.test/mcp" } }`, want: "mutually exclusive"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source, err := ParseString("test.kdl", test.source)
			if err != nil {
				if !strings.Contains(err.Error(), test.want) {
					t.Fatalf("ParseString() error = %v, want %q", err, test.want)
				}
				return
			}
			_, err = Compose(source)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Compose() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestComposeHTTPFieldsRetainsOrderAndProvenance(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd {
        mcp "remote" {
            scope "workspace"
            http "https://example.test/mcp?base=1" {
                query tenant="base"
                query empty=""
                header X-API-Key=(secret)"env://API_KEY"
                header Authorization="Bearer base"
            }
        }
    }`)
	if err != nil {
		t.Fatal(err)
	}
	local, err := ParseString("local.kdl", `wirecmd {
        mcp "remote" {
            http {
                query tenant="local"
                query added="value"
                header x-api-key="local"
                header X-Trace="trace"
            }
        }
    }`)
	if err != nil {
		t.Fatal(err)
	}

	config, err := Compose(base, local)
	if err != nil {
		t.Fatalf("Compose() error = %v", err)
	}
	http := config.Servers[0].HTTP
	if http == nil {
		t.Fatal("HTTP configuration is nil")
	}
	if got, want := http.Endpoint.Text, "https://example.test/mcp?base=1"; got != want {
		t.Fatalf("endpoint = %q, want %q", got, want)
	}
	if got, want := httpFieldNames(http.Query), []string{"tenant", "empty", "added"}; !sameStrings(got, want) {
		t.Fatalf("query order = %#v, want %#v", got, want)
	}
	if got, want := httpFieldNames(http.Headers), []string{"x-api-key", "Authorization", "X-Trace"}; !sameStrings(got, want) {
		t.Fatalf("header order = %#v, want %#v", got, want)
	}
	if http.Query[0].Value.Text != "local" || http.Query[0].File != "local.kdl" || http.Query[0].Path != `wirecmd.mcp["remote"].http.query["tenant"]` {
		t.Fatalf("overridden query field = %#v", http.Query[0])
	}
	if http.Query[1].Value.Text != "" || http.Query[1].File != "base.kdl" {
		t.Fatalf("present-empty query field = %#v", http.Query[1])
	}
	if http.Headers[0].Value.Kind != ValueLiteral || http.Headers[0].Value.Text != "local" || http.Headers[0].File != "local.kdl" {
		t.Fatalf("case-insensitive header override = %#v", http.Headers[0])
	}
	if http.Headers[1].Value.Text != "Bearer base" || http.Headers[1].File != "base.kdl" {
		t.Fatalf("retained header = %#v", http.Headers[1])
	}
	if http.Headers[2].Value.Text != "trace" || http.Headers[2].File != "local.kdl" {
		t.Fatalf("added header = %#v", http.Headers[2])
	}

	secret := base.Servers[0].HTTP.Headers[0]
	if secret.Value.Kind != ValueSecretReference || secret.Value.Text != "env://API_KEY" || secret.Value.Provenance != secret.Provenance {
		t.Fatalf("secret header field/value provenance = %#v", secret)
	}
}

func TestComposeSSETransportRetainsHTTPFieldValuesAndProvenance(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd {
        mcp "events" {
            scope "workspace"
            sse "https://example.test/events?base=1" {
                query tenant="base"
                query token=(secret)"env://SSE_TOKEN"
                header X-API-Key=(secret)"env://SSE_API_KEY"
                header X-Kept="base"
            }
        }
    }`)
	if err != nil {
		t.Fatal(err)
	}
	local, err := ParseString("local.kdl", `wirecmd {
        mcp "events" {
            sse {
                query tenant="local"
                header x-api-key="local"
                header X-Trace="trace"
            }
        }
    }`)
	if err != nil {
		t.Fatal(err)
	}

	config, err := Compose(base, local)
	if err != nil {
		t.Fatal(err)
	}
	sse := config.Servers[0].HTTP
	if sse == nil || sse.Kind != HTTPTransportSSE {
		t.Fatalf("SSE = %#v", sse)
	}
	if sse.Endpoint.Text != "https://example.test/events?base=1" || sse.EndpointProvenance.File != "base.kdl" || sse.Provenance.File != "local.kdl" {
		t.Fatalf("SSE endpoint/provenance = %#v", sse)
	}
	if got, want := httpFieldNames(sse.Query), []string{"tenant", "token"}; !sameStrings(got, want) {
		t.Fatalf("query order = %#v, want %#v", got, want)
	}
	if sse.Query[0].Value.Text != "local" || sse.Query[0].File != "local.kdl" || sse.Query[0].Path != `wirecmd.mcp["events"].sse.query["tenant"]` {
		t.Fatalf("overridden SSE query = %#v", sse.Query[0])
	}
	if sse.Query[1].Value.Kind != ValueSecretReference || sse.Query[1].Value.Text != "env://SSE_TOKEN" || sse.Query[1].File != "base.kdl" || sse.Query[1].Path != `wirecmd.mcp["events"].sse.query["token"]` {
		t.Fatalf("retained SSE secret query = %#v", sse.Query[1])
	}
	if got, want := httpFieldNames(sse.Headers), []string{"x-api-key", "X-Kept", "X-Trace"}; !sameStrings(got, want) {
		t.Fatalf("header order = %#v, want %#v", got, want)
	}
	if sse.Headers[0].Value.Text != "local" || sse.Headers[0].File != "local.kdl" || sse.Headers[1].File != "base.kdl" || sse.Headers[2].File != "local.kdl" {
		t.Fatalf("SSE headers = %#v", sse.Headers)
	}
}

func TestComposeTransportSwitchDoesNotInheritHTTPValuesOrOAuth(t *testing.T) {
	http, err := ParseString("http.kdl", `wirecmd {
        mcp "remote" {
            scope "workspace"
            http "https://example.test/mcp" {
                query inherited="query"
                header Authorization=(secret)"env://HTTP_AUTH"
                oauth {
                    client-id "http-client"
                    client-secret (secret)"env://HTTP_CLIENT_SECRET"
                    redirect-uri "http://127.0.0.1:8765/callback"
                }
            }
        }
    }`)
	if err != nil {
		t.Fatal(err)
	}
	withoutEndpoint, err := ParseString("sse-without-endpoint.kdl", `wirecmd {
        mcp "remote" { sse { header X-SSE="configured" } }
    }`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compose(http, withoutEndpoint); err == nil || !strings.Contains(err.Error(), `sse-without-endpoint.kdl: wirecmd.mcp["remote"].sse: endpoint is required`) {
		t.Fatalf("HTTP to incomplete SSE switch error = %v", err)
	}
	sse, err := ParseString("sse.kdl", `wirecmd {
        mcp "remote" {
            scope "workspace"
            sse "https://example.test/events" {
                query retained="sse"
                header X-SSE="configured"
            }
        }
    }`)
	if err != nil {
		t.Fatal(err)
	}

	effective, err := Compose(http, sse)
	if err != nil {
		t.Fatal(err)
	}
	transport := effective.Servers[0].HTTP
	if transport == nil || transport.Kind != HTTPTransportSSE || transport.Endpoint.Text != "https://example.test/events" || transport.OAuth != nil {
		t.Fatalf("HTTP to SSE switch = %#v", transport)
	}
	if got, want := httpFieldNames(transport.Query), []string{"retained"}; !sameStrings(got, want) {
		t.Fatalf("HTTP to SSE query = %#v", got)
	}
	if got, want := httpFieldNames(transport.Headers), []string{"X-SSE"}; !sameStrings(got, want) {
		t.Fatalf("HTTP to SSE headers = %#v", got)
	}

	backToHTTP, err := ParseString("replacement.kdl", `wirecmd {
        mcp "remote" { http "https://example.test/replacement" }
    }`)
	if err != nil {
		t.Fatal(err)
	}
	effective, err = Compose(sse, backToHTTP)
	if err != nil {
		t.Fatal(err)
	}
	transport = effective.Servers[0].HTTP
	if transport == nil || transport.Kind != HTTPTransportHTTP || transport.Endpoint.Text != "https://example.test/replacement" || len(transport.Query) != 0 || len(transport.Headers) != 0 || transport.OAuth != nil {
		t.Fatalf("SSE to HTTP switch = %#v", transport)
	}
}

func TestSSEConfigurationRejectsOAuth(t *testing.T) {
	source, err := ParseString("test.kdl", `wirecmd {
        mcp "events" {
            scope "workspace"
            sse "https://example.test/events" {
                oauth { client-id "client" }
            }
        }
    }`)
	if source != nil || err == nil || !strings.Contains(err.Error(), `sse: oauth is not supported for sse transport`) {
		t.Fatalf("ParseString() = %#v, %v", source, err)
	}

	scope := ScopeWorkspace
	endpoint := Value{Text: "https://example.test/events"}
	direct := &Source{Servers: []ServerSource{{
		Name:  "events",
		Scope: &scope,
		HTTP: &HTTPSource{
			Kind:     HTTPTransportSSE,
			Endpoint: &endpoint,
			OAuth:    &OAuthSource{},
		},
	}}}
	if _, err := Compose(direct); err == nil || !strings.Contains(err.Error(), `sse.oauth: oauth is not supported for sse transport`) {
		t.Fatalf("Compose() SSE OAuth error = %v", err)
	}
}

func TestParseHTTPFieldsRequiresOnePropertyAndRejectsDuplicates(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{name: "query arguments", source: `wirecmd { mcp "remote" { http "https://example.test/mcp" { query "tenant" } } }`, want: "query: expected one named value"},
		{name: "header multiple properties", source: `wirecmd { mcp "remote" { http "https://example.test/mcp" { header one="1" two="2" } } }`, want: "header: expected one named value"},
		{name: "query duplicate", source: `wirecmd { mcp "remote" { http "https://example.test/mcp" { query tenant="one"; query tenant="two" } } }`, want: "duplicate query name"},
		{name: "header duplicate case insensitive", source: `wirecmd { mcp "remote" { http "https://example.test/mcp" { header Token="one"; header tOkEn="two" } } }`, want: "duplicate header name"},
		{name: "unknown child", source: `wirecmd { mcp "remote" { http "https://example.test/mcp" { cookie value="one" } } }`, want: "unknown child node \"cookie\""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseString("test.kdl", test.source)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ParseString() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestHTTPHeaderValidation(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   string
	}{
		{name: "space", header: `"Bad Name"`, want: "invalid header name"},
		{name: "control", header: `"Bad\\nName"`, want: "invalid header name"},
		{name: "host", header: "hOsT", want: "is reserved"},
		{name: "mcp parameter prefix", header: "Mcp-Param-User", want: "is reserved"},
		{name: "last event id", header: "LAST-EVENT-ID", want: "is reserved"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source := `wirecmd { mcp "remote" { scope "workspace"; http "https://example.test/mcp" { header ` + test.header + `="value" } } }`
			parsed, err := ParseString("test.kdl", source)
			if err != nil {
				t.Fatalf("ParseString() error = %v", err)
			}
			_, err = Compose(parsed)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Compose() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestComposeOAuthConfigurationAndProvenance(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd {
        mcp "remote" {
            scope "workspace"
            http "https://example.test/mcp" {
                oauth {
                    client-id "base-client"
                    client-secret (secret)"env://BASE_SECRET"
                    redirect-uri "http://127.0.0.1:8765/callback"
                }
            }
        }
    }`)
	if err != nil {
		t.Fatal(err)
	}
	local, err := ParseString("local.kdl", `wirecmd {
        mcp "remote" {
            http {
                oauth {
                    client-id "local-client"
                    redirect-uri "http://localhost:8766/callback"
                }
            }
        }
    }`)
	if err != nil {
		t.Fatal(err)
	}

	effective, err := Compose(base, local)
	if err != nil {
		t.Fatal(err)
	}
	oauth := effective.Servers[0].HTTP.OAuth
	if oauth == nil {
		t.Fatal("OAuth = nil")
	}
	if oauth.ClientID.Text != "local-client" || oauth.ClientIDProvenance.File != "local.kdl" {
		t.Fatalf("client ID = %#v", oauth)
	}
	if oauth.RedirectURI.Text != "http://localhost:8766/callback" || oauth.RedirectURIProvenance.File != "local.kdl" {
		t.Fatalf("redirect URI = %#v", oauth)
	}
	if oauth.ClientSecret == nil || oauth.ClientSecret.Kind != ValueSecretReference || oauth.ClientSecret.Text != "env://BASE_SECRET" || oauth.ClientSecret.File != "base.kdl" {
		t.Fatalf("client secret = %#v", oauth.ClientSecret)
	}
	if oauth.Provenance.File != "local.kdl" || oauth.Provenance.Path != `wirecmd.mcp["remote"].http.oauth` {
		t.Fatalf("OAuth provenance = %#v", oauth.Provenance)
	}
}

func TestOAuthConfigurationValidation(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{name: "missing client ID", source: `oauth { redirect-uri "http://127.0.0.1:8765/callback" }`, want: "client-id is required"},
		{name: "missing redirect URI", source: `oauth { client-id "client" }`, want: "redirect-uri is required"},
		{name: "https", source: `oauth { client-id "client"; redirect-uri "https://127.0.0.1:8765/callback" }`, want: "absolute http loopback"},
		{name: "remote host", source: `oauth { client-id "client"; redirect-uri "http://example.test:8765/callback" }`, want: "host must be a loopback"},
		{name: "no port", source: `oauth { client-id "client"; redirect-uri "http://localhost/callback" }`, want: "explicit port"},
		{name: "user info", source: `oauth { client-id "client"; redirect-uri "http://user@localhost:8765/callback" }`, want: "user information"},
		{name: "fragment", source: `oauth { client-id "client"; redirect-uri "http://localhost:8765/callback#part" }`, want: "fragment"},
		{name: "authorization header", source: `header Authorization="Bearer configured"; oauth { client-id "client"; redirect-uri "http://localhost:8765/callback" }`, want: "cannot be combined"},
		{name: "duplicate block", source: `oauth { client-id "one" }; oauth { client-id "two" }`, want: "duplicate oauth"},
		{name: "unknown child", source: `oauth { scope "read" }`, want: "unknown child node"},
		{name: "secret client ID", source: `oauth { client-id (secret)"env://CLIENT"; redirect-uri "http://localhost:8765/callback" }`, want: "value annotation"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source, err := ParseString("test.kdl", `wirecmd { mcp "remote" { scope "workspace"; http "https://example.test/mcp" { `+test.source+` } } }`)
			if err == nil {
				_, err = Compose(source)
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("OAuth configuration error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestOAuthPartialSourcesNeedOnlyEffectiveCompleteness(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd { mcp "remote" { scope "workspace"; http "https://example.test/mcp" { oauth { client-id "client" } } } }`)
	if err != nil {
		t.Fatal(err)
	}
	local, err := ParseString("local.kdl", `wirecmd { mcp "remote" { http { oauth { redirect-uri "http://[::1]:8765/callback" } } } }`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compose(base, local); err != nil {
		t.Fatalf("Compose() error = %v", err)
	}
}

func httpFieldNames(fields []HTTPField) []string {
	result := make([]string, len(fields))
	for i, field := range fields {
		result[i] = field.Name
	}
	return result
}

func TestParseSecretReferences(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "unknown annotation", value: `(runtime)"TOKEN"`, want: "unsupported value annotation"},
		{name: "unqualified secret", value: `(secret)"TOKEN"`, want: "secret reference must use SCHEME://LOCATOR"},
		{name: "empty locator", value: `(secret)"env://"`, want: "secret reference must use SCHEME://LOCATOR"},
		{name: "invalid scheme", value: `(secret)"1age://TOKEN"`, want: "secret reference must use SCHEME://LOCATOR"},
		{name: "secret command", value: `(secret)"env://COMMAND"`, want: "value annotation"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var source string
			if test.name == "secret command" {
				source = `wirecmd { mcp "memory" { stdio ` + test.value + ` } }`
			} else {
				source = `wirecmd { mcp "memory" { stdio "go" { env TOKEN=` + test.value + ` } } }`
			}
			_, err := ParseString("test.kdl", source)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ParseString() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestParseAcceptsProviderQualifiedSecretReferences(t *testing.T) {
	source, err := ParseString("test.kdl", `wirecmd { mcp "memory" { stdio "memory" { env TOKEN=(secret)"AgE://project.token" } } }`)
	if err != nil {
		t.Fatalf("ParseString() error = %v", err)
	}
	value := source.Servers[0].Stdio.Env[0].Value
	if value.Kind != ValueSecretReference || value.Text != "AgE://project.token" {
		t.Fatalf("parsed secret = %#v", value)
	}
}

func TestComposeAgeIdentitiesReplaceOnlyWithNonEmptyStrongerList(t *testing.T) {
	global, err := ParseString("global.kdl", `wirecmd {
        secrets { age { identity "/global/first"; identity "/global/second"; } }
        mcp "memory" { stdio "memory" }
    }`)
	if err != nil {
		t.Fatal(err)
	}
	emptyWorkspace, err := ParseString("empty-workspace.kdl", `wirecmd { secrets { age } }`)
	if err != nil {
		t.Fatal(err)
	}
	config, err := Compose(global, emptyWorkspace)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := identityPaths(config.Secrets.Age.Identities), []string{"/global/first", "/global/second"}; !sameStrings(got, want) {
		t.Fatalf("empty workspace identities = %#v, want %#v", got, want)
	}

	workspace, err := ParseString("workspace.kdl", `wirecmd { secrets { age { identity "/workspace/identity" } } }`)
	if err != nil {
		t.Fatal(err)
	}
	config, err = Compose(global, workspace)
	if err != nil {
		t.Fatal(err)
	}
	if config.Secrets.Age == nil || config.Secrets.Age.Provenance != (Provenance{File: "workspace.kdl", Path: "wirecmd.secrets.age"}) {
		t.Fatalf("age configuration = %#v", config.Secrets.Age)
	}
	if got, want := identityPaths(config.Secrets.Age.Identities), []string{"/workspace/identity"}; !sameStrings(got, want) {
		t.Fatalf("workspace identities = %#v, want %#v", got, want)
	}
	if got := config.Secrets.Age.Identities[0].Provenance; got != (Provenance{File: "workspace.kdl", Path: "wirecmd.secrets.age.identity[0]"}) {
		t.Fatalf("identity provenance = %#v", got)
	}
}

func TestComposeValidatesEffectiveAgeIdentities(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{name: "empty", source: `wirecmd { secrets { age { identity "" } }; mcp "memory" { stdio "memory" } }`, want: "identity path must not be empty"},
		{name: "relative", source: `wirecmd { secrets { age { identity "relative.identity" } }; mcp "memory" { stdio "memory" } }`, want: "identity path must be absolute"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source, err := ParseString("test.kdl", test.source)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Compose(source); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Compose() error = %v, want %q", err, test.want)
			}
		})
	}

	weaker, err := ParseString("weaker.kdl", `wirecmd { secrets { age { identity "relative.identity" } }; mcp "memory" { stdio "memory" } }`)
	if err != nil {
		t.Fatal(err)
	}
	stronger, err := ParseString("stronger.kdl", `wirecmd { secrets { age { identity "/valid/identity" } } }`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compose(weaker, stronger); err != nil {
		t.Fatalf("Compose() with override error = %v", err)
	}
}

func TestParseUsesKDL2Only(t *testing.T) {
	_, err := ParseString("test.kdl", `wirecmd { mcp "memory" { stdio "go" { env FLAG=true } } }`)
	if err == nil {
		t.Fatal("ParseString() error = nil, want KDL 2 rejection for bare true")
	}
}

func valueTexts(values []Value) []string {
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = value.Text
	}
	return result
}

func identityPaths(values []AgeIdentity) []string {
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = value.Path
	}
	return result
}

func envNames(values []Environment) []string {
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = value.Name
	}
	return result
}

func serverNames(values []Server) []string {
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = value.Name
	}
	return result
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestParseSkillSelectionHint(t *testing.T) {
	for _, tt := range []struct {
		name, nodes, errorText string
	}{
		{"maximum", `skill-selection-hint "` + strings.Repeat("界", 160) + `"`, ""},
		{"too long", `skill-selection-hint "` + strings.Repeat("界", 161) + `"`, "at most 160"},
		{"multiline", `skill-selection-hint "First\nSecond"`, "single-line"},
		{"duplicate", `skill-selection-hint ""; skill-selection-hint "Other"`, "duplicate"},
		{"annotation", `skill-selection-hint (secret)"env://TOKEN"`, "annotation"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source, err := ParseString("fixture.kdl", "wirecmd { "+tt.nodes+" }")
			if tt.errorText != "" {
				if err == nil || !strings.Contains(err.Error(), tt.errorText) {
					t.Fatalf("ParseString() error = %v, want %q", err, tt.errorText)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			effective, err := Compose(source)
			if err != nil {
				t.Fatal(err)
			}
			if effective.SkillSelectionHint == nil || effective.SkillSelectionHint.Text != strings.Repeat("界", 160) {
				t.Fatalf("unexpected selection hint: %#v", effective.SkillSelectionHint)
			}
		})
	}
}
