package config

import (
	"strings"
	"testing"
)

func TestExecComposition(t *testing.T) {
	base, err := ParseString("base.kdl", `wirecmd {
exec "query" {
  command (template)"${wirecmd.global-root}/tools/query"
  arg "base"
  env TOKEN=(secret)"age://TOKEN"
  env ROOT=(template)"${wirecmd.project-root}"
}
exec "other" { command "true"; }
}`)
	if err != nil {
		t.Fatal(err)
	}
	override, err := ParseString("project.kdl", `wirecmd {
exec "query" {
  arg (template)"${wirecmd.cwd}"
  env TOKEN=(secret)"env://TOKEN"
  env EXTRA=""
}
}`)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Compose(base, override)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Execs) != 2 || cfg.Execs[0].Name != "query" || cfg.Execs[1].Name != "other" {
		t.Fatalf("profile order = %#v", cfg.Execs)
	}
	profile := cfg.Execs[0]
	if profile.File != "project.kdl" || profile.Stdio.CommandProvenance.File != "base.kdl" || profile.Stdio.Command.Kind != ValueTemplate {
		t.Fatalf("profile or executable provenance = %#v", profile)
	}
	if len(profile.Stdio.Args) != 1 || profile.Stdio.Args[0].Kind != ValueTemplate || profile.Stdio.Args[0].Text != "${wirecmd.cwd}" {
		t.Fatalf("arguments = %#v", profile.Stdio.Args)
	}
	env := profile.Stdio.Env
	if len(env) != 3 || env[0].Name != "TOKEN" || env[0].Value.Text != "env://TOKEN" || !env[0].Value.IsSecret() ||
		env[1].Name != "ROOT" || env[1].Value.Kind != ValueTemplate || env[2].Name != "EXTRA" || env[2].Value.Text != "" {
		t.Fatalf("environment = %#v", env)
	}
}

func TestExecRejectsInvalidConfiguration(t *testing.T) {
	for _, tt := range []struct {
		node string
		want string
	}{
		{`exec "" { command "true"; }`, "name must not be empty"},
		{`exec "test" { env TOKEN="value"; }`, "executable is required"},
		{`exec "test" { command (secret)"env://TOKEN"; }`, "unsupported value annotation"},
		{`exec "test" { command "true"; arg (secret)"env://TOKEN"; }`, "unsupported value annotation"},
		{`exec "test" { command "true"; command "false"; }`, "duplicate command"},
		{`exec "test" { command "true"; env KEY="a"; env KEY="b"; }`, "duplicate environment name"},
		{`exec "test" { command "true"; }; exec "test" { command "true"; }`, "duplicate exec"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			source, err := ParseString("source.kdl", "wirecmd { "+tt.node+" }")
			if err == nil {
				_, err = Compose(source)
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}
