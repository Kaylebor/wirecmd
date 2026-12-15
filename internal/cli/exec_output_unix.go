//go:build linux || darwin

package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
)

// commandPipeOutput isolates blocking downstream writes in a process that can
// be killed without changing the shell's inherited file status flags.
func commandPipeOutput(ctx context.Context, writer io.Writer, failed func()) (io.Writer, func() error, error) {
	noFinish := func() error { return nil }
	file, ok := writer.(*os.File)
	if !ok {
		return writer, noFinish, nil
	}
	info, err := file.Stat()
	if err != nil {
		return nil, noFinish, err
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		return writer, noFinish, nil
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, noFinish, err
	}
	reader, input, err := os.Pipe()
	if err != nil {
		return nil, noFinish, err
	}
	defer reader.Close()
	helper := exec.CommandContext(ctx, executable, ExecOutputHelperArgument)
	helper.Env = []string{}
	helper.Stdin, helper.Stdout = reader, file
	if err := helper.Start(); err != nil {
		input.Close()
		return nil, noFinish, err
	}
	done := make(chan error, 1)
	go func() {
		err := helper.Wait()
		if err != nil {
			failed()
		}
		done <- err
	}()
	return input, func() error {
		return errors.Join(input.Close(), <-done)
	}, nil
}
