package config

import (
	"fmt"
	"strings"

	"github.com/njreid/gokdl2/document"
)

// Exec is a named command with configured arguments and environment.
type Exec struct {
	Name  string
	Stdio Stdio
	Provenance
}

// ExecSource is a potentially partial named command layer.
type ExecSource struct {
	Name  string
	Stdio StdioSource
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
	if err := parseCommandChildren(file, node.Children, &profile.Stdio, true); err != nil {
		return ExecSource{}, err
	}
	return profile, nil
}
