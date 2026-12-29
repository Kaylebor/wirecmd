package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleanupSkillStageReadOnlyDirectories(t *testing.T) {
	stage := filepath.Join(t.TempDir(), "stage")
	outside := t.TempDir()
	sentinel := filepath.Join(outside, "keep")
	if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(stage, "locked", "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "file"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(nested, "outside")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(nested, 0000); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(nested), 0500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stage, 0500); err != nil {
		t.Fatal(err)
	}
	if err := cleanupSkillStage(stage); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stage); !os.IsNotExist(err) {
		t.Fatalf("stage remains: %v", err)
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "keep" {
		t.Fatal("cleanup affected symlink target")
	}
}
