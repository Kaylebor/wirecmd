package skillinstall

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
)

const skillDir = ".agents/skills/wirecmd"

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRejectNoncanonicalBase(t *testing.T) {
	base := canonicalTempDir(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(base, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(alias, skillDir, []byte("skill"), false); err == nil {
		t.Fatal("accepted symlink base")
	}
	if _, err := os.Stat(filepath.Join(base, ".agents")); !os.IsNotExist(err) {
		t.Fatal("noncanonical base created directories")
	}
}

func TestLifecycle(t *testing.T) {
	base := canonicalTempDir(t)
	first, second := []byte("# First\n"), []byte("# Second\n")
	check := func(want string, content []byte) {
		t.Helper()
		got, err := Inspect(base, skillDir, content)
		if err != nil || got != want {
			t.Fatalf("Inspect = %q, %v; want %q", got, err, want)
		}
	}
	publish := func(want string, content []byte, regen bool) {
		t.Helper()
		got, err := Publish(base, skillDir, content, regen)
		if err != nil || got != want {
			t.Fatalf("Publish = %q, %v; want %q", got, err, want)
		}
	}
	check("missing", first)
	if _, err := os.Stat(filepath.Join(base, ".agents")); !os.IsNotExist(err) {
		t.Fatal("inspection wrote directories")
	}
	publish("missing", first, true)
	publish("current", first, false)
	path := filepath.Join(base, skillDir, "SKILL.md")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	publish("current", first, false)
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("identical publish rewrote file")
	}
	localNotes := filepath.Join(base, skillDir, "LOCAL.md")
	if err := os.WriteFile(localNotes, []byte("Prefer host git"), 0600); err != nil {
		t.Fatal(err)
	}
	check("stale", second)
	publish("stale", second, false)
	check("stale", second)
	publish("current", second, true)
	check("current", second)
	if notes, err := os.ReadFile(localNotes); err != nil || string(notes) != "Prefer host git" {
		t.Fatalf("local notes changed during regeneration: %q, %v", notes, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Replace(data, []byte("Second"), []byte("Edited"), 1), 0644); err != nil {
		t.Fatal(err)
	}
	check("modified", second)
	publish("modified", second, true)
	publish("modified", second, false)
	edited, _ := os.ReadFile(path)
	if !bytes.Contains(edited, []byte("Edited")) {
		t.Fatal("edited file overwritten")
	}
	if err := os.WriteFile(path, []byte("Unmanaged"), 0644); err != nil {
		t.Fatal(err)
	}
	check("unmanaged", second)
	publish("unmanaged", second, true)
	publish("unmanaged", second, false)
	got, _ := os.ReadFile(path)
	if string(got) != "Unmanaged" {
		t.Fatal("unmanaged file overwritten")
	}
}

func TestUnsafePaths(t *testing.T) {
	base := canonicalTempDir(t)
	outside := t.TempDir()
	for _, dir := range []string{"../escape", "/absolute", ".", "a/../b", "a//b"} {
		if _, err := Publish(base, dir, nil, false); err == nil {
			t.Errorf("accepted %q", dir)
		}
	}
	if err := os.Symlink(outside, filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(base, "link/child", nil, false); err == nil {
		t.Fatal("accepted symlink directory")
	}
	if err := os.Mkdir(filepath.Join(base, "dir"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "missing"), filepath.Join(base, "dir", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(base, "dir", nil, false); err == nil {
		t.Fatal("accepted symlink file")
	}
	if err := os.Mkdir(filepath.Join(base, "fifo"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(base, "fifo", "SKILL.md"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(base, "fifo", nil); err == nil {
		t.Fatal("accepted FIFO")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("wrote outside base")
	}
}

func TestPreserveOtherFiles(t *testing.T) {
	base := canonicalTempDir(t)
	dir := filepath.Join(base, skillDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "notes")
	if err := os.WriteFile(other, []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, regenerate := range []bool{false, true} {
		got, err := Publish(base, skillDir, []byte("first"), regenerate)
		if err != nil || got != "unmanaged" {
			t.Fatalf("collision = %q, %v", got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatal("collision created SKILL.md")
	}
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"first", "second"} {
		got, err := Publish(base, skillDir, []byte(content), content == "second")
		if err != nil || got != "current" {
			t.Fatalf("%q %v", got, err)
		}
		if content == "first" {
			if err := os.WriteFile(other, []byte("keep"), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	data, err := os.ReadFile(other)
	if err != nil || string(data) != "keep" {
		t.Fatal("unrelated file changed")
	}
}

func TestPrivateCreationModes(t *testing.T) {
	base := canonicalTempDir(t)
	got, err := Publish(base, skillDir, []byte("private"), false)
	if err != nil || got != "current" {
		t.Fatalf("%q %v", got, err)
	}
	for _, path := range []string{".agents", ".agents/skills", skillDir, skillDir + "/SKILL.md"} {
		info, err := os.Stat(filepath.Join(base, path))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0077 != 0 {
			t.Errorf("%s has public permissions %o", path, info.Mode().Perm())
		}
	}
}

func TestConcurrentPublish(t *testing.T) {
	base := canonicalTempDir(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := Publish(base, skillDir, []byte("same"), false)
			if err != nil || got != "current" {
				t.Errorf("Publish = %q, %v", got, err)
			}
		}()
	}
	wg.Wait()
	got, err := Inspect(base, skillDir, []byte("same"))
	if err != nil || got != "current" {
		t.Fatalf("Inspect = %q, %v", got, err)
	}
	entries, err := os.ReadDir(filepath.Join(base, skillDir))
	if err != nil || len(entries) != 1 || entries[0].Name() != "SKILL.md" {
		t.Fatal("temporary files remain")
	}
}

func TestDifferentAnchorRefused(t *testing.T) {
	base := canonicalTempDir(t)
	first, second := []byte("first"), []byte("second")
	if got, err := Publish(base, skillDir, first, false); err != nil || got != "current" {
		t.Fatalf("Publish = %q, %v", got, err)
	}
	otherBase := filepath.Join(base, ".agents")
	for _, regenerate := range []bool{false, true} {
		got, err := Publish(otherBase, "skills/wirecmd", second, regenerate)
		if err != nil || got != "unmanaged" {
			t.Fatalf("other anchor = %q, %v", got, err)
		}
	}
	if got, err := Inspect(base, skillDir, first); err != nil || got != "current" {
		t.Fatalf("original anchor = %q, %v", got, err)
	}
	if got, err := Publish(base, skillDir, second, true); err != nil || got != "current" {
		t.Fatalf("regenerate = %q, %v", got, err)
	}
}

func TestConcurrentInspectAndPublish(t *testing.T) {
	base := canonicalTempDir(t)
	otherBase := filepath.Join(base, ".agents")
	if got, err := Publish(base, skillDir, []byte("first"), false); err != nil || got != "current" {
		t.Fatalf("Publish = %q, %v", got, err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			got, err := Publish(otherBase, "skills/wirecmd", []byte("second"), true)
			if err != nil || got != "unmanaged" {
				t.Errorf("other anchor = %q, %v", got, err)
			}
			content := []byte("first")
			if i%2 == 0 {
				content = []byte("second")
			}
			got, err = Publish(base, skillDir, content, true)
			if err != nil || got != "current" {
				t.Errorf("regenerate = %q, %v", got, err)
			}
		}
	}()
	for i := 0; i < 50; i++ {
		got, err := Inspect(base, skillDir, []byte("first"))
		if err != nil || (got != "current" && got != "stale") {
			t.Errorf("Inspect = %q, %v", got, err)
		}
	}
	wg.Wait()
}
