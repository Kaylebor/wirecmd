package skillpackages

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

const initialSkill = "---\nname: example\ndescription: Example skill\nmetadata:\n  version: \"1\"\n---\n# Original\n"
const updatedSkill = "---\nname: example\ndescription: Updated skill\nmetadata:\n  version: \"2\"\n---\n# Updated\n"

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRejectNoncanonicalBase(t *testing.T) {
	base, source, owner := setup(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(base, alias); err != nil {
		t.Fatal(err)
	}
	owner.Anchor = alias
	if _, err := Publish(alias, ".agents/skills", owner, source, Package{}); err == nil {
		t.Fatal("accepted symlink base")
	}
	if _, err := os.Stat(filepath.Join(base, ".agents")); !os.IsNotExist(err) {
		t.Fatal("noncanonical base created directories")
	}
}

func setup(t *testing.T) (string, string, Owner) {
	t.Helper()
	base := canonicalTempDir(t)
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))
	source := canonicalTempDir(t)
	if err := os.Mkdir(filepath.Join(source, "scripts"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{"SKILL.md": 0644, "scripts/run": 0755} {
		content := name
		if name == "SKILL.md" {
			content = initialSkill
		}
		if err := os.WriteFile(filepath.Join(source, name), []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	return base, source, Owner{Scope: "project", Anchor: base, Family: "mcp", Provider: "provider", Name: "example"}
}

func TestLifecycle(t *testing.T) {
	base, source, owner := setup(t)
	const rel = ".agents/skills"
	dest := filepath.Join(base, rel, owner.Name)
	check := func(want string) Status {
		t.Helper()
		s, err := Inspect(base, rel, owner)
		if err != nil || s.State != want {
			t.Fatalf("Inspect = %+v, %v; want %s", s, err, want)
		}
		return s
	}
	check("missing")
	if _, err := os.Stat(filepath.Dir(dest)); !os.IsNotExist(err) {
		t.Fatal("inspect created directory")
	}
	first := Package{SourceID: "opaque", Revision: "one", Version: "1", Description: "Example skill", GuidanceVersion: GuidanceVersion}
	if s, err := Publish(base, rel, owner, source, first); err != nil || s.State != "current" {
		t.Fatalf("publish = %+v %v", s, err)
	}
	s := check("current")
	if s.Package == nil || *s.Package != first {
		t.Fatal("metadata mismatch")
	}
	old, err := os.Readlink(dest)
	if err != nil {
		t.Fatal(err)
	}
	sourceData, err := os.ReadFile(filepath.Join(source, "SKILL.md"))
	if err != nil || string(sourceData) != initialSkill {
		t.Fatal("publication changed the source skill")
	}
	oldSkill, err := os.ReadFile(filepath.Join(old, "SKILL.md"))
	frontmatter, body, _ := strings.Cut(initialSkill, "# Original")
	if err != nil || !strings.HasPrefix(string(oldSkill), frontmatter+"\n**Wirecmd usage.**") ||
		!strings.HasSuffix(string(oldSkill), "# Original"+body) ||
		!strings.Contains(string(oldSkill), "wirecmd --help mcp SERVER tool TOOL") {
		t.Fatalf("published skill missing usage note or original frontmatter: %s (%v)", oldSkill, err)
	}
	info, err := os.Stat(filepath.Join(old, "scripts/run"))
	if err != nil || info.Mode().Perm()&0100 == 0 || info.Mode().Perm()&0077 != 0 {
		t.Fatal("executable permissions not preserved privately")
	}
	if err := os.WriteFile(filepath.Join(source, "SKILL.md"), []byte(updatedSkill), 0644); err != nil {
		t.Fatal(err)
	}
	second := Package{SourceID: "opaque", Revision: "two", Version: "2", Description: "Updated skill"}
	if s, err := Publish(base, rel, owner, source, second); err != nil || s.State != "current" {
		t.Fatalf("update = %+v %v", s, err)
	}
	if data, err := os.ReadFile(filepath.Join(old, "SKILL.md")); err != nil || string(data) != string(oldSkill) {
		t.Fatal("old revision not retained")
	}
	check("current")
	if s, err := Remove(base, rel, owner); err != nil || s.State != "missing" {
		t.Fatalf("remove = %+v %v", s, err)
	}
	check("missing")
	if _, err := os.Stat(old); err != nil {
		t.Fatal("old revision removed")
	}
}

func TestCollisionAndModification(t *testing.T) {
	base, source, owner := setup(t)
	const rel = ".agents/skills"
	dest := filepath.Join(base, rel, owner.Name)
	if err := os.MkdirAll(dest, 0755); err != nil {
		t.Fatal(err)
	}
	if s, err := Publish(base, rel, owner, source, Package{}); err != nil || s.State != "unmanaged" {
		t.Fatalf("collision = %+v %v", s, err)
	}
	if s, err := Remove(base, rel, owner); err != nil || s.State != "unmanaged" {
		t.Fatalf("remove collision = %+v %v", s, err)
	}
	if err := os.Remove(dest); err != nil {
		t.Fatal(err)
	}
	if s, err := Publish(base, rel, owner, source, Package{}); err != nil || s.State != "current" {
		t.Fatalf("publish = %+v %v", s, err)
	}
	if err := os.WriteFile(filepath.Join(dest, "SKILL.md"), []byte("edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if s, err := Inspect(base, rel, owner); err != nil || s.State != "modified" {
		t.Fatalf("inspect = %+v %v", s, err)
	}
	if s, err := Remove(base, rel, owner); err != nil || s.State != "modified" {
		t.Fatalf("remove = %+v %v", s, err)
	}
	if s, err := Publish(base, rel, owner, source, Package{}); err != nil || s.State != "modified" {
		t.Fatalf("publish = %+v %v", s, err)
	}
}

func TestRejectUnsafeSource(t *testing.T) {
	base, source, owner := setup(t)
	const rel = ".agents/skills"
	if s, err := Publish(base, rel, owner, source, Package{Revision: "first"}); err != nil || s.State != "current" {
		t.Fatalf("publish = %+v %v", s, err)
	}
	dest := filepath.Join(base, rel, owner.Name)
	old, _ := os.Readlink(dest)
	for _, name := range []string{"link", ".git", "fifo"} {
		path := filepath.Join(source, name)
		switch name {
		case "link":
			if err := os.Symlink("../escape", path); err != nil {
				t.Fatal(err)
			}
		case ".git":
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
		case "fifo":
			if err := makeFIFO(path); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Publish(base, rel, owner, source, Package{}); err == nil {
			t.Fatalf("accepted %s", name)
		}
		link, err := os.Readlink(dest)
		if err != nil || link != old {
			t.Fatal("failed publication changed link")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOverlappingAnchor(t *testing.T) {
	base, source, owner := setup(t)
	const rel = ".agents/skills"
	if s, err := Publish(base, rel, owner, source, Package{}); err != nil || s.State != "current" {
		t.Fatalf("publish = %+v %v", s, err)
	}
	other := owner
	other.Anchor = filepath.Join(base, ".agents")
	if s, err := Inspect(other.Anchor, "skills", other); err != nil || s.State != "unmanaged" {
		t.Fatalf("inspect = %+v %v", s, err)
	}
	if s, err := Publish(other.Anchor, "skills", other, source, Package{}); err != nil || s.State != "unmanaged" {
		t.Fatalf("publish = %+v %v", s, err)
	}
}

func TestConcurrentPublication(t *testing.T) {
	base, source, owner := setup(t)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := Publish(base, ".agents/skills", owner, source, Package{})
			if err != nil || s.State != "current" {
				t.Errorf("publish = %+v %v", s, err)
			}
			s, err = Inspect(base, ".agents/skills", owner)
			if err != nil || s.State != "current" {
				t.Errorf("inspect = %+v %v", s, err)
			}
		}()
	}
	wg.Wait()
}

func TestRemoveNamed(t *testing.T) {
	base, source, owner := setup(t)
	const rel = ".agents/skills"
	s, err := Publish(base, rel, owner, source, Package{Revision: "first"})
	if err != nil || s.State != "current" || s.Digest == "" || s.Path == "" {
		t.Fatalf("publish = %+v %v", s, err)
	}
	for _, scope := range []string{"wrong"} {
		got, err := RemoveNamed(base, rel, scope, owner.Name)
		if err != nil || got.State != "unmanaged" {
			t.Fatalf("wrong scope = %+v %v", got, err)
		}
	}
	got, err := RemoveNamed(base, rel, owner.Scope, owner.Name)
	if err != nil || got.State != "missing" {
		t.Fatalf("remove = %+v %v", got, err)
	}
	if _, err := os.Stat(s.Path); err != nil {
		t.Fatal("revision not retained", err)
	}
	if got, err := Publish(base, rel, owner, source, Package{}); err != nil || got.State != "current" {
		t.Fatalf("publish = %+v %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(base, rel, owner.Name, "SKILL.md"), []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := RemoveNamed(base, rel, owner.Scope, owner.Name); err != nil || got.State != "modified" {
		t.Fatalf("modified remove = %+v %v", got, err)
	}
}

func TestStateHomeResolution(t *testing.T) {
	base, source, owner := setup(t)
	stateParent := canonicalTempDir(t)
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(stateParent, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(link, "state"))
	s, err := Publish(base, ".agents/skills", owner, source, Package{})
	if err != nil || s.State != "current" {
		t.Fatalf("publish = %+v %v", s, err)
	}
	if !strings.HasPrefix(s.Path, stateParent+string(filepath.Separator)) {
		t.Fatalf("state path not canonical: %s", s.Path)
	}
	t.Setenv("XDG_STATE_HOME", "relative")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	got, err := stateHome()
	if err != nil || got != filepath.Join(want, ".local", "state") {
		t.Fatalf("fallback = %s %v", got, err)
	}
}

func TestCurrentDirectoryAndPublishedBasename(t *testing.T) {
	base, source, owner := setup(t)
	s, err := Publish(base, ".", owner, source, Package{})
	if err != nil || s.State != "current" {
		t.Fatalf("publish = %+v %v", s, err)
	}
	real, err := filepath.EvalSymlinks(filepath.Join(base, owner.Name))
	if err != nil || filepath.Base(real) != owner.Name || s.Path != filepath.Join(real, "SKILL.md") {
		t.Fatalf("published path = %s, %+v, %v", real, s, err)
	}
	if got, err := RemoveNamed(base, ".", owner.Scope, owner.Name); err != nil || got.State != "missing" {
		t.Fatalf("remove = %+v %v", got, err)
	}
	for _, name := range []string{"wirecmd", "wirecmd-project"} {
		if got, err := RemoveNamed(base, ".", owner.Scope, name); err != nil || got.State != "unmanaged" {
			t.Fatalf("reserved removal = %+v %v", got, err)
		}
		owner.Name = name
		if _, err := Publish(base, ".", owner, source, Package{}); err == nil {
			t.Fatal("published reserved name")
		}
	}
}

func TestPublishUsesStagedMetadataAndIsIdempotent(t *testing.T) {
	base, source, owner := setup(t)
	const rel = ".agents/skills"
	metadata := Package{SourceID: "source", Revision: "revision", Version: "incorrect", Description: "incorrect"}
	first, err := Publish(base, rel, owner, source, metadata)
	if err != nil || first.State != "current" || first.Package == nil ||
		first.Package.Version != "1" || first.Package.Description != "Example skill" {
		t.Fatalf("publish = %+v %v", first, err)
	}
	second, err := Publish(base, rel, owner, source, metadata)
	if err != nil || second.Path != first.Path || second.Digest != first.Digest {
		t.Fatalf("repeat publish = %+v %v", second, err)
	}
	loc, err := locate(base, rel, owner)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(loc.namespace)
	if err != nil || len(entries) != 1 {
		t.Fatalf("duplicate revision: %v %v", entries, err)
	}
	if err := os.WriteFile(filepath.Join(source, "SKILL.md"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(base, rel, owner, source, metadata); err == nil {
		t.Fatal("invalid staged metadata accepted")
	}
	current, err := Inspect(base, rel, owner)
	if err != nil || current.Path != first.Path {
		t.Fatalf("invalid update changed publication = %+v %v", current, err)
	}
}

func TestProtectedValuesNeverPublished(t *testing.T) {
	base, source, owner := setup(t)
	const rel = ".agents/skills"
	const secret = "private-value-123"
	first, err := Publish(base, rel, owner, source, Package{})
	if err != nil {
		t.Fatal(err)
	}
	loc, err := locate(base, rel, owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, file, content string
	}{
		{"filename", secret, "ordinary"},
		{"content", "extra", secret},
		{"decoded metadata", "SKILL.md", "---\nname: example\ndescription: \"private-\\x76alue-123\"\n---\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(source, tc.file)
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := Publish(base, rel, owner, source, Package{}, "", secret)
			if err == nil || strings.Contains(err.Error(), secret) {
				t.Fatal("expected a redacted rejection")
			}
			if tc.file == "SKILL.md" {
				if err := os.WriteFile(path, []byte(initialSkill), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			current, err := Inspect(base, rel, owner)
			if err != nil || current.Path != first.Path {
				t.Fatalf("last good revision changed: %+v %v", current, err)
			}
			entries, err := os.ReadDir(loc.namespace)
			if err != nil || len(entries) != 1 {
				t.Fatalf("failed staging revision retained: %v %v", entries, err)
			}
		})
	}
}

func makeFIFO(path string) error { return syscall.Mkfifo(path, 0600) }
