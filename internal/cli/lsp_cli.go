package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/Kaylebor/wirecmd/internal/buildinfo"
	"github.com/Kaylebor/wirecmd/internal/config"
	"github.com/Kaylebor/wirecmd/internal/discovery"
	"github.com/Kaylebor/wirecmd/internal/lspclient"
	secretpkg "github.com/Kaylebor/wirecmd/internal/secrets"
	"github.com/bmatcuk/doublestar/v4"
	"go.lsp.dev/jsonrpc2"
)

const (
	lspDefinition       = "definition"
	lspDeclaration      = "declaration"
	lspTypeDefinition   = "type-definition"
	lspImplementation   = "implementation"
	lspReferences       = "references"
	lspHover            = "hover"
	lspSignatureHelp    = "signature-help"
	lspDiagnostics      = "diagnostics"
	lspDocumentSymbols  = "document-symbols"
	lspWorkspaceSymbols = "workspace-symbols"
	lspStatus           = "status"
)

type lspRequest struct {
	Operation          string
	File               string
	Line               int
	Column             int
	Query              string
	QuerySet           bool
	IncludeDeclaration bool
}

type lspPosition struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

type lspRange struct {
	Start lspPosition `json:"start"`
	End   lspPosition `json:"end"`
}

type lspLocation struct {
	Provider string   `json:"provider"`
	Path     string   `json:"path"`
	Range    lspRange `json:"range"`
}

type lspProviderOutcome struct {
	Name      string     `json:"name"`
	Status    string     `json:"status"`
	Locations *int       `json:"locations,omitempty"`
	Error     *errorBody `json:"error,omitempty"`
}

type lspResult struct {
	Operation string               `json:"operation"`
	File      string               `json:"file"`
	Partial   bool                 `json:"partial"`
	Locations []lspLocation        `json:"locations"`
	Providers []lspProviderOutcome `json:"providers"`
}

type lspEnvelope struct {
	OK  bool      `json:"ok"`
	LSP lspResult `json:"lsp"`
}

type lspHoverContent struct {
	Kind     string `json:"kind"`
	Text     string `json:"text"`
	Language string `json:"language,omitempty"`
}

type lspHoverEntry struct {
	Provider string            `json:"provider"`
	Range    *lspRange         `json:"range,omitempty"`
	Contents []lspHoverContent `json:"contents"`
}

type lspHoverProviderOutcome struct {
	Name   string     `json:"name"`
	Status string     `json:"status"`
	Hovers *int       `json:"hovers,omitempty"`
	Error  *errorBody `json:"error,omitempty"`
}

type lspHoverResult struct {
	Operation string                    `json:"operation"`
	File      string                    `json:"file"`
	Line      int                       `json:"line"`
	Column    int                       `json:"column"`
	Partial   bool                      `json:"partial"`
	Hovers    []lspHoverEntry           `json:"hovers"`
	Providers []lspHoverProviderOutcome `json:"providers"`
}

type lspHoverEnvelope struct {
	OK  bool           `json:"ok"`
	LSP lspHoverResult `json:"lsp"`
}

type lspSignatureDocumentation struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type lspSignatureParameter struct {
	Label         string                     `json:"label"`
	Active        bool                       `json:"active"`
	Documentation *lspSignatureDocumentation `json:"documentation,omitempty"`
}

type lspSignature struct {
	Provider      string                     `json:"provider"`
	Label         string                     `json:"label"`
	Active        bool                       `json:"active"`
	Documentation *lspSignatureDocumentation `json:"documentation,omitempty"`
	Parameters    []lspSignatureParameter    `json:"parameters"`
}

type lspSignatureProviderOutcome struct {
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Signatures *int       `json:"signatures,omitempty"`
	Error      *errorBody `json:"error,omitempty"`
}

type lspSignatureResult struct {
	Operation  string                        `json:"operation"`
	File       string                        `json:"file"`
	Line       int                           `json:"line"`
	Column     int                           `json:"column"`
	Partial    bool                          `json:"partial"`
	Signatures []lspSignature                `json:"signatures"`
	Providers  []lspSignatureProviderOutcome `json:"providers"`
}

type lspSignatureEnvelope struct {
	OK  bool               `json:"ok"`
	LSP lspSignatureResult `json:"lsp"`
}

type lspSymbol struct {
	Provider       string      `json:"provider"`
	Name           string      `json:"name"`
	Kind           int         `json:"kind"`
	KindName       string      `json:"kind_name"`
	Path           string      `json:"path"`
	Range          lspRange    `json:"range"`
	SelectionRange *lspRange   `json:"selection_range,omitempty"`
	Detail         string      `json:"detail,omitempty"`
	ContainerName  string      `json:"container_name,omitempty"`
	Deprecated     bool        `json:"deprecated,omitempty"`
	Children       []lspSymbol `json:"children,omitempty"`
}

type lspSymbolProviderOutcome struct {
	Name    string     `json:"name"`
	Status  string     `json:"status"`
	Symbols *int       `json:"symbols,omitempty"`
	Error   *errorBody `json:"error,omitempty"`
}

type lspSymbolResult struct {
	Operation string                     `json:"operation"`
	File      string                     `json:"file,omitempty"`
	Workspace string                     `json:"workspace,omitempty"`
	Query     *string                    `json:"query,omitempty"`
	Partial   bool                       `json:"partial"`
	Symbols   []lspSymbol                `json:"symbols"`
	Providers []lspSymbolProviderOutcome `json:"providers"`
}

type lspSymbolEnvelope struct {
	OK  bool            `json:"ok"`
	LSP lspSymbolResult `json:"lsp"`
}

type lspStatusSelector struct {
	LanguageID string `json:"language_id"`
	Pattern    string `json:"pattern"`
	Matched    *bool  `json:"matched,omitempty"`
}

type lspRuntimeStatus struct {
	Status        string                  `json:"status"`
	ServerName    string                  `json:"server_name,omitempty"`
	ServerVersion string                  `json:"server_version,omitempty"`
	Capabilities  *lspclient.Capabilities `json:"capabilities,omitempty"`
}

type lspDefinitionStatus struct {
	Name             string              `json:"name"`
	Scope            string              `json:"scope"`
	Root             string              `json:"root"`
	ImplementationID string              `json:"implementation_id,omitempty"`
	Executable       string              `json:"executable"`
	Selectors        []lspStatusSelector `json:"selectors"`
	Runtime          lspRuntimeStatus    `json:"runtime"`
}

type lspStatusResult struct {
	Operation string                `json:"operation"`
	Workspace string                `json:"workspace"`
	File      string                `json:"file,omitempty"`
	Providers []lspDefinitionStatus `json:"providers"`
}

type lspStatusEnvelope struct {
	OK  bool            `json:"ok"`
	LSP lspStatusResult `json:"lsp"`
}

type lspMatch struct {
	Definition config.LSP
	LanguageID string
	Context    providerRuntimeContext
}

type lspProviderRun struct {
	Locations           []lspclient.Location
	Hovers              []lspclient.Hover
	Signatures          []lspclient.Signature
	Symbols             []lspclient.Symbol
	Diagnostics         []lspclient.Diagnostic
	Err                 *appError
	Unsupported         bool
	OmitLocationsCount  bool
	OmitHoversCount     bool
	OmitSignaturesCount bool
	OmitSymbolsCount    bool
}

func isLSPNavigation(operation string) bool {
	switch operation {
	case lspDefinition, lspDeclaration, lspTypeDefinition, lspImplementation, lspReferences:
		return true
	default:
		return false
	}
}

func isLSPInspection(operation string) bool {
	switch operation {
	case lspHover, lspSignatureHelp, lspDocumentSymbols, lspWorkspaceSymbols, lspDiagnostics:
		return true
	default:
		return false
	}
}

func isLSPFileOperation(operation string) bool {
	return isLSPNavigation(operation) || operation == lspHover || operation == lspSignatureHelp || operation == lspDocumentSymbols || operation == lspDiagnostics
}

func isLSPPositionOperation(operation string) bool {
	return isLSPNavigation(operation) || operation == lspHover || operation == lspSignatureHelp
}

// parseLSPCommand reserves only bare native forms. JSON input modes remain
// structural escapes for an MCP server named lsp.
func parseLSPCommand(positionals []string, opts options) (lspRequest, *appError, bool) {
	if len(positionals) < 2 || positionals[0] != "lsp" || opts.jsonSet || opts.stdin {
		return lspRequest{}, nil, false
	}
	operation := positionals[1]
	if !isLSPNavigation(operation) && !isLSPInspection(operation) && operation != lspStatus {
		return lspRequest{}, nil, false
	}
	flags := flag.NewFlagSet("wirecmd lsp "+operation, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var file string
	var line, column int
	var lineSet, columnSet bool
	var query string
	var querySet bool
	var includeDeclaration bool
	flags.StringVar(&file, "file", "", "source file")
	if isLSPPositionOperation(operation) {
		flags.Func("line", "one-based line", func(value string) error {
			parsed, err := parsePositiveLSPPosition("line", value)
			if err == nil {
				line, lineSet = parsed, true
			}
			return err
		})
		flags.Func("column", "one-based column", func(value string) error {
			parsed, err := parsePositiveLSPPosition("column", value)
			if err == nil {
				column, columnSet = parsed, true
			}
			return err
		})
	}
	if operation == lspWorkspaceSymbols {
		flags.Func("query", "workspace symbol query", func(value string) error {
			query, querySet = value, true
			return nil
		})
	}
	if operation == lspReferences {
		flags.BoolVar(&includeDeclaration, "include-declaration", false, "include declarations")
	}
	usage := "use wirecmd lsp " + operation
	if isLSPPositionOperation(operation) {
		usage += " --file PATH --line N --column N"
	} else if isLSPFileOperation(operation) {
		usage += " --file PATH"
	} else if operation == lspWorkspaceSymbols {
		usage += " --query TEXT"
	}
	if err := flags.Parse(positionals[2:]); err != nil {
		return lspRequest{}, invocationError("lsp_"+strings.ReplaceAll(operation, "-", "_")+"_flags", err.Error(), usage), true
	}
	if flags.NArg() != 0 {
		return lspRequest{}, invocationError("lsp_"+strings.ReplaceAll(operation, "-", "_")+"_arguments", operation+" does not accept positional arguments", usage), true
	}
	if isLSPFileOperation(operation) {
		if file == "" {
			return lspRequest{}, invocationError("lsp_file_required", operation+" requires a non-empty --file", "supply --file PATH"), true
		}
	}
	if isLSPPositionOperation(operation) {
		if !lineSet {
			return lspRequest{}, invocationError("lsp_line_required", operation+" requires --line", "supply a one-based --line N"), true
		}
		if !columnSet {
			return lspRequest{}, invocationError("lsp_column_required", operation+" requires --column", "supply a one-based --column N"), true
		}
	}
	if operation == lspWorkspaceSymbols && !querySet {
		return lspRequest{}, invocationError("lsp_query_required", operation+" requires --query", "supply --query TEXT; an explicit empty query is allowed"), true
	}
	return lspRequest{Operation: operation, File: file, Line: line, Column: column, Query: query, QuerySet: querySet, IncludeDeclaration: includeDeclaration}, nil, true
}

func parsePositiveLSPPosition(name, value string) (int, error) {
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 || uint64(parsed) > math.MaxUint32 {
		return 0, fmt.Errorf("--%s must be a positive integer", name)
	}
	return parsed, nil
}

func lspHelp(positionals []string, opts options) (helpText, *appError, bool) {
	if len(positionals) == 0 || positionals[0] != "lsp" {
		return "", nil, false
	}
	if opts.jsonSet || opts.stdin {
		return "", invocationError("input_with_help", "--json and --stdin cannot be used with --help", "request help without a tool input mode"), true
	}
	if len(positionals) == 1 {
		return helpText(lspHelpText()), nil, true
	}
	if len(positionals) == 2 && (isLSPNavigation(positionals[1]) || isLSPInspection(positionals[1]) || positionals[1] == lspStatus) {
		return helpText(lspOperationHelpText(positionals[1])), nil, true
	}
	return "", nil, false
}

func lspHelpText() string {
	return `Native LSP operations:
  wirecmd [client flags] lsp definition --file PATH --line N --column N
  wirecmd [client flags] lsp declaration --file PATH --line N --column N
  wirecmd [client flags] lsp type-definition --file PATH --line N --column N
  wirecmd [client flags] lsp implementation --file PATH --line N --column N
  wirecmd [client flags] lsp references [--include-declaration] --file PATH --line N --column N
  wirecmd [client flags] lsp hover --file PATH --line N --column N
  wirecmd [client flags] lsp signature-help --file PATH --line N --column N
  wirecmd [client flags] lsp document-symbols --file PATH
  wirecmd [client flags] lsp diagnostics --file PATH
  wirecmd [client flags] lsp workspace-symbols --query TEXT
  wirecmd [client flags] lsp status [--file PATH]

Wirecmd routes file operations to every configured LSP selector matching the
file; workspace-symbols queries every configured provider.
Normal calls retain sessions through the daemon; --direct uses one-shot
processes. The bare lsp command is native help. Use wirecmd mcp lsp to reach a
configured MCP server named lsp. LSP definitions may pass one strict JSON
initialization-options value; status never displays that document.
`
}

func lspOperationHelpText(operation string) string {
	if operation == lspStatus {
		return "Inspect configured LSP providers without starting them.\n\nUsage:\n  wirecmd [client flags] lsp status [--file PATH]\n"
	}
	if operation == lspDiagnostics {
		return "Pull diagnostics for an on-disk file through matching providers that advertise support.\n\nUsage:\n  wirecmd [client flags] lsp diagnostics --file PATH\n\nPATH resolves from the caller CWD. Set server-specific opt-ins in\ninitialization-options. A successful empty report returns diagnostics: [].\n"
	}
	if operation == lspDocumentSymbols {
		return "Inspect document symbols through every matching capable provider.\n\nUsage:\n  wirecmd [client flags] lsp document-symbols --file PATH\n\nPATH resolves from the caller CWD.\n"
	}
	if operation == lspWorkspaceSymbols {
		return "Search workspace symbols through every configured capable provider.\n\nUsage:\n  wirecmd [client flags] lsp workspace-symbols --query TEXT\n\nThe query is required, may be empty, and is passed unchanged.\n"
	}
	if operation == lspSignatureHelp {
		return "Inspect callable signatures through every matching capable provider.\n\nUsage:\n  wirecmd [client flags] lsp signature-help --file PATH --line N --column N\n\nPATH resolves from the caller CWD; line and column are one-based.\n"
	}
	extra := ""
	if operation == lspReferences {
		extra = " [--include-declaration]"
	}
	return fmt.Sprintf("Run LSP %s through every matching capable provider.\n\nUsage:\n  wirecmd [client flags] lsp %s%s --file PATH --line N --column N\n\nPATH resolves from the caller CWD; line and column are one-based.\n", operation, operation, extra)
}

var executeLSPCommand = runLSPCommand

func runLSPCommand(ctx context.Context, opts options, request lspRequest, _ io.Reader, errOut io.Writer) (any, *appError) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, transportError("caller_cwd_unavailable", err.Error(), "run Wirecmd from an accessible working directory")
	}
	sourceContext, appErr := resolveConfigContext(cwd, opts.configs)
	if appErr != nil {
		return nil, appErr
	}
	cwd = sourceContext.CWD
	var client *daemonClient
	if !opts.direct {
		client, appErr = openDaemonClient(ctx)
		if appErr != nil {
			return nil, appErr
		}
		defer client.Close()
	}
	loaded, err := loadContextConfig(sourceContext)
	if err != nil {
		return nil, configurationError("config_invalid", err.Error(), "correct the supplied KDL configuration")
	}
	cfg := loaded.Config
	if len(cfg.LSPs) == 0 {
		return nil, configurationError("lsp_not_configured", "the effective workspace configuration has no LSP definition", "add a workspace lsp block with at least one selector")
	}
	providerContext, contextErr := resolveInvocationContext(ctx, sourceContext, loaded)
	if contextErr != nil {
		return nil, contextErr
	}
	workspace := providerContext.ProjectRoot
	file := request.File
	if file != "" {
		if !filepath.IsAbs(file) {
			file = filepath.Join(cwd, file)
		}
		file = canonicalPath(file)
	}
	if request.Operation == lspStatus {
		definitions, materializeErr := materializeLSPStatusDefinitions(cfg.LSPs, providerContext)
		if materializeErr != nil {
			return nil, materializeErr
		}
		if opts.direct {
			return makeLSPStatusEnvelope(definitions, providerContext, file, nil), nil
		}
		rpc := daemonRequest{Operation: statusLSP, CWD: cwd, ProjectRoot: workspace, GlobalRoot: providerContext.GlobalRoot, StateRoot: daemonStateRoot(), TrustedBoundary: providerContext.TrustedBoundary, WorkspaceConfig: providerContext.WorkspaceConfig, WorkspaceDirectory: providerContext.WorkspaceDirectory, Configs: providerContext.Configs, Discovered: providerContext.Discovered, Fingerprint: daemonConfigurationFingerprint(loaded), LSPFile: file, LSPOperation: lspStatus}
		result, callErr, _ := daemonRequestCallWithClient(client, rpc, errOut)
		return result, callErr
	}
	var matches []lspMatch
	if request.Operation == lspWorkspaceSymbols {
		matches, appErr = allLSPDefinitionsForContext(cfg.LSPs, providerContext)
	} else {
		matches, appErr = matchLSPDefinitionsForContext(cfg.LSPs, providerContext, file)
	}
	if appErr != nil {
		return nil, appErr
	}
	matches, appErr = materializeLSPMatches(matches, providerContext)
	if appErr != nil {
		return nil, appErr
	}
	if appErr := validateLSPRequestInput(file, request, matches); appErr != nil {
		return nil, appErr
	}
	scopeMatches := lspMatchesByScope(matches)
	secretScopes := make(map[string]secretScopeInput, len(scopeMatches))
	for _, scope := range lspScopeOrder(scopeMatches) {
		scopedMatches := scopeMatches[scope]
		selectedValues := lspSecretValues(scopedMatches)
		secretStores, storesErr := selectedSecretStores(cwd, providerContext.Configs, providerContext.Discovered, scope, providerContext.GlobalRoot, selectedValues)
		if storesErr != nil {
			return nil, storesErr
		}
		secretScopes[string(scope)] = secretScopeInput{EnvSecrets: selectedLSPMatchesSecretInputs(scopedMatches, os.LookupEnv), SecretStores: secretStores}
	}
	if !opts.direct {
		daemonOperation := inspectLSP
		if isLSPNavigation(request.Operation) {
			daemonOperation = navigateLSP
		}
		rpc := daemonRequest{Operation: daemonOperation, CWD: cwd, ProjectRoot: workspace, GlobalRoot: providerContext.GlobalRoot, StateRoot: daemonStateRoot(), TrustedBoundary: providerContext.TrustedBoundary, WorkspaceConfig: providerContext.WorkspaceConfig, WorkspaceDirectory: providerContext.WorkspaceDirectory, Configs: providerContext.Configs, Discovered: providerContext.Discovered, Fingerprint: daemonConfigurationFingerprint(loaded), Execution: matchedLSPExecutionFingerprint(matches, nil, workspace, cfg.Secrets), SecretScopes: secretScopes, LSPFile: file, LSPLine: request.Line, LSPColumn: request.Column, LSPQuery: request.Query, LSPQuerySet: request.QuerySet, LSPOperation: request.Operation, LSPIncludeDeclaration: request.IncludeDeclaration}
		result, callErr, _ := daemonRequestCallWithClient(client, rpc, errOut)
		return result, callErr
	}
	resolvedByScope := make(map[config.Scope]resolvedSecretSet, len(scopeMatches))
	ageSession := secretpkg.NewAgeSession()
	for _, scope := range lspScopeOrder(scopeMatches) {
		scopedMatches := scopeMatches[scope]
		input := secretScopes[string(scope)]
		resolved, resolveErr := resolveSelectedSecretsWithAgeSession(ctx, scope, cfg.Secrets, input.SecretStores, providerContext.Discovered && scope == config.ScopeWorkspace, nil, lspSecretValues(scopedMatches), os.LookupEnv, ageSession)
		if resolveErr != nil {
			return nil, resolveErr
		}
		resolvedByScope[scope] = resolved
	}
	return runDirectLSPMatches(ctx, workspace, file, request, matches, resolvedByScope, errOut)
}

func lspMatchesByScope(matches []lspMatch) map[config.Scope][]lspMatch {
	grouped := make(map[config.Scope][]lspMatch)
	for _, match := range matches {
		scope := normalizedScope(match.Definition.Scope)
		grouped[scope] = append(grouped[scope], match)
	}
	return grouped
}

func lspScopeOrder(grouped map[config.Scope][]lspMatch) []config.Scope {
	order := make([]config.Scope, 0, 2)
	for _, scope := range []config.Scope{config.ScopeWorkspace, config.ScopeGlobal} {
		if len(grouped[scope]) != 0 {
			order = append(order, scope)
		}
	}
	return order
}

func allLSPDefinitions(definitions []config.LSP) []lspMatch {
	matches := make([]lspMatch, len(definitions))
	for index, definition := range definitions {
		matches[index] = lspMatch{Definition: definition}
	}
	return matches
}

func allLSPDefinitionsForContext(definitions []config.LSP, context invocationContext) ([]lspMatch, *appError) {
	matches := make([]lspMatch, len(definitions))
	for index, definition := range definitions {
		runtimeContext, appErr := lspRuntimeContext(definition, context)
		if appErr != nil {
			return nil, appErr
		}
		matches[index] = lspMatch{Definition: definition, Context: runtimeContext}
	}
	return matches, nil
}

func validateLSPRequestInput(file string, request lspRequest, matches []lspMatch) *appError {
	for _, match := range matches {
		var err error
		switch {
		case isLSPPositionOperation(request.Operation):
			_, err = lspclient.PrepareTarget(file, uint32(request.Line), uint32(request.Column), match.LanguageID)
		case isLSPFileOperation(request.Operation):
			_, err = lspclient.PrepareDocument(file, match.LanguageID)
		}
		if err != nil {
			return lspOperationError(err, request.Operation)
		}
	}
	return nil
}

func lspConfigPaths(cwd string, configured []string) ([]string, bool, *appError) {
	if len(configured) != 0 {
		paths, err := absoluteConfigPaths(cwd, configured)
		if err != nil {
			return nil, false, configurationError("config_path_invalid", err.Error(), "supply valid configuration paths")
		}
		return paths, false, nil
	}
	paths, err := discovery.Paths(cwd)
	if err == nil {
		return paths, true, nil
	}
	var untrusted *discovery.UntrustedError
	var notFound *discovery.NotFoundError
	switch {
	case errors.As(err, &untrusted):
		return nil, true, userActionError("workspace_untrusted", err.Error(), "run wirecmd config trust "+shellQuote(untrusted.Workspace))
	case errors.As(err, &notFound):
		return nil, true, configurationError("config_not_found", err.Error(), "create a global config.kdl or trusted workspace .wirecmd/config.kdl, or supply --config PATH")
	default:
		return nil, true, configurationError("config_discovery_failed", err.Error(), "check Wirecmd configuration and trust state")
	}
}

func loadLSPConfig(paths []string, discovered bool) (*config.Config, error) {
	if discovered {
		return config.LoadEffectiveDiscovered(paths)
	}
	return config.LoadEffective(paths)
}

func effectiveLSPWorkspace(root *config.Root, cwd string) string {
	if root != nil {
		return resolveRoot(*root)
	}
	return cwd
}

func matchLSPDefinitions(definitions []config.LSP, workspace, file string) ([]lspMatch, *appError) {
	return matchLSPDefinitionsForContext(definitions, invocationContext{ProjectRoot: workspace}, file)
}

func matchLSPDefinitionsForContext(definitions []config.LSP, context invocationContext, file string) ([]lspMatch, *appError) {
	matches := make([]lspMatch, 0)
	for _, definition := range definitions {
		root := providerRootForScope(definition.Scope, context)
		if root == "" {
			continue
		}
		relative, err := filepath.Rel(root, file)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		runtimeContext, appErr := lspRuntimeContext(definition, context)
		if appErr != nil {
			return nil, appErr
		}
		relative = filepath.ToSlash(relative)
		languageID := ""
		for _, selector := range definition.Selectors {
			matched, _ := doublestar.Match(selector.Pattern, relative)
			if !matched {
				continue
			}
			if languageID != "" && languageID != selector.LanguageID {
				return nil, configurationError("lsp_selector_ambiguous", fmt.Sprintf("LSP %q matches %q with language IDs %q and %q", definition.Name, relative, languageID, selector.LanguageID), "make matching selectors for one provider use the same language-id")
			}
			languageID = selector.LanguageID
		}
		if languageID != "" {
			matches = append(matches, lspMatch{Definition: definition, LanguageID: languageID, Context: runtimeContext})
		}
	}
	if len(matches) == 0 {
		return nil, configurationError("lsp_no_matching_provider", fmt.Sprintf("no configured LSP selector matches %q", file), "add or correct a selector pattern for this file")
	}
	return matches, nil
}

func selectedLSPSecretInputs(definition config.LSP, lookup func(string) (string, bool)) map[string]secretInput {
	return selectedStdioSecretInputs(definition.Stdio, lookup)
}

func selectedStdioSecretInputs(stdio config.Stdio, lookup func(string) (string, bool)) map[string]secretInput {
	result := map[string]secretInput{}
	add := func(value config.Value) {
		if !value.IsSecret() {
			return
		}
		name, env := isEnvReference(value.Text)
		if !env {
			return
		}
		if _, exists := result[name]; exists {
			return
		}
		resolved, present := lookup(name)
		result[name] = secretInput{Present: present, Value: resolved}
	}
	for _, value := range stdio.Args {
		add(value)
	}
	for _, assignment := range stdio.Env {
		add(assignment.Value)
	}
	return result
}

func selectedLSPMatchesSecretInputs(matches []lspMatch, lookup func(string) (string, bool)) map[string]secretInput {
	result := map[string]secretInput{}
	for _, match := range matches {
		for name, value := range selectedLSPSecretInputs(match.Definition, lookup) {
			result[name] = value
		}
	}
	return result
}

func runDirectLSPMatches(ctx context.Context, workspace, file string, request lspRequest, matches []lspMatch, resolvedByScope map[config.Scope]resolvedSecretSet, errOut io.Writer) (any, *appError) {
	results := make([]lspProviderRun, len(matches))
	var wait sync.WaitGroup
	var stderrMu sync.Mutex
	lockedErr := writerFunc(func(p []byte) (int, error) {
		stderrMu.Lock()
		defer stderrMu.Unlock()
		return errOut.Write(p)
	})
	for index, match := range matches {
		wait.Add(1)
		go func(index int, match lspMatch) {
			defer wait.Done()
			scope := normalizedScope(match.Definition.Scope)
			lookup := resolvedByScope[scope].lookup
			command, secrets, appErr := makeStdioCommand(match.Definition.Stdio, nil, match.Context.Root, lookup)
			if appErr != nil {
				results[index].Err = appErr
				return
			}
			redactor := newRedactor(secrets, lockedErr)
			protectLSPInitializationOptions(redactor, match.Definition)
			defer redactor.FlushTo(lockedErr)
			session, err := lspclient.Start(ctx, lspclient.Command{Path: command.Path, Args: command.Args[1:], Env: command.Env, Dir: command.Dir, Stderr: redactor}, match.Context.Root, buildinfo.Version(), initializationOptions(match.Definition))
			if err != nil {
				results[index].Err = sanitizeLSPError(lspOperationError(err, "initialize").redacted(redactor), match.Definition, "initialize")
				return
			}
			defer session.Close()
			err = callLSPRequest(ctx, session, file, request, match.LanguageID, &results[index])
			if errors.Is(err, lspclient.ErrCapabilityUnavailable) {
				results[index].Unsupported = true
				return
			}
			if err != nil {
				results[index].Err = sanitizeLSPError(lspOperationError(err, request.Operation).redacted(redactor), match.Definition, request.Operation)
				return
			}
			redactLSPProviderRun(&results[index], redactor)
		}(index, match)
	}
	wait.Wait()
	return aggregateLSPRequestResults(request, workspace, file, matches, results)
}

func initializationOptions(definition config.LSP) []byte {
	if definition.InitializationOptions == nil {
		return nil
	}
	return definition.InitializationOptions.Raw
}

func protectLSPInitializationOptions(redactor *redactor, definition config.LSP) {
	if definition.InitializationOptions != nil {
		redactor.ProtectJSON(definition.InitializationOptions.Raw)
	}
}

func sanitizeLSPError(appErr *appError, definition config.LSP, operation string) *appError {
	if appErr == nil || definition.InitializationOptions == nil {
		return appErr
	}
	providerFailureCode := "lsp_" + strings.ReplaceAll(operation, "-", "_") + "_failed"
	result := *appErr
	if appErr.code == providerFailureCode {
		result.message = "the LSP provider failed during " + operation
		result.action = "inspect the language server independently, correct its configuration, then retry"
		result.details = nil
		return &result
	}
	switch appErr.code {
	case "lsp_encoding_unsupported":
		result.message = "the LSP server selected an unsupported position encoding"
	case "lsp_result_unsupported":
		result.message = "the LSP server returned an unsupported result"
	case "lsp_server_request_unsupported":
		result.message = "the LSP server made an unsupported client request"
	default:
		return appErr
	}
	result.details = nil
	return &result
}

func redactLSPProviderRun(result *lspProviderRun, redactor *redactor) {
	locations := result.Locations[:0]
	for locationIndex := range result.Locations {
		location := &result.Locations[locationIndex]
		if protectedLSPRange(location.Range, redactor) {
			continue
		}
		location.Path = redactor.RedactPath(location.Path)
		locations = append(locations, *location)
	}
	result.Locations = locations
	hovers := result.Hovers[:0]
	for hoverIndex := range result.Hovers {
		hover := &result.Hovers[hoverIndex]
		if hover.Range != nil && protectedLSPRange(*hover.Range, redactor) {
			continue
		}
		for contentIndex := range hover.Content {
			content := &hover.Content[contentIndex]
			content.Kind = redactor.Redact(content.Kind)
			content.Text = redactor.Redact(content.Text)
			content.Language = redactor.Redact(content.Language)
		}
		hovers = append(hovers, *hover)
	}
	result.Hovers = hovers
	signatures := result.Signatures[:0]
	for signatureIndex := range result.Signatures {
		signature := &result.Signatures[signatureIndex]
		if protectedLSPSignature(*signature, redactor) {
			continue
		}
		signature.Label = redactor.Redact(signature.Label)
		if signature.Documentation != nil {
			signature.Documentation.Kind = redactor.Redact(signature.Documentation.Kind)
			signature.Documentation.Text = redactor.Redact(signature.Documentation.Text)
		}
		for parameterIndex := range signature.Parameters {
			parameter := &signature.Parameters[parameterIndex]
			parameter.Label = redactor.Redact(parameter.Label)
			if parameter.Documentation != nil {
				parameter.Documentation.Kind = redactor.Redact(parameter.Documentation.Kind)
				parameter.Documentation.Text = redactor.Redact(parameter.Documentation.Text)
			}
		}
		signatures = append(signatures, *signature)
	}
	result.Signatures = signatures
	symbols := result.Symbols[:0]
	for symbolIndex := range result.Symbols {
		symbol := &result.Symbols[symbolIndex]
		if protectedLSPSymbol(*symbol, redactor) {
			continue
		}
		redactLSPSymbol(symbol, redactor)
		symbols = append(symbols, *symbol)
	}
	result.Symbols = symbols
	result.Diagnostics = redactLSPDiagnostics(result.Diagnostics, redactor)
	result.OmitLocationsCount = redactor.matchesProtectedJSONInt(len(result.Locations))
	result.OmitHoversCount = redactor.matchesProtectedJSONInt(len(result.Hovers))
	result.OmitSignaturesCount = redactor.matchesProtectedJSONInt(len(result.Signatures))
	result.OmitSymbolsCount = redactor.matchesProtectedJSONInt(len(result.Symbols))
}

func visibleLSPCount(value int, omit bool) *int {
	if omit {
		return nil
	}
	return &value
}

func protectedLSPRange(value lspclient.Range, redactor *redactor) bool {
	return redactor.matchesProtectedJSONUint32(value.Start.Line) ||
		redactor.matchesProtectedJSONUint32(value.Start.Column) ||
		redactor.matchesProtectedJSONUint32(value.End.Line) ||
		redactor.matchesProtectedJSONUint32(value.End.Column)
}

func protectedLSPSignature(value lspclient.Signature, redactor *redactor) bool {
	if redactor.matchesProtectedJSONScalar(value.Active) {
		return true
	}
	for _, parameter := range value.Parameters {
		if redactor.matchesProtectedJSONScalar(parameter.Active) {
			return true
		}
	}
	return false
}

func protectedLSPSymbol(value lspclient.Symbol, redactor *redactor) bool {
	return redactor.matchesProtectedJSONUint32(value.Kind) ||
		redactor.matchesProtectedJSONScalar(value.Deprecated) ||
		protectedLSPRange(value.Range, redactor) ||
		value.SelectionRange != nil && protectedLSPRange(*value.SelectionRange, redactor)
}

func redactLSPSymbol(symbol *lspclient.Symbol, redactor *redactor) {
	symbol.Name = redactor.Redact(symbol.Name)
	symbol.KindName = redactor.Redact(symbol.KindName)
	symbol.Path = redactor.RedactPath(symbol.Path)
	if symbol.Detail != nil {
		value := redactor.Redact(*symbol.Detail)
		symbol.Detail = &value
	}
	if symbol.ContainerName != nil {
		value := redactor.Redact(*symbol.ContainerName)
		symbol.ContainerName = &value
	}
	children := symbol.Children[:0]
	for index := range symbol.Children {
		child := &symbol.Children[index]
		if protectedLSPSymbol(*child, redactor) {
			continue
		}
		redactLSPSymbol(child, redactor)
		children = append(children, *child)
	}
	symbol.Children = children
}

func callLSPRequest(ctx context.Context, session *lspclient.Session, file string, request lspRequest, languageID string, result *lspProviderRun) error {
	switch request.Operation {
	case lspHover:
		target, err := lspclient.PrepareTarget(file, uint32(request.Line), uint32(request.Column), languageID)
		if err != nil {
			return err
		}
		result.Hovers, err = session.Hover(ctx, target)
		return err
	case lspSignatureHelp:
		target, err := lspclient.PrepareTarget(file, uint32(request.Line), uint32(request.Column), languageID)
		if err != nil {
			return err
		}
		result.Signatures, err = session.SignatureHelp(ctx, target)
		return err
	case lspDocumentSymbols, lspDiagnostics:
		target, err := lspclient.PrepareDocument(file, languageID)
		if err != nil {
			return err
		}
		if request.Operation == lspDiagnostics {
			result.Diagnostics, err = session.Diagnostics(ctx, target)
			return err
		}
		result.Symbols, err = session.DocumentSymbols(ctx, target)
		return err
	case lspWorkspaceSymbols:
		var err error
		result.Symbols, err = session.WorkspaceSymbols(ctx, request.Query)
		return err
	default:
		target, err := lspclient.PrepareTarget(file, uint32(request.Line), uint32(request.Column), languageID)
		if err != nil {
			return err
		}
		result.Locations, err = callLSPNavigation(ctx, session, target, request.Operation, request.IncludeDeclaration)
		return err
	}
}

func aggregateLSPRequestResults(request lspRequest, workspace, file string, matches []lspMatch, results []lspProviderRun) (any, *appError) {
	switch request.Operation {
	case lspHover:
		return aggregateLSPHoverResults(request, file, matches, results)
	case lspSignatureHelp:
		return aggregateLSPSignatureResults(request, file, matches, results)
	case lspDiagnostics:
		return aggregateLSPDiagnostics(file, matches, results)
	case lspDocumentSymbols, lspWorkspaceSymbols:
		return aggregateLSPSymbolResults(request, workspace, file, matches, results)
	default:
		return aggregateLSPResults(request.Operation, file, matches, results)
	}
}

func aggregateLSPSignatureResults(request lspRequest, file string, matches []lspMatch, results []lspProviderRun) (any, *appError) {
	outcomes := make([]lspSignatureProviderOutcome, len(matches))
	signatures := make([]lspSignature, 0)
	successes, failures := 0, 0
	var firstErr *appError
	for index, match := range matches {
		outcome := lspSignatureProviderOutcome{Name: match.Definition.Name}
		switch {
		case results[index].Unsupported:
			outcome.Status = "unsupported"
		case results[index].Err != nil:
			outcome.Status = "failed"
			outcome.Error = bodyFromAppError(results[index].Err)
			failures++
			if firstErr == nil {
				firstErr = results[index].Err
			}
		default:
			outcome.Status = "ok"
			outcome.Signatures = visibleLSPCount(len(results[index].Signatures), results[index].OmitSignaturesCount)
			successes++
			for _, signature := range results[index].Signatures {
				signatures = append(signatures, cliLSPSignature(match.Definition.Name, signature))
			}
		}
		outcomes[index] = outcome
	}
	if successes > 0 {
		return lspSignatureEnvelope{OK: true, LSP: lspSignatureResult{Operation: request.Operation, File: file, Line: request.Line, Column: request.Column, Partial: failures > 0, Signatures: signatures, Providers: outcomes}}, nil
	}
	if firstErr == nil {
		firstErr = protocolError("lsp_capability_unavailable", "no matching LSP provider advertises the requested operation", "configure a matching LSP that supports textDocument/signatureHelp")
	}
	firstErr.details = map[string]any{"providers": outcomes}
	return nil, firstErr
}

type writerFunc func([]byte) (int, error)

func (fn writerFunc) Write(p []byte) (int, error) { return fn(p) }

func callLSPNavigation(ctx context.Context, session *lspclient.Session, target *lspclient.DefinitionTarget, operation string, includeDeclaration bool) ([]lspclient.Location, error) {
	switch operation {
	case lspDefinition:
		return session.Definition(ctx, target)
	case lspDeclaration:
		return session.Declaration(ctx, target)
	case lspTypeDefinition:
		return session.TypeDefinition(ctx, target)
	case lspImplementation:
		return session.Implementation(ctx, target)
	case lspReferences:
		return session.References(ctx, target, includeDeclaration)
	default:
		return nil, fmt.Errorf("unsupported LSP operation %q", operation)
	}
}

func aggregateLSPResults(operation, file string, matches []lspMatch, results []lspProviderRun) (any, *appError) {
	outcomes := make([]lspProviderOutcome, len(matches))
	locations := make([]lspLocation, 0)
	successes, failures := 0, 0
	var firstErr *appError
	for index, match := range matches {
		outcome := lspProviderOutcome{Name: match.Definition.Name}
		switch {
		case results[index].Unsupported:
			outcome.Status = "unsupported"
		case results[index].Err != nil:
			outcome.Status = "failed"
			outcome.Error = bodyFromAppError(results[index].Err)
			failures++
			if firstErr == nil {
				firstErr = results[index].Err
			}
		default:
			outcome.Status = "ok"
			outcome.Locations = visibleLSPCount(len(results[index].Locations), results[index].OmitLocationsCount)
			successes++
			for _, location := range results[index].Locations {
				locations = append(locations, lspLocation{Provider: match.Definition.Name, Path: location.Path, Range: lspRange{Start: lspPosition{Line: int(location.Range.Start.Line), Column: int(location.Range.Start.Column)}, End: lspPosition{Line: int(location.Range.End.Line), Column: int(location.Range.End.Column)}}})
			}
		}
		outcomes[index] = outcome
	}
	if successes > 0 {
		return lspEnvelope{OK: true, LSP: lspResult{Operation: operation, File: file, Partial: failures > 0, Locations: locations, Providers: outcomes}}, nil
	}
	if firstErr == nil {
		firstErr = protocolError("lsp_capability_unavailable", "no matching LSP provider advertises the requested operation", "configure a matching LSP that supports textDocument/"+operation)
	}
	firstErr.details = map[string]any{"providers": outcomes}
	return nil, firstErr
}

func aggregateLSPHoverResults(request lspRequest, file string, matches []lspMatch, results []lspProviderRun) (any, *appError) {
	outcomes := make([]lspHoverProviderOutcome, len(matches))
	hovers := make([]lspHoverEntry, 0)
	successes, failures := 0, 0
	var firstErr *appError
	for index, match := range matches {
		outcome := lspHoverProviderOutcome{Name: match.Definition.Name}
		switch {
		case results[index].Unsupported:
			outcome.Status = "unsupported"
		case results[index].Err != nil:
			outcome.Status = "failed"
			outcome.Error = bodyFromAppError(results[index].Err)
			failures++
			if firstErr == nil {
				firstErr = results[index].Err
			}
		default:
			outcome.Status = "ok"
			outcome.Hovers = visibleLSPCount(len(results[index].Hovers), results[index].OmitHoversCount)
			successes++
			for _, hover := range results[index].Hovers {
				entry := lspHoverEntry{Provider: match.Definition.Name, Contents: make([]lspHoverContent, len(hover.Content))}
				if hover.Range != nil {
					rng := cliLSPRange(*hover.Range)
					entry.Range = &rng
				}
				for contentIndex, content := range hover.Content {
					entry.Contents[contentIndex] = lspHoverContent{Kind: content.Kind, Text: content.Text, Language: content.Language}
				}
				hovers = append(hovers, entry)
			}
		}
		outcomes[index] = outcome
	}
	if successes > 0 {
		return lspHoverEnvelope{OK: true, LSP: lspHoverResult{Operation: request.Operation, File: file, Line: request.Line, Column: request.Column, Partial: failures > 0, Hovers: hovers, Providers: outcomes}}, nil
	}
	if firstErr == nil {
		firstErr = protocolError("lsp_capability_unavailable", "no matching LSP provider advertises the requested operation", "configure a matching LSP that supports textDocument/hover")
	}
	firstErr.details = map[string]any{"providers": outcomes}
	return nil, firstErr
}

func aggregateLSPSymbolResults(request lspRequest, workspace, file string, matches []lspMatch, results []lspProviderRun) (any, *appError) {
	outcomes := make([]lspSymbolProviderOutcome, len(matches))
	symbols := make([]lspSymbol, 0)
	successes, failures := 0, 0
	var firstErr *appError
	for index, match := range matches {
		outcome := lspSymbolProviderOutcome{Name: match.Definition.Name}
		switch {
		case results[index].Unsupported:
			outcome.Status = "unsupported"
		case results[index].Err != nil:
			outcome.Status = "failed"
			outcome.Error = bodyFromAppError(results[index].Err)
			failures++
			if firstErr == nil {
				firstErr = results[index].Err
			}
		default:
			outcome.Status = "ok"
			outcome.Symbols = visibleLSPCount(len(results[index].Symbols), results[index].OmitSymbolsCount)
			successes++
			for _, symbol := range results[index].Symbols {
				symbols = append(symbols, cliLSPSymbol(match.Definition.Name, symbol))
			}
		}
		outcomes[index] = outcome
	}
	if successes > 0 {
		result := lspSymbolResult{Operation: request.Operation, File: file, Partial: failures > 0, Symbols: symbols, Providers: outcomes}
		if request.Operation == lspWorkspaceSymbols {
			result.File = ""
			result.Workspace = workspace
			result.Query = &request.Query
		}
		return lspSymbolEnvelope{OK: true, LSP: result}, nil
	}
	if firstErr == nil {
		method := "textDocument/documentSymbol"
		if request.Operation == lspWorkspaceSymbols {
			method = "workspace/symbol"
		}
		firstErr = protocolError("lsp_capability_unavailable", "no matching LSP provider advertises the requested operation", "configure an LSP that supports "+method)
	}
	firstErr.details = map[string]any{"providers": outcomes}
	return nil, firstErr
}

func cliLSPRange(value lspclient.Range) lspRange {
	return lspRange{Start: lspPosition{Line: int(value.Start.Line), Column: int(value.Start.Column)}, End: lspPosition{Line: int(value.End.Line), Column: int(value.End.Column)}}
}

func cliLSPSymbol(provider string, value lspclient.Symbol) lspSymbol {
	result := lspSymbol{Provider: provider, Name: value.Name, Kind: int(value.Kind), KindName: value.KindName, Path: value.Path, Range: cliLSPRange(value.Range), Deprecated: value.Deprecated}
	if value.SelectionRange != nil {
		rng := cliLSPRange(*value.SelectionRange)
		result.SelectionRange = &rng
	}
	if value.Detail != nil {
		result.Detail = *value.Detail
	}
	if value.ContainerName != nil {
		result.ContainerName = *value.ContainerName
	}
	if len(value.Children) != 0 {
		result.Children = make([]lspSymbol, len(value.Children))
		for index, child := range value.Children {
			result.Children[index] = cliLSPSymbol(provider, child)
		}
	}
	return result
}

func cliLSPSignature(provider string, value lspclient.Signature) lspSignature {
	result := lspSignature{Provider: provider, Label: value.Label, Active: value.Active, Parameters: make([]lspSignatureParameter, len(value.Parameters))}
	if value.Documentation != nil {
		result.Documentation = &lspSignatureDocumentation{Kind: value.Documentation.Kind, Text: value.Documentation.Text}
	}
	for index, parameter := range value.Parameters {
		result.Parameters[index] = lspSignatureParameter{Label: parameter.Label, Active: parameter.Active}
		if parameter.Documentation != nil {
			result.Parameters[index].Documentation = &lspSignatureDocumentation{Kind: parameter.Documentation.Kind, Text: parameter.Documentation.Text}
		}
	}
	return result
}

func bodyFromAppError(value *appError) *errorBody {
	if value == nil {
		return nil
	}
	return &errorBody{Category: value.category, Code: value.code, Message: value.message, Action: value.action}
}

func makeLSPStatusEnvelope(definitions []config.LSP, context invocationContext, file string, runtime map[string]lspRuntimeStatus) lspStatusEnvelope {
	providers := make([]lspDefinitionStatus, 0, len(definitions))
	for _, definition := range definitions {
		root := providerRootForScope(definition.Scope, context)
		selectors := make([]lspStatusSelector, 0, len(definition.Selectors))
		for _, selector := range definition.Selectors {
			item := lspStatusSelector{LanguageID: selector.LanguageID, Pattern: selector.Pattern}
			if file != "" {
				relative, err := filepath.Rel(root, file)
				matched := false
				if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
					matched, _ = doublestar.Match(selector.Pattern, filepath.ToSlash(relative))
				}
				item.Matched = &matched
			}
			selectors = append(selectors, item)
		}
		state := lspRuntimeStatus{Status: "not_checked"}
		if value, ok := runtime[definition.Name]; ok {
			state = value
		}
		// A server may reflect arbitrary initialization data through serverInfo or
		// through otherwise-valid capability enums. Keep provider-controlled
		// initialize output out of the status channel whenever a document was
		// supplied.
		if definition.InitializationOptions != nil {
			state.ServerName = ""
			state.ServerVersion = ""
			state.Capabilities = nil
		}
		providers = append(providers, lspDefinitionStatus{Name: definition.Name, Scope: string(definition.Scope), Root: root, ImplementationID: definition.ImplementationID, Executable: definition.Stdio.Command.Text, Selectors: selectors, Runtime: state})
	}
	return lspStatusEnvelope{OK: true, LSP: lspStatusResult{Operation: lspStatus, Workspace: context.ProjectRoot, File: file, Providers: providers}}
}

func lspOperationError(err error, operation string) *appError {
	var position *lspclient.PositionError
	var pathErr *os.PathError
	switch {
	case errors.Is(err, lspclient.ErrStart):
		return transportError("lsp_instance_unavailable", err.Error(), "correct the configured LSP executable or environment")
	case errors.As(err, &pathErr), errors.As(err, &position):
		if operation == lspDiagnostics {
			return invocationError("lsp_file_invalid", err.Error(), "supply a readable UTF-8 file with --file PATH")
		}
		return invocationError("lsp_position_invalid", err.Error(), "supply a readable file and a valid one-based line and column")
	case errors.Is(err, lspclient.ErrCapabilityUnavailable):
		return protocolError("lsp_capability_unavailable", err.Error(), "configure a matching LSP that supports "+lspProtocolMethod(operation))
	case errors.Is(err, lspclient.ErrEncodingUnsupported):
		return protocolError("lsp_encoding_unsupported", err.Error(), "configure an LSP server that supports UTF-16 positions")
	case errors.Is(err, lspclient.ErrResultUnsupported):
		return protocolError("lsp_result_unsupported", err.Error(), "use an LSP server that returns a supported result")
	case errors.Is(err, lspclient.ErrServerRequestUnsupported):
		return protocolError("lsp_server_request_unsupported", err.Error(), "use an LSP server that does not require unsupported client capabilities for this operation")
	case errors.Is(err, jsonrpc2.ErrMethodNotFound):
		return protocolError("lsp_capability_mismatch", "the LSP server advertised support but rejected "+lspProtocolMethod(operation), "check the selected LSP server and workspace configuration")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return transportError("lsp_request_canceled", "the LSP "+operation+" operation was canceled", "retry the request")
	case errors.Is(err, io.EOF), errors.Is(err, net.ErrClosed):
		return transportError("lsp_instance_unavailable", err.Error(), "run wirecmd daemon reload or restart the daemon")
	default:
		return protocolError("lsp_"+strings.ReplaceAll(operation, "-", "_")+"_failed", err.Error(), "check the LSP server diagnostics and workspace configuration")
	}
}

func lspProtocolMethod(operation string) string {
	switch operation {
	case lspWorkspaceSymbols:
		return "workspace/symbol"
	case lspDiagnostics:
		return "textDocument/diagnostic"
	case lspDocumentSymbols:
		return "textDocument/documentSymbol"
	case lspTypeDefinition:
		return "textDocument/typeDefinition"
	case lspSignatureHelp:
		return "textDocument/signatureHelp"
	default:
		return "textDocument/" + operation
	}
}
