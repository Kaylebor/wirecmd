package lspclient

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-json-experiment/json/jsontext"
)

func TestDecodeDiagnostics(t *testing.T) {
	// Shape captured from gopls 0.25.0 with pullDiagnostics enabled.
	const emptyKind = `{"kind":"","items":[{"range":{"start":{"line":1,"character":12},"end":{"line":1,"character":19}},"severity":1,"code":"IncompatibleAssign","source":"compiler","message":"incompatible assignment"}]}`
	for _, raw := range []string{emptyKind, strings.Replace(emptyKind, `"kind":""`, `"kind":"full"`, 1)} {
		items, err := decodeDiagnostics(jsontext.Value(raw))
		if err != nil || len(items) != 1 || items[0].Range.Start != (Point{Line: 2, Column: 13}) ||
			items[0].Code != "IncompatibleAssign" || items[0].Source != "compiler" || items[0].Severity != 1 {
			t.Fatalf("diagnostics=%#v, error=%v", items, err)
		}
	}
	items, err := decodeDiagnostics(jsontext.Value(`{"kind":"","items":[]}`))
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("empty report=%#v, error=%v", items, err)
	}
	for _, raw := range []string{
		`null`, `{"items":[]}`, `{"kind":null,"items":[]}`, `{"kind":"unchanged","items":[]}`,
		`{"kind":""}`, `{"kind":"","items":null}`, `{"kind":"","items":[null]}`,
		`{"kind":"","items":[{"message":"private fixture"}]}`,
		`{"kind":"","items":[{"range":{"start":{},"end":{"line":0,"character":0}},"message":"missing position"}]}`,
		`{"kind":"full","items":[{"range":{"start":{"line":0,"character":1},"end":{"line":0,"character":0}},"message":"reversed range"}]}`,
		`{"kind":"full","items":[{"range":{"start":{"line":0,"character":0},"end":{"line":4294967295,"character":0}},"message":"out of bounds"}]}`,
		`{"kind":"full","kind":"","items":[]}`,
	} {
		_, err := decodeDiagnostics(jsontext.Value(raw))
		if !errors.Is(err, ErrResultUnsupported) || strings.Contains(err.Error(), "private fixture") {
			t.Errorf("decodeDiagnostics(%s) error=%v", raw, err)
		}
	}
}
