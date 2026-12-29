package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Kaylebor/wirecmd/internal/observations"
)

func TestSkillInventoryRefreshAndRegenerate(t *testing.T) {
	for _, direct := range []bool{true, false} {
		name := "daemon"
		if direct {
			name = "direct"
		}
		t.Run(name, func(t *testing.T) {
			_, state := discoveryEnvironment(t)
			runtimeDir := filepath.Join(t.TempDir(), "runtime")
			if err := os.Mkdir(runtimeDir, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
			t.Setenv("GO_WIRECMD_HELPER", "1")
			project := t.TempDir()
			t.Chdir(project)
			configPath := filepath.Join(project, ".wirecmd", "config.kdl")
			executable := filepath.Join(t.TempDir(), "helper")
			if err := os.Symlink(os.Args[0], executable); err != nil {
				t.Fatal(err)
			}
			source := "wirecmd {\nmcp \"helper\" {\ndescription \"Synthetic provider\"\ntool \"a_tool\" { description \"Configured first tool\"; }\ntool \"declared_only\" { description \"Declared only description\"; }\nstdio " + strconv.Quote(executable) + " { arg \"-test.run=TestHelperProcess\"; arg \"--\"; }\n}\n}"
			writeSkillConfig(t, configPath, source)
			if code, out, _ := invoke(t, []string{"config", "trust", project}); code != exitOK {
				t.Fatalf("trust: %d %s", code, out)
			}
			if !direct {
				startTestDaemon(t)
			}
			prefix := []string{}
			if direct {
				prefix = append(prefix, "--direct")
			}
			call := func(args ...string) (int, string, string) {
				t.Helper()
				return invoke(t, append(append([]string{}, prefix...), args...))
			}
			status := func() map[string]any {
				t.Helper()
				code, out, errOut := invoke(t, []string{"skill", "status", "project"})
				if code != exitOK {
					t.Fatalf("status: %d %s %s", code, out, errOut)
				}
				return decodeOutput(t, out)["skill"].(map[string]any)["inventory"].([]any)[0].(map[string]any)
			}
			if code, out, errOut := call("mcp", "helper"); code != exitOK {
				t.Fatalf("ordinary discovery: %d %s %s", code, out, errOut)
			}
			if got := status()["status"]; got != "declared" {
				t.Fatalf("inventory enabled before refresh: %v", got)
			}
			if _, err := os.Stat(filepath.Join(state, "wirecmd", "observations-v1")); !os.IsNotExist(err) {
				t.Fatalf("ordinary discovery created observation state: %v", err)
			}
			if code, out, errOut := call("skill", "refresh", "project", "helper"); code != exitOK {
				t.Fatalf("refresh: %d %s %s", code, out, errOut)
			}
			got := status()
			if got["status"] != "historical" || got["server_version"] != "dev" || got["observed_at"] == "" || got["checked_at"] == "" {
				t.Fatalf("unexpected refreshed status: %#v", got)
			}
			if code, out, errOut := invoke(t, []string{"skill", "install", "project"}); code != exitOK {
				t.Fatalf("install: %d %s %s", code, out, errOut)
			}
			skillPath := filepath.Join(project, ".agents", "skills", "wirecmd-project", "SKILL.md")
			content := readSkill(t, skillPath)
			for _, want := range []string{"Configured first tool", "Declared only description", "last tool", "dev"} {
				if !strings.Contains(content, want) {
					t.Errorf("skill missing %q", want)
				}
			}
			// A full ordinary list refreshes an already enabled observation.
			src, loaded, appErr := skillConfiguration("project", project)
			if appErr != nil {
				t.Fatal(appErr)
			}
			key := observationKey("project", src, loaded, loaded.Config.Servers[0])
			before, err := observations.Read(key)
			if err != nil || before == nil || before.Catalog == nil {
				t.Fatalf("read observation: %v", err)
			}
			if code, out, errOut := call("mcp", "helper"); code != exitOK {
				t.Fatalf("ordinary discovery after refresh: %d %s %s", code, out, errOut)
			}
			updated, err := observations.Read(key)
			if err != nil || updated == nil || !updated.CheckedAt.After(before.CheckedAt) {
				t.Fatalf("ordinary discovery did not update observation: %v", err)
			}
			before = updated
			if !direct {
				if code, out, errOut := invoke(t, []string{"daemon", "reload"}); code != exitOK {
					t.Fatalf("reload: %d %s %s", code, out, errOut)
				}
			}
			if err := os.Remove(executable); err != nil {
				t.Fatal(err)
			}
			if code, _, _ := call("skill", "refresh", "project", "helper"); code == exitOK {
				t.Fatal("refresh unexpectedly succeeded with missing executable")
			}
			after, err := observations.Read(key)
			if err != nil || after == nil || after.Catalog == nil || after.LastFailure == "" || !after.ObservedAt.Equal(before.ObservedAt) {
				t.Fatalf("failed refresh lost last good catalog: %#v, %v", after, err)
			}
			// Changing startup configuration must not publish the old catalog.
			writeSkillConfig(t, configPath, strings.Replace(source, "arg \"--\";", "arg \"--\"; arg \"changed\";", 1))
			if got := status()["status"]; got != "declared" {
				t.Fatalf("changed execution reused catalog: %v", got)
			}
			if code, out, errOut := invoke(t, []string{"skill", "regenerate", "project"}); code != exitOK {
				t.Fatalf("regenerate: %d %s %s", code, out, errOut)
			}
			if strings.Contains(readSkill(t, skillPath), "last tool") {
				t.Fatal("regeneration published a catalog for different execution")
			}
		})
	}
}

func TestSkillInventoryGlobalIgnoresUntrustedWorkspace(t *testing.T) {
	configHome, _ := discoveryEnvironment(t)
	t.Setenv("GO_WIRECMD_HELPER", "1")
	global := filepath.Join(configHome, "wirecmd", "config.kdl")
	helperConfigAt(t, global, "", "")
	project := t.TempDir()
	writeSkillConfig(t, filepath.Join(project, ".wirecmd", "config.kdl"), "invalid untrusted configuration")
	t.Chdir(project)
	code, out, errOut := invoke(t, []string{"--direct", "skill", "refresh", "global", "helper"})
	if code != exitOK {
		t.Fatalf("global refresh: %d %s %s", code, out, errOut)
	}
	code, out, errOut = invoke(t, []string{"skill", "install", "global"})
	if code != exitOK {
		t.Fatalf("global install: %d %s %s", code, out, errOut)
	}
	skill := decodeOutput(t, out)["skill"].(map[string]any)
	inventory := skill["inventory"].([]any)[0].(map[string]any)
	if inventory["status"] != "historical" || inventory["server_version"] != "dev" {
		t.Fatalf("unexpected global inventory: %#v", inventory)
	}
}

func TestSkillInventoryPartialRefreshAndForget(t *testing.T) {
	configHome, _ := discoveryEnvironment(t)
	t.Setenv("GO_WIRECMD_HELPER", "1")
	path := filepath.Join(configHome, "wirecmd", "config.kdl")
	helperConfigAt(t, path, "", "")
	text := readSkill(t, path)
	text = strings.TrimSuffix(strings.TrimSpace(text), "}") + `
        mcp "unavailable" { stdio "/not-an-installed-wirecmd-fixture"; }
    }`
	writeSkillConfig(t, path, text)
	code, out, stderr := invoke(t, []string{"--direct", "skill", "refresh", "global"})
	if code != exitOK {
		t.Fatalf("partial refresh: %d %s %s", code, out, stderr)
	}
	skill := decodeOutput(t, out)["skill"].(map[string]any)
	if skill["partial"] != true {
		t.Fatalf("missing partial failure: %s", out)
	}
	providers := skill["providers"].([]any)
	if len(providers) != 2 || providers[0].(map[string]any)["status"] != "ok" || providers[1].(map[string]any)["status"] != "failed" {
		t.Fatalf("unexpected provider outcomes: %s", out)
	}
	if code, out, _ := invoke(t, []string{"skill", "forget", "global", "helper"}); code != exitOK {
		t.Fatalf("forget: %d %s", code, out)
	}
	code, out, _ = invoke(t, []string{"skill", "status", "global"})
	if code != exitOK {
		t.Fatalf("status: %d %s", code, out)
	}
	inventory := decodeOutput(t, out)["skill"].(map[string]any)["inventory"].([]any)
	if inventory[0].(map[string]any)["status"] != "declared" || inventory[1].(map[string]any)["last_failure"] == "" {
		t.Fatalf("forget affected unrelated failure or retained forgotten inventory: %s", out)
	}
}

func TestSkillInventoryDaemonCredentialChangeInvalidatesObservation(t *testing.T) {
	discoveryEnvironment(t)
	t.Setenv("GO_WIRECMD_HELPER", "1")
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	t.Setenv("WIRECMD_TEST_INVENTORY_CREDENTIAL", "fixture-account-one")
	project := t.TempDir()
	t.Chdir(project)
	path := filepath.Join(project, ".wirecmd", "config.kdl")
	helperConfigAt(t, path, "", `env TOKEN=(secret)"env://WIRECMD_TEST_INVENTORY_CREDENTIAL"`)
	if code, out, _ := invoke(t, []string{"config", "trust", project}); code != exitOK {
		t.Fatalf("trust: %d %s", code, out)
	}
	startTestDaemon(t)
	if code, out, _ := invoke(t, []string{"skill", "refresh", "project", "helper"}); code != exitOK {
		t.Fatalf("refresh: %d %s", code, out)
	}
	source, loaded, appErr := skillConfiguration("project", project)
	if appErr != nil {
		t.Fatal(appErr)
	}
	key := observationKey("project", source, loaded, loaded.Config.Servers[0])
	before, err := observations.Read(key)
	if err != nil || before == nil || before.Catalog == nil {
		t.Fatal("expected initial historical catalog")
	}
	t.Setenv("WIRECMD_TEST_INVENTORY_CREDENTIAL", "fixture-account-two")
	if code, out, _ := invoke(t, []string{"mcp", "helper", "tool", "recall"}); code != exitOK {
		t.Fatalf("call: %d %s", code, out)
	}
	after, err := observations.Read(key)
	if err != nil || after == nil || after.Catalog != nil {
		t.Fatal("historical catalog survived a known daemon credential change")
	}
	if code, out, _ := invoke(t, []string{"mcp", "helper"}); code != exitOK {
		t.Fatalf("ordinary discovery: %d %s", code, out)
	}
	refreshed, err := observations.Read(key)
	if err != nil || refreshed == nil || refreshed.Catalog == nil {
		t.Fatal("known identity change disabled future capture")
	}
}

func TestSkillInventoryEmptyDaemonHelp(t *testing.T) {
	// An empty server help response intentionally omits the tools member.
	result := map[string]any{"kind": serverHelp, "server": "empty"}
	if catalogFromDaemon(result, &catalogMetadata{}) != nil {
		t.Fatal("incomplete metadata was accepted as an empty catalog")
	}
	got := catalogFromDaemon(result, &catalogMetadata{Complete: true, ServerVersion: "1.0"})
	if got == nil || got.ServerVersion != "1.0" || len(got.Tools) != 0 {
		t.Fatal("complete empty server help was not captured")
	}
}
