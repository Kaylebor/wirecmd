package lspclient

import (
	"context"
	"fmt"
	"math"

	"github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	"go.lsp.dev/protocol"
)

// Diagnostic is a normalized finding for the requested document.
type Diagnostic struct {
	Range    Range  `json:"range"`
	Message  string `json:"message"`
	Severity uint32 `json:"severity,omitempty"`
	Source   string `json:"source,omitempty"`
	Code     any    `json:"code,omitempty"`
}

func diagnosticIdentifier(provider protocol.DiagnosticProvider) *string {
	switch options := provider.(type) {
	case *protocol.DiagnosticOptions:
		return options.Identifier
	case *protocol.DiagnosticRegistrationOptions:
		return options.Identifier
	default:
		return nil
	}
}

// Diagnostics synchronizes the document and pulls a full diagnostic report.
func (s *Session) Diagnostics(ctx context.Context, target *DefinitionTarget) ([]Diagnostic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fmt.Errorf("LSP session is closed")
	}
	if !s.status.Capabilities.Diagnostics {
		return nil, fmt.Errorf("%w: diagnostics", ErrCapabilityUnavailable)
	}
	if err := s.synchronize(ctx, target.path, target.uri, target.content, target.languageID); err != nil {
		return nil, err
	}
	var raw jsontext.Value
	params := &protocol.DocumentDiagnosticParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: target.uri},
		Identifier:   s.diagnosticIdentifier,
	}
	err := protocol.Call(ctx, s.conn, protocol.MethodTextDocumentDiagnostic, params, &raw)
	method := s.client.takeUnsupported()
	if err != nil {
		if method != "" {
			return nil, fmt.Errorf("%w: %s", ErrServerRequestUnsupported, method)
		}
		return nil, fmt.Errorf("request LSP diagnostics: %w", err)
	}
	return decodeDiagnostics(raw)
}

func decodeDiagnostics(raw jsontext.Value) ([]Diagnostic, error) {
	invalid := fmt.Errorf("%w: invalid full document diagnostic report", ErrResultUnsupported)
	var report struct {
		Kind  *string          `json:"kind"`
		Items []jsontext.Value `json:"items"`
	}
	// The SDK union requires kind:"full". Some servers, including gopls
	// v0.25.0, send an explicit empty kind with the full report's items.
	if err := json.Unmarshal(raw, &report); err != nil || report.Kind == nil ||
		(*report.Kind != "full" && *report.Kind != "") || report.Items == nil {
		return nil, invalid
	}
	results := make([]Diagnostic, 0, len(report.Items))
	type position struct {
		Line      *uint32 `json:"line"`
		Character *uint32 `json:"character"`
	}
	for _, item := range report.Items {
		var required struct {
			Range struct {
				Start position `json:"start"`
				End   position `json:"end"`
			} `json:"range"`
			Message jsontext.Value `json:"message"`
		}
		if err := json.Unmarshal(item, &required); err != nil || required.Message.Kind() != '"' {
			return nil, invalid
		}
		start, end := required.Range.Start, required.Range.End
		if start.Line == nil || start.Character == nil || end.Line == nil || end.Character == nil ||
			*start.Line > math.MaxInt32 || *start.Character > math.MaxInt32 ||
			*end.Line > math.MaxInt32 || *end.Character > math.MaxInt32 ||
			*start.Line > *end.Line || (*start.Line == *end.Line && *start.Character > *end.Character) {
			return nil, invalid
		}
		var diagnostic protocol.Diagnostic
		if err := json.Unmarshal(item, &diagnostic); err != nil {
			return nil, invalid
		}
		source, _ := diagnostic.Source.Get()
		message, ok := diagnostic.Message.(protocol.String)
		if !ok {
			return nil, invalid
		}
		var code any
		switch value := diagnostic.Code.(type) {
		case protocol.Integer:
			code = int32(value)
		case protocol.String:
			code = string(value)
		}
		results = append(results, Diagnostic{
			Range: normalizeRange(diagnostic.Range), Message: string(message),
			Severity: uint32(diagnostic.Severity), Source: source, Code: code,
		})
	}
	return results, nil
}
