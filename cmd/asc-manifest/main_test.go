package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunWritesDeterministicInventoryAndChecksDrift(t *testing.T) {
	t.Setenv("ASC_APP_ID", "environment-specific-app")
	t.Setenv("ASC_DEFAULT_OUTPUT", "table")
	root := t.TempDir()
	var stderr bytes.Buffer
	if exitCode := run([]string{"--root", root}, &stderr); exitCode != 0 {
		t.Fatalf("write exit code = %d, stderr = %s", exitCode, stderr.String())
	}
	path := filepath.Join(root, defaultOutputPath)
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read generated inventory: %v", err)
	}
	if !strings.HasSuffix(string(first), "\n") {
		t.Fatalf("generated inventory is missing trailing newline")
	}
	stderr.Reset()
	if exitCode := run([]string{"--root", root}, &stderr); exitCode != 0 {
		t.Fatalf("second write exit code = %d, stderr = %s", exitCode, stderr.String())
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read second generated inventory: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("separate generator runs produced different inventory bytes")
	}

	stderr.Reset()
	if exitCode := run([]string{"--root", root, "--check"}, &stderr); exitCode != 0 {
		t.Fatalf("check exit code = %d, stderr = %s", exitCode, stderr.String())
	}

	if err := os.WriteFile(path, []byte("drift\n"), 0o644); err != nil {
		t.Fatalf("write drift fixture: %v", err)
	}
	stderr.Reset()
	if exitCode := run([]string{"--root", root, "--check"}, &stderr); exitCode != 1 {
		t.Fatalf("drift exit code = %d, want 1; stderr = %s", exitCode, stderr.String())
	}
	if !strings.Contains(stderr.String(), "out of date") {
		t.Fatalf("drift stderr = %q, want out of date diagnostic", stderr.String())
	}
}

func TestRunRejectsInvalidArgumentsWithUsageExitCode(t *testing.T) {
	var stderr bytes.Buffer
	if exitCode := run([]string{"--unknown"}, &stderr); exitCode != 2 {
		t.Fatalf("exit code = %d, want 2; stderr = %s", exitCode, stderr.String())
	}
}
