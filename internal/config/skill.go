package config

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/njreid/gokdl2/document"
)

type SkillKind string

const (
	SkillLocal     SkillKind = "local"
	SkillReference SkillKind = "reference"
	SkillGit       SkillKind = "git"
	SkillCommand   SkillKind = "command"
)

// SkillSource is an atomic source selection. Provenance identifies the
// configuration file against which a relative local path is resolved.
type SkillSource struct {
	Kind     SkillKind
	Location string
	Ref      string
	Path     string
	Command  *Stdio
	Provenance
}

// Skill is an associated provider skill. A nil source or version in a source
// layer inherits the corresponding value from a weaker layer.
type Skill struct {
	Source          *SkillSource
	ProviderVersion *Description
	Removed         bool
	Provenance
}

// ValidSkillName implements the Agent Skills directory and frontmatter name syntax.
func ValidSkillName(name string) bool {
	if len(name) == 0 || len(name) > 64 || strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") || strings.Contains(name, "--") {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func parseSkill(file string, node *document.Node, providerPath string) (string, *Skill, error) {
	path := providerPath + ".skill"
	if err := plainNode(node, path); err != nil {
		return "", nil, err
	}
	if len(node.Arguments) < 1 || len(node.Arguments) > 2 {
		return "", nil, fmt.Errorf("%s: expected a skill name and optional false", path)
	}
	name, err := literalText(node.Arguments[0], path)
	if err != nil {
		return "", nil, err
	}
	if !ValidSkillName(name) {
		return "", nil, fmt.Errorf("%s: invalid skill name %q", path, name)
	}
	path = fmt.Sprintf("%s[%q]", path, name)
	skill := &Skill{Provenance: provenance(file, path)}
	if len(node.Arguments) == 2 {
		value := node.Arguments[1]
		if value.Type != "" || value.Value != false || len(node.Children) != 0 {
			return "", nil, fmt.Errorf("%s: only #false without children removes a skill", path)
		}
		skill.Removed = true
		return name, skill, nil
	}
	for _, child := range node.Children {
		switch nodeName(child) {
		case "local", "reference", "git", "command":
			if skill.Source != nil {
				return "", nil, fmt.Errorf("%s: duplicate skill source", path)
			}
			source, err := parseSkillSource(file, child, path)
			if err != nil {
				return "", nil, err
			}
			skill.Source = source
		case "provider-version":
			if skill.ProviderVersion != nil {
				return "", nil, fmt.Errorf("%s: duplicate provider-version", path)
			}
			skill.ProviderVersion, err = parseDescription(file, child, path+".provider-version")
			if err != nil {
				return "", nil, err
			}
		default:
			return "", nil, fmt.Errorf("%s: unknown child node %q", path, nodeName(child))
		}
	}
	return name, skill, nil
}

func parseSkillSource(file string, node *document.Node, path string) (*SkillSource, error) {
	kind := SkillKind(nodeName(node))
	path += "." + string(kind)
	if err := plainNode(node, path); err != nil {
		return nil, err
	}
	if kind == SkillCommand {
		return parseSkillCommand(file, node, path)
	}
	if len(node.Arguments) != 1 {
		return nil, fmt.Errorf("%s: expected one location", path)
	}
	location, err := literalText(node.Arguments[0], path)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(location) == "" {
		return nil, fmt.Errorf("%s: location must not be empty", path)
	}
	source := &SkillSource{Kind: kind, Location: location, Provenance: provenance(file, path)}
	seen := map[string]bool{}
	for _, child := range node.Children {
		field := nodeName(child)
		if kind != SkillGit || (field != "ref" && field != "path") {
			return nil, fmt.Errorf("%s: unknown child node %q", path, field)
		}
		if seen[field] {
			return nil, fmt.Errorf("%s: duplicate %s", path, field)
		}
		seen[field] = true
		value, err := parseLiteral(child, path+"."+field)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("%s.%s: must not be empty", path, field)
		}
		if field == "ref" {
			source.Ref = value
		} else {
			source.Path = value
		}
	}
	return source, nil
}

func parseSkillCommand(file string, node *document.Node, path string) (*SkillSource, error) {
	if len(node.Arguments) != 1 {
		return nil, fmt.Errorf("%s: expected one executable", path)
	}
	p := provenance(file, path)
	command, err := parseProviderValue(node.Arguments[0], p, false)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(command.Text) == "" {
		return nil, fmt.Errorf("%s: executable must not be empty", path)
	}
	stdio := Stdio{Command: command, CommandProvenance: p, Provenance: p}
	var output string
	var commandChildren []*document.Node
	for _, child := range node.Children {
		switch nodeName(child) {
		case "output":
			if output != "" {
				return nil, fmt.Errorf("%s: duplicate output", path)
			}
			output, err = parseLiteral(child, path+".output")
			if err != nil {
				return nil, err
			}
			if !filepath.IsLocal(output) || output == "." || filepath.Clean(output) != output || strings.Contains(output, "\\") || strings.ContainsFunc(output, unicode.IsControl) {
				return nil, fmt.Errorf("%s.output: expected a clean relative directory path", path)
			}
		case "arg", "env":
			commandChildren = append(commandChildren, child)
		default:
			return nil, fmt.Errorf("%s: unknown child node %q", path, nodeName(child))
		}
	}
	if output == "" {
		return nil, fmt.Errorf("%s: output is required", path)
	}
	partial := StdioSource{Provenance: p}
	if err := parseCommandChildren(file, commandChildren, &partial, true); err != nil {
		return nil, err
	}
	for _, env := range partial.Env {
		if env.Name == "" || strings.ContainsAny(env.Name, "=\x00") {
			return nil, fmt.Errorf("%s: invalid environment name for skill staging", path)
		}
		switch env.Name {
		case "HOME", "PWD", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "XDG_CONFIG_DIRS", "XDG_DATA_DIRS", "CODEX_HOME", "TMPDIR", "WIRECMD_SKILL_STAGE":
			return nil, fmt.Errorf("%s: environment name is reserved for skill staging", env.Path)
		}
	}
	composeStdio(&stdio, &partial)
	return &SkillSource{Kind: SkillCommand, Command: &stdio, Path: output, Provenance: p}, nil
}

func addSkill(file string, node *document.Node, path string, skills *map[string]*Skill) error {
	name, skill, err := parseSkill(file, node, path)
	if err != nil {
		return err
	}
	if *skills == nil {
		*skills = make(map[string]*Skill)
	}
	if _, exists := (*skills)[name]; exists {
		return fmt.Errorf("%s: duplicate skill", skill.Path)
	}
	(*skills)[name] = skill
	return nil
}

func composeSkills(result *map[string]*Skill, partial map[string]*Skill) {
	for name, skill := range partial {
		if skill.Removed {
			delete(*result, name)
			continue
		}
		if *result == nil {
			*result = make(map[string]*Skill)
		}
		merged := &Skill{}
		if previous := (*result)[name]; previous != nil {
			*merged = *previous
		}
		merged.Provenance = skill.Provenance
		if skill.Source != nil {
			merged.Source = skill.Source
		}
		if skill.ProviderVersion != nil {
			merged.ProviderVersion = skill.ProviderVersion
		}
		(*result)[name] = merged
	}
}

func validateSkills(skills map[string]*Skill) error {
	for _, skill := range skills {
		if skill.Source == nil {
			return fmt.Errorf("%s: skill source is required", skill.Path)
		}
	}
	return nil
}
