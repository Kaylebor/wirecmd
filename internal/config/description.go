package config

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/njreid/gokdl2/document"
)

// Description is optional literal metadata. An explicitly empty description
// overrides a weaker source just as a nonempty one does.
type Description struct {
	Text string
	Provenance
}

func parseDescription(file string, node *document.Node, path string) (*Description, error) {
	text, err := parseLiteral(node, path)
	if err != nil {
		return nil, err
	}
	return &Description{Text: text, Provenance: provenance(file, path)}, nil
}

func parseSkillSelectionHint(file string, node *document.Node) (*Description, error) {
	const path = "wirecmd.skill-selection-hint"
	const maxLength = 160
	hint, err := parseDescription(file, node, path)
	if err != nil {
		return nil, err
	}
	for _, r := range hint.Text {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return nil, fmt.Errorf("%s: expected single-line text without control or formatting characters", path)
		}
	}
	hint.Text = strings.TrimSpace(hint.Text)
	if utf8.RuneCountInString(hint.Text) > maxLength {
		return nil, fmt.Errorf("%s: expected at most %d characters", path, maxLength)
	}
	return hint, nil
}

func parseToolDescription(file string, node *document.Node, serverPath string) (string, *Description, error) {
	path := serverPath + ".tool"
	if err := plainNode(node, path); err != nil {
		return "", nil, err
	}
	if len(node.Arguments) != 1 {
		return "", nil, fmt.Errorf("%s: expected one tool name", path)
	}
	name, err := literalText(node.Arguments[0], path)
	if err != nil {
		return "", nil, err
	}
	if strings.TrimSpace(name) == "" {
		return "", nil, fmt.Errorf("%s: tool name must not be empty", path)
	}
	path = fmt.Sprintf("%s[%q]", path, name)
	var description *Description
	for _, child := range node.Children {
		if nodeName(child) != "description" {
			return "", nil, fmt.Errorf("%s: unknown child node %q", path, nodeName(child))
		}
		if description != nil {
			return "", nil, fmt.Errorf("%s.description: duplicate description", path)
		}
		description, err = parseDescription(file, child, path+".description")
		if err != nil {
			return "", nil, err
		}
	}
	if description == nil {
		return "", nil, fmt.Errorf("%s: expected description", path)
	}
	return name, description, nil
}
