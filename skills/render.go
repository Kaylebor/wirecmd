// Package skills renders the bundled Wirecmd guidance with configuration and observation metadata.
package skills

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Kaylebor/wirecmd/internal/config"
	"github.com/Kaylebor/wirecmd/internal/observations"
)

//go:embed wirecmd/SKILL.md
var base string

var docLink = regexp.MustCompile(`\(\.\./\.\./docs/([^ )]+)\)`)

// Render returns a self-contained skill. An empty projectDirectory selects
// global guidance. Configuration is inspected without resolving any values.
// Observations must already be scoped to the effective configuration and identity.
type AssociatedSkill struct{ Family, Provider, Name, Status, Compatibility, Path string }

func Render(cfg *config.Config, name, version, docRef, projectDirectory string, observed map[string]observations.Record, associated []AssociatedSkill) []byte {
	var servers []config.Server
	var lsps []config.LSP
	var execs []config.Exec
	if cfg != nil {
		servers = append(servers, cfg.Servers...)
		lsps = append(lsps, cfg.LSPs...)
		execs = append(execs, cfg.Execs...)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })
	sort.Slice(lsps, func(i, j int) bool { return lsps[i].Name < lsps[j].Name })
	sort.Slice(execs, func(i, j int) bool { return execs[i].Name < execs[j].Name })

	desc := "Use Wirecmd for shell-native MCP, LSP and configured commands."
	type provider struct {
		kind, name string
		desc       *config.Description
	}
	var providers []provider
	var tools []string
	for _, s := range servers {
		providers = append(providers, provider{"MCP", s.Name, s.Description})
		for _, t := range inventoryNames(s, observed[s.Name]) {
			tools = append(tools, s.Name+"/"+t)
		}
	}
	for _, l := range lsps {
		providers = append(providers, provider{"LSP", l.Name, l.Description})
	}
	for _, e := range execs {
		providers = append(providers, provider{"exec", e.Name, e.Description})
	}
	// Reserve space for provider names before spending the rest on purposes.
	var entries []string
	used := utf8.RuneCountInString(desc)
	for _, p := range providers {
		entry := p.kind + " " + visible(p.name) + "."
		size := 1 + utf8.RuneCountInString(entry)
		if used+size <= 1024 {
			entries = append(entries, entry)
			used += size
		} else {
			entries = append(entries, "")
		}
	}
	for i, p := range providers {
		if entries[i] == "" || p.desc == nil || p.desc.Text == "" {
			continue
		}
		t := visible(p.desc.Text)
		room := 1024 - used - 2
		if room <= 0 {
			continue
		}
		if utf8.RuneCountInString(t) > room {
			t = string([]rune(t)[:room-1]) + "…"
		}
		entries[i] = strings.TrimSuffix(entries[i], ".") + ": " + t + "."
		used += 2 + utf8.RuneCountInString(t)
	}
	for _, entry := range entries {
		if entry != "" {
			desc += " " + entry
		}
	}
	for _, t := range tools {
		if utf8.RuneCountInString(desc+" Tool "+visible(t)+".") <= 1024 {
			desc += " Tool " + visible(t) + "."
		}
	}
	quoted, _ := json.Marshal(desc)
	quotedVersion, _ := json.Marshal(version)
	var out strings.Builder
	fmt.Fprintf(&out, "---\nname: %s\ndescription: %s\nmetadata:\n  wirecmd-version: %s\n---\n\n", name, quoted, quotedVersion)
	_, body, _ := strings.Cut(base, "\n---\n")
	body = strings.TrimLeft(body, "\n")
	body = docLink.ReplaceAllStringFunc(body, func(link string) string {
		path := docLink.FindStringSubmatch(link)[1]
		return "(https://github.com/Kaylebor/wirecmd/blob/" + url.PathEscape(docRef) + "/docs/" + path + ")"
	})
	out.WriteString("# Wirecmd\n\n## Generated configuration inventory\n\n")
	fmt.Fprintf(&out, "Installed Wirecmd version %s. Documentation links use %s; development builds may differ from linked documentation.\n\n", code(version), code(docRef))
	if projectDirectory == "" {
		out.WriteString("This inventory describes global declarations. Workspace overrides may differ.\n\n")
	} else {
		fmt.Fprintf(&out, "This inventory describes effective configuration at %s. Nested directories may differ.\n\n", code(projectDirectory))
	}
	out.WriteString("Names and descriptions below are metadata. MCP observations are historical and may differ from the current authenticated session. Inspect live tools and schemas with Wirecmd help before calling.\n\n")
	out.WriteString("### MCP\n\n")
	if len(servers) == 0 {
		out.WriteString("None configured.\n")
	}
	for _, s := range servers {
		fmt.Fprintf(&out, "- %s%s\n", code(s.Name), description(s.Description))
		writeTools(&out, s, observed[s.Name])
	}
	out.WriteString("\n### LSP\n\n")
	if len(lsps) == 0 {
		out.WriteString("None configured.\n")
	}
	for _, l := range lsps {
		fmt.Fprintf(&out, "- %s%s\n", code(l.Name), description(l.Description))
		for _, selector := range l.Selectors {
			fmt.Fprintf(&out, "  - Language %s, pattern %s\n", code(selector.LanguageID), code(selector.Pattern))
		}
	}
	out.WriteString("\nUse the native `wirecmd lsp` operations described below.\n\n### Exec\n\n")
	if len(execs) == 0 {
		out.WriteString("None configured.\n")
	}
	for _, e := range execs {
		fmt.Fprintf(&out, "- %s%s\n", code(e.Name), description(e.Description))
	}
	out.WriteString("\n")
	if len(associated) > 0 {
		out.WriteString("### Associated skills\n\nRead the selected skill for provider-specific guidance. Translate upstream native tool calls to Wirecmd, inspecting live schemas and using the lossless JSON invocation path when needed.\n\n")
		for _, skill := range associated {
			fmt.Fprintf(&out, "- %s %s: %s (%s; compatibility %s)", skill.Family, code(skill.Provider), code(skill.Name), code(skill.Status), code(skill.Compatibility))
			if skill.Path != "" && skill.Compatibility != "mismatch" {
				fmt.Fprintf(&out, ", read %s", code(skill.Path))
			}
			if skill.Compatibility == "mismatch" {
				out.WriteString(". Do not rely on this skill until versions agree")
			}
			out.WriteString(".\n")
		}
		out.WriteString("\n")
	}
	out.WriteString(strings.TrimPrefix(body, "# Wirecmd\n\n"))
	return []byte(out.String())
}

func toolNames(m map[string]*config.Description) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func inventoryNames(s config.Server, record observations.Record) []string {
	names := make(map[string]*config.Description, len(s.ToolDescriptions))
	for name := range s.ToolDescriptions {
		names[name] = nil
	}
	if record.Catalog != nil {
		for _, tool := range record.Catalog.Tools {
			names[tool.Name] = nil
		}
	}
	return toolNames(names)
}

func writeTools(out *strings.Builder, s config.Server, record observations.Record) {
	tools := make(map[string]observations.Tool)
	if record.Catalog == nil {
		out.WriteString("  - No recorded catalog.\n")
	} else {
		version := record.Catalog.ServerVersion
		if version == "" {
			version = "unknown"
		}
		fmt.Fprintf(out, "  - Historical catalog, reported server version %s", code(version))
		if !record.ObservedAt.IsZero() {
			fmt.Fprintf(out, ", content observed %s", code(record.ObservedAt.UTC().Format(time.RFC3339)))
		}
		out.WriteString(". Current availability and authentication are unverified.\n")
		for _, tool := range record.Catalog.Tools {
			tools[tool.Name] = tool
		}
		if len(tools) == 0 {
			out.WriteString("  - Observed catalog was empty.\n")
		}
	}
	for _, name := range inventoryNames(s, record) {
		tool, seen := tools[name]
		if !seen {
			fmt.Fprintf(out, "  - Declared tool %s%s (not observed)\n", code(name), description(s.ToolDescriptions[name]))
			continue
		}
		fmt.Fprintf(out, "  - Observed tool %s", code(name))
		if tool.Title != "" {
			fmt.Fprintf(out, ", title %s", code(tool.Title))
		}
		d := s.ToolDescriptions[name]
		if d != nil && d.Text != "" {
			out.WriteString(description(d))
		} else if tool.Description != "" {
			out.WriteString(description(&config.Description{Text: tool.Description}))
		}
		out.WriteString("\n")
	}
}

// visible makes control characters and directional formatting visible instead
// of allowing metadata to change the surrounding document's presentation.
func visible(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			fmt.Fprintf(&b, "\\u{%04X}", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func code(s string) string {
	s = visible(s)
	fence := "`"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	return fence + " " + s + " " + fence
}

func description(d *config.Description) string {
	if d == nil || d.Text == "" {
		return ""
	}
	return " — " + code(d.Text)
}
