package skillmetadata

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkill(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRead(t *testing.T) {
	dir := writeSkill(t, "---\r\nname: example\r\ndescription: >\r\n  Search the\r\n  project.\r\ncompatibility: |\r\n  Requires a shell.\r\nmetadata:\r\n  version: \"2.1\"\r\n  author: example\r\nextra:\r\n  nested: true\r\n---\r\n# Instructions\r\n"+strings.Repeat("x", maxFrontmatter*2))
	got, err := Read(dir, "example")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "example" || got.Description != "Search the project.\n" || got.Version != "2.1" || got.Compatibility != "Requires a shell.\n" {
		t.Fatalf("unexpected metadata: %#v", got)
	}
}

func TestReadInvalid(t *testing.T) {
	for name, content := range map[string]string{
		"missing delimiter":   "name: example",
		"missing close":       "---\nname: example\n",
		"mismatch":            "---\nname: other\ndescription: test\n---\n",
		"duplicate":           "---\nname: example\nname: other\ndescription: test\n---\n",
		"invalid yaml":        "---\nname: [secret\n---\n",
		"missing description": "---\nname: example\n---\n",
		"numeric description": "---\nname: example\ndescription: 42\n---\n",
		"invalid metadata":    "---\nname: example\ndescription: test\nmetadata: [bad]\n---\n",
		"numeric version":     "---\nname: example\ndescription: test\nmetadata: {version: 2}\n---\n",
		"long compatibility":  "---\nname: example\ndescription: test\ncompatibility: " + strings.Repeat("x", 501) + "\n---\n",
		"oversized":           "---\nname: example\ndescription: " + strings.Repeat("x", maxFrontmatter) + "\n---\n",
		"alias":               "---\nname: example\ndescription: &d test\nother: *d\n---\n",
		"multiple documents":  "---\nname: example\ndescription: test\n--- \nname: evil\n---\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Read(writeSkill(t, content), "example")
			if err == nil {
				t.Fatal("expected error")
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatal("error exposed input")
			}
		})
	}
}

func TestReadMissingAndSymlink(t *testing.T) {
	dir := t.TempDir()
	if _, err := Read(dir, "example"); err == nil {
		t.Fatal("missing file accepted")
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("---\nname: example\ndescription: test\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "SKILL.md")); err != nil {
		t.Skip(err)
	}
	if _, err := Read(dir, "example"); err == nil {
		t.Fatal("symlink accepted")
	}
	if _, err := Read(dir, "../example"); err == nil {
		t.Fatal("invalid name accepted")
	}
}
