// Package config parses and composes the first-slice Wirecmd configuration.
package config

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/Kaylebor/wirecmd/internal/contexttmpl"
	"github.com/Kaylebor/wirecmd/internal/jsontemplate"
	secretref "github.com/Kaylebor/wirecmd/internal/secrets"
	"github.com/bmatcuk/doublestar/v4"
	"github.com/go-json-experiment/json/jsontext"
	kdl "github.com/njreid/gokdl2"
	"github.com/njreid/gokdl2/document"
)

// Scope identifies the context that owns a configured server instance.
type Scope string

const (
	// ScopeWorkspace makes a server instance specific to its effective workspace.
	ScopeWorkspace Scope = "workspace"
	// ScopeGlobal makes a server instance specific to the same-user daemon namespace.
	ScopeGlobal Scope = "global"
)

// ValueKind distinguishes literals from values resolved at invocation time.
type ValueKind uint8

const (
	ValueLiteral ValueKind = iota
	ValueSecretReference
	ValueTemplate
)

// Provenance identifies the configuration source and semantic location that
// supplied a model value.
type Provenance struct {
	File string
	Path string
}

// Value is a textual literal, secret reference, or context template.
type Value struct {
	Kind ValueKind
	Text string
	Provenance
}

// IsSecret reports whether the value is an unresolved secret reference.
func (v Value) IsSecret() bool {
	return v.Kind == ValueSecretReference
}

// IsTemplate reports whether the value requires invocation-context expansion.
func (v Value) IsTemplate() bool {
	return v.Kind == ValueTemplate
}

// ResolvedValue is a value ready for a destination. Sensitive marks values
// that must be kept out of normal diagnostics.
type ResolvedValue struct {
	Text      string
	Sensitive bool
}

// Environment assigns a value to a child process environment name.
type Environment struct {
	Name  string
	Value Value
	Provenance
}

// Stdio describes one complete local command transport.
type Stdio struct {
	Command           Value
	CommandProvenance Provenance
	Args              []Value
	Env               []Environment
	Provenance
}

// HTTPField is one named HTTP query or header value. Name retains the spelling
// from the source while composition uses the appropriate case-sensitivity for
// the field collection.
type HTTPField struct {
	Name  string
	Value Value
	Provenance
}

// HTTPTransportKind identifies the protocol carried by an HTTP endpoint. Its
// zero value is Streamable HTTP so existing programmatic HTTP configuration
// remains compatible.
type HTTPTransportKind string

const (
	HTTPTransportHTTP HTTPTransportKind = ""
	HTTPTransportSSE  HTTPTransportKind = "sse"
)

// HTTP describes one complete HTTP-family transport.
type HTTP struct {
	Kind               HTTPTransportKind
	Endpoint           Value
	EndpointProvenance Provenance
	Query              []HTTPField
	Headers            []HTTPField
	OAuth              *OAuth
	Provenance
}

// OAuth describes a complete preregistered OAuth client for an HTTP server.
// When OAuth is nil, execution may use dynamic client registration instead.
type OAuth struct {
	ClientID              Value
	ClientIDProvenance    Provenance
	ClientSecret          *Value
	RedirectURI           Value
	RedirectURIProvenance Provenance
	Provenance
}

// Server is a named complete configured capability source.
type Server struct {
	Name             string
	Skills           map[string]*Skill
	Description      *Description
	ToolDescriptions map[string]*Description
	Scope            Scope
	ScopeProvenance  Provenance
	Stdio            Stdio
	HTTP             *HTTP
	Provenance
}

// Root is a configured workspace root. Resolving relative paths and applying
// caller overrides are daemon concerns, not configuration composition.
type Root struct {
	Path string
	Provenance
}

// GitRoot controls whether automatic invocation-context resolution may use
// the current Git worktree as an implicit project-root candidate.
type GitRoot struct {
	Enabled bool
	Provenance
}

// Source is one partially specified KDL configuration layer. It is valid for
// a source to omit fields that are supplied by a weaker layer.
type Source struct {
	Root    *Root
	GitRoot *GitRoot
	Secrets *SecretsSource
	Servers []ServerSource
	LSPs    []LSPSource
	Execs   []ExecSource
	Provenance
	SkillSelectionHint *Description
}

// SecretsSource is a potentially partial secret-provider configuration layer.
type SecretsSource struct {
	Age        *AgeSecretsSource
	Provenance Provenance
}

// AgeSecretsSource is a potentially partial age configuration layer. A
// non-empty identity list replaces weaker lists during composition.
type AgeSecretsSource struct {
	Identities []AgeIdentity
	Provenance Provenance
}

// AgeIdentity identifies one user-managed age identity file.
type AgeIdentity struct {
	Path string
	Provenance
}

// ServerSource is a potentially partial server layer.
type ServerSource struct {
	Name             string
	Skills           map[string]*Skill
	Description      *Description
	ToolDescriptions map[string]*Description
	Scope            *Scope
	ScopeProvenance  Provenance
	Stdio            *StdioSource
	HTTP             *HTTPSource
	Provenance
}

// LSP is a named complete local language-server definition. Its name is a
// configuration and instance identity; routine LSP operations select matching
// effective workspace definitions rather than exposing a name as an argument.
type LSP struct {
	Name                       string
	Skills                     map[string]*Skill
	Description                *Description
	Scope                      Scope
	ScopeProvenance            Provenance
	ImplementationID           string
	ImplementationIDProvenance Provenance
	Selectors                  []LSPSelector
	InitializationOptions      *JSONValue
	Stdio                      Stdio
	Provenance
}

// LSPSource is a potentially partial language-server layer.
type LSPSource struct {
	Name                       string
	Skills                     map[string]*Skill
	Description                *Description
	Scope                      *Scope
	ScopeProvenance            Provenance
	ImplementationID           *string
	ImplementationIDProvenance Provenance
	Selectors                  []LSPSelector
	InitializationOptions      *JSONValue
	Stdio                      *StdioSource
	Provenance
}

// JSONValue is one validated arbitrary JSON value. Template marks a document
// whose string values require invocation-context materialization.
type JSONValue struct {
	Raw      []byte
	Template bool
	Provenance
}

// LSPSelector routes files matching Pattern to an LSP using LanguageID for
// text-document synchronization. Pattern is workspace-relative and uses
// doublestar path syntax.
type LSPSelector struct {
	LanguageID           string
	LanguageIDProvenance Provenance
	Pattern              string
	PatternProvenance    Provenance
	Provenance           Provenance
}

// StdioSource is a potentially partial stdio layer. A non-empty Args slice
// replaces inherited arguments; Env entries merge by name.
type StdioSource struct {
	Command           *Value
	CommandProvenance Provenance
	Args              []Value
	Env               []Environment
	Provenance
}

// HTTPSource is a potentially partial HTTP-family transport layer. A present
// source selects its transport even when it omits the endpoint to inherit one
// from a weaker layer of the same kind.
type HTTPSource struct {
	Kind               HTTPTransportKind
	Endpoint           *Value
	EndpointProvenance Provenance
	Query              []HTTPField
	Headers            []HTTPField
	OAuth              *OAuthSource
	Provenance
}

// OAuthSource is a potentially partial preregistered OAuth client layer.
// ClientSecret is optional even in a complete OAuth configuration.
type OAuthSource struct {
	ClientID              *Value
	ClientIDProvenance    Provenance
	ClientSecret          *Value
	RedirectURI           *Value
	RedirectURIProvenance Provenance
	Provenance
}

// Config is the complete source-syntax-independent configuration model
// consumed by execution.
type Config struct {
	Root               *Root
	GitRoot            GitRoot
	Secrets            Secrets
	Servers            []Server
	LSPs               []LSP
	Execs              []Exec
	SkillSelectionHint *Description
}

// Secrets is the complete secret-provider configuration consumed by secret
// resolution. Nil providers are not configured.
type Secrets struct {
	Age *AgeSecrets
}

// AgeSecrets configures the fixed age executable's identity files.
type AgeSecrets struct {
	Identities []AgeIdentity
	Provenance Provenance
}

// Load parses one KDL 2 configuration source file.
func Load(path string) (*Source, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	defer f.Close()

	source, err := Parse(path, f)
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	return source, nil
}

// LoadRegular parses an ordinary file without blocking on a FIFO substituted
// before open. Explicit and global configuration can use symlinked regular
// files, but the descriptor must still identify the current path.
func LoadRegular(path string) (*Source, error) {
	expected, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	if !expected.Mode().IsRegular() {
		return nil, fmt.Errorf("load configuration %q: expected a regular file", path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	current, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	if !actual.Mode().IsRegular() || !os.SameFile(expected, actual) || !os.SameFile(current, actual) {
		return nil, fmt.Errorf("load configuration %q: file changed during open", path)
	}
	source, err := Parse(path, f)
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	return source, nil
}

// LoadDiscovered safely loads one automatically discovered workspace source.
// It rejects symlinks and pathname replacement while retaining the opened file
// descriptor used for parsing.
func LoadDiscovered(path string) (*Source, error) {
	directory := filepath.Dir(path)
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	defer root.Close()
	directoryInfo, err := os.Lstat(directory)
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	openedDirectoryInfo, err := root.Stat(".")
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	if directoryInfo.Mode()&os.ModeSymlink != 0 || !directoryInfo.IsDir() || !openedDirectoryInfo.IsDir() || !os.SameFile(directoryInfo, openedDirectoryInfo) {
		return nil, fmt.Errorf("load configuration %q: discovered workspace metadata must remain a non-symlink directory", path)
	}
	f, err := root.OpenFile(filepath.Base(path), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	defer f.Close()
	pathInfo, err := root.Lstat(filepath.Base(path))
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	openInfo, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	if pathInfo.Mode()&os.ModeSymlink != 0 || !pathInfo.Mode().IsRegular() || !openInfo.Mode().IsRegular() || !os.SameFile(pathInfo, openInfo) {
		return nil, fmt.Errorf("load configuration %q: discovered workspace config must remain a regular non-symlink file", path)
	}
	source, err := Parse(path, f)
	if err != nil {
		return nil, fmt.Errorf("load configuration %q: %w", path, err)
	}
	return source, nil
}

// LoadEffective loads paths from weakest to strongest, composes their partial
// sources, and validates the resulting complete configuration.
func LoadEffective(paths []string) (*Config, error) {
	config, _, err := LoadEffectiveSources(paths, false)
	return config, err
}

// LoadEffectiveDiscovered validates workspace .wirecmd/config.kdl files without
// changing the behavior of trusted global or explicitly supplied files.
func LoadEffectiveDiscovered(paths []string) (*Config, error) {
	config, _, err := LoadEffectiveSources(paths, true)
	return config, err
}

// LoadEffectiveSources loads and composes paths while also returning the exact
// parsed sources from that same read. Runtime context resolution uses the
// source list to distinguish the nearest workspace declaration from weaker
// roots without reopening configuration files.
func LoadEffectiveSources(paths []string, discovered bool) (*Config, []*Source, error) {
	return loadEffectiveSources(paths, discovered, Load)
}

// LoadEffectiveRegularSources is for daemon and offline administration paths
// that must never wait for a stream of configuration input.
func LoadEffectiveRegularSources(paths []string, discovered bool) (*Config, []*Source, error) {
	return loadEffectiveSources(paths, discovered, LoadRegular)
}

func loadEffectiveSources(paths []string, discovered bool, load func(string) (*Source, error)) (*Config, []*Source, error) {
	if len(paths) == 0 {
		return nil, nil, fmt.Errorf("configuration: at least one config file is required")
	}

	sources := make([]*Source, 0, len(paths))
	for _, path := range paths {
		var source *Source
		var err error
		if discovered && filepath.Base(path) == "config.kdl" && filepath.Base(filepath.Dir(path)) == ".wirecmd" {
			source, err = LoadDiscovered(path)
		} else {
			source, err = load(path)
		}
		if err != nil {
			return nil, nil, err
		}
		sources = append(sources, source)
	}
	composed, err := Compose(sources...)
	if err != nil {
		return nil, nil, err
	}
	return composed, sources, nil
}

// Parse parses one possibly partial first-slice Wirecmd KDL 2 source from r.
func Parse(file string, r io.Reader) (*Source, error) {
	doc, err := kdl.ParseWithOptions(r, kdl.ParseOptions{Version: kdl.ParseVersionV2})
	if err != nil {
		return nil, fmt.Errorf("parse KDL 2: %w", err)
	}
	return parseDocument(file, doc)
}

// ParseString is Parse for source text already held in memory.
func ParseString(file, source string) (*Source, error) {
	return Parse(file, strings.NewReader(source))
}

// Compose combines sources from weakest to strongest and validates the
// effective result. Scalars use the strongest present value. Named servers and
// environment entries retain first-introduction order while later sources
// replace matching entries.
func Compose(sources ...*Source) (*Config, error) {
	config := &Config{GitRoot: GitRoot{Enabled: true}}
	serverIndex := make(map[string]int)
	lspIndex := make(map[string]int)
	execIndex := make(map[string]int)

	for _, source := range sources {
		if source.Root != nil {
			root := *source.Root
			config.Root = &root
		}
		if source.GitRoot != nil {
			gitRoot := *source.GitRoot
			config.GitRoot = gitRoot
		}
		if source.SkillSelectionHint != nil {
			hint := *source.SkillSelectionHint
			config.SkillSelectionHint = &hint
		}
		if source.Secrets != nil && source.Secrets.Age != nil && len(source.Secrets.Age.Identities) != 0 {
			config.Secrets.Age = &AgeSecrets{
				Identities: append([]AgeIdentity(nil), source.Secrets.Age.Identities...),
				Provenance: source.Secrets.Age.Provenance,
			}
		}

		for _, partial := range source.Servers {
			index, exists := serverIndex[partial.Name]
			if !exists {
				index = len(config.Servers)
				serverIndex[partial.Name] = index
				config.Servers = append(config.Servers, Server{
					Name:       partial.Name,
					Provenance: partial.Provenance,
				})
			}

			server := &config.Servers[index]
			server.Provenance = partial.Provenance
			composeSkills(&server.Skills, partial.Skills)
			if partial.Description != nil {
				server.Description = partial.Description
			}
			for name, description := range partial.ToolDescriptions {
				if server.ToolDescriptions == nil {
					server.ToolDescriptions = make(map[string]*Description)
				}
				server.ToolDescriptions[name] = description
			}
			if partial.Scope != nil {
				server.Scope = *partial.Scope
				server.ScopeProvenance = partial.ScopeProvenance
			}
			if partial.Stdio != nil {
				if server.HTTP != nil {
					server.HTTP = nil
					server.Stdio = Stdio{}
				}
				composeStdio(&server.Stdio, partial.Stdio)
			}
			if partial.HTTP != nil {
				if server.Stdio.Provenance != (Provenance{}) {
					server.Stdio = Stdio{}
					server.HTTP = nil
				}
				if server.HTTP != nil && server.HTTP.Kind != partial.HTTP.Kind {
					server.HTTP = nil
				}
				if server.HTTP == nil {
					server.HTTP = &HTTP{}
				}
				composeHTTP(server.HTTP, partial.HTTP)
			}
		}

		for _, partial := range source.Execs {
			index, exists := execIndex[partial.Name]
			if !exists {
				index = len(config.Execs)
				execIndex[partial.Name] = index
				config.Execs = append(config.Execs, Exec{Name: partial.Name})
			}
			profile := &config.Execs[index]
			profile.Provenance = partial.Provenance
			composeSkills(&profile.Skills, partial.Skills)
			if partial.Description != nil {
				profile.Description = partial.Description
			}
			composeStdio(&profile.Stdio, &partial.Stdio)
		}

		for _, partial := range source.LSPs {
			index, exists := lspIndex[partial.Name]
			if !exists {
				index = len(config.LSPs)
				lspIndex[partial.Name] = index
				config.LSPs = append(config.LSPs, LSP{
					Name:       partial.Name,
					Provenance: partial.Provenance,
				})
			}

			lsp := &config.LSPs[index]
			lsp.Provenance = partial.Provenance
			composeSkills(&lsp.Skills, partial.Skills)
			if partial.Description != nil {
				lsp.Description = partial.Description
			}
			if partial.Scope != nil {
				lsp.Scope = *partial.Scope
				lsp.ScopeProvenance = partial.ScopeProvenance
			}
			if partial.ImplementationID != nil {
				lsp.ImplementationID = *partial.ImplementationID
				lsp.ImplementationIDProvenance = partial.ImplementationIDProvenance
			}
			if len(partial.Selectors) != 0 {
				lsp.Selectors = append([]LSPSelector(nil), partial.Selectors...)
			}
			if partial.InitializationOptions != nil {
				value := *partial.InitializationOptions
				value.Raw = append([]byte(nil), value.Raw...)
				lsp.InitializationOptions = &value
			}
			if partial.Stdio != nil {
				composeStdio(&lsp.Stdio, partial.Stdio)
			}
		}
	}

	// Omitted scope keeps the project-local lifecycle boundary as the default.
	for index := range config.Servers {
		server := &config.Servers[index]
		if server.Scope == "" && server.ScopeProvenance == (Provenance{}) {
			server.Scope = ScopeWorkspace
			server.ScopeProvenance = server.Provenance
		}
	}
	for index := range config.LSPs {
		lsp := &config.LSPs[index]
		if lsp.Scope == "" && lsp.ScopeProvenance == (Provenance{}) {
			lsp.Scope = ScopeWorkspace
			lsp.ScopeProvenance = lsp.Provenance
		}
	}

	for _, server := range config.Servers {
		if err := validateSkills(server.Skills); err != nil {
			return nil, err
		}
	}
	for _, lsp := range config.LSPs {
		if err := validateSkills(lsp.Skills); err != nil {
			return nil, err
		}
	}
	for _, profile := range config.Execs {
		if err := validateSkills(profile.Skills); err != nil {
			return nil, err
		}
	}
	if err := validate(config); err != nil {
		return nil, err
	}
	return config, nil
}

func composeHTTP(result *HTTP, partial *HTTPSource) {
	result.Kind = partial.Kind
	result.Provenance = partial.Provenance
	if partial.Endpoint != nil {
		result.Endpoint = *partial.Endpoint
		result.EndpointProvenance = partial.EndpointProvenance
	}
	result.Query = composeHTTPFields(result.Query, partial.Query, false)
	result.Headers = composeHTTPFields(result.Headers, partial.Headers, true)
	if partial.OAuth != nil {
		if result.OAuth == nil {
			result.OAuth = &OAuth{}
		}
		composeOAuth(result.OAuth, partial.OAuth)
	}
}

func composeOAuth(result *OAuth, partial *OAuthSource) {
	result.Provenance = partial.Provenance
	if partial.ClientID != nil {
		result.ClientID = *partial.ClientID
		result.ClientIDProvenance = partial.ClientIDProvenance
	}
	if partial.ClientSecret != nil {
		secret := *partial.ClientSecret
		result.ClientSecret = &secret
	}
	if partial.RedirectURI != nil {
		result.RedirectURI = *partial.RedirectURI
		result.RedirectURIProvenance = partial.RedirectURIProvenance
	}
}

func composeHTTPFields(result, partial []HTTPField, caseInsensitive bool) []HTTPField {
	if len(partial) == 0 {
		return result
	}

	index := make(map[string]int, len(result))
	for i, field := range result {
		index[httpFieldKey(field.Name, caseInsensitive)] = i
	}
	for _, field := range partial {
		key := httpFieldKey(field.Name, caseInsensitive)
		if i, exists := index[key]; exists {
			// Stronger sources replace the field in place so composition remains
			// stable for callers that depend on declaration order.
			result[i] = field
			continue
		}
		index[key] = len(result)
		result = append(result, field)
	}
	return result
}

func httpFieldKey(name string, caseInsensitive bool) string {
	if caseInsensitive {
		return strings.ToLower(name)
	}
	return name
}

func composeStdio(result *Stdio, partial *StdioSource) {
	result.Provenance = partial.Provenance
	if partial.Command != nil {
		result.Command = *partial.Command
		result.CommandProvenance = partial.CommandProvenance
	}
	if len(partial.Args) != 0 {
		result.Args = append([]Value(nil), partial.Args...)
	}

	envIndex := make(map[string]int, len(result.Env))
	for index, env := range result.Env {
		envIndex[env.Name] = index
	}
	for _, env := range partial.Env {
		if index, exists := envIndex[env.Name]; exists {
			result.Env[index] = env
			continue
		}
		envIndex[env.Name] = len(result.Env)
		result.Env = append(result.Env, env)
	}
}

func validate(config *Config) error {
	if config.Root != nil && config.Root.Path == "" {
		return validationError(config.Root.Provenance, config.Root.Provenance.Path, "path must not be empty")
	}
	if len(config.Servers) == 0 && len(config.LSPs) == 0 && len(config.Execs) == 0 && config.SkillSelectionHint == nil {
		return fmt.Errorf("configuration: expected at least one server or exec profile")
	}
	if config.Secrets.Age != nil {
		for _, identity := range config.Secrets.Age.Identities {
			if identity.Path == "" {
				return validationError(identity.Provenance, identity.Provenance.Path, "identity path must not be empty")
			}
			if !filepath.IsAbs(identity.Path) {
				return validationError(identity.Provenance, identity.Provenance.Path, "identity path must be absolute")
			}
		}
	}
	for _, server := range config.Servers {
		path := serverPath(server.Name)
		if server.Scope != ScopeWorkspace && server.Scope != ScopeGlobal {
			return validationError(server.ScopeProvenance, path+".scope", "unsupported scope %q", server.Scope)
		}
		if server.HTTP != nil {
			transportPath := path + "." + httpTransportName(server.HTTP.Kind)
			if server.HTTP.Kind != HTTPTransportHTTP && server.HTTP.Kind != HTTPTransportSSE {
				return validationError(server.HTTP.Provenance, path+".http", "unsupported HTTP transport %q", server.HTTP.Kind)
			}
			if server.HTTP.Endpoint.Text == "" {
				return validationError(server.HTTP.Provenance, transportPath, "endpoint is required")
			}
			if !server.HTTP.Endpoint.IsTemplate() {
				if err := validateHTTPEndpoint(server.HTTP.Endpoint.Text); err != nil {
					return validationError(server.HTTP.EndpointProvenance, transportPath, "%v", err)
				}
			}
			if err := validateHTTPHeaders(server.HTTP.Headers); err != nil {
				return validationError(err.Provenance, err.Path, "%s", err.Message)
			}
			if server.HTTP.OAuth != nil {
				if server.HTTP.Kind == HTTPTransportSSE {
					return validationError(server.HTTP.OAuth.Provenance, transportPath+".oauth", "oauth is not supported for sse transport")
				}
				if hasHTTPHeader(server.HTTP.Headers, "authorization") {
					return validationError(server.HTTP.OAuth.Provenance, transportPath+".oauth", "oauth cannot be combined with an Authorization header")
				}
				if server.HTTP.OAuth.ClientID.Text == "" {
					return validationError(server.HTTP.OAuth.Provenance, transportPath+".oauth.client-id", "client-id is required")
				}
				if server.HTTP.OAuth.RedirectURI.Text == "" {
					return validationError(server.HTTP.OAuth.Provenance, transportPath+".oauth.redirect-uri", "redirect-uri is required")
				}
				if !server.HTTP.OAuth.RedirectURI.IsTemplate() {
					if err := validateOAuthRedirectURI(server.HTTP.OAuth.RedirectURI.Text); err != nil {
						return validationError(server.HTTP.OAuth.RedirectURIProvenance, transportPath+".oauth.redirect-uri", "%v", err)
					}
				}
			}
		} else {
			if server.Stdio.Provenance == (Provenance{}) {
				return validationError(server.Provenance, path+".stdio", "stdio, http, or sse is required")
			}
			if server.Stdio.Command.Text == "" {
				return validationError(server.Stdio.Provenance, path+".stdio", "executable is required")
			}
		}
	}
	for _, profile := range config.Execs {
		if profile.Stdio.Command.Text == "" {
			origin := profile.Stdio.CommandProvenance
			if origin == (Provenance{}) {
				origin = profile.Provenance
			}
			return validationError(origin, profile.Path+".command", "executable is required")
		}
	}
	for _, lsp := range config.LSPs {
		path := lspPath(lsp.Name)
		if lsp.Scope != ScopeWorkspace && lsp.Scope != ScopeGlobal {
			return validationError(lsp.ScopeProvenance, path+".scope", "unsupported scope %q", lsp.Scope)
		}
		if lsp.ImplementationIDProvenance != (Provenance{}) && lsp.ImplementationID == "" {
			return validationError(lsp.ImplementationIDProvenance, path+".implementation-id", "implementation-id must not be empty")
		}
		if len(lsp.Selectors) == 0 {
			return validationError(lsp.Provenance, path+".selector", "at least one selector is required")
		}
		for index, selector := range lsp.Selectors {
			selectorPath := fmt.Sprintf("%s.selector[%d]", path, index)
			if selector.LanguageID == "" {
				return validationError(selector.LanguageIDProvenance, selectorPath+".language-id", "language-id is required")
			}
			if selector.Pattern == "" {
				return validationError(selector.PatternProvenance, selectorPath+".pattern", "pattern must not be empty")
			}
			if !doublestar.ValidatePattern(selector.Pattern) {
				return validationError(selector.PatternProvenance, selectorPath+".pattern", "invalid pattern %q", selector.Pattern)
			}
		}
		if lsp.Stdio.Provenance == (Provenance{}) {
			return validationError(lsp.Provenance, path+".stdio", "stdio is required")
		}
		if lsp.Stdio.Command.Text == "" {
			return validationError(lsp.Stdio.Provenance, path+".stdio", "executable is required")
		}
	}
	return nil
}

func hasHTTPHeader(headers []HTTPField, name string) bool {
	for _, header := range headers {
		if strings.EqualFold(header.Name, name) {
			return true
		}
	}
	return false
}

type httpHeaderValidationError struct {
	Provenance
	Message string
}

func validateHTTPHeaders(headers []HTTPField) *httpHeaderValidationError {
	for _, header := range headers {
		if !validHTTPHeaderName(header.Name) {
			return &httpHeaderValidationError{
				Provenance: header.Provenance,
				Message:    fmt.Sprintf("invalid header name %q", header.Name),
			}
		}
		if reservedHTTPHeaderName(header.Name) {
			return &httpHeaderValidationError{
				Provenance: header.Provenance,
				Message:    fmt.Sprintf("header name %q is reserved", header.Name),
			}
		}
	}
	return nil
}

// validHTTPHeaderName accepts the RFC 7230 token grammar used for HTTP field
// names. Header values are intentionally not checked here: they are resolved
// and validated at the request boundary, after secret lookup.
func validHTTPHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}

func reservedHTTPHeaderName(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case "host", "content-length", "content-type", "accept", "connection", "transfer-encoding", "trailer", "upgrade", "proxy-connection", "mcp-protocol-version", "mcp-session-id", "mcp-method", "mcp-name", "last-event-id":
		return true
	default:
		return strings.HasPrefix(name, "mcp-param-")
	}
}

func validateHTTPEndpoint(endpoint string) error {
	parsed, err := url.Parse(endpoint)
	if err != nil || !parsed.IsAbs() || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("endpoint must be an absolute http or https URL with a host")
	}
	if parsed.User != nil {
		return fmt.Errorf("endpoint must not contain URL user information")
	}
	if parsed.Fragment != "" {
		return fmt.Errorf("endpoint must not contain a fragment")
	}
	return nil
}

func validateOAuthRedirectURI(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Scheme != "http" || parsed.Host == "" {
		return fmt.Errorf("redirect-uri must be an absolute http loopback URL")
	}
	if parsed.User != nil {
		return fmt.Errorf("redirect-uri must not contain URL user information")
	}
	if parsed.Fragment != "" {
		return fmt.Errorf("redirect-uri must not contain a fragment")
	}
	host := strings.Trim(parsed.Hostname(), "[]")
	if host != "127.0.0.1" && host != "::1" && !strings.EqualFold(host, "localhost") {
		return fmt.Errorf("redirect-uri host must be a loopback address")
	}
	port := parsed.Port()
	if port == "" {
		return fmt.Errorf("redirect-uri must include an explicit port")
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("redirect-uri port must be between 1 and 65535")
	}
	return nil
}

// ValidateMaterializedServer checks destinations whose syntax can only be
// validated after invocation-context templates have been expanded.
func ValidateMaterializedServer(server Server) (string, error) {
	if server.HTTP == nil {
		if server.Stdio.Command.Text == "" {
			return "executable", fmt.Errorf("executable is required")
		}
		return "", nil
	}
	if err := validateHTTPEndpoint(server.HTTP.Endpoint.Text); err != nil {
		return "endpoint", err
	}
	if server.HTTP.OAuth != nil {
		if server.HTTP.OAuth.ClientID.Text == "" {
			return "client-id", fmt.Errorf("client-id is required")
		}
		if err := validateOAuthRedirectURI(server.HTTP.OAuth.RedirectURI.Text); err != nil {
			return "redirect-uri", err
		}
	}
	return "", nil
}

func validationError(provenance Provenance, path, format string, args ...any) error {
	message := fmt.Sprintf(format, args...)
	if provenance.File == "" {
		return fmt.Errorf("%s: %s", path, message)
	}
	return fmt.Errorf("%s: %s: %s", provenance.File, path, message)
}

func parseDocument(file string, doc *document.Document) (*Source, error) {
	if len(doc.Nodes) != 1 {
		return nil, fmt.Errorf("configuration: expected one wirecmd root node")
	}

	root := doc.Nodes[0]
	if nodeName(root) != "wirecmd" {
		return nil, fmt.Errorf("configuration: expected wirecmd root node")
	}
	if err := plainNode(root, "wirecmd"); err != nil {
		return nil, err
	}
	if len(root.Arguments) != 0 {
		return nil, fmt.Errorf("wirecmd: root does not accept arguments")
	}

	source := &Source{Provenance: provenance(file, "wirecmd")}
	seenServers := make(map[string]struct{}, len(root.Children))
	seenLSPs := make(map[string]struct{}, len(root.Children))
	seenExecs := make(map[string]struct{})
	for _, child := range root.Children {
		switch nodeName(child) {
		case "root":
			if source.Root != nil {
				return nil, fmt.Errorf("wirecmd.root: duplicate root")
			}
			configRoot, err := parseRoot(file, child)
			if err != nil {
				return nil, err
			}
			source.Root = &configRoot
		case "git-root":
			if source.GitRoot != nil {
				return nil, fmt.Errorf("wirecmd.git-root: duplicate git-root")
			}
			gitRoot, err := parseGitRoot(file, child)
			if err != nil {
				return nil, err
			}
			source.GitRoot = &gitRoot
		case "skill-selection-hint":
			if source.SkillSelectionHint != nil {
				return nil, fmt.Errorf("wirecmd.skill-selection-hint: duplicate skill-selection-hint")
			}
			hint, err := parseSkillSelectionHint(file, child)
			if err != nil {
				return nil, err
			}
			source.SkillSelectionHint = hint
		case "secrets":
			if source.Secrets != nil {
				return nil, fmt.Errorf("wirecmd.secrets: duplicate secrets")
			}
			secrets, err := parseSecrets(file, child)
			if err != nil {
				return nil, err
			}
			source.Secrets = &secrets
		case "mcp":
			server, err := parseServer(file, child)
			if err != nil {
				return nil, err
			}
			if _, exists := seenServers[server.Name]; exists {
				return nil, fmt.Errorf("%s: duplicate mcp", server.Path)
			}
			seenServers[server.Name] = struct{}{}
			source.Servers = append(source.Servers, server)
		case "lsp":
			lsp, err := parseLSP(file, child)
			if err != nil {
				return nil, err
			}
			if _, exists := seenLSPs[lsp.Name]; exists {
				return nil, fmt.Errorf("%s: duplicate lsp", lsp.Path)
			}
			seenLSPs[lsp.Name] = struct{}{}
			source.LSPs = append(source.LSPs, lsp)
		case "exec":
			profile, err := parseExec(file, child)
			if err != nil {
				return nil, err
			}
			if _, exists := seenExecs[profile.Name]; exists {
				return nil, fmt.Errorf("%s: duplicate exec", profile.Path)
			}
			seenExecs[profile.Name] = struct{}{}
			source.Execs = append(source.Execs, profile)
		default:
			return nil, fmt.Errorf("wirecmd: unknown child node %q", nodeName(child))
		}
	}
	return source, nil
}

func parseSecrets(file string, node *document.Node) (SecretsSource, error) {
	const path = "wirecmd.secrets"
	if err := plainNode(node, path); err != nil {
		return SecretsSource{}, err
	}
	if len(node.Arguments) != 0 {
		return SecretsSource{}, fmt.Errorf("%s: does not accept arguments", path)
	}

	secrets := SecretsSource{Provenance: provenance(file, path)}
	for _, child := range node.Children {
		switch nodeName(child) {
		case "age":
			if secrets.Age != nil {
				return SecretsSource{}, fmt.Errorf("%s.age: duplicate age", path)
			}
			age, err := parseAgeSecrets(file, child)
			if err != nil {
				return SecretsSource{}, err
			}
			secrets.Age = &age
		default:
			return SecretsSource{}, fmt.Errorf("%s: unknown child node %q", path, nodeName(child))
		}
	}
	return secrets, nil
}

func parseAgeSecrets(file string, node *document.Node) (AgeSecretsSource, error) {
	const path = "wirecmd.secrets.age"
	if err := plainNode(node, path); err != nil {
		return AgeSecretsSource{}, err
	}
	if len(node.Arguments) != 0 {
		return AgeSecretsSource{}, fmt.Errorf("%s: does not accept arguments", path)
	}

	age := AgeSecretsSource{Provenance: provenance(file, path)}
	for _, child := range node.Children {
		if nodeName(child) != "identity" {
			return AgeSecretsSource{}, fmt.Errorf("%s: unknown child node %q", path, nodeName(child))
		}
		identityPath := fmt.Sprintf("%s.identity[%d]", path, len(age.Identities))
		identity, err := parseLiteral(child, identityPath)
		if err != nil {
			return AgeSecretsSource{}, err
		}
		age.Identities = append(age.Identities, AgeIdentity{Path: identity, Provenance: provenance(file, identityPath)})
	}
	return age, nil
}

func parseRoot(file string, node *document.Node) (Root, error) {
	const path = "wirecmd.root"
	if err := plainNode(node, path); err != nil {
		return Root{}, err
	}
	if len(node.Arguments) != 1 || len(node.Children) != 0 {
		return Root{}, fmt.Errorf("%s: expected one path", path)
	}
	value, err := literalText(node.Arguments[0], path)
	if err != nil {
		return Root{}, err
	}
	return Root{Path: value, Provenance: provenance(file, path)}, nil
}

func parseGitRoot(file string, node *document.Node) (GitRoot, error) {
	const path = "wirecmd.git-root"
	if err := plainNode(node, path); err != nil {
		return GitRoot{}, err
	}
	if len(node.Arguments) != 1 || len(node.Children) != 0 {
		return GitRoot{}, fmt.Errorf("%s: expected one boolean", path)
	}
	value := node.Arguments[0]
	if value.Type != "" {
		return GitRoot{}, fmt.Errorf("%s: value annotation %q is not allowed here", path, value.Type)
	}
	enabled, ok := value.Value.(bool)
	if !ok {
		return GitRoot{}, fmt.Errorf("%s: expected a boolean value", path)
	}
	return GitRoot{Enabled: enabled, Provenance: provenance(file, path)}, nil
}

func parseServer(file string, node *document.Node) (ServerSource, error) {
	if err := plainNode(node, "mcp"); err != nil {
		return ServerSource{}, err
	}
	if len(node.Arguments) != 1 {
		return ServerSource{}, fmt.Errorf("wirecmd.mcp: expected one name")
	}
	name, err := literalText(node.Arguments[0], "wirecmd.mcp")
	if err != nil {
		return ServerSource{}, err
	}
	path := serverPath(name)
	server := ServerSource{Name: name, Provenance: provenance(file, path)}

	for _, child := range node.Children {
		switch nodeName(child) {
		case "skill":
			if err := addSkill(file, child, path, &server.Skills); err != nil {
				return ServerSource{}, err
			}
		case "description":
			if server.Description != nil {
				return ServerSource{}, fmt.Errorf("%s.description: duplicate description", path)
			}
			server.Description, err = parseDescription(file, child, path+".description")
			if err != nil {
				return ServerSource{}, err
			}
		case "tool":
			name, description, err := parseToolDescription(file, child, path)
			if err != nil {
				return ServerSource{}, err
			}
			if server.ToolDescriptions == nil {
				server.ToolDescriptions = make(map[string]*Description)
			}
			if _, exists := server.ToolDescriptions[name]; exists {
				return ServerSource{}, fmt.Errorf("%s.tool[%q]: duplicate tool", path, name)
			}
			server.ToolDescriptions[name] = description
		case "scope":
			if server.Scope != nil {
				return ServerSource{}, fmt.Errorf("%s.scope: duplicate scope", path)
			}
			scope, err := parseScope(child, path)
			if err != nil {
				return ServerSource{}, err
			}
			server.Scope = &scope
			server.ScopeProvenance = provenance(file, path+".scope")
		case "stdio":
			if server.Stdio != nil {
				return ServerSource{}, fmt.Errorf("%s.stdio: duplicate stdio", path)
			}
			if server.HTTP != nil {
				return ServerSource{}, fmt.Errorf("%s: stdio and %s are mutually exclusive", path, httpTransportName(server.HTTP.Kind))
			}
			stdio, err := parseStdio(file, child, path)
			if err != nil {
				return ServerSource{}, err
			}
			server.Stdio = &stdio
		case "http", "sse":
			kind := HTTPTransportHTTP
			if nodeName(child) == "sse" {
				kind = HTTPTransportSSE
			}
			if server.HTTP != nil {
				if server.HTTP.Kind == kind {
					return ServerSource{}, fmt.Errorf("%s.%s: duplicate %s", path, httpTransportName(kind), httpTransportName(kind))
				}
				return ServerSource{}, fmt.Errorf("%s: %s and %s are mutually exclusive", path, httpTransportName(server.HTTP.Kind), httpTransportName(kind))
			}
			if server.Stdio != nil {
				return ServerSource{}, fmt.Errorf("%s: stdio and %s are mutually exclusive", path, httpTransportName(kind))
			}
			http, err := parseHTTP(file, child, path, kind)
			if err != nil {
				return ServerSource{}, err
			}
			server.HTTP = &http
		default:
			return ServerSource{}, fmt.Errorf("%s: unknown child node %q", path, nodeName(child))
		}
	}
	return server, nil
}

func parseLSP(file string, node *document.Node) (LSPSource, error) {
	if err := plainNode(node, "lsp"); err != nil {
		return LSPSource{}, err
	}
	if len(node.Arguments) != 1 {
		return LSPSource{}, fmt.Errorf("wirecmd.lsp: expected one name")
	}
	name, err := literalText(node.Arguments[0], "wirecmd.lsp")
	if err != nil {
		return LSPSource{}, err
	}
	path := lspPath(name)
	lsp := LSPSource{Name: name, Provenance: provenance(file, path)}

	for _, child := range node.Children {
		switch nodeName(child) {
		case "skill":
			if err := addSkill(file, child, path, &lsp.Skills); err != nil {
				return LSPSource{}, err
			}
		case "description":
			if lsp.Description != nil {
				return LSPSource{}, fmt.Errorf("%s.description: duplicate description", path)
			}
			lsp.Description, err = parseDescription(file, child, path+".description")
			if err != nil {
				return LSPSource{}, err
			}
		case "scope":
			if lsp.Scope != nil {
				return LSPSource{}, fmt.Errorf("%s.scope: duplicate scope", path)
			}
			scope, err := parseScope(child, path)
			if err != nil {
				return LSPSource{}, err
			}
			lsp.Scope = &scope
			lsp.ScopeProvenance = provenance(file, path+".scope")
		case "implementation-id":
			if lsp.ImplementationID != nil {
				return LSPSource{}, fmt.Errorf("%s.implementation-id: duplicate implementation-id", path)
			}
			implementationID, err := parseLiteral(child, path+".implementation-id")
			if err != nil {
				return LSPSource{}, err
			}
			lsp.ImplementationID = &implementationID
			lsp.ImplementationIDProvenance = provenance(file, path+".implementation-id")
		case "selector":
			selector, err := parseLSPSelector(file, child, path, len(lsp.Selectors))
			if err != nil {
				return LSPSource{}, err
			}
			lsp.Selectors = append(lsp.Selectors, selector)
		case "initialization-options":
			if lsp.InitializationOptions != nil {
				return LSPSource{}, fmt.Errorf("%s.initialization-options: duplicate initialization-options", path)
			}
			value, err := parseInitializationOptions(file, child, path+".initialization-options")
			if err != nil {
				return LSPSource{}, err
			}
			lsp.InitializationOptions = &value
		case "stdio":
			if lsp.Stdio != nil {
				return LSPSource{}, fmt.Errorf("%s.stdio: duplicate stdio", path)
			}
			stdio, err := parseStdio(file, child, path)
			if err != nil {
				return LSPSource{}, err
			}
			lsp.Stdio = &stdio
		default:
			return LSPSource{}, fmt.Errorf("%s: unknown child node %q", path, nodeName(child))
		}
	}
	return lsp, nil
}

func parseInitializationOptions(file string, node *document.Node, path string) (JSONValue, error) {
	if err := plainNode(node, path); err != nil {
		return JSONValue{}, err
	}
	if len(node.Arguments) != 1 || len(node.Children) != 0 {
		return JSONValue{}, fmt.Errorf("%s: expected one JSON string", path)
	}
	argument := node.Arguments[0]
	text, ok := argument.Value.(string)
	if !ok {
		return JSONValue{}, fmt.Errorf("%s: expected one JSON string", path)
	}
	raw := []byte(text)
	if !jsontext.Value(raw).IsValid() {
		return JSONValue{}, fmt.Errorf("%s: invalid JSON value", path)
	}
	value := JSONValue{Raw: append([]byte(nil), raw...), Provenance: provenance(file, path)}
	switch argument.Type {
	case "":
		return value, nil
	case "template":
		if err := jsontemplate.Validate(raw); err != nil {
			return JSONValue{}, fmt.Errorf("%s: invalid template: %v", path, err)
		}
		value.Template = true
		return value, nil
	default:
		return JSONValue{}, fmt.Errorf("%s: unsupported value annotation %q", path, argument.Type)
	}
}

func parseLSPSelector(file string, node *document.Node, lspPath string, index int) (LSPSelector, error) {
	path := fmt.Sprintf("%s.selector[%d]", lspPath, index)
	if node.Type != "" || len(node.Arguments) != 0 || node.Properties.Len() == 0 || len(node.Children) != 0 {
		return LSPSelector{}, fmt.Errorf("%s: expected language-id and optional pattern properties", path)
	}

	selector := LSPSelector{Pattern: "**/*", Provenance: provenance(file, path)}
	seenLanguageID := false
	seenPattern := false
	for name, rawValue := range node.Properties.Unordered() {
		switch name {
		case "language-id":
			if seenLanguageID {
				return LSPSelector{}, fmt.Errorf("%s.language-id: duplicate language-id", path)
			}
			value, err := literalText(rawValue, path+".language-id")
			if err != nil {
				return LSPSelector{}, err
			}
			selector.LanguageID = value
			selector.LanguageIDProvenance = provenance(file, path+".language-id")
			seenLanguageID = true
		case "pattern":
			if seenPattern {
				return LSPSelector{}, fmt.Errorf("%s.pattern: duplicate pattern", path)
			}
			value, err := literalText(rawValue, path+".pattern")
			if err != nil {
				return LSPSelector{}, err
			}
			selector.Pattern = value
			selector.PatternProvenance = provenance(file, path+".pattern")
			seenPattern = true
		default:
			return LSPSelector{}, fmt.Errorf("%s: unknown property %q", path, name)
		}
	}
	if !seenLanguageID {
		return LSPSelector{}, fmt.Errorf("%s.language-id: language-id is required", path)
	}
	if !seenPattern {
		// The catch-all is a deliberate derived value. Point its provenance at
		// the selector node so callers can explain where the effective selector
		// came from without pretending the default was written in KDL.
		selector.PatternProvenance = selector.Provenance
	}
	return selector, nil
}

func parseHTTP(file string, node *document.Node, serverPath string, kind HTTPTransportKind) (HTTPSource, error) {
	path := serverPath + "." + httpTransportName(kind)
	if err := plainNode(node, path); err != nil {
		return HTTPSource{}, err
	}
	if len(node.Arguments) > 1 {
		return HTTPSource{}, fmt.Errorf("%s: expected at most one endpoint", path)
	}
	source := HTTPSource{Kind: kind, Provenance: provenance(file, path)}
	if len(node.Arguments) == 1 {
		endpoint, err := parseProviderValue(node.Arguments[0], provenance(file, path), false)
		if err != nil {
			return HTTPSource{}, err
		}
		source.Endpoint = &endpoint
		source.EndpointProvenance = provenance(file, path)
	}
	seenQuery := make(map[string]struct{})
	seenHeader := make(map[string]struct{})
	for _, child := range node.Children {
		switch nodeName(child) {
		case "query":
			field, err := parseHTTPField(file, child, path, false)
			if err != nil {
				return HTTPSource{}, err
			}
			if _, exists := seenQuery[field.Name]; exists {
				return HTTPSource{}, fmt.Errorf("%s: duplicate query name", field.Path)
			}
			seenQuery[field.Name] = struct{}{}
			source.Query = append(source.Query, field)
		case "header":
			field, err := parseHTTPField(file, child, path, true)
			if err != nil {
				return HTTPSource{}, err
			}
			key := httpFieldKey(field.Name, true)
			if _, exists := seenHeader[key]; exists {
				return HTTPSource{}, fmt.Errorf("%s: duplicate header name", field.Path)
			}
			seenHeader[key] = struct{}{}
			source.Headers = append(source.Headers, field)
		case "oauth":
			if kind == HTTPTransportSSE {
				return HTTPSource{}, fmt.Errorf("%s: oauth is not supported for sse transport", path)
			}
			if source.OAuth != nil {
				return HTTPSource{}, fmt.Errorf("%s.oauth: duplicate oauth", path)
			}
			oauth, err := parseOAuth(file, child, path)
			if err != nil {
				return HTTPSource{}, err
			}
			source.OAuth = &oauth
		default:
			return HTTPSource{}, fmt.Errorf("%s: unknown child node %q", path, nodeName(child))
		}
	}
	return source, nil
}

func parseOAuth(file string, node *document.Node, httpPath string) (OAuthSource, error) {
	path := httpPath + ".oauth"
	if err := plainNode(node, path); err != nil {
		return OAuthSource{}, err
	}
	if len(node.Arguments) != 0 {
		return OAuthSource{}, fmt.Errorf("%s: does not accept arguments", path)
	}

	source := OAuthSource{Provenance: provenance(file, path)}
	for _, child := range node.Children {
		switch nodeName(child) {
		case "client-id":
			if source.ClientID != nil {
				return OAuthSource{}, fmt.Errorf("%s.client-id: duplicate client-id", path)
			}
			value, err := parseSingleProviderValue(file, child, path+".client-id", false)
			if err != nil {
				return OAuthSource{}, err
			}
			source.ClientID = &value
			source.ClientIDProvenance = provenance(file, path+".client-id")
		case "client-secret":
			if source.ClientSecret != nil {
				return OAuthSource{}, fmt.Errorf("%s.client-secret: duplicate client-secret", path)
			}
			value, err := parseSingleValue(file, child, path+".client-secret")
			if err != nil {
				return OAuthSource{}, err
			}
			source.ClientSecret = &value
		case "redirect-uri":
			if source.RedirectURI != nil {
				return OAuthSource{}, fmt.Errorf("%s.redirect-uri: duplicate redirect-uri", path)
			}
			value, err := parseSingleProviderValue(file, child, path+".redirect-uri", false)
			if err != nil {
				return OAuthSource{}, err
			}
			source.RedirectURI = &value
			source.RedirectURIProvenance = provenance(file, path+".redirect-uri")
		default:
			return OAuthSource{}, fmt.Errorf("%s: unknown child node %q", path, nodeName(child))
		}
	}
	return source, nil
}

func parseLiteral(node *document.Node, path string) (string, error) {
	if err := plainNode(node, path); err != nil {
		return "", err
	}
	if len(node.Arguments) != 1 || len(node.Children) != 0 {
		return "", fmt.Errorf("%s: expected one value", path)
	}
	return literalText(node.Arguments[0], path)
}

func parseHTTPField(file string, node *document.Node, httpPath string, header bool) (HTTPField, error) {
	kind := "query"
	if header {
		kind = "header"
	}
	path := httpPath + "." + kind
	if node.Type != "" || len(node.Arguments) != 0 || node.Properties.Len() != 1 || len(node.Children) != 0 {
		return HTTPField{}, fmt.Errorf("%s: expected one named value", path)
	}
	for name, rawValue := range node.Properties.Unordered() {
		entryPath := fmt.Sprintf("%s[%q]", path, name)
		value, err := parseValue(rawValue, provenance(file, entryPath))
		if err != nil {
			return HTTPField{}, err
		}
		return HTTPField{Name: name, Value: value, Provenance: provenance(file, entryPath)}, nil
	}
	return HTTPField{}, fmt.Errorf("%s: expected one named value", path)
}

func parseScope(node *document.Node, serverPath string) (Scope, error) {
	path := serverPath + ".scope"
	if err := plainNode(node, path); err != nil {
		return "", err
	}
	if len(node.Arguments) != 1 || len(node.Children) != 0 {
		return "", fmt.Errorf("%s: expected one value", path)
	}
	scope, err := literalText(node.Arguments[0], path)
	if err != nil {
		return "", err
	}
	return Scope(scope), nil
}

func parseStdio(file string, node *document.Node, serverPath string) (StdioSource, error) {
	path := serverPath + ".stdio"
	if err := plainNode(node, path); err != nil {
		return StdioSource{}, err
	}
	if len(node.Arguments) > 1 {
		return StdioSource{}, fmt.Errorf("%s: expected at most one executable", path)
	}

	stdio := StdioSource{Provenance: provenance(file, path)}
	if len(node.Arguments) == 1 {
		command, err := parseProviderValue(node.Arguments[0], provenance(file, path), false)
		if err != nil {
			return StdioSource{}, err
		}
		stdio.Command = &command
		stdio.CommandProvenance = provenance(file, path)
	}

	if err := parseCommandChildren(file, node.Children, &stdio, false); err != nil {
		return StdioSource{}, err
	}
	return stdio, nil
}

func parseCommandChildren(file string, children []*document.Node, stdio *StdioSource, execProfile bool) error {
	path := stdio.Path
	seenEnv := make(map[string]struct{}, len(children))
	for _, child := range children {
		switch nodeName(child) {
		case "command":
			if !execProfile {
				return fmt.Errorf("%s: unknown child node %q", path, nodeName(child))
			}
			commandPath := path + ".command"
			if stdio.Command != nil {
				return fmt.Errorf("%s: duplicate command", commandPath)
			}
			command, err := parseSingleProviderValue(file, child, commandPath, false)
			if err != nil {
				return err
			}
			stdio.Command = &command
			stdio.CommandProvenance = command.Provenance
		case "arg":
			arg, err := parseSingleProviderValue(file, child, fmt.Sprintf("%s.arg[%d]", path, len(stdio.Args)), !execProfile)
			if err != nil {
				return err
			}
			stdio.Args = append(stdio.Args, arg)
		case "env":
			env, err := parseEnvironment(file, child, path)
			if err != nil {
				return err
			}
			if _, exists := seenEnv[env.Name]; exists {
				return fmt.Errorf("%s: duplicate environment name", env.Path)
			}
			seenEnv[env.Name] = struct{}{}
			stdio.Env = append(stdio.Env, env)
		default:
			return fmt.Errorf("%s: unknown child node %q", path, nodeName(child))
		}
	}
	return nil
}

func parseSingleValue(file string, node *document.Node, path string) (Value, error) {
	if err := plainNode(node, path); err != nil {
		return Value{}, err
	}
	if len(node.Arguments) != 1 || len(node.Children) != 0 {
		return Value{}, fmt.Errorf("%s: expected one value", path)
	}
	return parseValue(node.Arguments[0], provenance(file, path))
}

func parseSingleProviderValue(file string, node *document.Node, path string, secret bool) (Value, error) {
	if err := plainNode(node, path); err != nil {
		return Value{}, err
	}
	if len(node.Arguments) != 1 || len(node.Children) != 0 {
		return Value{}, fmt.Errorf("%s: expected one value", path)
	}
	return parseProviderValue(node.Arguments[0], provenance(file, path), secret)
}

func parseEnvironment(file string, node *document.Node, stdioPath string) (Environment, error) {
	path := stdioPath + ".env"
	if node.Type != "" || len(node.Arguments) != 0 || node.Properties.Len() != 1 || len(node.Children) != 0 {
		return Environment{}, fmt.Errorf("%s: expected one named value", path)
	}
	for name, rawValue := range node.Properties.Unordered() {
		entryPath := fmt.Sprintf("%s[%q]", path, name)
		value, err := parseValue(rawValue, provenance(file, entryPath))
		if err != nil {
			return Environment{}, err
		}
		return Environment{Name: name, Value: value, Provenance: provenance(file, entryPath)}, nil
	}
	return Environment{}, fmt.Errorf("%s: expected one named value", path)
}

func parseValue(value *document.Value, p Provenance) (Value, error) {
	return parseProviderValue(value, p, true)
}

func parseProviderValue(value *document.Value, p Provenance, secret bool) (Value, error) {
	text, ok := value.Value.(string)
	if !ok {
		return Value{}, fmt.Errorf("%s: expected a text value", p.Path)
	}

	switch value.Type {
	case "":
		return Value{Kind: ValueLiteral, Text: text, Provenance: p}, nil
	case "secret":
		if !secret {
			return Value{}, fmt.Errorf("%s: unsupported value annotation %q", p.Path, value.Type)
		}
		if _, err := secretref.ParseReference(text); err != nil {
			return Value{}, fmt.Errorf("%s: secret reference must use SCHEME://LOCATOR", p.Path)
		}
		return Value{Kind: ValueSecretReference, Text: text, Provenance: p}, nil
	case "template":
		if err := contexttmpl.Validate(text); err != nil {
			return Value{}, fmt.Errorf("%s: invalid template: %v", p.Path, err)
		}
		return Value{Kind: ValueTemplate, Text: text, Provenance: p}, nil
	default:
		return Value{}, fmt.Errorf("%s: unsupported value annotation %q", p.Path, value.Type)
	}
}

func plainNode(node *document.Node, path string) error {
	if node.Type != "" || node.Properties.Exist() {
		return fmt.Errorf("%s: annotations and properties are not supported", path)
	}
	return nil
}

func literalText(value *document.Value, path string) (string, error) {
	if value.Type != "" {
		return "", fmt.Errorf("%s: value annotation %q is not allowed here", path, value.Type)
	}
	text, ok := value.Value.(string)
	if !ok {
		return "", fmt.Errorf("%s: expected a text value", path)
	}
	return text, nil
}

func provenance(file, path string) Provenance {
	return Provenance{File: file, Path: path}
}

func nodeName(node *document.Node) string {
	if node == nil || node.Name == nil {
		return ""
	}
	name, _ := node.Name.Value.(string)
	return name
}

func serverPath(name string) string {
	return fmt.Sprintf("wirecmd.mcp[%q]", name)
}

func lspPath(name string) string {
	return fmt.Sprintf("wirecmd.lsp[%q]", name)
}

func httpTransportName(kind HTTPTransportKind) string {
	if kind == HTTPTransportSSE {
		return "sse"
	}
	return "http"
}
