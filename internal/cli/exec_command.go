package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"sync"
	"time"

	"github.com/Kaylebor/wirecmd/internal/config"
)

const execHelp = `Usage:
  wirecmd [--config PATH] exec NAME

Run an exec profile from Wirecmd configuration as the invoking account.
The profile fixes the executable and arguments. Its environment values can
use env:// or age:// secret references.

Pipe or redirect stdin to supply input. Wirecmd streams the child's stdout
and stderr with configured secrets masked and returns the child's exit status
on normal completion.
`

// ExecOutputHelperArgument selects the private redacted-output relay.
const ExecOutputHelperArgument = "--wirecmd-exec-output-helper"

// RelayExecOutput copies previously redacted bytes to an inherited stream.
func RelayExecOutput(in *os.File, out *os.File) int {
	if _, err := io.Copy(out, in); err != nil {
		return exitTransport
	}
	return exitOK
}

type configuredCommand struct {
	command *exec.Cmd
	secrets []string
	input   io.Reader
}

func prepareConfiguredCommand(ctx context.Context, opts options, name string, in io.Reader) (any, *appError) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, transportError("caller_cwd_unavailable", "cannot determine the current directory", "run Wirecmd from an accessible working directory")
	}
	source, appErr := resolveConfigContext(cwd, opts.configs)
	if appErr != nil {
		return nil, appErr
	}
	loaded, err := loadContextConfig(source)
	if err != nil {
		return nil, configurationError("config_invalid", err.Error(), "correct the Wirecmd configuration")
	}
	for _, profile := range loaded.Config.Execs {
		if profile.Name != name {
			continue
		}
		context, appErr := resolveInvocationContext(ctx, source, loaded)
		if appErr != nil {
			return nil, appErr
		}
		stdio, appErr := materializeStdio(profile.Stdio, context)
		if appErr != nil {
			return nil, appErr
		}
		values := stdioSecretValues(stdio)
		stores, appErr := selectedSecretStores(context.CWD, source.Configs, source.Discovered, config.ScopeWorkspace, context.GlobalRoot, values)
		if appErr != nil {
			return nil, appErr
		}
		resolved, appErr := resolveSelectedSecrets(ctx, config.ScopeWorkspace, loaded.Config.Secrets, stores, source.Discovered, nil, values, os.LookupEnv)
		if appErr != nil {
			return nil, appErr
		}
		command, secrets, appErr := makeStdioCommand(stdio, nil, context.CWD, resolved.lookup)
		if appErr != nil {
			return nil, appErr
		}
		return configuredCommand{command: command, secrets: secrets, input: in}, nil
	}
	return nil, configurationError("exec_not_found", "no configured command matches that name", "check the exec profiles in your Wirecmd configuration")
}

func (run configuredCommand) execute(ctx context.Context, out, errOut io.Writer) int {
	if ctx.Err() != nil {
		return 130
	}
	cmd := run.command
	if file, ok := run.input.(*os.File); !ok || !outputFileIsTerminal(file) {
		cmd.Stdin = run.input
	}
	outputCtx, cancelOutput := context.WithCancel(ctx)
	defer cancelOutput()
	writeFailed := make(chan struct{})
	var failure sync.Once
	onFailure := func() { failure.Do(func() { cancelOutput(); close(writeFailed) }) }

	outPipe, finishOut, err := commandPipeOutput(outputCtx, out, onFailure)
	if err != nil {
		return exitTransport
	}
	defer func() { cancelOutput(); _ = finishOut() }()
	errPipe, finishErr, err := commandPipeOutput(outputCtx, errOut, onFailure)
	if err != nil {
		return exitTransport
	}
	defer func() { cancelOutput(); _ = finishErr() }()
	stdout := newRedactor(run.secrets, outPipe)
	stderr := newRedactor(run.secrets, errPipe)
	restorePipeSignal := handleCommandPipeSignal()
	defer restorePipeSignal()
	stdoutMu, stderrMu := &sync.Mutex{}, &sync.Mutex{}
	if t := reflect.TypeOf(out); t != nil && t == reflect.TypeOf(errOut) && t.Comparable() && out == errOut {
		stderrMu = stdoutMu
	}
	cmd.Stdout = commandOutput{stdout, onFailure, stdoutMu}
	cmd.Stderr = commandOutput{stderr, onFailure, stderrMu}
	cmd.WaitDelay = 2 * time.Second
	configureCommandGroup(cmd)
	if ctx.Err() != nil {
		return 130
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(errOut, "wirecmd: could not start the configured command")
		return exitTransport
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
			killCommandGroup(cmd)
		case <-writeFailed:
			killCommandGroup(cmd)
		case <-done:
		}
	}()
	err = cmd.Wait()
	close(done)
	<-stopped
	if ctx.Err() != nil {
		return 130
	}
	select {
	case <-writeFailed:
		return exitTransport
	default:
	}
	flushErr := errors.Join(flushCommandOutput(stdout), flushCommandOutput(stderr))
	if flushErr != nil {
		cancelOutput()
	}
	relayErr := errors.Join(finishOut(), finishErr())
	finishOut, finishErr = func() error { return nil }, func() error { return nil }
	if ctx.Err() != nil {
		return 130
	}
	if flushErr != nil || relayErr != nil {
		return exitTransport
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &exit):
		return commandExitCode(exit)
	default:
		fmt.Fprintln(errOut, "wirecmd: configured command streams did not finish")
		return exitTransport
	}
}

type commandOutput struct {
	redactor *redactor
	failed   func()
	mu       *sync.Mutex
}

func (output commandOutput) Write(input []byte) (int, error) {
	output.mu.Lock()
	defer output.mu.Unlock()
	r := output.redactor
	r.pending += string(input)
	value, pending := r.consume(false)
	r.pending = pending
	if err := writeCommandOutput(r.writer, value); err != nil {
		output.failed()
		return 0, err
	}
	return len(input), nil
}

func flushCommandOutput(r *redactor) error {
	value, _ := r.consume(true)
	r.pending = ""
	return writeCommandOutput(r.writer, value)
}

func writeCommandOutput(writer io.Writer, value string) error {
	if value == "" {
		return nil
	}
	n, err := io.WriteString(writer, value)
	if err == nil && n != len(value) {
		return io.ErrShortWrite
	}
	return err
}
