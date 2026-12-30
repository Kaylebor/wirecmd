package skills

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Kaylebor/wirecmd/internal/config"
	"github.com/Kaylebor/wirecmd/internal/observations"
)

func TestRenderInventory(t *testing.T) {
	cfg := &config.Config{
		Servers: []config.Server{
			{Name: "z", ToolDescriptions: map[string]*config.Description{"search": {Text: "Find things"}, "A": nil}},
			{Name: "a", Description: &config.Description{Text: "Repository search"}},
		},
		LSPs:  []config.LSP{{Name: "go", Selectors: []config.LSPSelector{{LanguageID: "go", Pattern: "**/*.go"}}}},
		Execs: []config.Exec{{Name: "build", Description: &config.Description{Text: "Build project"}}},
	}
	render := func() string { return string(Render(cfg, "wirecmd-project", "v1", "v1", "/work", nil, nil)) }
	got := render()
	if got != render() {
		t.Fatal("render is not deterministic")
	}
	for _, s := range []string{"name: wirecmd-project", "/work", "v1", "Repository search", "Declared tool", "search", "Find things", "**/*.go", "Build project", "historical", "Nested directories may differ", "https://github.com/Kaylebor/wirecmd/blob/v1/docs/configuration.md", "wirecmd lsp definition"} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %q", s)
		}
	}
	if strings.Index(got, "- ` a `") > strings.Index(got, "- ` z `") {
		t.Fatal("servers not sorted")
	}
	if strings.Index(got, "Declared tool ` A `") > strings.Index(got, "Declared tool ` search `") {
		t.Fatal("tools not sorted")
	}
	if strings.Contains(got, "../../docs/") {
		t.Fatal("relative documentation link")
	}
}

func TestRenderSafeMetadataAndDescriptionBudget(t *testing.T) {
	cfg := &config.Config{Servers: []config.Server{{
		Name:             "bad`\n\u202e# name",
		Description:      &config.Description{Text: strings.Repeat("界", 1500) + "\n---"},
		ToolDescriptions: map[string]*config.Description{"last-tool": nil},
	}}}
	got := string(Render(cfg, "wirecmd", "dev", "main", "", nil, nil))
	lines := strings.Split(got, "\n")
	var desc string
	if err := json.Unmarshal([]byte(strings.TrimPrefix(lines[2], "description: ")), &desc); err != nil {
		t.Fatal(err)
	}
	if utf8.RuneCountInString(desc) > 1024 {
		t.Fatal("description exceeds budget")
	}
	if strings.Contains(got, "\u202e") || strings.Contains(got, "bad`\n") {
		t.Fatal("unsafe control characters")
	}
	for _, s := range []string{"\\u{000A}", "\\u{202E}", "last-tool", "global declarations", "Trusted workspace configuration can add or override"} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %q", s)
		}
	}
}

func TestRenderObservedCatalog(t *testing.T) {
	cfg := &config.Config{Servers: []config.Server{{Name: "server", ToolDescriptions: map[string]*config.Description{
		"override": {Text: "configured description"}, "fallback": {Text: ""}, "declared": nil,
	}}}}
	record := observations.Record{
		Catalog: &observations.Catalog{ServerVersion: "1.2\n\u202e", Tools: []observations.Tool{
			{Name: "override", Description: "hidden upstream description"},
			{Name: "fallback", Title: "Title`", Description: "upstream description\n---"},
			{Name: "observed-only"},
		}},
		ObservedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	render := func(r observations.Record) string {
		return string(Render(cfg, "wirecmd", "v1", "v1", "", map[string]observations.Record{"server": r}, nil))
	}
	got := render(record)
	for _, s := range []string{"Historical catalog", "2026-01-02T03:04:05Z", "Current availability and authentication are unverified", "configured description", "upstream description", "Observed tool ` observed-only `", "Declared tool ` declared `", "\\u{202E}", "\\u{000A}"} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %q", s)
		}
	}
	if strings.Contains(got, "hidden upstream description") || strings.Contains(got, "\u202e") {
		t.Fatal("unsafe or overridden metadata rendered")
	}
	record.CheckedAt = time.Now()
	record.LastFailure = "untrusted upstream error"
	if got != render(record) {
		t.Fatal("check status changed skill content")
	}
	record.Catalog = &observations.Catalog{}
	empty := render(record)
	if !strings.Contains(empty, "Observed catalog was empty") || !strings.Contains(empty, "Declared tool ` override `") || strings.Contains(empty, "Observed tool ` observed-only `") {
		t.Fatal("empty catalog did not remove observed tools and retain declarations")
	}
	record.Catalog = nil
	if !strings.Contains(render(record), "No recorded catalog") {
		t.Fatal("missing catalog not distinguished")
	}
}

func TestRenderDescriptionPrioritizesRoutingMetadata(t *testing.T) {
	hint := strings.Repeat("界", 160)
	cfg := &config.Config{SkillSelectionHint: &config.Description{Text: hint}}
	for range 25 {
		cfg.Servers = append(cfg.Servers, config.Server{Name: strings.Repeat("a", 48)})
	}
	cfg.Servers = append(cfg.Servers, config.Server{
		Name: "dbhub", Description: &config.Description{Text: "Query SQL databases"},
		ToolDescriptions: map[string]*config.Description{"query": nil},
	})
	got := string(Render(cfg, "wirecmd", "v1", "v1", "", nil, nil))
	line := strings.SplitN(got, "\n", 4)[2]
	var description string
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "description: ")), &description); err != nil {
		t.Fatal(err)
	}
	if utf8.RuneCountInString(description) > 1024 || strings.Index(description, hint) > strings.Index(description, "MCP dbhub") {
		t.Fatal("hint exceeded budget or lost priority")
	}
	for _, want := range []string{hint, "OAuth", "jq", "MCP dbhub: Query SQL databases", "Tool dbhub/query"} {
		if !strings.Contains(line, want) {
			t.Errorf("selection description missing %q", want)
		}
	}
	for _, want := range []string{"[LOCAL.md](LOCAL.md)", "Tool inventory is incomplete", "Trusted workspace configuration can add or override MCP, LSP and exec providers"} {
		if !strings.Contains(got, want) {
			t.Errorf("generated body missing %q", want)
		}
	}
}
