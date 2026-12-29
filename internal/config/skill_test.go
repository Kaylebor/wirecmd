package config

import (
	"strings"
	"testing"
)

func TestSkillComposition(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd {
		mcp "server" {
			stdio "server"
			skill "search" { local "./skills/search"; provider-version "1"; }
			skill "old" { reference "./old"; }
		}
		lsp "go" {
			stdio "gopls"
			selector language-id="go"
			skill "go-guide" { git "https://example.test/guide"; }
		}
		exec "query" { command "query"; skill "query-guide" { reference "./query"; }; }
	}`)
	if err != nil {
		t.Fatal(err)
	}
	override, err := ParseString("project.kdl", `wirecmd {
		mcp "server" {
			skill "search" { provider-version ""; }
			skill "old" #false
		}
		lsp "go" { skill "go-guide" { git "https://example.test/new" { ref "v2"; path "skills/go"; }; }; }
		exec "query" { skill "query-guide" #false; }
	}`)
	if err != nil {
		t.Fatal(err)
	}
	redefine, err := ParseString("last.kdl", `wirecmd {
		mcp "server" { skill "old" { reference "./new"; }; }
	}`)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Compose(base, override, redefine)
	if err != nil {
		t.Fatal(err)
	}
	search := cfg.Servers[0].Skills["search"]
	if search.Source.Kind != SkillLocal || search.Source.Location != "./skills/search" ||
		search.Source.File != "base.kdl" || search.ProviderVersion == nil ||
		search.ProviderVersion.Text != "" || search.ProviderVersion.File != "project.kdl" {
		t.Fatalf("search = %#v", search)
	}
	old := cfg.Servers[0].Skills["old"]
	if old.Source.Kind != SkillReference || old.Source.File != "last.kdl" {
		t.Fatalf("redefined skill = %#v", old)
	}
	git := cfg.LSPs[0].Skills["go-guide"].Source
	if git.Kind != SkillGit || git.Location != "https://example.test/new" || git.Ref != "v2" || git.Path != "skills/go" || git.File != "project.kdl" {
		t.Fatalf("git source = %#v", git)
	}
	if len(cfg.Execs[0].Skills) != 0 {
		t.Fatalf("removed exec skill = %#v", cfg.Execs[0].Skills)
	}
}

func TestSkillRejectsInvalidConfiguration(t *testing.T) {
	for _, tt := range []struct {
		node string
		want string
	}{
		{`skill "Bad" { local "./x"; }`, "invalid skill name"},
		{`skill "a--b" { local "./x"; }`, "invalid skill name"},
		{`skill "-a" { local "./x"; }`, "invalid skill name"},
		{`skill "a-" { local "./x"; }`, "invalid skill name"},
		{`skill "x" { local "./x"; }; skill "x" #false`, "duplicate skill"},
		{`skill "x" #true`, "only #false"},
		{`skill "x" { local "./x"; reference "./y"; }`, "duplicate skill source"},
		{`skill "x" { local (secret)"env://X"; }`, "value annotation"},
		{`skill "x" { git "url" { ref "a"; ref "b"; }; }`, "duplicate ref"},
		{`skill "x" { provider-version "1"; }`, "skill source is required"},
		{`skill "x" { local "./x"; provider-version "1"; provider-version "2"; }`, "duplicate provider-version"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			source, err := ParseString("source.kdl", `wirecmd { mcp "server" { stdio "server"; `+tt.node+` ; } }`)
			if err == nil {
				_, err = Compose(source)
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestSkillCommandSource(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd {
		exec "tool" { command "tool"; skill "guide" {
			command (template)"${wirecmd.global-root}/installer" {
				arg (template)"${wirecmd.cwd}"
				arg "--yes"
				env TOKEN=(secret)"env://TOKEN"
				env TARGET=(template)"${wirecmd.project-root}"
				output "home/.agents/skills/guide"
			}
			provider-version "1"
		} }
	}`)
	if err != nil {
		t.Fatal(err)
	}
	override, err := ParseString("override.kdl", `wirecmd {
		exec "tool" { skill "guide" { command "other" { output "result/guide"; }; }; }
	}`)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Compose(base)
	if err != nil {
		t.Fatal(err)
	}
	source := cfg.Execs[0].Skills["guide"].Source
	if source.Kind != SkillCommand || source.Path != "home/.agents/skills/guide" || source.Command == nil || !source.Command.Command.IsTemplate() || len(source.Command.Args) != 2 || !source.Command.Args[0].IsTemplate() || len(source.Command.Env) != 2 || !source.Command.Env[0].Value.IsSecret() {
		t.Fatalf("unexpected command source: %#v", source)
	}
	cfg, err = Compose(base, override)
	if err != nil {
		t.Fatal(err)
	}
	skill := cfg.Execs[0].Skills["guide"]
	if skill.Source.Command.Command.Text != "other" || len(skill.Source.Command.Args) != 0 || len(skill.Source.Command.Env) != 0 || skill.Source.Path != "result/guide" || skill.ProviderVersion.Text != "1" {
		t.Fatalf("unexpected composed source: %#v", skill)
	}
}

func TestSkillCommandRejectsInvalidConfiguration(t *testing.T) {
	for _, tt := range []struct{ command, want string }{
		{`command "" { output "x"; }`, "executable must not be empty"},
		{`command "x"`, "output is required"},
		{`command "x" { output "/tmp/x"; }`, "relative directory"},
		{`command "x" { output "../x"; }`, "relative directory"},
		{`command "x" { output "x/../y"; }`, "relative directory"},
		{`command "x" { output "."; }`, "relative directory"},
		{`command "x" { output "x"; output "y"; }`, "duplicate output"},
		{`command "x" { output "x"; env HOME="x"; }`, "reserved"},
		{`command "x" { output "x"; env "HOME=elsewhere"="x"; }`, "invalid environment name"},
		{`command "x" { output "x"; env ""="x"; }`, "invalid environment name"},
		{`command "x" { output "x"; env XDG_STATE_HOME="x"; }`, "reserved"},
		{`command "x" { output "x"; env WIRECMD_SKILL_STAGE="x"; }`, "reserved"},
		{`command "x" { output "x"; env X="a"; env X="b"; }`, "duplicate environment"},
		{`command "x" { output "x"; arg (secret)"env://X"; }`, "value annotation"},
		{`command "x" { output "x"; command "y"; }`, "unknown child"},
		{`command "x" { output "x"; }; local "y"`, "duplicate skill source"},
	} {
		t.Run(tt.command, func(t *testing.T) {
			_, err := ParseString("source.kdl", `wirecmd { exec "tool" { command "tool"; skill "guide" { `+tt.command+`; }; }; }`)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}
