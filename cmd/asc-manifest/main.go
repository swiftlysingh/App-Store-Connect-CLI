// asc-manifest writes the reviewed command-tree inventory for the locked ASC
// source release. It never invokes commands or resolves credentials.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	asccommand "github.com/rudrankriyam/App-Store-Connect-CLI/cmd"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/manifest"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/rootfs"
)

const defaultOutputPath = "manifests/asc-4.10.0.commands.json"

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

func run(args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("asc-manifest", flag.ContinueOnError)
	flags.SetOutput(stderr)
	rootPath := flags.String("root", ".", "Repository root where the inventory is written")
	check := flags.Bool("check", false, "Fail when the committed inventory differs from generated output")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "error: asc-manifest accepts no positional arguments")
		flags.Usage()
		return 2
	}

	root, err := rootfs.New(*rootPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: open repository root: %v\n", err)
		return 1
	}
	defer root.Close()

	data, err := buildInventory()
	if err != nil {
		fmt.Fprintf(stderr, "error: build command inventory: %v\n", err)
		return 1
	}
	if *check {
		return checkInventory(root, data, stderr)
	}
	if err := root.MkdirAll(filepath.Dir(defaultOutputPath), 0o755); err != nil {
		fmt.Fprintf(stderr, "error: create inventory directory: %v\n", err)
		return 1
	}
	if err := root.WriteFile(defaultOutputPath, data, 0o644); err != nil {
		fmt.Fprintf(stderr, "error: write command inventory: %v\n", err)
		return 1
	}
	return 0
}

func buildInventory() ([]byte, error) {
	restoreEnvironment := useCanonicalEnvironment()
	defer restoreEnvironment()

	inventory, err := manifest.BuildChecked(asccommand.RootCommand(manifest.Release), manifest.LockedSource())
	if err != nil {
		return nil, err
	}
	if err := manifest.ValidateSourceAliases(inventory); err != nil {
		return nil, fmt.Errorf("validate command aliases: %w", err)
	}
	return manifest.Marshal(inventory)
}

// Command factories contain CLI convenience defaults derived from the process
// environment. An integrity lock must describe the source tree, not the machine
// that generated it, so materialize the tree in one explicit environment.
func useCanonicalEnvironment() func() {
	original := os.Environ()
	os.Clearenv()
	_ = os.Setenv("ASC_DEFAULT_OUTPUT", "json")
	_ = os.Setenv("CI", "1")
	_ = os.Setenv("NO_COLOR", "1")
	_ = os.Setenv("TERM", "dumb")

	return func() {
		os.Clearenv()
		for _, entry := range original {
			name, value, found := strings.Cut(entry, "=")
			if found {
				_ = os.Setenv(name, value)
			}
		}
	}
}

func checkInventory(root rootfs.Root, generated []byte, stderr io.Writer) int {
	existing, err := root.ReadFile(defaultOutputPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: read committed command inventory: %v\n", err)
		return 1
	}
	if !bytes.Equal(existing, generated) {
		fmt.Fprintf(stderr, "error: %s is out of date; run go run ./cmd/asc-manifest\n", defaultOutputPath)
		return 1
	}
	return 0
}
