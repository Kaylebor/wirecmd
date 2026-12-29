package skillacquire

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kaylebor/wirecmd/internal/config"
)

func TestLocal(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "skill")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	snap, err := Acquire(context.Background(), config.SkillSource{Kind: config.SkillLocal, Location: "skill", Provenance: config.Provenance{File: filepath.Join(root, "config.kdl")}})
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Directory != want {
		t.Fatalf("directory = %s; want %s", snap.Directory, want)
	}
	snap.Cleanup()
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
}

func TestGit(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-b", "main")
	if err := os.MkdirAll(filepath.Join(repo, "skills", "example"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("skills/example/SKILL.md", "first", 0600)
	write("skills/example/run", "#!/bin/sh\n", 0700)
	write("outside", "outside", 0600)
	run("add", ".")
	run("commit", "-m", "first")
	first := run("rev-parse", "HEAD")
	write("skills/example/SKILL.md", "second", 0600)
	run("add", ".")
	run("commit", "-m", "second")
	// Exercise the symlinked temporary root used by macOS, even on Linux.
	stagingRoot := t.TempDir()
	alias := filepath.Join(t.TempDir(), "tmp-alias")
	if err := os.Symlink(stagingRoot, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", alias)
	source := config.SkillSource{Kind: config.SkillGit, Location: "repo", Path: "skills/example", Ref: first, Provenance: config.Provenance{File: filepath.Join(root, "config.kdl")}}
	snap, err := Acquire(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Revision != first {
		t.Fatalf("revision = %s", snap.Revision)
	}
	canonical, err := filepath.EvalSymlinks(snap.Directory)
	if err != nil || snap.Directory != canonical || !filepath.IsAbs(snap.Directory) {
		t.Fatalf("noncanonical staging directory = %s, %v", snap.Directory, err)
	}
	data, err := os.ReadFile(filepath.Join(snap.Directory, "SKILL.md"))
	if err != nil || string(data) != "first" {
		t.Fatalf("file = %s, %v", data, err)
	}
	info, err := os.Stat(filepath.Join(snap.Directory, "run"))
	if err != nil || info.Mode()&0100 == 0 {
		t.Fatalf("executable: %v", err)
	}
	if _, err := os.Stat(filepath.Join(snap.Directory, "outside")); !os.IsNotExist(err) {
		t.Fatal("unexpected outside file")
	}
	staged := snap.Directory
	snap.Cleanup()
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatal("staging not cleaned")
	}
	source.Ref = "main"
	snap, err = Acquire(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Revision == first {
		t.Fatal("branch did not advance")
	}
	snap.Cleanup()
	for _, tc := range []struct{ ref, path string }{{"missing", "skills/example"}, {"main", "missing"}, {"main", "../escape"}, {"main", "/absolute"}} {
		source.Ref, source.Path = tc.ref, tc.path
		if snap, err := Acquire(context.Background(), source); err == nil {
			snap.Cleanup()
			t.Fatalf("accepted %v", tc)
		}
	}
	// Failed acquisitions must remove their private staging directory.
	staging := t.TempDir()
	t.Setenv("TMPDIR", staging)
	source.Ref, source.Path = "main", "skills/example"
	if err := os.Symlink("../../outside", filepath.Join(repo, "skills/example/link")); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "symlink")
	if snap, err := Acquire(context.Background(), source); err == nil {
		snap.Cleanup()
		t.Fatal("accepted symlink")
	}
	if err := os.Remove(filepath.Join(repo, "skills/example/link")); err != nil {
		t.Fatal(err)
	}
	write("skills/example/large", "version https://git-lfs.github.com/spec/v1\noid sha256:abc\nsize 10\n", 0600)
	run("add", "-A")
	run("commit", "-m", "pointer")
	if snap, err := Acquire(context.Background(), source); err == nil {
		snap.Cleanup()
		t.Fatal("accepted LFS pointer")
	}
	entries, err := os.ReadDir(staging)
	if err != nil || len(entries) != 0 {
		t.Fatalf("staging not cleaned after failures: %v, %v", entries, err)
	}
}

func TestRejectGitLocations(t *testing.T) {
	for _, loc := range []string{"https://user:pass@example.org/repo", "https://example.org/repo?token=secret", "https://example.org/repo#frag", "ext::command", "evil://host/repo", "ssh://user:pass@example.org/repo"} {
		if _, err := gitLocation(loc, "/tmp/config"); err == nil || strings.Contains(err.Error(), loc) {
			t.Fatalf("location accepted or disclosed")
		}
	}
	for _, loc := range []string{"https://example.org/repo", "ssh://git@example.org/repo", "git@example.org:repo", "file:///tmp/repo", "../repo"} {
		if _, err := gitLocation(loc, "/tmp/config"); err != nil {
			t.Fatalf("rejected %s: %v", loc, err)
		}
	}
}

func TestSourceID(t *testing.T) {
	root := t.TempDir()
	a := config.SkillSource{Kind: config.SkillGit, Location: "repo", Provenance: config.Provenance{File: filepath.Join(root, "config.kdl")}}
	b := a
	b.Location = filepath.Join(root, "repo")
	b.Ref, b.Path = "HEAD", "."
	b.File = filepath.Join(root, "elsewhere", "config.kdl")
	first, err := SourceID(a)
	if err != nil {
		t.Fatal(err)
	}
	second, err := SourceID(b)
	if err != nil || first != second || len(first) != 64 {
		t.Fatalf("identity mismatch: %v", err)
	}
	b.Ref = "refs/heads/main"
	third, err := SourceID(b)
	if err != nil || third == first {
		t.Fatalf("ref not reflected: %v", err)
	}
	for _, bad := range []config.SkillSource{
		{Kind: config.SkillGit, Location: "https://user:password@example.org/repo"},
		{Kind: config.SkillGit, Location: "repo", Ref: "main:refs/heads/other"},
		{Kind: config.SkillGit, Location: "repo", Ref: "../bad"},
		{Kind: config.SkillGit, Location: "repo", Path: "../escape"},
		{Kind: config.SkillReference, Location: "skill"},
		{Kind: config.SkillLocal},
	} {
		if _, err := SourceID(bad); err == nil || strings.Contains(err.Error(), "password@example") {
			t.Fatal("invalid source accepted or disclosed")
		}
	}
	local := config.SkillSource{Kind: config.SkillLocal, Location: "repo", Provenance: a.Provenance}
	localID, err := SourceID(local)
	if err != nil || localID == first {
		t.Fatalf("kind not reflected: %v", err)
	}
	local.Location = filepath.Join(root, "repo")
	absoluteID, err := SourceID(local)
	if err != nil || absoluteID != localID {
		t.Fatalf("local path mismatch: %v", err)
	}
}

func TestCommandSourceID(t *testing.T) {
	command := config.Stdio{Command: config.Value{Text: "installer"}, Args: []config.Value{{Text: "--copy"}}, Env: []config.Environment{{Name: "TOKEN", Value: config.Value{Kind: config.ValueSecretReference, Text: "env://WIRECMD_TEST_TOKEN"}}, {Name: "MODE", Value: config.Value{Text: "copy"}}}}
	source := config.SkillSource{Kind: config.SkillCommand, Command: &command, Path: "skills/guide"}
	first, err := SourceID(source)
	if err != nil || len(first) != 64 {
		t.Fatalf("command identity: %v", err)
	}
	t.Setenv("WIRECMD_TEST_TOKEN", "synthetic-fixture-credential")
	command.Env[0], command.Env[1] = command.Env[1], command.Env[0]
	source.File = "/different/config.kdl"
	second, err := SourceID(source)
	if err != nil || second != first {
		t.Fatal("identity depends on environment, order or provenance")
	}
	source.Path = "other/guide"
	third, err := SourceID(source)
	if err != nil || third == first {
		t.Fatal("identity ignored output path")
	}
}
