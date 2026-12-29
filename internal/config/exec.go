package config

import (
	"fmt"
	"strings"

	"github.com/njreid/gokdl2/document"
)

// Exec is a named command with configured arguments and environment.
type Exec struct {
	Name        string
	Skills      map[string]*Skill
	Description *Description
	Stdio       Stdio
	Provenance
}

// ExecSource is a potentially partial named command layer.
type ExecSource struct {
	Name        string
	Skills      map[string]*Skill
	Description *Description
	Stdio       StdioSource
	Provenance
}

func parseExec(file string, node *document.Node) (ExecSource, error) {
	const root = "wirecmd.exec"
	if err := plainNode(node, root); err != nil {
		return ExecSource{}, err
	}
	if len(node.Arguments) != 1 {
		return ExecSource{}, fmt.Errorf("%s: expected one name", root)
	}
	name, err := literalText(node.Arguments[0], root)
	if err != nil {
		return ExecSource{}, err
	}
	if strings.TrimSpace(name) == "" {
		return ExecSource{}, fmt.Errorf("%s: name must not be empty", root)
	}
	if strings.HasPrefix(name, "-") {
		return ExecSource{}, fmt.Errorf("%s: name cannot start with a hyphen", root)
	}
	p := provenance(file, fmt.Sprintf("%s[%q]", root, name))
	profile := ExecSource{Name: name, Stdio: StdioSource{Provenance: p}, Provenance: p}
	var commandChildren []*document.Node
	for _, child := range node.Children {
		if nodeName(child) == "skill" {
			if err := addSkill(file, child, p.Path, &profile.Skills); err != nil {
				return ExecSource{}, err
			}
			continue
		}
		if nodeName(child) != "description" {
			commandChildren = append(commandChildren, child)
			continue
		}
		if profile.Description != nil {
			return ExecSource{}, fmt.Errorf("%s.description: duplicate description", p.Path)
		}
		profile.Description, err = parseDescription(file, child, p.Path+".description")
		if err != nil {
			return ExecSource{}, err
		}
	}
	if err := parseCommandChildren(file, commandChildren, &profile.Stdio, true); err != nil {
		return ExecSource{}, err
	}
	return profile, nil
}
