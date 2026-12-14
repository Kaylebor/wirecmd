//go:build !linux && !darwin

package cli

import "os/exec"

func configureCommandGroup(*exec.Cmd) {}

func killCommandGroup(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
}

func commandExitCode(exit *exec.ExitError) int { return exit.ExitCode() }

func handleCommandPipeSignal() func() { return func() {} }
