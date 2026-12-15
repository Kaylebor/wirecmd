//go:build !linux && !darwin

package cli

import (
	"context"
	"io"
	"os/exec"
)

func configureCommandGroup(*exec.Cmd) {}

func killCommandGroup(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
}

func commandExitCode(exit *exec.ExitError) int { return exit.ExitCode() }

func handleCommandPipeSignal() func() { return func() {} }

func commandPipeOutput(_ context.Context, writer io.Writer, failed func()) (io.Writer, func() error, error) {
	return writer, func() error { return nil }, nil
}
