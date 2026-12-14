package cli

import "github.com/Kaylebor/wirecmd/internal/lspclient"

type lspDiagnostic struct {
	Provider string `json:"provider"`
	lspclient.Diagnostic
}

type lspDiagnosticProviderOutcome struct {
	Name   string     `json:"name"`
	Status string     `json:"status"`
	Error  *errorBody `json:"error,omitempty"`
}

type lspDiagnosticResult struct {
	Operation   string                         `json:"operation"`
	File        string                         `json:"file"`
	Partial     bool                           `json:"partial"`
	Diagnostics []lspDiagnostic                `json:"diagnostics"`
	Providers   []lspDiagnosticProviderOutcome `json:"providers"`
}

type lspDiagnosticEnvelope struct {
	OK  bool                `json:"ok"`
	LSP lspDiagnosticResult `json:"lsp"`
}

func redactLSPDiagnostics(diagnostics []lspclient.Diagnostic, redactor *redactor) []lspclient.Diagnostic {
	visible := diagnostics[:0]
	for _, diagnostic := range diagnostics {
		if protectedLSPRange(diagnostic.Range, redactor) || redactor.matchesProtectedJSONUint32(diagnostic.Severity) {
			continue
		}
		switch code := diagnostic.Code.(type) {
		case string:
			diagnostic.Code = redactor.Redact(code)
		case int32:
			if redactor.matchesProtectedJSONInt(int(code)) {
				diagnostic.Code = nil
			}
		}
		diagnostic.Message = redactor.Redact(diagnostic.Message)
		diagnostic.Source = redactor.Redact(diagnostic.Source)
		visible = append(visible, diagnostic)
	}
	return visible
}

func aggregateLSPDiagnostics(file string, matches []lspMatch, results []lspProviderRun) (any, *appError) {
	result := lspDiagnosticResult{
		Operation: lspDiagnostics, File: file,
		Diagnostics: make([]lspDiagnostic, 0),
		Providers:   make([]lspDiagnosticProviderOutcome, len(matches)),
	}
	succeeded := false
	var firstErr *appError
	for index, match := range matches {
		run := results[index]
		outcome := lspDiagnosticProviderOutcome{Name: match.Definition.Name}
		switch {
		case run.Unsupported:
			outcome.Status = "unsupported"
		case run.Err != nil:
			outcome.Status = "failed"
			outcome.Error = bodyFromAppError(run.Err)
			if firstErr == nil {
				firstErr = run.Err
			}
		default:
			outcome.Status = "ok"
			succeeded = true
			for _, diagnostic := range run.Diagnostics {
				result.Diagnostics = append(result.Diagnostics, lspDiagnostic{Provider: outcome.Name, Diagnostic: diagnostic})
			}
		}
		result.Providers[index] = outcome
	}
	if succeeded {
		result.Partial = firstErr != nil
		return lspDiagnosticEnvelope{OK: true, LSP: result}, nil
	}
	if firstErr == nil {
		firstErr = protocolError("lsp_capability_unavailable", "no matching LSP provider advertises pull diagnostics", "configure a matching LSP that supports textDocument/diagnostic")
	}
	firstErr.details = map[string]any{"providers": result.Providers}
	return nil, firstErr
}
