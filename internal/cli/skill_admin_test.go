package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kaylebor/wirecmd/internal/buildinfo"
)

func TestSkillAdministrationGlobalAndProject(t *testing.T) {
	configHome, _ := discoveryEnvironment(t)
	t.Setenv("XDG_RUNTIME_DIR", "/not-an-available-runtime")
	home := os.Getenv("HOME")
	global := filepath.Join(configHome, "wirecmd", "config.kdl")
	writeSkillConfig(t, global, `wirecmd {
        skill-selection-hint "Use Wirecmd for internal documentation."
        mcp "docs" {
            description "Global documentation"
            tool "search" { description "Find documentation"; }
            stdio "never-launch-this-server" { env TOKEN=(secret)"env://MISSING_SKILL_TEST_TOKEN"; }
        }
    }`)
	workspace := t.TempDir()
	project := filepath.Join(workspace, "nested")
	projectConfig := filepath.Join(project, ".wirecmd", "config.kdl")
	writeSkillConfig(t, projectConfig, `wirecmd { mcp "docs" { description "Project documentation"; }; exec "report" { command "never-launch-this-command"; }; }`)
	t.Chdir(project)

	globalSkill := filepath.Join(home, ".agents", "skills", "wirecmd", "SKILL.md")
	projectSkill := filepath.Join(project, ".agents", "skills", "wirecmd-project", "SKILL.md")
	assertSkillStatus(t, "missing", "status", "global")
	if _, err := os.Stat(filepath.Dir(globalSkill)); !os.IsNotExist(err) {
		t.Fatalf("status created skill destination: %v", err)
	}
	assertSkillStatus(t, "current", "install", "global")
	globalContent := readSkill(t, globalSkill)
	for _, want := range []string{"name: wirecmd\n", "Global documentation", "Find documentation", "Use Wirecmd for internal documentation.", buildinfo.Version()} {
		if !strings.Contains(globalContent, want) {
			t.Errorf("global skill missing %q", want)
		}
	}
	for _, absent := range []string{"Project documentation", "never-launch-this-server", "MISSING_SKILL_TEST_TOKEN"} {
		if strings.Contains(globalContent, absent) {
			t.Errorf("global skill contains %q", absent)
		}
	}
	code, output, _ := invoke(t, []string{"skill", "install", "project"})
	if code != exitUserAction || !strings.Contains(output, "workspace_untrusted") {
		t.Fatalf("untrusted project: code=%d output=%s", code, output)
	}
	if _, err := os.Stat(filepath.Dir(projectSkill)); !os.IsNotExist(err) {
		t.Fatalf("untrusted install created destination: %v", err)
	}
	if code, output, _ := invoke(t, []string{"config", "trust", workspace}); code != exitOK {
		t.Fatalf("trust: code=%d output=%s", code, output)
	}
	assertSkillStatus(t, "current", "install", "project")
	projectContent := readSkill(t, projectSkill)
	for _, want := range []string{"name: wirecmd-project\n", "Project documentation", "Find documentation", "Use Wirecmd for internal documentation.", "report", project} {
		if !strings.Contains(projectContent, want) {
			t.Errorf("project skill missing %q", want)
		}
	}
	for _, absent := range []string{"Global documentation", "never-launch-this-command"} {
		if strings.Contains(projectContent, absent) {
			t.Errorf("project skill contains %q", absent)
		}
	}
	writeSkillConfig(t, projectConfig, `wirecmd { skill-selection-hint "Use Wirecmd for project runbooks."; mcp "docs" { description "Updated project documentation"; }; }`)
	assertSkillStatus(t, "stale", "status", "project")
	if code, output, _ := invoke(t, []string{"skill", "install", "project"}); code != exitUserAction || !strings.Contains(output, "skill_stale") {
		t.Fatalf("stale installation: code=%d output=%s", code, output)
	}
	assertSkillStatus(t, "current", "regenerate", "project")
	if got := readSkill(t, projectSkill); !strings.Contains(got, "Updated project documentation") {
		t.Fatal("regeneration did not apply effective metadata")
	}
	projectContent = readSkill(t, projectSkill)
	if !strings.Contains(projectContent, "Use Wirecmd for project runbooks.") || strings.Contains(projectContent, "Use Wirecmd for internal documentation.") {
		t.Fatal("regeneration did not replace inherited selection hint")
	}
	writeSkillConfig(t, projectConfig, `wirecmd { skill-selection-hint ""; }`)
	assertSkillStatus(t, "stale", "status", "project")
	assertSkillStatus(t, "current", "regenerate", "project")
	if got := readSkill(t, projectSkill); strings.Contains(got, "Use Wirecmd for internal documentation.") || strings.Contains(got, "Use Wirecmd for project runbooks.") {
		t.Fatal("regeneration did not clear the selection hint")
	}
	if readSkill(t, globalSkill) != globalContent {
		t.Fatal("project regeneration changed the global skill")
	}
}

func TestSkillAdministrationEmptyConfigurationAndHelp(t *testing.T) {
	discoveryEnvironment(t)
	t.Setenv("XDG_RUNTIME_DIR", "/not-an-available-runtime")
	workspace := t.TempDir()
	t.Chdir(workspace)
	for _, args := range [][]string{{"--help", "skill"}, {"skill", "install", "--help"}, {"skill", "status", "project", "-h"}} {
		code, output, _ := invoke(t, args)
		if code != exitOK || !strings.Contains(output, "wirecmd skill install") {
			t.Fatalf("%v: code=%d output=%s", args, code, output)
		}
	}
	for _, args := range [][]string{{"skill", "install"}, {"--config", "missing", "skill", "status", "global"}, {"skill", "install", "project", "../other"}} {
		code, _, _ := invoke(t, args)
		if code != exitInvocation {
			t.Fatalf("%v: code=%d", args, code)
		}
	}
	assertSkillStatus(t, "current", "install", "project", ".claude/skills")
	content := readSkill(t, filepath.Join(workspace, ".claude", "skills", "wirecmd-project", "SKILL.md"))
	if !strings.Contains(content, "None in this inventory") || strings.Contains(content, "../../docs/") {
		t.Fatal("empty skill does not contain usable standalone guidance")
	}
}

func writeSkillConfig(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func readSkill(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertSkillStatus(t *testing.T, want string, args ...string) {
	t.Helper()
	code, output, stderr := invoke(t, append([]string{"skill"}, args...))
	if code != exitOK || stderr != "" {
		t.Fatalf("%v: code=%d output=%s stderr=%s", args, code, output, stderr)
	}
	skill := decodeOutput(t, output)["skill"].(map[string]any)
	if skill["status"] != want || skill["wirecmd_version"] != buildinfo.Version() {
		t.Fatalf("%v: unexpected skill status %#v", args, skill)
	}
}
