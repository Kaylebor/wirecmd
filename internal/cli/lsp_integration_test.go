package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kaylebor/wirecmd/internal/config"
	"github.com/go-json-experiment/json/jsontext"
	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
)

func TestLSPDefinitionDirectAndDaemon(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	runtime := testRuntimeDirectory(t)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "wirecmd.kdl")
	writeSource(t, configPath, fmt.Sprintf("wirecmd {\nroot %s\nlsp \"fixture\" {\nselector language-id=\"fixture\"\nstdio %s {\narg \"-test.run=TestCLILSPHelperProcess\"\n}\n}\n}\n", strconv.Quote(workspace), strconv.Quote(os.Args[0])))
	args := []string{"--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"}
	invalidArgs := []string{"--config", configPath, "lsp", "definition", "--file", filepath.Join(workspace, "missing.go"), "--line", "1", "--column", "1"}
	badExecutableConfig := filepath.Join(workspace, "bad-executable.kdl")
	writeSource(t, badExecutableConfig, fmt.Sprintf("wirecmd {\nroot %s\nlsp \"fixture\" {\nselector language-id=\"fixture\"\ninitialization-options #\"{\"private\":true}\"#\nstdio \"/wirecmd/does-not-exist\"\n}\n}\n", strconv.Quote(workspace)))
	code, output, stderr := invoke(t, []string{"--direct", "--config", badExecutableConfig, "lsp", "status", "--file", input})
	if code != exitOK || stderr != "" || decodeOutput(t, output)["lsp"].(map[string]any)["providers"].([]any)[0].(map[string]any)["runtime"].(map[string]any)["status"] != "not_checked" {
		t.Fatalf("direct status started or resolved the executable: code=%d stdout=%s stderr=%q", code, output, stderr)
	}
	directInvalid := append([]string{"--direct", "--config", badExecutableConfig}, invalidArgs[2:]...)
	code, output, stderr = invoke(t, directInvalid)
	if code != exitInvocation || stderr != "" || decodeOutput(t, output)["error"].(map[string]any)["code"] != "lsp_position_invalid" {
		t.Fatalf("direct invalid input started executable resolution: code=%d stdout=%s stderr=%q", code, output, stderr)
	}
	code, output, stderr = invoke(t, []string{"--direct", "--config", badExecutableConfig, "lsp", "definition", "--file", input, "--line", "1", "--column", "1"})
	localError := decodeOutput(t, output)["error"].(map[string]any)
	if code != exitTransport || stderr != "" || localError["code"] != "lsp_instance_unavailable" || localError["action"] != "correct the configured LSP executable or environment" {
		t.Fatalf("direct local startup error was over-sanitized: code=%d stdout=%s stderr=%q", code, output, stderr)
	}
	code, output, stderr = invoke(t, invalidArgs)
	if code != exitInvocation || stderr != "" || decodeOutput(t, output)["error"].(map[string]any)["code"] != "lsp_position_invalid" {
		t.Fatalf("invalid input: code=%d stdout=%s stderr=%q", code, output, stderr)
	}
	code, output, stderr = invoke(t, []string{"daemon", "status"})
	if code != exitOK || decodeOutput(t, output)["daemon"].(map[string]any)["active_instances"].(json.Number).String() != "0" {
		t.Fatalf("invalid input started an LSP instance: code=%d stdout=%s stderr=%q", code, output, stderr)
	}

	directCode, directOutput, directStderr := invoke(t, append([]string{"--direct"}, args...))
	if directCode != exitOK || directStderr != "" {
		t.Fatalf("direct: code=%d stdout=%s stderr=%q", directCode, directOutput, directStderr)
	}
	code, output, stderr = invoke(t, args)
	if code != exitOK || stderr != "" || !reflect.DeepEqual(decodeOutput(t, output), decodeOutput(t, directOutput)) {
		t.Fatalf("daemon: code=%d stdout=%s stderr=%q; direct=%s", code, output, stderr, directOutput)
	}
	lsp := decodeOutput(t, output)["lsp"].(map[string]any)
	locations := lsp["locations"].([]any)
	if len(locations) != 1 || locations[0].(map[string]any)["path"] != canonicalPath(input)+".definition" {
		t.Fatalf("locations = %#v", locations)
	}
	code, output, stderr = invoke(t, args)
	if code != exitOK || stderr != "" {
		t.Fatalf("retained call: code=%d stdout=%s stderr=%q", code, output, stderr)
	}
	code, output, stderr = invoke(t, []string{"daemon", "status"})
	if code != exitOK || stderr != "" || decodeOutput(t, output)["daemon"].(map[string]any)["active_instances"].(json.Number).String() != "1" {
		t.Fatalf("status: code=%d stdout=%s stderr=%q", code, output, stderr)
	}
	code, output, stderr = invoke(t, []string{"daemon", "reload"})
	if code != exitOK || stderr != "" || decodeOutput(t, output)["reload"].(map[string]any)["instances_retired"].(json.Number).String() != "1" {
		t.Fatalf("reload: code=%d stdout=%s stderr=%q", code, output, stderr)
	}
	code, output, stderr = invoke(t, args)
	if code != exitOK || stderr != "" {
		t.Fatalf("post-reload call: code=%d stdout=%s stderr=%q", code, output, stderr)
	}
}

func TestLSPInitializationOptionsDirectAndDaemon(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	expected := fmt.Sprintf(`{"root":%s,"large":123456789012345678901234567890,"sentinel":"initialization-only"}`, strconv.Quote(canonicalPath(workspace)))
	configPath := filepath.Join(workspace, "config.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "fixture" {
selector language-id="fixture"
initialization-options (template)#"{"root":"${wirecmd.project-root}","large":123456789012345678901234567890,"sentinel":"initialization-only"}"#
stdio %s {
arg "-test.run=TestCLILSPHelperProcess"
env WIRECMD_LSP_EXPECT_INITIALIZATION_OPTIONS=%s
env WIRECMD_LSP_ECHO_INIT_SERVER_INFO="1"
env WIRECMD_LSP_ECHO_INIT_SUCCESS="1"
}
}
}
`, strconv.Quote(workspace), strconv.Quote(os.Args[0]), strconv.Quote(expected)))

	for _, prefix := range [][]string{{"--direct"}, {}} {
		statusArgs := append(append([]string{}, prefix...), "--config", configPath, "lsp", "status", "--file", input)
		status := mustInvokeLSP(t, statusArgs)
		if strings.Contains(status, "initialization-only") {
			t.Fatal("LSP status exposed initialization options")
		}
		args := append(append([]string{}, prefix...), "--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2")
		mustInvokeLSP(t, args)
		hoverArgs := append(append([]string{}, prefix...), "--config", configPath, "lsp", "hover", "--file", input, "--line", "1", "--column", "2")
		hover := mustInvokeLSP(t, hoverArgs)
		if strings.Contains(hover, "initialization-only") || !strings.Contains(hover, "[REDACTED]") {
			t.Fatalf("successful LSP response exposed initialization options %v: %s", prefix, hover)
		}
	}
	status := mustInvokeLSP(t, []string{"--config", configPath, "lsp", "status", "--file", input})
	if strings.Contains(status, "initialization-only") {
		t.Fatal("retained LSP status exposed initialization options through serverInfo")
	}
	runtime := decodeOutput(t, status)["lsp"].(map[string]any)["providers"].([]any)[0].(map[string]any)["runtime"].(map[string]any)
	if _, ok := runtime["server_name"]; ok {
		t.Fatalf("retained LSP status exposed provider-controlled server name: %#v", runtime)
	}
	if _, ok := runtime["server_version"]; ok {
		t.Fatalf("retained LSP status exposed provider-controlled server version: %#v", runtime)
	}
}

func TestLSPInitializationOptionsAreRedactedFromErrors(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "config.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "fixture" {
selector language-id="fixture"
initialization-options #"{"private":"\u006eever-print-initialization"}"#
stdio %s {
arg "-test.run=TestCLILSPHelperProcess"
env WIRECMD_LSP_ECHO_INIT_ERROR="1"
}
}
}
`, strconv.Quote(workspace), strconv.Quote(os.Args[0])))
	for _, prefix := range [][]string{{"--direct"}, {}} {
		args := append(append([]string{}, prefix...), "--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2")
		code, output, stderr := invoke(t, args)
		if code != exitProtocol || strings.Contains(output, "never-print-initialization") || strings.Contains(stderr, "never-print-initialization") || strings.Contains(output, `\u006eever-print-initialization`) || strings.Contains(stderr, `\u006eever-print-initialization`) {
			t.Fatalf("initialization-options redaction %v: code=%d stdout=%q stderr=%q", prefix, code, output, stderr)
		}
	}
}

func TestLSPInitializationOptionsAreRedactedFromRequestErrors(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "config.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "fixture" {
selector language-id="fixture"
initialization-options #"{"private":"\u006eever-print-request"}"#
stdio %s {
arg "-test.run=TestCLILSPHelperProcess"
env WIRECMD_LSP_ECHO_REQUEST_ERROR="1"
}
}
}
`, strconv.Quote(workspace), strconv.Quote(os.Args[0])))
	for _, prefix := range [][]string{{"--direct"}, {}} {
		args := append(append([]string{}, prefix...), "--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2")
		code, output, stderr := invoke(t, args)
		if code != exitProtocol || strings.Contains(output, "never-print-request") || strings.Contains(stderr, "never-print-request") || strings.Contains(output, `\u006eever-print-request`) || strings.Contains(stderr, `\u006eever-print-request`) {
			t.Fatalf("request-error initialization-options redaction %v: code=%d stdout=%q stderr=%q", prefix, code, output, stderr)
		}
		action := decodeOutput(t, output)["error"].(map[string]any)["action"]
		if action != "inspect the language server independently, correct its configuration, then retry" {
			t.Fatalf("request-error recovery action %v = %v", prefix, action)
		}
	}
}

func TestLSPInitializationOptionsAreRedactedFromValidationErrors(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "config.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "fixture" {
selector language-id="fixture"
initialization-options #"{"private":"never-print-validation"}"#
stdio %s {
arg "-test.run=TestCLILSPHelperProcess"
env WIRECMD_LSP_ECHO_INIT_ENCODING="1"
}
}
}
`, strconv.Quote(workspace), strconv.Quote(os.Args[0])))
	for _, prefix := range [][]string{{"--direct"}, {}} {
		args := append(append([]string{}, prefix...), "--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2")
		code, output, stderr := invoke(t, args)
		appErr := decodeOutput(t, output)["error"].(map[string]any)
		if code != exitProtocol || appErr["code"] != "lsp_encoding_unsupported" || strings.Contains(output, "never-print-validation") || strings.Contains(stderr, "never-print-validation") {
			t.Fatalf("validation-error initialization-options redaction %v: code=%d stdout=%q stderr=%q", prefix, code, output, stderr)
		}
	}
}

func TestLSPInitializationOptionsAreRedactedFromNavigationPaths(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "config.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "fixture" {
selector language-id="fixture"
initialization-options "\"never-print-location\""
stdio %s {
arg "-test.run=TestCLILSPHelperProcess"
env WIRECMD_LSP_ECHO_INIT_LOCATION="1"
}
}
}
`, strconv.Quote(workspace), strconv.Quote(os.Args[0])))
	for _, prefix := range [][]string{{"--direct"}, {}} {
		args := append(append([]string{}, prefix...), "--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2")
		output := mustInvokeLSP(t, args)
		if strings.Contains(output, "never-print-location") || !strings.Contains(output, "[REDACTED]") {
			t.Fatalf("navigation-path initialization-options redaction %v: %s", prefix, output)
		}
	}
}

func TestLSPInspectionDirectAndDaemon(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	runtime := testRuntimeDirectory(t)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "wirecmd.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "fixture" { selector language-id="fixture" pattern="**/*.go"; stdio %s { arg "-test.run=TestCLILSPHelperProcess" } }
lsp "nonmatching" { selector language-id="html" pattern="**/*.html"; stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env WIRECMD_LSP_PROVIDER=".nonmatching" } }
}`, strconv.Quote(workspace), strconv.Quote(os.Args[0]), strconv.Quote(os.Args[0])))
	commands := [][]string{
		{"lsp", "hover", "--file", input, "--line", "1", "--column", "2"},
		{"lsp", "signature-help", "--file", input, "--line", "1", "--column", "2"},
		{"lsp", "document-symbols", "--file", input},
		{"lsp", "diagnostics", "--file", input},
		{"lsp", "workspace-symbols", "--query", "Needle"},
		{"lsp", "workspace-symbols", "--query", ""},
	}
	for _, command := range commands {
		args := append([]string{"--config", configPath}, command...)
		directCode, directOutput, directStderr := invoke(t, append([]string{"--direct"}, args...))
		if directCode != exitOK || directStderr != "" {
			t.Fatalf("direct %v: code=%d stdout=%s stderr=%q", command, directCode, directOutput, directStderr)
		}
		code, output, stderr := invoke(t, args)
		if code != exitOK || stderr != "" || !reflect.DeepEqual(decodeOutput(t, output), decodeOutput(t, directOutput)) {
			t.Fatalf("daemon %v: code=%d stdout=%s stderr=%q direct=%s", command, code, output, stderr, directOutput)
		}
	}
	statusOutput := mustInvokeLSP(t, []string{"--config", configPath, "lsp", "status"})
	runtimeStatus := decodeOutput(t, statusOutput)["lsp"].(map[string]any)["providers"].([]any)[0].(map[string]any)["runtime"].(map[string]any)
	capabilities := runtimeStatus["capabilities"].(map[string]any)
	if capabilities["diagnostics"] != true || capabilities["hover"] != true || capabilities["signature_help"] != true || capabilities["document_symbols"] != true || capabilities["workspace_symbols"] != true {
		t.Fatalf("inspection capabilities=%#v", capabilities)
	}

	hover := decodeOutput(t, mustInvokeLSP(t, []string{"--direct", "--config", configPath, "lsp", "hover", "--file", input, "--line", "1", "--column", "2"}))["lsp"].(map[string]any)
	if len(hover["hovers"].([]any)) != 1 || hover["providers"].([]any)[0].(map[string]any)["hovers"].(json.Number).String() != "1" {
		t.Fatalf("hover=%#v", hover)
	}
	signatures := decodeOutput(t, mustInvokeLSP(t, []string{"--direct", "--config", configPath, "lsp", "signature-help", "--file", input, "--line", "1", "--column", "2"}))["lsp"].(map[string]any)
	if len(signatures["signatures"].([]any)) != 1 || signatures["providers"].([]any)[0].(map[string]any)["signatures"].(json.Number).String() != "1" {
		t.Fatalf("signature help=%#v", signatures)
	}
	document := decodeOutput(t, mustInvokeLSP(t, []string{"--direct", "--config", configPath, "lsp", "document-symbols", "--file", input}))["lsp"].(map[string]any)
	top := document["symbols"].([]any)[0].(map[string]any)
	if top["provider"] != "fixture" || top["kind_name"] != "function" || len(top["children"].([]any)) != 1 {
		t.Fatalf("document symbols=%#v", document)
	}
	workspaceResult := decodeOutput(t, mustInvokeLSP(t, []string{"--direct", "--config", configPath, "lsp", "workspace-symbols", "--query", "Needle"}))["lsp"].(map[string]any)
	if workspaceResult["query"] != "Needle" || workspaceResult["workspace"] != canonicalPath(workspace) || len(workspaceResult["providers"].([]any)) != 2 || workspaceResult["symbols"].([]any)[0].(map[string]any)["name"] != "Needle" {
		t.Fatalf("workspace symbols=%#v", workspaceResult)
	}
}

func TestLSPDiagnosticsCapabilityErrors(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	writeSource(t, input, "package example")
	for _, tc := range []struct{ name, env, code string }{
		{"unavailable", "WIRECMD_LSP_UNSUPPORTED", "lsp_capability_unavailable"},
		{"mismatch", "WIRECMD_LSP_DIAGNOSTIC_METHOD_NOT_FOUND", "lsp_capability_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configPath := filepath.Join(workspace, tc.name+".kdl")
			writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "fixture" { selector language-id="fixture"; stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env %s="1" } }
}`, strconv.Quote(workspace), strconv.Quote(os.Args[0]), tc.env))
			for _, prefix := range [][]string{{"--direct"}, {}} {
				code, output, stderr := invoke(t, append(prefix, "--config", configPath, "lsp", "diagnostics", "--file", input))
				if code != exitProtocol || stderr != "" || decodeOutput(t, output)["error"].(map[string]any)["code"] != tc.code {
					t.Fatalf("%v: code=%d stdout=%s stderr=%q", prefix, code, output, stderr)
				}
			}
		})
	}
}

func TestLSPInspectionRedactsSuccessfulResults(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	t.Setenv("LSP_RESULT_SECRET", "never-print-this-value")
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "wirecmd.kdl")
	writeSource(t, configPath, fmt.Sprintf("wirecmd { root %s; lsp \"fixture\" { selector language-id=\"fixture\"; stdio %s { arg \"-test.run=TestCLILSPHelperProcess\"; env WIRECMD_LSP_PROVIDER=(secret)\"env://LSP_RESULT_SECRET\" } } }", strconv.Quote(workspace), strconv.Quote(os.Args[0])))
	for _, operation := range []string{"hover", "signature-help"} {
		code, output, stderr := invoke(t, []string{"--direct", "--config", configPath, "lsp", operation, "--file", input, "--line", "1", "--column", "2"})
		if code != exitOK || strings.Contains(output, "never-print-this-value") || strings.Contains(stderr, "never-print-this-value") || !strings.Contains(output, "[REDACTED]") {
			t.Fatalf("%s redaction: code=%d stdout=%q stderr=%q", operation, code, output, stderr)
		}
	}
}

func TestLSPSignatureHelpCapabilityMismatch(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	runtime := testRuntimeDirectory(t)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "wirecmd.kdl")
	writeSource(t, configPath, fmt.Sprintf("wirecmd { root %s; lsp \"fixture\" { selector language-id=\"fixture\"; stdio %s { arg \"-test.run=TestCLILSPHelperProcess\"; env WIRECMD_LSP_SIGNATURE_METHOD_NOT_FOUND=\"1\" } } }", strconv.Quote(workspace), strconv.Quote(os.Args[0])))
	for _, prefix := range [][]string{{"--direct"}, {}} {
		code, output, stderr := invoke(t, append(prefix, "--config", configPath, "lsp", "signature-help", "--file", input, "--line", "1", "--column", "2"))
		if code != exitProtocol || stderr != "" || decodeOutput(t, output)["error"].(map[string]any)["code"] != "lsp_capability_mismatch" {
			t.Fatalf("%v: code=%d stdout=%s stderr=%q", prefix, code, output, stderr)
		}
	}
}

func mustInvokeLSP(t *testing.T, args []string) string {
	t.Helper()
	code, output, stderr := invoke(t, args)
	if code != exitOK || stderr != "" {
		t.Fatalf("%v: code=%d stdout=%s stderr=%q", args, code, output, stderr)
	}
	return output
}

func TestLSPDefinitionUsesTrustedWorkspaceComposition(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	configHome, _ := discoveryEnvironment(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(configHome, "wirecmd", "config.kdl")
	if err := os.MkdirAll(filepath.Dir(global), 0o700); err != nil {
		t.Fatal(err)
	}
	writeSource(t, global, "wirecmd {\nlsp \"fixture\" {\nselector language-id=\"fixture\"\n}\n}\n")
	workspaceConfig := filepath.Join(workspace, ".wirecmd", "config.kdl")
	if err := os.MkdirAll(filepath.Dir(workspaceConfig), 0o700); err != nil {
		t.Fatal(err)
	}
	writeSource(t, workspaceConfig, fmt.Sprintf("wirecmd {\nroot \"..\"\nlsp \"fixture\" {\nstdio %s {\narg \"-test.run=TestCLILSPHelperProcess\"\n}\n}\n}\n", strconv.Quote(os.Args[0])))
	alias := filepath.Join(t.TempDir(), "workspace-alias")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Fatal(err)
	}
	if code, output, _ := invoke(t, []string{"config", "trust", alias}); code != exitOK {
		t.Fatalf("trust: code=%d output=%s", code, output)
	}
	t.Setenv("PWD", alias)
	t.Chdir(alias)
	canonicalWorkspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	code, output, stderr := invoke(t, []string{"--direct", "lsp", "definition", "--file", "input.go", "--line", "1", "--column", "2"})
	if code != exitOK || stderr != "" {
		t.Fatalf("discovered definition: code=%d stdout=%s stderr=%q", code, output, stderr)
	}
	if decodeOutput(t, output)["lsp"].(map[string]any)["file"] != filepath.Join(canonicalWorkspace, "input.go") {
		t.Fatalf("output = %s", output)
	}
}

func TestLSPWorkspaceContextAgreesAcrossSiblingCallerDirectories(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	discoveryEnvironment(t)
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	project := t.TempDir()
	canonicalProject, err := filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(project, "src", "one")
	second := filepath.Join(project, "src", "two")
	for _, path := range []string{first, second, filepath.Join(project, ".wirecmd")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	input := filepath.Join(project, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(project, ".wirecmd", "config.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
git-root #false
lsp "fixture" {
selector language-id="fixture" pattern="**/*.go"
stdio %s {
arg "-test.run=TestCLILSPHelperProcess"
env WIRECMD_LSP_EXPECT_WORKSPACE=%s
}
}
}
`, strconv.Quote(os.Args[0]), strconv.Quote(canonicalProject)))
	if code, output, _ := invoke(t, []string{"config", "trust", project}); code != exitOK {
		t.Fatalf("trust: code=%d output=%s", code, output)
	}

	t.Chdir(first)
	mustInvokeLSP(t, []string{"--direct", "lsp", "definition", "--file", input, "--line", "1", "--column", "2"})
	startTestDaemon(t)
	for _, directory := range []string{first, second} {
		t.Chdir(directory)
		mustInvokeLSP(t, []string{"lsp", "definition", "--file", input, "--line", "1", "--column", "2"})
	}
	code, output, stderr := invoke(t, []string{"daemon", "status"})
	if code != exitOK || stderr != "" || decodeOutput(t, output)["daemon"].(map[string]any)["active_instances"].(json.Number).String() != "1" {
		t.Fatalf("LSP context was not reused: code=%d stdout=%s stderr=%q", code, output, stderr)
	}
	status := mustInvokeLSP(t, []string{"lsp", "status", "--file", input})
	if got := decodeOutput(t, status)["lsp"].(map[string]any)["workspace"]; got != canonicalProject {
		t.Fatalf("LSP status workspace = %v, want %s", got, canonicalProject)
	}
}

func TestGlobalLSPUsesGlobalRootAndReusesAcrossProjects(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	configHome := t.TempDir()
	globalRoot := filepath.Join(configHome, "wirecmd")
	if err := os.Mkdir(globalRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", configHome)
	input := filepath.Join(globalRoot, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "config.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
lsp "fixture" {
scope "global"
selector language-id="fixture" pattern="**/*.go"
stdio %s {
arg "-test.run=TestCLILSPHelperProcess"
env WIRECMD_LSP_EXPECT_WORKSPACE=%s
}
}
}
`, strconv.Quote(os.Args[0]), strconv.Quote(canonicalPath(globalRoot))))

	projects := []string{t.TempDir(), t.TempDir()}
	t.Chdir(projects[0])
	mustInvokeLSP(t, []string{"--direct", "--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"})
	startTestDaemon(t)
	for _, project := range projects {
		t.Chdir(project)
		mustInvokeLSP(t, []string{"--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"})
	}
	code, output, stderr := invoke(t, []string{"daemon", "status"})
	if code != exitOK || stderr != "" || decodeOutput(t, output)["daemon"].(map[string]any)["active_instances"].(json.Number).String() != "1" {
		t.Fatalf("global LSP reuse: code=%d stderr=%q output=%s", code, stderr, output)
	}
	status := decodeOutput(t, mustInvokeLSP(t, []string{"--config", configPath, "lsp", "status", "--file", input}))["lsp"].(map[string]any)
	provider := status["providers"].([]any)[0].(map[string]any)
	if status["workspace"] != canonicalPath(projects[1]) || provider["scope"] != "global" || provider["root"] != canonicalPath(globalRoot) {
		t.Fatalf("global LSP status = %#v", status)
	}

	projectFile := filepath.Join(projects[1], "main.go")
	if err := os.WriteFile(projectFile, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, output, _ = invoke(t, []string{"--direct", "--config", configPath, "lsp", "definition", "--file", projectFile, "--line", "1", "--column", "2"})
	if code != exitConfiguration || decodeOutput(t, output)["error"].(map[string]any)["code"] != "lsp_no_matching_provider" {
		t.Fatalf("global LSP attached outside global root: code=%d output=%s", code, output)
	}
}

func TestGlobalLSPInitializationTemplateSplitsAcrossProjects(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	configHome := t.TempDir()
	globalRoot := filepath.Join(configHome, "wirecmd")
	if err := os.Mkdir(globalRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", configHome)
	input := filepath.Join(globalRoot, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "config.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
lsp "fixture" {
scope "global"
selector language-id="fixture" pattern="**/*.go"
initialization-options (template)#"{"project":"${wirecmd.project-root}"}"#
stdio %s {
arg "-test.run=TestCLILSPHelperProcess"
env WIRECMD_LSP_EXPECT_INITIALIZATION_OPTIONS=(template)"{\"project\":\"${wirecmd.project-root}\"}"
}
}
}
`, strconv.Quote(os.Args[0])))

	startTestDaemon(t)
	for _, project := range []string{t.TempDir(), t.TempDir()} {
		t.Chdir(project)
		mustInvokeLSP(t, []string{"--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"})
	}
	code, output, stderr := invoke(t, []string{"daemon", "status"})
	if code != exitOK || stderr != "" || decodeOutput(t, output)["daemon"].(map[string]any)["active_instances"].(json.Number).String() != "2" {
		t.Fatalf("context-dependent initialization options did not split instances: code=%d stderr=%q output=%s", code, stderr, output)
	}
}

func TestGlobalLSPReportsUnavailableRootOnlyWhenSelected(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	project := t.TempDir()
	t.Chdir(project)
	input := filepath.Join(project, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(project, "config.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
lsp "workspace" { selector language-id="fixture" pattern="**/*.go"; stdio %s { arg "-test.run=TestCLILSPHelperProcess" } }
lsp "global" { scope "global"; selector language-id="fixture" pattern="**/*.go"; stdio %s { arg "-test.run=TestCLILSPHelperProcess" } }
}
`, strconv.Quote(os.Args[0]), strconv.Quote(os.Args[0])))

	status := decodeOutput(t, mustInvokeLSP(t, []string{"--direct", "--config", configPath, "lsp", "status", "--file", input}))["lsp"].(map[string]any)
	if len(status["providers"].([]any)) != 2 {
		t.Fatalf("static status providers = %#v", status["providers"])
	}
	output := decodeOutput(t, mustInvokeLSP(t, []string{"--direct", "--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"}))["lsp"].(map[string]any)
	if len(output["providers"].([]any)) != 1 || output["providers"].([]any)[0].(map[string]any)["name"] != "workspace" {
		t.Fatalf("workspace selection with absent global root = %#v", output)
	}

	code, raw, _ := invoke(t, []string{"--direct", "--config", configPath, "lsp", "workspace-symbols", "--query", "call"})
	if code != exitConfiguration || decodeOutput(t, raw)["error"].(map[string]any)["code"] != "global_root_unavailable" {
		t.Fatalf("selected global LSP without root: code=%d output=%s", code, raw)
	}
}

func TestMixedScopeLSPDecryptsEachUniqueStoreOnce(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	calls := filepath.Join(t.TempDir(), "age.calls")
	t.Setenv("WIRECMD_FAKE_AGE_CALLS", calls)
	writePassthroughFakeAge(t)
	configHome := t.TempDir()
	globalRoot := filepath.Join(configHome, "wirecmd")
	if err := os.Mkdir(globalRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", configHome)
	if err := os.WriteFile(filepath.Join(globalRoot, "secrets.json.age"), []byte(`{"SHARED":".shared"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(globalRoot, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configDirectory := t.TempDir()
	configPath := filepath.Join(configDirectory, "config.kdl")
	identity := filepath.Join(configDirectory, "identity.age")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
secrets { age { identity %s } }
lsp "workspace" { scope "workspace"; selector language-id="fixture" pattern="**/*.go"; stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env WIRECMD_LSP_PROVIDER=(secret)"age://SHARED" } }
lsp "global" { scope "global"; selector language-id="fixture" pattern="**/*.go"; stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env WIRECMD_LSP_PROVIDER=(secret)"age://SHARED" } }
}
`, strconv.Quote(globalRoot), strconv.Quote(identity), strconv.Quote(os.Args[0]), strconv.Quote(os.Args[0])))
	if err := os.WriteFile(filepath.Join(configDirectory, "secrets.json.age"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	output := decodeOutput(t, mustInvokeLSP(t, []string{"--direct", "--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"}))["lsp"].(map[string]any)
	if len(output["providers"].([]any)) != 2 || len(output["locations"].([]any)) != 2 {
		t.Fatalf("mixed-scope result = %#v", output)
	}
	if got := fakeAgeDecryptCount(t, calls); got != 2 {
		t.Fatalf("mixed-scope decrypts = %d, want one per unique store (2)", got)
	}
}

func TestMixedScopeLSPSetupFailureReleasesCachedInstances(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	writePassthroughFakeAge(t)
	configHome := t.TempDir()
	globalRoot := filepath.Join(configHome, "wirecmd")
	if err := os.Mkdir(globalRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", configHome)
	globalStore := filepath.Join(globalRoot, "secrets.json.age")
	if err := os.WriteFile(globalStore, []byte(`{"GLOBAL":"global"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(globalRoot, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configDirectory := t.TempDir()
	configPath := filepath.Join(configDirectory, "config.kdl")
	workspacePID := filepath.Join(configDirectory, "workspace.pid")
	globalPID := filepath.Join(configDirectory, "global.pid")
	identity := filepath.Join(configDirectory, "identity.age")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
secrets { age { identity %s } }
lsp "workspace" { selector language-id="fixture" pattern="**/*.go"; stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env TOKEN=(secret)"age://WORKSPACE"; env WIRECMD_LSP_PID_FILE=%s } }
lsp "global" { scope "global"; selector language-id="fixture" pattern="**/*.go"; stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env TOKEN=(secret)"age://GLOBAL"; env WIRECMD_LSP_PID_FILE=%s } }
}
`, strconv.Quote(globalRoot), strconv.Quote(identity), strconv.Quote(os.Args[0]), strconv.Quote(workspacePID), strconv.Quote(os.Args[0]), strconv.Quote(globalPID)))
	if err := os.WriteFile(filepath.Join(configDirectory, "secrets.json.age"), []byte(`{"WORKSPACE":"workspace"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	startTestDaemon(t)
	mustInvokeLSP(t, []string{"--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"})
	workspaceProcess := childPIDs(t, workspacePID)[0]
	globalProcess := childPIDs(t, globalPID)[0]

	if err := os.WriteFile(globalStore, []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, output, _ := invoke(t, []string{"--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"})
	if code != exitConfiguration || decodeOutput(t, output)["error"].(map[string]any)["code"] != "secret_store_invalid" {
		t.Fatalf("mixed-scope setup failure: code=%d output=%s", code, output)
	}
	code, output, stderr := invoke(t, []string{"daemon", "reload"})
	if code != exitOK || stderr != "" {
		t.Fatalf("daemon reload: code=%d output=%s stderr=%q", code, output, stderr)
	}
	waitForProcessExit(t, workspaceProcess)
	waitForProcessExit(t, globalProcess)
}

func TestLSPFingerprintAndSelectedSecrets(t *testing.T) {
	source, err := config.ParseString("lsp.kdl", `wirecmd {
        lsp "fixture" {
            scope "workspace"
            selector language-id="fixture"
            stdio "fixture-lsp" {
                arg (secret)"env://ARG_SECRET"
                env TOKEN=(secret)"env://TOKEN_SECRET"
                env PUBLIC="literal"
            }
        }
    }`)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Compose(source)
	if err != nil {
		t.Fatal(err)
	}
	inputs := selectedLSPSecretInputs(cfg.LSPs[0], func(name string) (string, bool) { return name + "-value", true })
	if len(inputs) != 2 || inputs["ARG_SECRET"].Value != "ARG_SECRET-value" || inputs["TOKEN_SECRET"].Value != "TOKEN_SECRET-value" {
		t.Fatalf("inputs = %#v", inputs)
	}
	first := lspExecutionFingerprint(cfg.LSPs[0], nil, "/workspace")
	changed := cfg.LSPs[0]
	changed.Selectors[0].LanguageID = "changed"
	if second := lspExecutionFingerprint(changed, nil, "/workspace"); second == first {
		t.Fatal("language ID did not affect LSP execution fingerprint")
	}
}

func TestDaemonKeepsBrokenLSPUnavailable(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "exit-on-definition")
	runtime := testRuntimeDirectory(t)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "config.kdl")
	writeSource(t, configPath, fmt.Sprintf("wirecmd {\nroot %s\nlsp \"fixture\" {\nselector language-id=\"fixture\"\nstdio %s { arg \"-test.run=TestCLILSPHelperProcess\" }\n}\n}\n", strconv.Quote(workspace), strconv.Quote(os.Args[0])))
	args := []string{"--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"}
	for attempt := 0; attempt < 2; attempt++ {
		code, output, _ := invoke(t, args)
		if code != exitTransport || decodeOutput(t, output)["error"].(map[string]any)["code"] != "lsp_instance_unavailable" {
			t.Fatalf("attempt %d: code=%d output=%s", attempt, code, output)
		}
	}
}

func TestLSPMultiProviderPartialAndStatus(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	runtime := testRuntimeDirectory(t)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.ts")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "config.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "angular" {
  implementation-id "angular.test"
  selector language-id="typescript" pattern="**/*.ts"
  stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env WIRECMD_LSP_PROVIDER=".angular" }
}
lsp "typescript" {
  selector language-id="typescript" pattern="**/*"
  stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env WIRECMD_LSP_PROVIDER=".typescript"; env WIRECMD_LSP_FAIL="1" }
}
}
`, strconv.Quote(workspace), strconv.Quote(os.Args[0]), strconv.Quote(os.Args[0])))
	args := []string{"--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"}
	for _, prefix := range [][]string{{"--direct"}, {}} {
		code, output, stderr := invoke(t, append(prefix, args...))
		if code != exitOK || stderr != "" {
			t.Fatalf("%v: code=%d stdout=%s stderr=%q", prefix, code, output, stderr)
		}
		lsp := decodeOutput(t, output)["lsp"].(map[string]any)
		locations := lsp["locations"].([]any)
		providers := lsp["providers"].([]any)
		if lsp["partial"] != true || len(locations) != 1 || locations[0].(map[string]any)["provider"] != "angular" || len(providers) != 2 || providers[1].(map[string]any)["status"] != "failed" {
			t.Fatalf("multi-provider output = %#v", lsp)
		}
	}
	for _, command := range [][]string{
		{"lsp", "hover", "--file", input, "--line", "1", "--column", "2"},
		{"lsp", "signature-help", "--file", input, "--line", "1", "--column", "2"},
		{"lsp", "document-symbols", "--file", input},
		{"lsp", "workspace-symbols", "--query", "value"},
	} {
		code, output, stderr := invoke(t, append([]string{"--direct", "--config", configPath}, command...))
		if code != exitOK || stderr != "" {
			t.Fatalf("inspection %v: code=%d stdout=%s stderr=%q", command, code, output, stderr)
		}
		lsp := decodeOutput(t, output)["lsp"].(map[string]any)
		providers := lsp["providers"].([]any)
		if lsp["partial"] != true || providers[0].(map[string]any)["status"] != "ok" || providers[1].(map[string]any)["status"] != "failed" {
			t.Fatalf("inspection partial %v=%#v", command, lsp)
		}
	}
	code, output, stderr := invoke(t, []string{"--config", configPath, "lsp", "status", "--file", input})
	if code != exitOK || stderr != "" {
		t.Fatalf("status: code=%d stdout=%s stderr=%q", code, output, stderr)
	}
	providers := decodeOutput(t, output)["lsp"].(map[string]any)["providers"].([]any)
	if len(providers) != 2 || providers[0].(map[string]any)["runtime"].(map[string]any)["status"] != "connected" || providers[1].(map[string]any)["runtime"].(map[string]any)["status"] != "connected" {
		t.Fatalf("status providers = %#v", providers)
	}
}

func TestLSPNavigationOperations(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	runtime := testRuntimeDirectory(t)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "config.kdl")
	writeSource(t, configPath, fmt.Sprintf("wirecmd { root %s; lsp \"fixture\" { selector language-id=\"fixture\"; stdio %s { arg \"-test.run=TestCLILSPHelperProcess\" } } }", strconv.Quote(workspace), strconv.Quote(os.Args[0])))
	for _, test := range []struct {
		operation string
		extra     []string
		suffix    string
	}{
		{lspDeclaration, nil, ".declaration"},
		{lspTypeDefinition, nil, ".type-definition"},
		{lspImplementation, nil, ".implementation"},
		{lspReferences, nil, ".references-false"},
		{lspReferences, []string{"--include-declaration"}, ".references-true"},
	} {
		base := []string{"--config", configPath, "lsp", test.operation, "--file", input, "--line", "1", "--column", "2"}
		base = append(base, test.extra...)
		var direct any
		for _, prefix := range [][]string{{"--direct"}, {}} {
			code, output, stderr := invoke(t, append(prefix, base...))
			if code != exitOK || stderr != "" {
				t.Fatalf("%s %v: code=%d stdout=%s stderr=%q", test.operation, prefix, code, output, stderr)
			}
			decoded := decodeOutput(t, output)
			if direct == nil {
				direct = decoded
			} else if !reflect.DeepEqual(direct, decoded) {
				t.Fatalf("%s daemon output differs: direct=%#v daemon=%#v", test.operation, direct, decoded)
			}
			location := decoded["lsp"].(map[string]any)["locations"].([]any)[0].(map[string]any)
			if location["path"] != canonicalPath(input)+test.suffix {
				t.Fatalf("%s location = %#v", test.operation, location)
			}
		}
	}
}

func TestLSPContextTemplateDirectDaemonParity(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	runtime := testRuntimeDirectory(t)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	startTestDaemon(t)
	workspace := t.TempDir()
	workspace = canonicalPath(workspace)
	t.Setenv("WIRECMD_LSP_EXPECT_CONTEXT", workspace)
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "config.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "fixture" {
  selector language-id="fixture"
  stdio %s {
    arg "-test.run=TestCLILSPHelperProcess"
    env WIRECMD_LSP_CONTEXT=(template)"${wirecmd.project-root}"
  }
}
}
`, strconv.Quote(workspace), strconv.Quote(os.Args[0])))
	args := []string{"--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"}
	for _, prefix := range [][]string{{"--direct"}, nil} {
		code, output, stderr := invoke(t, append(prefix, args...))
		if code != exitOK || stderr != "" {
			t.Fatalf("%v: code=%d stdout=%s stderr=%q", prefix, code, output, stderr)
		}
	}
}

func TestLSPProviderFailureContracts(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	runtime := testRuntimeDirectory(t)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		env  string
		code string
	}{
		{"unsupported", "WIRECMD_LSP_UNSUPPORTED", "lsp_capability_unavailable"},
		{"failed", "WIRECMD_LSP_FAIL", "lsp_definition_failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			configPath := filepath.Join(workspace, test.name+".kdl")
			writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "first" { selector language-id="fixture"; stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env %s="1" } }
lsp "second" { selector language-id="fixture"; stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env %s="1" } }
}

`, strconv.Quote(workspace), strconv.Quote(os.Args[0]), test.env, strconv.Quote(os.Args[0]), test.env))
			for _, prefix := range [][]string{{"--direct"}, {}} {
				args := []string{"--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"}
				code, output, stderr := invoke(t, append(prefix, args...))
				if code != exitProtocol || stderr != "" {
					t.Fatalf("%v: code=%d stdout=%s stderr=%q", prefix, code, output, stderr)
				}
				errorValue := decodeOutput(t, output)["error"].(map[string]any)
				providers := errorValue["details"].(map[string]any)["providers"].([]any)
				if errorValue["code"] != test.code || len(providers) != 2 || providers[0].(map[string]any)["name"] != "first" || providers[1].(map[string]any)["name"] != "second" || providers[0].(map[string]any)["status"] != test.name {
					t.Fatalf("%v output=%#v", prefix, errorValue)
				}
			}
		})
	}
}

func TestLSPProvidersRunConcurrently(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	runtime := testRuntimeDirectory(t)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range [][]string{{"--direct"}, {}} {
		barrier := t.TempDir()
		configPath := filepath.Join(workspace, fmt.Sprintf("concurrent-%d.kdl", len(prefix)))
		writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "first" { selector language-id="fixture"; stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env WIRECMD_LSP_PROVIDER="first"; env WIRECMD_LSP_BARRIER=%s } }
lsp "second" { selector language-id="fixture"; stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env WIRECMD_LSP_PROVIDER="second"; env WIRECMD_LSP_BARRIER=%s } }
}

`, strconv.Quote(workspace), strconv.Quote(os.Args[0]), strconv.Quote(barrier), strconv.Quote(os.Args[0]), strconv.Quote(barrier)))
		args := []string{"--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"}
		code, output, stderr := invoke(t, append(prefix, args...))
		if code != exitOK || stderr != "" {
			t.Fatalf("%v: code=%d stdout=%s stderr=%q", prefix, code, output, stderr)
		}
		providers := decodeOutput(t, output)["lsp"].(map[string]any)["providers"].([]any)
		if providers[0].(map[string]any)["status"] != "ok" || providers[1].(map[string]any)["status"] != "ok" {
			t.Fatalf("%v providers=%#v", prefix, providers)
		}
	}
}

func TestRetainedLSPProviderSerializesOperations(t *testing.T) {
	t.Setenv("WIRECMD_CLI_LSP_HELPER", "1")
	runtime := testRuntimeDirectory(t)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	startTestDaemon(t)
	workspace := t.TempDir()
	input := filepath.Join(workspace, "input.go")
	if err := os.WriteFile(input, []byte("call()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(workspace, "serialized.kdl")
	writeSource(t, configPath, fmt.Sprintf(`wirecmd {
root %s
lsp "only" { selector language-id="fixture"; stdio %s { arg "-test.run=TestCLILSPHelperProcess"; env WIRECMD_LSP_DELAY_MS="100" } }
}
`, strconv.Quote(workspace), strconv.Quote(os.Args[0])))
	args := []string{"--config", configPath, "lsp", "definition", "--file", input, "--line", "1", "--column", "2"}
	type result struct {
		code           int
		output, stderr string
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			code, output, stderr := invoke(t, args)
			results <- result{code: code, output: output, stderr: stderr}
		}()
	}
	for range 2 {
		result := <-results
		if result.code != exitOK || result.stderr != "" {
			t.Fatalf("concurrent retained call: code=%d stdout=%s stderr=%q", result.code, result.output, result.stderr)
		}
	}
}

func TestCLILSPHelperProcess(t *testing.T) {
	if os.Getenv("WIRECMD_CLI_LSP_HELPER") == "" {
		return
	}
	if pidFile := os.Getenv("WIRECMD_LSP_PID_FILE"); pidFile != "" {
		if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
	}
	stream := jsonrpc2.NewStream(&cliLSPStdio{Reader: os.Stdin, Writer: os.Stdout})
	delay, _ := strconv.Atoi(os.Getenv("WIRECMD_LSP_DELAY_MS"))
	_, connection, _ := protocol.NewServer(context.Background(), cliLSPServer{UnimplementedServer: protocol.UnimplementedServer{}, mode: os.Getenv("WIRECMD_CLI_LSP_HELPER"), provider: os.Getenv("WIRECMD_LSP_PROVIDER"), fail: os.Getenv("WIRECMD_LSP_FAIL") == "1", unsupported: os.Getenv("WIRECMD_LSP_UNSUPPORTED") == "1", signatureMethodNotFound: os.Getenv("WIRECMD_LSP_SIGNATURE_METHOD_NOT_FOUND") == "1", delay: time.Duration(delay) * time.Millisecond, active: &atomic.Int32{}, initializationOptions: &capturedInitializationOptions{}}, stream)
	<-connection.Done()
}

type cliLSPStdio struct {
	io.Reader
	io.Writer
}

func (*cliLSPStdio) Close() error { return nil }

type cliLSPServer struct {
	protocol.UnimplementedServer
	mode                    string
	provider                string
	fail                    bool
	unsupported             bool
	signatureMethodNotFound bool
	delay                   time.Duration
	active                  *atomic.Int32
	initializationOptions   *capturedInitializationOptions
}

type capturedInitializationOptions struct {
	mu  sync.Mutex
	raw []byte
}

func (server cliLSPServer) Initialize(_ context.Context, params *protocol.InitializeParams) (*protocol.InitializeResult, error) {
	if os.Getenv("WIRECMD_LSP_ECHO_INIT_ERROR") == "1" {
		var decoded any
		if err := json.Unmarshal(params.InitializationOptions, &decoded); err != nil {
			return nil, fmt.Errorf("decode initialization options")
		}
		pretty, _ := json.MarshalIndent(decoded, "", "  ")
		fmt.Fprintf(os.Stderr, "rejected initialization options %s\n", pretty)
		return nil, fmt.Errorf("rejected initialization options %s", pretty)
	}
	server.initializationOptions.mu.Lock()
	server.initializationOptions.raw = append(server.initializationOptions.raw[:0], params.InitializationOptions...)
	server.initializationOptions.mu.Unlock()
	if expected := os.Getenv("WIRECMD_LSP_EXPECT_CONTEXT"); expected != "" && os.Getenv("WIRECMD_LSP_CONTEXT") != expected {
		return nil, fmt.Errorf("materialized context does not match expected project root")
	}
	if expected := os.Getenv("WIRECMD_LSP_EXPECT_WORKSPACE"); expected != "" {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		if cwd != expected {
			return nil, fmt.Errorf("process CWD %q does not match workspace %q", cwd, expected)
		}
		if params.RootURI == nil || string(*params.RootURI) != string(uri.File(expected)) {
			return nil, fmt.Errorf("initialize root URI does not match workspace %q", expected)
		}
	}
	if expected := os.Getenv("WIRECMD_LSP_EXPECT_INITIALIZATION_OPTIONS"); expected != "" {
		want := jsontext.Value(expected)
		if err := (&want).Compact(); err != nil {
			return nil, fmt.Errorf("invalid expected initialization options")
		}
		if string(params.InitializationOptions) != string(want) {
			return nil, fmt.Errorf("initialization options did not match the configured value")
		}
	}
	kind, open := protocol.TextDocumentSyncKindIncremental, true
	capabilities := protocol.ServerCapabilities{
		TextDocumentSync: &protocol.TextDocumentSyncOptions{OpenClose: &open, Change: &kind},
	}
	if params.Capabilities.TextDocument == nil || params.Capabilities.TextDocument.Diagnostic == nil {
		return nil, fmt.Errorf("expected diagnostic client capability")
	}
	diagnosticID := "fixture-diagnostics"
	if !server.unsupported {
		capabilities = protocol.ServerCapabilities{
			HoverProvider:           protocol.Boolean(true),
			SignatureHelpProvider:   &protocol.SignatureHelpOptions{},
			DeclarationProvider:     protocol.Boolean(true),
			DefinitionProvider:      protocol.Boolean(true),
			TypeDefinitionProvider:  protocol.Boolean(true),
			ImplementationProvider:  protocol.Boolean(true),
			ReferencesProvider:      protocol.Boolean(true),
			DocumentSymbolProvider:  protocol.Boolean(true),
			DiagnosticProvider:      &protocol.DiagnosticOptions{Identifier: &diagnosticID},
			WorkspaceSymbolProvider: protocol.Boolean(true),
			TextDocumentSync:        &protocol.TextDocumentSyncOptions{OpenClose: &open, Change: &kind},
		}
	}
	if os.Getenv("WIRECMD_LSP_ECHO_INIT_ENCODING") == "1" {
		server.initializationOptions.mu.Lock()
		raw := append([]byte(nil), server.initializationOptions.raw...)
		server.initializationOptions.mu.Unlock()
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return nil, fmt.Errorf("decode initialization options for position encoding")
		}
		pretty, _ := json.MarshalIndent(decoded, "", "  ")
		capabilities.PositionEncoding = protocol.PositionEncodingKind(pretty)
	}
	serverName, serverVersion := "wirecmd-test-lsp", "test"
	if os.Getenv("WIRECMD_LSP_ECHO_INIT_SERVER_INFO") == "1" {
		var decoded any
		if err := json.Unmarshal(params.InitializationOptions, &decoded); err != nil {
			return nil, fmt.Errorf("decode initialization options for server info")
		}
		pretty, _ := json.MarshalIndent(decoded, "", "  ")
		serverName, serverVersion = string(pretty), string(pretty)
	}
	return &protocol.InitializeResult{Capabilities: capabilities, ServerInfo: protocol.ServerInfo{Name: serverName, Version: protocol.NewOptional(serverVersion)}}, nil
}

func (server cliLSPServer) Hover(_ context.Context, params *protocol.HoverParams) (*protocol.Hover, error) {
	if server.fail {
		return nil, fmt.Errorf("provider failed")
	}
	if os.Getenv("WIRECMD_LSP_ECHO_INIT_SUCCESS") == "1" {
		server.initializationOptions.mu.Lock()
		raw := append([]byte(nil), server.initializationOptions.raw...)
		server.initializationOptions.mu.Unlock()
		var decoded any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&decoded); err != nil {
			return nil, fmt.Errorf("decode initialization options for successful response")
		}
		pretty, _ := json.MarshalIndent(decoded, "", "  ")
		return &protocol.Hover{Contents: &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: string(pretty)}, Range: &protocol.Range{Start: params.Position, End: params.Position}}, nil
	}
	return &protocol.Hover{Contents: &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "**hover** " + server.provider}, Range: &protocol.Range{Start: params.Position, End: params.Position}}, nil
}

func (server cliLSPServer) SignatureHelp(_ context.Context, _ *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
	if server.fail {
		return nil, fmt.Errorf("provider failed")
	}
	if server.signatureMethodNotFound {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return &protocol.SignatureHelp{Signatures: []protocol.SignatureInformation{{
		Label: "fixture(value)", Documentation: &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "**signature** " + server.provider},
		Parameters: []protocol.ParameterInformation{{Label: protocol.String("value"), Documentation: protocol.String("fixture parameter")}},
	}}}, nil
}

func (server cliLSPServer) Diagnostic(_ context.Context, params *protocol.DocumentDiagnosticParams) (protocol.DocumentDiagnosticReport, error) {
	if server.unsupported || os.Getenv("WIRECMD_LSP_DIAGNOSTIC_METHOD_NOT_FOUND") == "1" {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	if params.PreviousResultID != nil || params.PartialResultToken != nil ||
		params.Identifier == nil || *params.Identifier != "fixture-diagnostics" {
		return nil, fmt.Errorf("expected a full diagnostic report request")
	}
	return &protocol.RelatedFullDocumentDiagnosticReport{
		FullDocumentDiagnosticReport: protocol.FullDocumentDiagnosticReport{
			Kind: "full", Items: []protocol.Diagnostic{{Message: protocol.String("diagnostic" + server.provider)}},
		},
	}, nil
}

func (server cliLSPServer) DocumentSymbol(_ context.Context, params *protocol.DocumentSymbolParams) (protocol.DocumentSymbolResult, error) {
	if server.fail {
		return nil, fmt.Errorf("provider failed")
	}
	detail := "fixture detail"
	return protocol.DocumentSymbolSlice{{Name: "Top" + server.provider, Detail: &detail, Kind: protocol.SymbolKindFunction, Range: protocol.Range{}, SelectionRange: protocol.Range{}, Children: []protocol.DocumentSymbol{{Name: "Child", Kind: protocol.SymbolKindVariable, Range: protocol.Range{}, SelectionRange: protocol.Range{}}}}}, nil
}

func (server cliLSPServer) Symbols(_ context.Context, params *protocol.WorkspaceSymbolParams) (protocol.WorkspaceSymbolResult, error) {
	if server.fail {
		return nil, fmt.Errorf("provider failed")
	}
	return protocol.SymbolInformationSlice{{BaseSymbolInformation: protocol.BaseSymbolInformation{Name: params.Query + server.provider, Kind: protocol.SymbolKindClass}, Location: protocol.Location{URI: uri.File("/workspace/symbol.go"), Range: protocol.Range{}}}}, nil
}

func (cliLSPServer) Initialized(context.Context, *protocol.InitializedParams) error { return nil }
func (cliLSPServer) Shutdown(context.Context) error                                 { return nil }
func (cliLSPServer) Exit(context.Context) error                                     { return nil }
func (cliLSPServer) DidOpen(context.Context, *protocol.DidOpenTextDocumentParams) error {
	return nil
}
func (cliLSPServer) DidChange(context.Context, *protocol.DidChangeTextDocumentParams) error {
	return nil
}
func (cliLSPServer) DidClose(context.Context, *protocol.DidCloseTextDocumentParams) error {
	return nil
}

func (server cliLSPServer) Definition(_ context.Context, params *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
	if os.Getenv("WIRECMD_LSP_ECHO_REQUEST_ERROR") == "1" {
		server.initializationOptions.mu.Lock()
		raw := append([]byte(nil), server.initializationOptions.raw...)
		server.initializationOptions.mu.Unlock()
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return nil, fmt.Errorf("decode captured initialization options")
		}
		pretty, _ := json.MarshalIndent(decoded, "", "  ")
		return nil, fmt.Errorf("definition rejected initialization options %s", pretty)
	}
	if os.Getenv("WIRECMD_LSP_ECHO_INIT_LOCATION") == "1" {
		server.initializationOptions.mu.Lock()
		raw := append([]byte(nil), server.initializationOptions.raw...)
		server.initializationOptions.mu.Unlock()
		pathValue := string(raw)
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return nil, fmt.Errorf("decode initialization options for location")
		}
		if text, ok := decoded.(string); ok {
			pathValue = text
		}
		return &protocol.Location{URI: uri.File(filepath.Join(os.TempDir(), pathValue)), Range: protocol.Range{}}, nil
	}
	if server.mode == "exit-on-definition" {
		os.Exit(0)
	}
	if server.fail {
		return nil, fmt.Errorf("provider failed")
	}
	if server.delay > 0 {
		if active := server.active.Add(1); active != 1 {
			server.active.Add(-1)
			return nil, fmt.Errorf("provider operations overlapped")
		}
		defer server.active.Add(-1)
		time.Sleep(server.delay)
	}
	if barrier := os.Getenv("WIRECMD_LSP_BARRIER"); barrier != "" {
		if err := os.WriteFile(filepath.Join(barrier, server.provider), nil, 0o600); err != nil {
			return nil, err
		}
		deadline := time.Now().Add(2 * time.Second)
		for {
			entries, err := os.ReadDir(barrier)
			if err != nil {
				return nil, err
			}
			if len(entries) >= 2 {
				break
			}
			if time.Now().After(deadline) {
				return nil, fmt.Errorf("providers did not overlap")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	target := uri.File(params.TextDocument.URI.FsPath() + ".definition" + server.provider)
	return protocol.LocationSlice{{URI: target, Range: protocol.Range{Start: protocol.Position{Line: 2, Character: 3}, End: protocol.Position{Line: 2, Character: 5}}}}, nil
}

func (server cliLSPServer) Declaration(_ context.Context, params *protocol.DeclarationParams) (protocol.DeclarationResult, error) {
	target := uri.File(params.TextDocument.URI.FsPath() + ".declaration" + server.provider)
	return &protocol.Location{URI: target, Range: protocol.Range{}}, nil
}

func (server cliLSPServer) TypeDefinition(_ context.Context, params *protocol.TypeDefinitionParams) (protocol.DefinitionResult, error) {
	target := uri.File(params.TextDocument.URI.FsPath() + ".type-definition" + server.provider)
	return protocol.LocationSlice{{URI: target, Range: protocol.Range{}}}, nil
}

func (server cliLSPServer) Implementation(_ context.Context, params *protocol.ImplementationParams) (protocol.DefinitionResult, error) {
	target := uri.File(params.TextDocument.URI.FsPath() + ".implementation" + server.provider)
	return protocol.LocationSlice{{URI: target, Range: protocol.Range{}}}, nil
}

func (server cliLSPServer) References(_ context.Context, params *protocol.ReferenceParams) ([]protocol.Location, error) {
	suffix := ".references-false"
	if params.Context.IncludeDeclaration {
		suffix = ".references-true"
	}
	return []protocol.Location{{URI: uri.File(params.TextDocument.URI.FsPath() + suffix + server.provider), Range: protocol.Range{}}}, nil
}
