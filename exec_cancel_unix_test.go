//go:build linux || darwin

package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestExecCancellationWithUnreadOutput(t *testing.T) {
	for _, stream := range []string{"stdout", "stderr"} {
		t.Run(stream, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "started")
			config := filepath.Join(dir, "config.kdl")
			script := "echo $$ > \"$1\"; while :; do printf '%4096s' x; done"
			if stream == "stderr" {
				script = "exec >&2; " + script
			}
			source := "wirecmd { git-root #false; exec \"flood\" { command \"/bin/sh\"; arg \"-c\"; arg " +
				strconv.Quote(script) + "; arg \"sh\"; arg " + strconv.Quote(marker) + "; }; }"
			if err := os.WriteFile(config, []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			cmd := exec.Command(os.Args[0], "-test.run=^TestExecCancellationProcess$", "--", config)
			cmd.Env = append(os.Environ(), "WIRECMD_EXEC_CANCEL_HELPER=1")
			cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
			if stream == "stdout" {
				cmd.Stdout = writer
			} else {
				cmd.Stderr = writer
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			writer.Close()
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			var pid int
			defer func() {
				if pid > 0 {
					_ = syscall.Kill(-pid, syscall.SIGKILL)
				}
				_ = cmd.Process.Kill()
			}()
			deadline := time.Now().Add(5 * time.Second)
			for pid == 0 && time.Now().Before(deadline) {
				if data, err := os.ReadFile(marker); err == nil {
					pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
				}
				time.Sleep(10 * time.Millisecond)
			}
			if pid == 0 {
				t.Fatal("configured child did not start")
			}
			// The child floods the pipe while the reader stays open and idle.
			time.Sleep(200 * time.Millisecond)
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 130 {
					t.Fatalf("exit = %v, want status 130", err)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("Wirecmd hung on the unread output pipe")
			}
			if err := syscall.Kill(-pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Fatalf("child process group still present: %v", err)
			}
		})
	}
}

func TestExecCancellationProcess(t *testing.T) {
	if os.Getenv("WIRECMD_EXEC_CANCEL_HELPER") == "1" {
		os.Exit(runMain([]string{"--config", os.Args[len(os.Args)-1], "exec", "flood"}))
	}
}
