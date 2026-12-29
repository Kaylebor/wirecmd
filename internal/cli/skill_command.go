package cli

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Kaylebor/wirecmd/internal/config"
)

type commandSkillSnapshot struct {
	Directory string
	cleanup   func() error
}

func (s commandSkillSnapshot) Cleanup() error { return s.cleanup() }

// acquireCommandSkill runs a selected installer in a disposable staging directory.
// Staging redirects cooperative installers and provides no filesystem confinement.
func acquireCommandSkill(ctx context.Context, scope string, source config.SkillSource, contextSource configContext, loaded *loadedConfiguration) (snapshot commandSkillSnapshot, protected []string, appErr *appError) {
	if source.Command == nil || !filepath.IsLocal(source.Path) || source.Path == "." || filepath.Clean(source.Path) != source.Path {
		return commandSkillSnapshot{}, nil, configurationError("skill_source_invalid", "invalid command skill source", "correct the configured skill source")
	}
	invocation, appErr := resolveInvocationContext(ctx, contextSource, loaded)
	if appErr != nil {
		return commandSkillSnapshot{}, nil, appErr
	}
	stdio, appErr := materializeStdio(*source.Command, invocation)
	if appErr != nil {
		return commandSkillSnapshot{}, nil, appErr
	}
	secretScope := config.ScopeWorkspace
	if scope == "global" {
		secretScope = config.ScopeGlobal
	}
	values := stdioSecretValues(stdio)
	stores, appErr := selectedSecretStores(invocation.CWD, contextSource.Configs, contextSource.Discovered, secretScope, invocation.GlobalRoot, values)
	if appErr != nil {
		return commandSkillSnapshot{}, nil, appErr
	}
	resolved, appErr := resolveSelectedSecrets(ctx, secretScope, loaded.Config.Secrets, stores, contextSource.Discovered, nil, values, os.LookupEnv)
	if appErr != nil {
		return commandSkillSnapshot{}, nil, appErr
	}
	stage, err := os.MkdirTemp("", "wirecmd-skill-command-")
	if err != nil {
		return commandSkillSnapshot{}, nil, transportError("skill_stage_failed", "cannot create skill staging directory", "check temporary directory permissions")
	}
	canonical, err := filepath.EvalSymlinks(stage)
	if err != nil {
		_ = os.RemoveAll(stage)
		return commandSkillSnapshot{}, nil, transportError("skill_stage_failed", "cannot resolve skill staging directory", "check temporary directory permissions")
	}
	stage = canonical
	success := false
	defer func() {
		if !success && cleanupSkillStage(stage) != nil {
			appErr = transportError("skill_cleanup_failed", "cannot remove private skill staging directory", "remove the Wirecmd skill staging directory from the temporary directory")
		}
	}()
	home := filepath.Join(stage, "home")
	directories := []string{home, filepath.Join(stage, "tmp"), filepath.Join(home, ".config"), filepath.Join(home, ".local", "share"), filepath.Join(home, ".local", "state"), filepath.Join(home, ".cache"), filepath.Join(stage, "runtime"), filepath.Join(home, ".codex"), filepath.Join(stage, "config-dirs"), filepath.Join(stage, "data-dirs")}
	for _, directory := range directories {
		if err := os.MkdirAll(directory, 0700); err != nil {
			return commandSkillSnapshot{}, nil, transportError("skill_stage_failed", "cannot prepare skill staging directory", "check temporary directory permissions")
		}
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "PWD=" + stage,
		"XDG_CONFIG_HOME=" + directories[2], "XDG_DATA_HOME=" + directories[3], "XDG_STATE_HOME=" + directories[4],
		"XDG_CACHE_HOME=" + directories[5], "XDG_RUNTIME_DIR=" + directories[6], "CODEX_HOME=" + directories[7],
		"XDG_CONFIG_DIRS=" + directories[8], "XDG_DATA_DIRS=" + directories[9], "TMPDIR=" + directories[1],
		"WIRECMD_SKILL_STAGE=" + stage, "CI=1"}
	command, secrets, appErr := makeStdioCommandWithEnv(stdio, nil, stage, resolved.lookup, env)
	if appErr != nil {
		return commandSkillSnapshot{}, nil, appErr
	}
	run := configuredCommand{command: command, secrets: secrets}
	if code := run.execute(ctx, io.Discard, io.Discard); code != exitOK {
		return commandSkillSnapshot{}, nil, transportError("skill_command_failed", "configured skill installer did not complete successfully", "check the installer configuration and retry")
	}
	output := stage
	for _, component := range strings.Split(source.Path, string(filepath.Separator)) {
		output = filepath.Join(output, component)
		info, err := os.Lstat(output)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return commandSkillSnapshot{}, nil, configurationError("skill_output_invalid", "installer output must be a directory without symlink components", "check the configured output path")
		}
	}
	success = true
	return commandSkillSnapshot{Directory: output, cleanup: func() error { return cleanupSkillStage(stage) }}, newRedactor(resolved.protected, io.Discard).secrets, nil
}

// cleanupSkillStage restores access to directories created by the installer.
// WalkDir does not follow symlinks, including links pointing outside the stage.
func cleanupSkillStage(stage string) error {
	walkErr := filepath.WalkDir(stage, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.Chmod(path, 0700)
		}
		return nil
	})
	removeErr := os.RemoveAll(stage)
	if walkErr != nil || removeErr != nil {
		return errors.New("cannot remove private skill staging directory")
	}
	return nil
}
