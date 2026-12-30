// Package skillmetadata reads the frontmatter of an external skill without
// modifying or executing any part of the package.
package skillmetadata

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/Kaylebor/wirecmd/internal/config"
	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/loaderlimits"
)

const maxFrontmatter = 64 * 1024

// Metadata contains declared values from SKILL.md. Version describes the
// skill's own metadata.version, when present.
type Metadata struct {
	Name, Description, Version, Compatibility string
}

// Read reads the root SKILL.md of directory. expectedName is the publication
// directory name, which can differ from the staging directory name.
func Read(directory, expectedName string) (Metadata, error) {
	if !config.ValidSkillName(expectedName) {
		return Metadata{}, errors.New("invalid expected skill name")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Metadata{}, errors.New("cannot open skill directory")
	}
	defer root.Close()
	info, err := root.Lstat("SKILL.md")
	if err != nil || !info.Mode().IsRegular() {
		return Metadata{}, errors.New("skill directory must contain a regular SKILL.md")
	}
	f, err := root.Open("SKILL.md")
	if err != nil {
		return Metadata{}, errors.New("cannot open SKILL.md")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return Metadata{}, errors.New("SKILL.md changed while opening")
	}
	// Read only enough to contain the opening and closing delimiters and the
	// maximum frontmatter. The Markdown body may be arbitrarily large.
	prefix, err := io.ReadAll(io.LimitReader(f, maxFrontmatter+16))
	if err != nil {
		return Metadata{}, errors.New("cannot read SKILL.md")
	}
	front, _, err := frontmatter(prefix)
	if err != nil {
		return Metadata{}, err
	}
	var fields map[string]any
	err = yaml.Load(front, &fields, yaml.WithUniqueKeys(true),
		yaml.WithPlugin(loaderlimits.New(loaderlimits.DepthValue(64), loaderlimits.AliasValue(0))))
	if err != nil || fields == nil {
		// Parser errors can contain arbitrary upstream text.
		return Metadata{}, errors.New("invalid SKILL.md YAML frontmatter")
	}
	name, ok := fields["name"].(string)
	if !ok || name != expectedName {
		return Metadata{}, errors.New("SKILL.md name must match the configured skill name")
	}
	desc, ok := fields["description"].(string)
	if !ok || strings.TrimSpace(desc) == "" || utf8.RuneCountInString(desc) > 1024 {
		return Metadata{}, errors.New("SKILL.md requires a nonempty string description of at most 1024 characters")
	}
	m := Metadata{Name: name, Description: desc}
	if value, present := fields["compatibility"]; present {
		text, ok := value.(string)
		if !ok || utf8.RuneCountInString(text) > 500 {
			return Metadata{}, errors.New("SKILL.md compatibility must be a string of at most 500 characters")
		}
		m.Compatibility = text
	}
	if value, present := fields["metadata"]; present {
		metadata, ok := value.(map[string]any)
		if !ok {
			return Metadata{}, errors.New("SKILL.md metadata must be a string mapping")
		}
		for _, v := range metadata {
			if _, ok := v.(string); !ok {
				return Metadata{}, errors.New("SKILL.md metadata must contain string values")
			}
		}
		m.Version, _ = metadata["version"].(string)
	}
	return m, nil
}

// WithBodyNote inserts guidance after the closing frontmatter delimiter,
// preserving the original frontmatter and body bytes.
func WithBodyNote(data []byte, note string) ([]byte, error) {
	_, offset, err := frontmatter(data)
	if err != nil {
		return nil, err
	}
	newline := "\n"
	if bytes.HasPrefix(data, []byte("---\r\n")) {
		newline = "\r\n"
	}
	out := make([]byte, 0, len(data)+len(note)+4*len(newline))
	out = append(out, data[:offset]...)
	if !bytes.HasSuffix(out, []byte("\n")) {
		out = append(out, newline...)
	}
	out = append(out, newline...)
	out = append(out, note...)
	out = append(out, newline+newline...)
	return append(out, data[offset:]...), nil
}

func frontmatter(prefix []byte) ([]byte, int, error) {
	line, rest, ok := bytes.Cut(prefix, []byte("\n"))
	if !ok || !bytes.Equal(bytes.TrimSuffix(line, []byte("\r")), []byte("---")) {
		return nil, 0, errors.New("SKILL.md must start with a YAML frontmatter delimiter")
	}
	start := len(prefix) - len(rest)
	for len(rest) > 0 {
		line, next, hasNewline := bytes.Cut(rest, []byte("\n"))
		if bytes.Equal(bytes.TrimSuffix(line, []byte("\r")), []byte("---")) {
			end := len(prefix) - len(rest)
			if end-start > maxFrontmatter {
				break
			}
			return prefix[start:end], len(prefix) - len(next), nil
		}
		if !hasNewline || len(prefix)-len(next)-start > maxFrontmatter {
			break
		}
		rest = next
	}
	return nil, 0, errors.New("SKILL.md frontmatter is missing a closing delimiter or exceeds 64 KiB")
}
