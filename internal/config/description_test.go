package config

import (
	"strings"
	"testing"
)

func TestDescriptionComposition(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd {
		mcp "server" {
			description "base server"
			stdio "server"
			tool "Search" { description "base search"; }
			tool "search" { description "different tool"; }
		}
		lsp "go" { description "Go navigation"; selector language-id="go"; stdio "gopls"; }
		exec "query" { description "Query database"; command "query"; }
	}`)
	if err != nil {
		t.Fatal(err)
	}
	override, err := ParseString("project.kdl", `wirecmd {
		mcp "server" {
			description ""
			tool "Search" { description "project search"; }
		}
		lsp "go" { description "project navigation"; }
		exec "query" { description ""; }
	}`)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Compose(base, override)
	if err != nil {
		t.Fatal(err)
	}
	server := cfg.Servers[0]
	if server.Description == nil || server.Description.Text != "" || server.Description.File != "project.kdl" {
		t.Fatalf("server description = %#v", server.Description)
	}
	if got := server.ToolDescriptions["Search"]; got == nil || got.Text != "project search" || got.File != "project.kdl" {
		t.Fatalf("overridden tool description = %#v", got)
	}
	if got := server.ToolDescriptions["search"]; got == nil || got.Text != "different tool" || got.File != "base.kdl" {
		t.Fatalf("inherited tool description = %#v", got)
	}
	if got := cfg.LSPs[0].Description; got == nil || got.Text != "project navigation" || got.File != "project.kdl" {
		t.Fatalf("LSP description = %#v", got)
	}
	if got := cfg.Execs[0].Description; got == nil || got.Text != "" || got.File != "project.kdl" {
		t.Fatalf("exec description = %#v", got)
	}
}

func TestDescriptionRejectsInvalidConfiguration(t *testing.T) {
	for _, tt := range []struct {
		node string
		want string
	}{
		{`mcp "x" { description "a"; description "b"; }`, "duplicate description"},
		{`lsp "x" { description (template)"text"; }`, "value annotation"},
		{`exec "x" { description (secret)"env://X"; }`, "value annotation"},
		{`mcp "x" { tool "a" { description "x"; }; tool "a" { description "y"; }; }`, "duplicate tool"},
		{`mcp "x" { tool "a"; }`, "expected description"},
		{`mcp "x" { tool "" { description "x"; }; }`, "tool name must not be empty"},
		{`mcp "x" { tool "a" { description "x"; description "y"; }; }`, "duplicate description"},
		{`mcp "x" { tool "a" { other "x"; }; }`, "unknown child node"},
		{`exec "x" { description "a" extra="b"; }`, "annotations and properties"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			_, err := ParseString("source.kdl", "wirecmd { "+tt.node+" }")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}
