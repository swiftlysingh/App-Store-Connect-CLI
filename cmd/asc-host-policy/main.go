// asc-host-policy materializes and checks the exact hosted-execution sidecar
// for the locked ASC command inventory. It never executes an ASC operation or
// resolves credentials.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/hostpolicy"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/rootfs"
)

const (
	defaultManifestPath = "manifests/asc-4.10.0.commands.json"
	defaultOverlayPath  = "manifests/asc-4.10.0.hosted-policy.reviewed.json"
	defaultOutputPath   = "manifests/asc-4.10.0.hosted-policy.json"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("asc-host-policy", flag.ContinueOnError)
	flags.SetOutput(stderr)
	rootPath := flags.String("root", ".", "Repository root containing the command inventory")
	manifestPath := flags.String("manifest", defaultManifestPath, "Command inventory path relative to root")
	overlayPath := flags.String("overlay", defaultOverlayPath, "Exact reviewed policy overlay path relative to root")
	outputPath := flags.String("output", defaultOutputPath, "Hosted policy path relative to root")
	check := flags.Bool("check", false, "Fail when committed hosted policy differs from the locked inventory and reviewed overlay")
	requireComplete := flags.Bool("require-complete", false, "Fail when any command or flag is pending review")
	report := flags.Bool("report", false, "Print policy coverage counts")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "error: asc-host-policy accepts no positional arguments")
		flags.Usage()
		return 2
	}

	root, err := rootfs.New(*rootPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: open repository root: %v\n", err)
		return 1
	}
	defer root.Close()

	inventoryBytes, err := root.ReadFile(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: read command inventory: %v\n", err)
		return 1
	}
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	overlayBytes, err := root.ReadFile(*overlayPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: read reviewed policy overlay: %v\n", err)
		return 1
	}
	document, err := hostpolicy.BuildLockedWithOverlay(inventory, inventoryBytes, overlayBytes)
	if err != nil {
		fmt.Fprintf(stderr, "error: build locked hosted policy: %v\n", err)
		return 1
	}
	generated, err := hostpolicy.Marshal(document)
	if err != nil {
		fmt.Fprintf(stderr, "error: encode hosted policy: %v\n", err)
		return 1
	}

	if *check {
		existing, readErr := root.ReadFile(*outputPath)
		if readErr != nil {
			fmt.Fprintf(stderr, "error: read committed hosted policy: %v\n", readErr)
			return 1
		}
		if !bytes.Equal(existing, generated) {
			fmt.Fprintf(stderr, "error: %s is out of date; run go run ./cmd/asc-host-policy\n", *outputPath)
			return 1
		}
	}
	if !*check {
		if err := root.MkdirAll(filepath.Dir(*outputPath), 0o755); err != nil {
			fmt.Fprintf(stderr, "error: create hosted policy directory: %v\n", err)
			return 1
		}
		if err := root.WriteFile(*outputPath, generated, 0o644); err != nil {
			fmt.Fprintf(stderr, "error: write hosted policy: %v\n", err)
			return 1
		}
	}

	if err := hostpolicy.ValidateAgainstInventory(document, inventory, inventoryBytes, false); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *requireComplete {
		if err := hostpolicy.ValidateAgainstInventory(document, inventory, inventoryBytes, true); err != nil {
			printCompletenessDiagnostic(stderr, document, err)
			return 1
		}
	}
	if *report {
		printSummary(stdout, document)
	}
	return 0
}

func printSummary(writer io.Writer, document hostpolicy.Document) {
	summary := document.Summary()
	fmt.Fprintf(writer, "commands=%d reviewed_commands=%d pending_commands=%d flags=%d reviewed_flags=%d pending_flags=%d\n", summary.Commands, summary.ReviewedCommands, summary.UnclassifiedCommands, summary.Flags, summary.ReviewedFlags, summary.UnclassifiedFlags)
	for _, category := range []hostpolicy.Category{
		hostpolicy.CategoryGroupOnly,
		hostpolicy.CategoryRenderAPI,
		hostpolicy.CategoryRenderJob,
		hostpolicy.CategoryLocalOnly,
		hostpolicy.CategoryUnavailable,
		hostpolicy.CategoryHostOwnedWeb,
	} {
		if count := summary.Categories[category]; count > 0 {
			fmt.Fprintf(writer, "%s=%d\n", category, count)
		}
	}
}

func printCompletenessDiagnostic(writer io.Writer, document hostpolicy.Document, validationErr error) {
	summary := document.Summary()
	fmt.Fprintf(writer, "error: hosted policy is incomplete: pending_commands=%d pending_flags=%d\n", summary.UnclassifiedCommands, summary.UnclassifiedFlags)
	if summary.UnclassifiedCommands == 0 && summary.UnclassifiedFlags == 0 {
		fmt.Fprintf(writer, "error: %v\n", validationErr)
	}
}
