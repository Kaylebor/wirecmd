package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestConfiguredCommand(t *testing.T) {
	t.Setenv("WIRECMD_EXEC_FIXTURE", "1")
	t.Setenv("WIRECMD_EXEC_SENTINEL", "fixture-value")
	workspace := t.TempDir()
	path := filepath.Join(workspace, "config.kdl")
	writeSource(t, path, fmt.Sprintf(`wirecmd {
exec "fixture" {
command %s
arg "-test.run=^TestConfiguredCommandChild$"
env CHILD_VALUE=(secret)"env://WIRECMD_EXEC_SENTINEL"
}
exec "unselected" {
command "/unused"
env CHILD_VALUE=(secret)"env://WIRECMD_EXEC_MISSING"
}
}`, strconv.Quote(os.Args[0])))
	var out, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--config", path, "exec", "fixture"}, strings.NewReader("input"), &out, &stderr)
	if code != 23 || out.String() != "input [REDACTED]\n" || stderr.String() != "[REDACTED]\n" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out.String(), stderr.String())
	}
}

func TestConfiguredCommandChild(t *testing.T) {
	if os.Getenv("WIRECMD_EXEC_FIXTURE") != "1" {
		return
	}
	value := os.Getenv("CHILD_VALUE")
	input, err := io.ReadAll(os.Stdin)
	if err != nil || len(value) < 2 {
		os.Exit(99)
	}
	fmt.Fprintf(os.Stdout, "%s %s", input, value[:2])
	fmt.Fprintln(os.Stdout, value[2:])
	fmt.Fprintln(os.Stderr, value)
	os.Exit(23)
}

func TestCommandOutputMasksOverlappingSecretsAcrossWrites(t *testing.T) {
	var out bytes.Buffer
	stream := commandOutput{newRedactor([]string{"short", "short-long"}, &out), func() { t.Error("unexpected output failure") }, &sync.Mutex{}}
	for _, chunk := range []string{"short", "-long"} {
		if _, err := stream.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	if err := flushCommandOutput(stream.redactor); err != nil {
		t.Fatal(err)
	}
	if out.String() != "[REDACTED]" {
		t.Fatalf("stdout=%q", out.String())
	}
}

func TestCommandOutputReportsClosedPipe(t *testing.T) {
	reader, writer := io.Pipe()
	reader.Close()
	defer writer.Close()
	failed := make(chan struct{}, 1)
	stream := commandOutput{newRedactor(nil, writer), func() { failed <- struct{}{} }, &sync.Mutex{}}
	if _, err := stream.Write([]byte("output")); err != io.ErrClosedPipe || len(failed) != 1 {
		t.Fatalf("write error=%v, notifications=%d", err, len(failed))
	}
}
