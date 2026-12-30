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

	_, descriptionLine, _ := strings.Cut(base, "\ndescription: ")
	desc, _, _ := strings.Cut(descriptionLine, "\n")
	if cfg != nil && cfg.SkillSelectionHint != nil && cfg.SkillSelectionHint.Text != "" {
		desc += " " + visible(cfg.SkillSelectionHint.Text)
	}
	var purposes, tools, names []string
	addProvider := func(kind, name string, purpose *config.Description) {
		label := kind + " " + visible(name)
		if purpose == nil || purpose.Text == "" {
			names = append(names, label+".")
			return
		}
		summary := []rune(visible(purpose.Text))
		if len(summary) > 140 {
			summary = append(summary[:139], '…')
		}
		purposes = append(purposes, label+": "+string(summary)+".")
	}
	for _, s := range servers {
		addProvider("MCP", s.Name, s.Description)
		for _, t := range inventoryNames(s, observed[s.Name]) {
			tools = append(tools, "Tool "+visible(s.Name+"/"+t)+".")
		}
	}
	for _, l := range lsps {
		addProvider("LSP", l.Name, l.Description)
	}
	for _, e := range execs {
		addProvider("exec", e.Name, e.Description)
	}
	// Prefer configured purposes and specific tool names to bare provider names.
	for _, group := range [][]string{purposes, tools, names} {
		for _, entry := range group {
			if utf8.RuneCountInString(desc)+1+utf8.RuneCountInString(entry) <= 1024 {
				desc += " " + entry
			}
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
	routing, body, _ := strings.Cut(body, "## Command output")
	out.WriteString(routing)
	out.WriteString("Read [LOCAL.md](LOCAL.md) beside this skill if present for local routing preferences.\n\n## Generated configuration inventory\n\n")
	fmt.Fprintf(&out, "Installed Wirecmd version %s. Documentation links use %s; development builds may differ from linked documentation.\n\n", code(version), code(docRef))
	if projectDirectory == "" {
		out.WriteString("This inventory describes global declarations. Trusted workspace configuration can add or override MCP, LSP and exec providers. Use the project skill if available. From your working directory, run `wirecmd mcp` to discover MCP servers and `wirecmd lsp status` to inspect LSP providers.\n\n")
	} else {
		fmt.Fprintf(&out, "This inventory describes effective configuration at %s. Nested directories may differ.\n\n", code(projectDirectory))
	}
	out.WriteString("Names and descriptions below are metadata. MCP observations are historical and may differ from the current authenticated session. Inspect live tools and schemas with Wirecmd help before calling.\n\n")
	out.WriteString("### MCP\n\n")
	if len(servers) == 0 {
		out.WriteString("None in this inventory.\n")
	}
	for _, s := range servers {
		fmt.Fprintf(&out, "- %s%s\n", code(s.Name), description(s.Description))
		writeTools(&out, s, observed[s.Name])
	}
	out.WriteString("\n### LSP\n\n")
	if len(lsps) == 0 {
		out.WriteString("None in this inventory.\n")
	}
	for _, l := range lsps {
		fmt.Fprintf(&out, "- %s%s\n", code(l.Name), description(l.Description))
		for _, selector := range l.Selectors {
			fmt.Fprintf(&out, "  - Language %s, pattern %s\n", code(selector.LanguageID), code(selector.Pattern))
		}
	}
	out.WriteString("\nUse the native `wirecmd lsp` operations described below.\n\n### Exec\n\n")
	if len(execs) == 0 {
		out.WriteString("None in this inventory.\n")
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
	out.WriteString("## Command output")
	out.WriteString(body)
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
		out.WriteString("  - No recorded catalog. Tool inventory is incomplete. Run `wirecmd mcp SERVER` from the working directory for live tools, or use `wirecmd skill refresh` with the applicable scope to record a catalog.\n")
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
