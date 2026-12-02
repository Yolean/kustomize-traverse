package applecontainerexec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestIsNotFoundOutput(t *testing.T) {
	cases := map[string]bool{
		"":                                false,
		"Error: container not found: foo": true,
		`Error: notFound: "container with ID foo not found"`: true,
		"Error: XPC connection error":                        false,
		"invalidState: container foo is running":             false,
	}
	for in, want := range cases {
		if got := isNotFoundOutput([]byte(in)); got != want {
			t.Errorf("isNotFoundOutput(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestParseState(t *testing.T) {
	object := `[{"configuration":{},"id":"k","status":{"networks":[],"state":"stopped"}}]`
	if got, err := parseState([]byte(object), "k"); err != nil || got != "stopped" {
		t.Errorf("1.7 object status: %q, %v", got, err)
	}
	str := `[{"configuration":{},"id":"k","status":"running"}]`
	if got, err := parseState([]byte(str), "k"); err != nil || got != "running" {
		t.Errorf("string status: %q, %v", got, err)
	}
	if _, err := parseState([]byte(object), "other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a different container's document: %v, want ErrNotFound", err)
	}
	if _, err := parseState([]byte("not json"), "k"); err == nil {
		t.Error("garbage should not parse")
	}
}

// Without -i the CLI does not forward stdin, so ctr image import
// would read nothing.
func TestExecArgs_InteractiveOnlyWithStdin(t *testing.T) {
	if got := strings.Join(execArgs("c1", []string{"sh", "-c", "ctr version"}, true), " "); got != "exec -i c1 sh -c ctr version" {
		t.Errorf("with stdin: %q", got)
	}
	if got := strings.Join(execArgs("c1", []string{"true"}, false), " "); got != "exec c1 true" {
		t.Errorf("without stdin: %q", got)
	}
}

func TestStopArgs(t *testing.T) {
	if got := strings.Join(stopArgs("c1", 60), " "); got != "stop --time 60 c1" {
		t.Errorf("stop: %q", got)
	}
}

// fakeContainerOnPATH puts a shell script named `container` first on
// PATH, so Exec runs it instead of Apple's CLI.
func fakeContainerOnPATH(t *testing.T, body string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake container shim is /bin/sh-only")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, Binary), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestExec_StreamsStdinAndExitStatus(t *testing.T) {
	// The shim drops `exec -i <name>` and runs the rest.
	fakeContainerOnPATH(t, `shift; [ "$1" = -i ] && shift; shift; exec "$@"`)
	var out bytes.Buffer
	in := strings.NewReader(strings.Repeat("x", 1<<20))
	if err := Exec(context.Background(), "c1", []string{"wc", "-c"}, in, &out, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "1048576" {
		t.Errorf("bytes seen by the remote process: %q", got)
	}
	if err := Exec(context.Background(), "c1", []string{"sh", "-c", "exit 3"}, nil, io.Discard, io.Discard); err == nil {
		t.Error("a non-zero remote exit should be an error")
	}
}

func TestExec_IdleStdinDoesNotBlock(t *testing.T) {
	fakeContainerOnPATH(t, `shift; [ "$1" = -i ] && shift; shift; exec "$@"`)
	never, neverW := io.Pipe()
	t.Cleanup(func() { _ = neverW.Close() })
	done := make(chan error, 1)
	go func() { done <- Exec(context.Background(), "c1", []string{"true"}, never, io.Discard, io.Discard) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Exec still waiting after the process exited; it is blocked on the caller's stdin")
	}
}

func TestSystemStatus_NamesTheStartCommand(t *testing.T) {
	fakeContainerOnPATH(t, `echo "apiserver is not running and not registered with launchd"; exit 1`)
	err := SystemStatus(context.Background())
	if err == nil || !strings.Contains(err.Error(), SystemStartCommand) {
		t.Fatalf("want an error naming %q, got %v", SystemStartCommand, err)
	}
}
