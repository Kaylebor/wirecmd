package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kaylebor/wirecmd/internal/config"
	"github.com/Kaylebor/wirecmd/internal/skillpackages"
)

func TestAssociatedSkillLifecycle(t *testing.T) {
	configHome, _ := discoveryEnvironment(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	home := os.Getenv("HOME")
	configFile := filepath.Join(configHome, "wirecmd", "config.kdl")
	writeSkillConfig(t, configFile, `wirecmd {
 exec "sample" { command "never-launch-this-command"; skill "guide" { local "guide"; provider-version "1.0"; }; skill "independent" { reference "independent"; }; skill "missing" { local "absent"; }; }
 }`)
	guide := filepath.Join(filepath.Dir(configFile), "guide", "SKILL.md")
	writeSkillConfig(t, guide, "---\nname: guide\ndescription: Guide\nmetadata:\n  version: '1'\n---\nFirst revision\n")
	writeSkillConfig(t, filepath.Join(filepath.Dir(guide), "notes.txt"), "supporting file")
	writeSkillConfig(t, filepath.Join(filepath.Dir(configFile), "independent", "SKILL.md"), "---\nname: independent\ndescription: Reference\n---\nExisting\n")
	run := func(args ...string) map[string]any {
		t.Helper()
		code, out, _ := invoke(t, append([]string{"skill"}, args...))
		if code != exitOK {
			t.Fatalf("%v: %d %s", args, code, out)
		}
		return decodeOutput(t, out)["skill"].(map[string]any)
	}
	run("install", "global")
	root := filepath.Join(home, ".agents", "skills")
	link := filepath.Join(root, "guide")
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("offline install acquired package: %v", err)
	}
	if sync := run("sync", "global"); sync["partial"] != true {
		t.Fatalf("expected partial success: %#v", sync)
	}
	first, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(first) != "guide" || readSkill(t, filepath.Join(link, "notes.txt")) != "supporting file" {
		t.Fatal("incomplete linked package")
	}
	if got := readSkill(t, filepath.Join(link, "SKILL.md")); !strings.Contains(got, "wirecmd exec NAME") || !strings.Contains(got, "First revision") {
		t.Fatal("managed skill missing routing note or upstream body")
	}
	if got := readSkill(t, filepath.Join(filepath.Dir(configFile), "independent", "SKILL.md")); strings.Contains(got, "Wirecmd usage") {
		t.Fatal("referenced skill was modified")
	}
	if _, err := os.Lstat(filepath.Join(root, "independent")); !os.IsNotExist(err) {
		t.Fatalf("reference published unexpectedly: %v", err)
	}
	run("regenerate", "global")
	if got := readSkill(t, filepath.Join(root, "wirecmd", "SKILL.md")); !strings.Contains(got, "compatibility ` unverified `") || !strings.Contains(got, first) {
		t.Fatalf("missing associated guidance")
	}
	run("sync", "global", "--", "guide")
	if next, _ := os.Readlink(link); next != first {
		t.Fatal("unchanged package created revision")
	}
	if status := run("status", "global"); status["status"] != "current" {
		t.Fatal("unchanged sync staled generated skill")
	}
	writeSkillConfig(t, guide, "---\nname: guide\ndescription: Guide\nmetadata:\n  version: '1'\n---\nSecond revision\n")
	run("sync", "global", "--", "guide")
	second, _ := os.Readlink(link)
	if second == first || !strings.Contains(readSkill(t, filepath.Join(first, "SKILL.md")), "First revision") {
		t.Fatal("same-version update failed to retain prior revision")
	}
	writeSkillConfig(t, configFile, `wirecmd { exec "sample" { command "never-launch-this-command"; }; }`)
	run("remove", "global", "guide")
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("published link remains: %v", err)
	}
	if _, err := os.Stat(second); err != nil {
		t.Fatal("retained revision removed")
	}
}

func TestAssociatedSkillVersionConstraint(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	base, _ = filepath.EvalSymlinks(base)
	source := filepath.Join(base, "source")
	writeSkillConfig(t, filepath.Join(source, "SKILL.md"), "---\nname: guide\ndescription: Guide\n---\n")
	a := associatedSkill{owner: skillpackages.Owner{Scope: "project", Anchor: base, Family: "MCP", Provider: "test", Name: "guide"}, definition: &config.Skill{Source: &config.SkillSource{Kind: config.SkillLocal, Location: source}, ProviderVersion: &config.Description{Text: "1"}}}
	s, err := syncOneAssociatedSkill(t.Context(), base, "skills", a, configContext{}, nil, io.Discard)
	if err != nil || s.InstalledCompatibility != "unverified" {
		t.Fatalf("unknown compatibility: %#v %v", s, err)
	}
	a.reportedVersion = "2"
	s, err = syncOneAssociatedSkill(t.Context(), base, "skills", a, configContext{}, nil, io.Discard)
	if err == nil || err.code != "skill_version_mismatch" || s.InstalledCompatibility != "mismatch" {
		t.Fatalf("known mismatch: %#v %v", s, err)
	}
	a.definition.ProviderVersion.Text = "2"
	s, err = inspectAssociatedSkill(base, "skills", a)
	if err != nil || s.Status != "stale" || s.Compatibility != "observed-match" || s.InstalledCompatibility != "mismatch" {
		t.Fatalf("desired vs installed: %#v %v", s, err)
	}
	s, err = syncOneAssociatedSkill(t.Context(), base, "skills", a, configContext{}, nil, io.Discard)
	if err != nil || s.InstalledCompatibility != "observed-match" {
		t.Fatalf("compatible update: %#v %v", s, err)
	}
}

func TestCommandSkillLifecycle(t *testing.T) {
	configHome, _ := discoveryEnvironment(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("WIRECMD_AMBIENT_FIXTURE", "ambient-fixture-only")
	const token = "synthetic-installer-credential-9F4"
	t.Setenv("WIRECMD_INSTALLER_TOKEN", token)
	home := os.Getenv("HOME")
	realRules := filepath.Join(home, ".codex", "AGENTS.md")
	writeSkillConfig(t, realRules, "real harness fixture")
	configFile := filepath.Join(configHome, "wirecmd", "config.kdl")
	script := filepath.Join(t.TempDir(), "installer.sh")
	writeSkillConfig(t, configFile, fmt.Sprintf(`wirecmd {
 exec "sample" { command "never-launch-this-command";
  skill "fixture" { command "sh" { arg %q; env INSTALLER_TOKEN=(secret)"env://WIRECMD_INSTALLER_TOKEN"; env CONTEXT=(template)"${wirecmd.cwd}"; output "home/.agents/skills/fixture"; }; }
  skill "local-guide" { local "local-guide"; }
 }
 }`, script))
	writeSkillConfig(t, filepath.Join(filepath.Dir(configFile), "local-guide", "SKILL.md"), "---\nname: local-guide\ndescription: Local guide\n---\n")
	fixture := `set -eu
 test "$PWD" = "$WIRECMD_SKILL_STAGE"
 test "$HOME" = "$PWD/home"
 test "$CONTEXT" != "$PWD"
 test "$CODEX_HOME" = "$HOME/.codex"
 test "$XDG_CONFIG_HOME" = "$HOME/.config"
 test "$XDG_STATE_HOME" = "$HOME/.local/state"
 test "$TMPDIR" = "$PWD/tmp"
 test -z "${WIRECMD_AMBIENT_FIXTURE:-}"
 test -z "${WIRECMD_INSTALLER_TOKEN:-}"
 test -n "$INSTALLER_TOKEN"
 printf '%s\n' "$INSTALLER_TOKEN" >&2
 printf '%s\n' "$INSTALLER_TOKEN"
 printf 'temporary rules\n' > "$CODEX_HOME/AGENTS.md"
 mkdir -p "$HOME/.agents/skills/fixture"
 cat > "$HOME/.agents/skills/fixture/SKILL.md" <<'SKILL'
---
name: fixture
description: Installer fixture
metadata:
  version: '1'
---
Installed guide
SKILL
 printf 'supporting file\n' > "$HOME/.agents/skills/fixture/notes.md"
`
	writeSkillConfig(t, script, fixture)
	run := func(args ...string) (int, string, string) {
		t.Helper()
		code, out, errOut := invoke(t, append([]string{"skill"}, args...))
		if strings.Contains(out, token) || strings.Contains(errOut, token) {
			t.Fatal("installer secret disclosed")
		}
		return code, out, errOut
	}
	root := filepath.Join(home, ".agents", "skills")
	link := filepath.Join(root, "fixture")
	if code, _, _ := run("install", "global"); code != exitOK {
		t.Fatal("offline install failed")
	}
	if code, out, _ := run("sync", "global"); code != exitOK || !strings.Contains(out, "skill_explicit_selection_required") {
		t.Fatalf("batch didn't skip command: %d %s", code, out)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("batch executed installer")
	}
	if _, err := os.Stat(filepath.Join(root, "local-guide", "SKILL.md")); err != nil {
		t.Fatal("batch failed other source")
	}
	if code, out, errOut := run("sync", "global", "--", "fixture"); code != exitOK || !strings.Contains(errOut, "without filesystem confinement") {
		t.Fatalf("command sync: %d %s %s", code, out, errOut)
	}
	first, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if readSkill(t, filepath.Join(link, "notes.md")) != "supporting file\n" {
		t.Fatal("missing artifact")
	}
	if readSkill(t, realRules) != "real harness fixture" {
		t.Fatal("installer altered real harness rules")
	}
	if code, _, _ := run("sync", "global", "--", "fixture"); code != exitOK {
		t.Fatal("repeat sync failed")
	}
	if next, _ := os.Readlink(link); next != first {
		t.Fatal("identical command package created revision")
	}
	for _, bad := range []string{fixture + "exit 9\n", fixture + `printf '%s' "$INSTALLER_TOKEN" > "$HOME/.agents/skills/fixture/secret.txt"` + "\n", `set -eu
 mkdir -p "$HOME/.agents/skills"
 ln -s "$WIRECMD_SKILL_STAGE" "$HOME/.agents/skills/fixture"
`} {
		writeSkillConfig(t, script, bad)
		if code, _, _ := run("sync", "global", "--", "fixture"); code == exitOK {
			t.Fatal("failed/unsafe installer accepted")
		}
		if next, _ := os.Readlink(link); next != first {
			t.Fatal("failed installer replaced last good package")
		}
	}
	if entries, err := os.ReadDir(temp); err != nil || len(entries) != 0 {
		t.Fatalf("stage not cleaned: %d entries, %v", len(entries), err)
	}
}
