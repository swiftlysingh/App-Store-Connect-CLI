package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunWritesChecksAndReportsLockedPolicy(t *testing.T) {
	root := t.TempDir()
	manifestPath := filepath.Join("..", "..", "manifests", "asc-4.10.0.commands.json")
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read fixture inventory: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "manifests"), 0o755); err != nil {
		t.Fatalf("create fixture directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, defaultManifestPath), manifestBytes, 0o644); err != nil {
		t.Fatalf("write fixture inventory: %v", err)
	}
	overlayPath := filepath.Join("..", "..", "manifests", "asc-4.10.0.hosted-policy.reviewed.json")
	overlayBytes, err := os.ReadFile(overlayPath)
	if err != nil {
		t.Fatalf("read fixture reviewed overlay: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, defaultOverlayPath), overlayBytes, 0o644); err != nil {
		t.Fatalf("write fixture reviewed overlay: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"--root", root}, &stdout, &stderr); code != 0 {
		t.Fatalf("write code = %d, stderr = %s", code, stderr.String())
	}
	policyPath := filepath.Join(root, defaultOutputPath)
	if _, err := os.Stat(policyPath); err != nil {
		t.Fatalf("generated policy missing: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--root", root, "--check", "--report"}, &stdout, &stderr); code != 0 {
		t.Fatalf("check code = %d, stdout = %s, stderr = %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "commands=1844") || !strings.Contains(stdout.String(), "reviewed_commands=55") || !strings.Contains(stdout.String(), "pending_commands=1789") || !strings.Contains(stdout.String(), "flags=8963") || !strings.Contains(stdout.String(), "reviewed_flags=2751") || !strings.Contains(stdout.String(), "pending_flags=6212") {
		t.Fatalf("coverage report = %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--root", root, "--check", "--require-complete"}, &stdout, &stderr); code != 1 {
		t.Fatalf("strict code = %d, stdout = %s, stderr = %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "pending_flags=6212") {
		t.Fatalf("strict stderr = %q", stderr.String())
	}

	if err := os.WriteFile(policyPath, []byte("drift\n"), 0o644); err != nil {
		t.Fatalf("write drift: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--root", root, "--check"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "out of date") {
		t.Fatalf("drift code = %d, stderr = %q", code, stderr.String())
	}
}

func TestRunRejectsInvalidArguments(t *testing.T) {
	var stderr bytes.Buffer
	if code := run([]string{"--unknown"}, &bytes.Buffer{}, &stderr); code != 2 {
		t.Fatalf("code = %d, want 2; stderr = %s", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"extra"}, &bytes.Buffer{}, &stderr); code != 2 {
		t.Fatalf("positional code = %d, want 2; stderr = %s", code, stderr.String())
	}
}
