package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Kaylebor/wirecmd/internal/skillacquire"
	"github.com/Kaylebor/wirecmd/internal/skillinstall"
	"github.com/Kaylebor/wirecmd/internal/skillpackages"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func waitForSkillContent(t *testing.T, path, contains string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), contains) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("managed skill did not acquire %q", contains)
}

func TestRegisteredSkillAutomaticRegeneration(t *testing.T) {
	configHome, _ := discoveryEnvironment(t)
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	configFile := filepath.Join(configHome, "wirecmd", "config.kdl")
	source := func(description string) string {
		return fmt.Sprintf(`wirecmd { mcp "provider" { description %q; stdio "never-launch-this-provider"; }; }`, description)
	}
	writeSkillConfig(t, configFile, source("Initial capability"))
	assertSkillStatus(t, "current", "install", "global")
	path := filepath.Join(os.Getenv("HOME"), ".agents", "skills", "wirecmd", "SKILL.md")
	registrations, err := skillinstall.Registrations()
	if err != nil || len(registrations) != 1 {
		t.Fatalf("registration missing: %v", err)
	}
	writeSkillConfig(t, configFile, source("Changed while daemon offline"))
	startTestDaemon(t)
	waitForSkillContent(t, path, "Changed while daemon offline")
	// Atomically replacing the config is an ordinary editor operation.
	replacement := configFile + ".new"
	writeSkillConfig(t, replacement, source("Changed while daemon running"))
	if err := os.Rename(replacement, configFile); err != nil {
		t.Fatal(err)
	}
	waitForSkillContent(t, path, "Changed while daemon running")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeSkillConfig(t, configFile, source("Must not recreate manually removed skill"))
	time.Sleep(2 * skillWatchInterval)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("automatic regeneration recreated manually removed file")
	}
}

func TestRegisteredProjectTrustRevocationWithdrawsOwnedLinks(t *testing.T) {
	discoveryEnvironment(t)
	project := t.TempDir()
	t.Chdir(project)
	source := filepath.Join(project, ".wirecmd", "config.kdl")
	writeSkillConfig(t, source, `wirecmd { exec "provider" { command "never-launch"; skill "guide" { local "guide"; }; }; }`)
	writeSkillConfig(t, filepath.Join(filepath.Dir(source), "guide", "SKILL.md"), "---\nname: guide\ndescription: Guide\n---\n")
	run := func(args ...string) {
		t.Helper()
		code, out, errOut := invoke(t, args)
		if code != exitOK {
			t.Fatalf("%v: %d %s %s", args, code, out, errOut)
		}
	}
	run("config", "trust", project)
	run("skill", "install", "project")
	run("skill", "sync", "project")
	directory := filepath.Join(project, ".agents", "skills")
	link := filepath.Join(directory, "guide")
	previous, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(directory, "unrelated", "SKILL.md")
	writeSkillConfig(t, unrelated, "Unmanaged fixture")
	// Removing the source file first must not erase the recorded trust dependency.
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	// Untrust withdraws exposure synchronously even with no daemon running.
	run("config", "untrust", project)
	for _, path := range []string{link, filepath.Join(directory, "wirecmd-project", "SKILL.md")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("managed exposure remains: %v", err)
		}
	}
	if _, err := os.Stat(previous); err != nil {
		t.Fatal("previous revision removed")
	}
	if readSkill(t, unrelated) != "Unmanaged fixture" {
		t.Fatal("unrelated skill changed")
	}
	records, err := skillinstall.Registrations()
	if err != nil || len(records) != 0 {
		t.Fatalf("revoked registration remains: %v", err)
	}
}

func TestNotificationProvider(t *testing.T) {
	if os.Getenv("GO_WIRECMD_NOTIFICATION_HELPER") != "1" {
		return
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "notification-fixture", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "add_tool", Description: "Add a new tool"}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		mcp.AddTool(server, &mcp.Tool{Name: "added_tool", Description: "Dynamically added capability"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{}, nil, nil
		})
		return &mcp.CallToolResult{}, nil, nil
	})
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestRegisteredSkillMCPNotificationRefresh(t *testing.T) {
	discoveryEnvironment(t)
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	t.Setenv("GO_WIRECMD_NOTIFICATION_HELPER", "1")
	project := t.TempDir()
	t.Chdir(project)
	source := fmt.Sprintf(`wirecmd { mcp "notify" { stdio %s { arg "-test.run=TestNotificationProvider"; arg "--"; }; }; }`, strconv.Quote(os.Args[0]))
	writeSkillConfig(t, filepath.Join(project, ".wirecmd", "config.kdl"), source)
	run := func(args ...string) {
		t.Helper()
		code, out, errOut := invoke(t, args)
		if code != exitOK {
			t.Fatalf("%v: %d %s %s", args, code, out, errOut)
		}
	}
	run("config", "trust", project)
	startTestDaemon(t)
	run("skill", "refresh", "project", "notify")
	run("skill", "install", "project")
	path := filepath.Join(project, ".agents", "skills", "wirecmd-project", "SKILL.md")
	if strings.Contains(readSkill(t, path), "added_tool") {
		t.Fatal("tool already advertised")
	}
	run("notify", "add_tool")
	waitForSkillContent(t, path, "Dynamically added capability")
	run("skill", "forget", "project", "notify")
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if !strings.Contains(readSkill(t, path), "Dynamically added capability") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("forgotten observation remains advertised")
}

func TestRegisteredTrustRevocationRetiresNestedDaemonConsumer(t *testing.T) {
	discoveryEnvironment(t)
	t.Setenv("XDG_RUNTIME_DIR", testRuntimeDirectory(t))
	t.Setenv("GO_WIRECMD_HELPER", "1")
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	writeSkillConfig(t, filepath.Join(root, ".wirecmd", "config.kdl"), helperSource(""))
	run := func(args ...string) {
		t.Helper()
		code, out, errOut := invoke(t, args)
		if code != exitOK {
			t.Fatalf("%v: %d %s %s", args, code, out, errOut)
		}
	}
	run("config", "trust", root)
	run("skill", "install", "project")
	d := startTestDaemon(t)
	t.Chdir(nested)
	run("mcp", "helper")
	d.mu.Lock()
	count := len(d.pools)
	d.mu.Unlock()
	if count != 1 {
		t.Fatalf("expected one retained provider, got %d", count)
	}
	run("config", "untrust", root)
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		count = len(d.pools)
		d.mu.Unlock()
		if count == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("revoked nested consumer remained retained")
}

func TestPinnedProjectSkillRegistersWithoutAcquisition(t *testing.T) {
	discoveryEnvironment(t)
	project := t.TempDir()
	t.Chdir(project)
	pin := strings.Repeat("a", 40)
	writeSkillConfig(t, filepath.Join(project, ".wirecmd", "config.kdl"), fmt.Sprintf(`wirecmd { exec "tool" { command "never-launch"; skill "guide" { git "missing-repo" { ref %q; }; }; }; }`, pin))
	run := func(args ...string) {
		t.Helper()
		code, out, errOut := invoke(t, args)
		if code != exitOK {
			t.Fatalf("%v: %d %s %s", args, code, out, errOut)
		}
	}
	run("config", "trust", project)
	source, loaded, err := skillConfiguration("project", project)
	if err != nil {
		t.Fatal(err)
	}
	project = source.CWD
	definition := loaded.Config.Execs[0].Skills["guide"]
	id, sourceErr := skillacquire.SourceID(*definition.Source)
	if sourceErr != nil {
		t.Fatal(sourceErr)
	}
	packageDir := canonicalPath(t.TempDir())
	writeSkillConfig(t, filepath.Join(packageDir, "SKILL.md"), "---\nname: guide\ndescription: Pinned guide\n---\n")
	owner := skillpackages.Owner{Scope: "project", Anchor: project, Family: "exec", Provider: "tool", Name: "guide"}
	if status, err := skillpackages.Publish(project, ".agents/skills", owner, packageDir, skillpackages.Package{SourceID: id, Revision: pin}); err != nil || status.State != "current" {
		t.Fatalf("fixture publish: %v", err)
	}
	run("skill", "sync", "project", "--", "guide")
	records, registryErr := skillinstall.Registrations()
	if registryErr != nil || len(records) != 1 {
		t.Fatal("pinned reuse did not register")
	}
	run("config", "untrust", project)
	if _, err := os.Lstat(filepath.Join(project, ".agents", "skills", "guide")); !os.IsNotExist(err) {
		t.Fatal("pinned managed link remains")
	}
}

func TestSkillWatcherChecksCurrentRegistrationNamespace(t *testing.T) {
	configHome, _ := discoveryEnvironment(t)
	home := os.Getenv("HOME")
	writeSkillConfig(t, filepath.Join(configHome, "wirecmd", "config.kdl"), `wirecmd { exec "one" { command "never-launch"; }; }`)
	assertSkillStatus(t, "current", "install", "global")
	records, err := skillinstall.Registrations()
	if err != nil || len(records) != 1 {
		t.Fatal("missing registration")
	}
	old := records[0]
	current := old
	current.GlobalConfig = filepath.Join(t.TempDir(), "config.kdl")
	unlock, err := skillinstall.LockRegistration(current, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := skillinstall.Register(current); err != nil {
		t.Fatal(err)
	}
	unlock()
	path := filepath.Join(home, ".agents", "skills", "wirecmd", "SKILL.md")
	before := readSkill(t, path)
	writeSkillConfig(t, filepath.Join(configHome, "wirecmd", "config.kdl"), `wirecmd { exec "two" { command "never-launch"; }; }`)
	if _, err := reconcileRegisteredSkill(t.Context(), old, nil); err != nil {
		t.Fatal(err)
	}
	if readSkill(t, path) != before {
		t.Fatal("daemon rendered another configuration namespace's registration")
	}
}
