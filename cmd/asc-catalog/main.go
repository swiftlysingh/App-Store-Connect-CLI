// asc-catalog writes the bounded, request-safe catalog consumed by mcpserver.
// It reads only the locked inventory and hosted policy; it never executes an
// ASC command or resolves a credential.
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"time"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/hostpolicy"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/hostpolicylock"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/manifest"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/rootfs"
)

const (
	defaultManifestPath = "manifests/asc-4.10.0.commands.json"
	defaultPolicyPath   = "manifests/asc-4.10.0.hosted-policy.json"
	defaultOverlayPath  = "manifests/asc-4.10.0.hosted-policy.reviewed.json"
	defaultOutputPath   = "mcpserver/catalog.json.gz"
	defaultDigestPath   = "mcpserver/catalog_digest.go"
)

type catalogFile struct {
	SchemaVersion         int              `json:"schema_version"`
	ASCRelease            string           `json:"asc_release"`
	UpstreamCommit        string           `json:"upstream_commit"`
	ManifestSHA256        string           `json:"manifest_sha256"`
	PolicySHA256          string           `json:"policy_sha256"`
	ReviewedOverlaySHA256 string           `json:"reviewed_overlay_sha256"`
	Counts                catalogCounts    `json:"counts"`
	Commands              []catalogCommand `json:"commands"`
}

type catalogCounts struct {
	Commands         int `json:"commands"`
	Flags            int `json:"flags"`
	ReviewedCommands int `json:"reviewed_commands"`
	PendingCommands  int `json:"pending_commands"`
	ReviewedFlags    int `json:"reviewed_flags"`
	PendingFlags     int `json:"pending_flags"`
}

type catalogCommand struct {
	OperationID      string               `json:"operation_id"`
	Path             []string             `json:"path"`
	CLIPath          string               `json:"cli_path"`
	Usage            string               `json:"usage"`
	Family           string               `json:"family"`
	Executable       bool                 `json:"executable"`
	ExecutableParent bool                 `json:"executable_parent"`
	Lifecycle        string               `json:"lifecycle"`
	Visible          bool                 `json:"visible"`
	ShortSummary     string               `json:"short_summary"`
	Replacement      *string              `json:"replacement"`
	Aliases          []string             `json:"aliases"`
	AliasKind        *string              `json:"alias_kind"`
	Policy           catalogCommandPolicy `json:"policy"`
	Flags            []catalogFlag        `json:"flags"`
}

type catalogCommandPolicy struct {
	Status               string         `json:"status"`
	Category             *string        `json:"category"`
	AliasOf              *string        `json:"alias_of"`
	Aliases              []catalogAlias `json:"aliases"`
	CredentialType       *string        `json:"credential_type"`
	RequiredPermission   *string        `json:"required_permission"`
	RiskLabels           []string       `json:"risk_labels"`
	Executor             *string        `json:"executor"`
	FileArtifactBehavior *string        `json:"file_artifact_behavior"`
	DryRunSupported      *bool          `json:"dry_run_supported"`
	ConfirmationRequired *bool          `json:"confirmation_required"`
	IdempotencyBehavior  *string        `json:"idempotency_behavior"`
	TimeoutLimit         *string        `json:"timeout_limit"`
	OutputLimit          *string        `json:"output_limit"`
	RedactionPolicy      *string        `json:"redaction_policy"`
	UnavailableReason    *string        `json:"unavailable_reason"`
	Evidence             []string       `json:"evidence"`
}

type catalogFlag struct {
	Name         string            `json:"name"`
	Aliases      []string          `json:"aliases"`
	Usage        string            `json:"usage"`
	Default      string            `json:"default"`
	SemanticType *string           `json:"semantic_type"`
	TakesValue   bool              `json:"takes_value"`
	Visible      bool              `json:"visible"`
	Deprecated   bool              `json:"deprecated"`
	Behavior     *string           `json:"behavior"`
	Policy       catalogFlagPolicy `json:"policy"`
}

type catalogFlagPolicy struct {
	Status     string         `json:"status"`
	Type       *string        `json:"type"`
	TypeSource string         `json:"type_source"`
	Default    string         `json:"default"`
	Required   *bool          `json:"required"`
	Enum       []string       `json:"enum"`
	Repeatable *bool          `json:"repeatable"`
	Sensitive  *bool          `json:"sensitive"`
	Behavior   *string        `json:"behavior"`
	Aliases    []catalogAlias `json:"aliases"`
	AliasOf    *string        `json:"alias_of"`
	Evidence   []string       `json:"evidence"`
}

type catalogAlias struct {
	ID       string `json:"id"`
	TargetID string `json:"target_id"`
	Kind     string `json:"kind"`
	Evidence string `json:"evidence"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("asc-catalog", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "repository root")
	check := flags.Bool("check", false, "fail when committed catalog differs")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "error: asc-catalog accepts no positional arguments")
		return 2
	}

	trustedRoot, err := rootfs.New(*root)
	if err != nil {
		fmt.Fprintf(stderr, "error: open repository root: %v\n", err)
		return 1
	}
	defer trustedRoot.Close()
	inventoryBytes, err := trustedRoot.ReadFile(defaultManifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: read inventory: %v\n", err)
		return 1
	}
	policyBytes, err := trustedRoot.ReadFile(defaultPolicyPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: read policy: %v\n", err)
		return 1
	}
	overlayBytes, err := trustedRoot.ReadFile(defaultOverlayPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: read overlay: %v\n", err)
		return 1
	}
	generated, err := buildCatalog(inventoryBytes, policyBytes, overlayBytes)
	if err != nil {
		fmt.Fprintf(stderr, "error: build catalog: %v\n", err)
		return 1
	}
	compressed, err := compressCatalog(generated)
	if err != nil {
		fmt.Fprintf(stderr, "error: compress catalog: %v\n", err)
		return 1
	}
	digest := sha256.Sum256(compressed)
	digestSource := catalogDigestSource(digest)
	if *check {
		existing, readErr := trustedRoot.ReadFile(defaultOutputPath)
		if readErr != nil {
			fmt.Fprintf(stderr, "error: read committed catalog: %v\n", readErr)
			return 1
		}
		if !bytes.Equal(existing, compressed) {
			fmt.Fprintf(stderr, "error: %s is out of date; run go run ./cmd/asc-catalog\n", defaultOutputPath)
			return 1
		}
		existingDigest, readErr := trustedRoot.ReadFile(defaultDigestPath)
		if readErr != nil {
			fmt.Fprintf(stderr, "error: read generated catalog digest: %v\n", readErr)
			return 1
		}
		if !bytes.Equal(existingDigest, digestSource) {
			fmt.Fprintf(stderr, "error: %s is out of date; run go run ./cmd/asc-catalog\n", defaultDigestPath)
			return 1
		}
		return 0
	}
	if err := trustedRoot.MkdirAll("mcpserver", 0o755); err != nil {
		fmt.Fprintf(stderr, "error: create catalog directory: %v\n", err)
		return 1
	}
	if err := trustedRoot.WriteFile(defaultOutputPath, compressed, 0o644); err != nil {
		fmt.Fprintf(stderr, "error: write catalog: %v\n", err)
		return 1
	}
	if err := trustedRoot.WriteFile(defaultDigestPath, digestSource, 0o644); err != nil {
		fmt.Fprintf(stderr, "error: write generated catalog digest: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "catalog_sha256=%x\n", digest)
	return 0
}

func catalogDigestSource(digest [sha256.Size]byte) []byte {
	return []byte(fmt.Sprintf("// Code generated by cmd/asc-catalog; DO NOT EDIT.\npackage mcpserver\n\nconst generatedCatalogDataSHA256 = \"%x\"\n", digest))
}

func compressCatalog(data []byte) ([]byte, error) {
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	writer.ModTime = time.Unix(0, 0)
	writer.Header.OS = 255
	if _, err := writer.Write(data); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return compressed.Bytes(), nil
}

func buildCatalog(inventoryBytes, policyBytes, overlayBytes []byte) ([]byte, error) {
	var inventory manifest.Inventory
	if err := decodeStrict(inventoryBytes, &inventory, "inventory"); err != nil {
		return nil, err
	}
	if err := manifest.ValidateSourceAliases(inventory); err != nil {
		return nil, fmt.Errorf("validate inventory aliases: %w", err)
	}
	var policy hostpolicy.Document
	err := decodeStrict(policyBytes, &policy, "host policy")
	if err != nil {
		return nil, err
	}
	if err := hostpolicy.ValidateAgainstInventory(policy, inventory, inventoryBytes, false); err != nil {
		return nil, fmt.Errorf("validate policy: %w", err)
	}
	overlay, err := hostpolicy.DecodeReviewOverlay(overlayBytes)
	if err != nil {
		return nil, err
	}
	if err := hostpolicy.ValidateReviewOverlay(overlay, inventory, inventoryBytes); err != nil {
		return nil, fmt.Errorf("validate overlay: %w", err)
	}

	policyByID := make(map[string]hostpolicy.CommandPolicy, len(policy.Commands))
	for _, value := range policy.Commands {
		policyByID[value.ID] = value
	}
	flagsByKey := make(map[string]hostpolicy.FlagPolicy, len(policy.Flags))
	for _, value := range policy.Flags {
		flagsByKey[value.CommandID+"\x00"+value.Name] = value
	}
	commands := make([]catalogCommand, 0, len(inventory.Commands))
	counts := catalogCounts{Commands: len(inventory.Commands)}
	for _, source := range inventory.Commands {
		review, ok := policyByID[source.ID]
		if !ok {
			return nil, fmt.Errorf("policy is missing command %q", source.ID)
		}
		if review.Status == hostpolicy.StatusReviewed {
			counts.ReviewedCommands++
		} else {
			counts.PendingCommands++
		}
		command := catalogCommand{
			OperationID:      source.ID,
			Path:             append([]string{}, source.Path...),
			CLIPath:          source.CLIPath,
			Usage:            source.Usage,
			Family:           review.Family,
			Executable:       source.Executable,
			ExecutableParent: source.ExecutableParent,
			Lifecycle:        string(source.Lifecycle),
			Visible:          source.Visible,
			ShortSummary:     source.ShortHelp,
			Replacement:      source.Replacement,
			Aliases:          append([]string{}, source.Aliases...),
			Policy:           commandPolicy(review),
			Flags:            make([]catalogFlag, 0, len(source.Flags)),
		}
		if source.AliasKind != nil {
			kind := string(*source.AliasKind)
			command.AliasKind = &kind
		}
		for _, sourceFlag := range source.Flags {
			flagPolicy, ok := flagsByKey[source.ID+"\x00"+sourceFlag.Name]
			if !ok {
				return nil, fmt.Errorf("policy is missing flag %q/%q", source.ID, sourceFlag.Name)
			}
			if flagPolicy.Status == hostpolicy.StatusReviewed {
				counts.ReviewedFlags++
			} else {
				counts.PendingFlags++
			}
			command.Flags = append(command.Flags, catalogFlag{
				Name:         sourceFlag.Name,
				Aliases:      append([]string{}, sourceFlag.Aliases...),
				Usage:        sourceFlag.Usage,
				Default:      sourceFlag.Default,
				SemanticType: sourceFlag.SemanticType,
				TakesValue:   sourceFlag.TakesValue,
				Visible:      sourceFlag.Visible,
				Deprecated:   sourceFlag.Deprecated,
				Behavior:     cloneString(sourceFlag.Behavior),
				Policy:       flagPolicyData(flagPolicy),
			})
		}
		commands = append(commands, command)
	}
	sort.Slice(commands, func(i, j int) bool { return commands[i].OperationID < commands[j].OperationID })
	for index := range commands {
		sort.Slice(commands[index].Flags, func(i, j int) bool { return commands[index].Flags[i].Name < commands[index].Flags[j].Name })
	}
	counts.Flags = counts.ReviewedFlags + counts.PendingFlags
	if counts.Commands != hostpolicylock.Commands || counts.Flags != hostpolicylock.Flags || counts.ReviewedCommands != hostpolicylock.ReviewedCommands || counts.PendingCommands != hostpolicylock.PendingCommands || counts.ReviewedFlags != hostpolicylock.ReviewedFlags || counts.PendingFlags != hostpolicylock.PendingFlags {
		return nil, fmt.Errorf("policy counts do not match lock: %+v", counts)
	}
	policyDigest := hostpolicy.ManifestDigest(policyBytes)
	overlayDigest := hostpolicy.ManifestDigest(overlayBytes)
	if policyDigest != hostpolicylock.PolicySHA256 || overlayDigest != hostpolicylock.ReviewedOverlaySHA256 {
		return nil, fmt.Errorf("policy or overlay digest does not match lock")
	}
	result := catalogFile{
		SchemaVersion:         1,
		ASCRelease:            inventory.Source.Release,
		UpstreamCommit:        inventory.Source.UpstreamCommit,
		ManifestSHA256:        hostpolicy.ManifestDigest(inventoryBytes),
		PolicySHA256:          policyDigest,
		ReviewedOverlaySHA256: overlayDigest,
		Counts:                counts,
		Commands:              commands,
	}
	if result.ManifestSHA256 != manifest.CommandManifestSHA256 {
		return nil, fmt.Errorf("inventory digest does not match lock")
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode catalog: %w", err)
	}
	return append(data, '\n'), nil
}

func decodeStrict(data []byte, target any, label string) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode %s: %w", label, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("decode %s: multiple JSON values", label)
		}
		return fmt.Errorf("decode %s: trailing JSON: %w", label, err)
	}
	return nil
}

func commandPolicy(value hostpolicy.CommandPolicy) catalogCommandPolicy {
	return catalogCommandPolicy{
		Status:               string(value.Status),
		Category:             cloneString(value.Category),
		AliasOf:              cloneString(value.AliasOf),
		Aliases:              aliases(value.Aliases),
		CredentialType:       cloneString(value.CredentialType),
		RequiredPermission:   cloneString(value.RequiredPermission),
		RiskLabels:           append([]string{}, value.RiskLabels...),
		Executor:             cloneString(value.Executor),
		FileArtifactBehavior: cloneString(value.FileArtifactBehavior),
		DryRunSupported:      cloneBool(value.DryRunSupported),
		ConfirmationRequired: cloneBool(value.ConfirmationRequired),
		IdempotencyBehavior:  cloneString(value.IdempotencyBehavior),
		TimeoutLimit:         cloneString(value.TimeoutLimit),
		OutputLimit:          cloneString(value.OutputLimit),
		RedactionPolicy:      cloneString(value.RedactionPolicy),
		UnavailableReason:    cloneString(value.UnavailableReason),
		Evidence:             append([]string{}, value.Evidence...),
	}
}

func flagPolicyData(value hostpolicy.FlagPolicy) catalogFlagPolicy {
	return catalogFlagPolicy{
		Status:     string(value.Status),
		Type:       cloneString(value.Type),
		TypeSource: value.TypeSource,
		Default:    value.Default,
		Required:   cloneBool(value.Required),
		Enum:       append([]string{}, value.Enum...),
		Repeatable: cloneBool(value.Repeatable),
		Sensitive:  cloneBool(value.Sensitive),
		Behavior:   cloneString(value.Behavior),
		Aliases:    aliases(value.Aliases),
		AliasOf:    cloneString(value.AliasOf),
		Evidence:   append([]string{}, value.Evidence...),
	}
}

func aliases(values []hostpolicy.Alias) []catalogAlias {
	result := make([]catalogAlias, len(values))
	for index, value := range values {
		result[index] = catalogAlias{ID: value.ID, TargetID: value.TargetID, Kind: value.Kind, Evidence: value.Evidence}
	}
	return result
}

func cloneString[T ~string](value *T) *string {
	if value == nil {
		return nil
	}
	copyValue := string(*value)
	return &copyValue
}

func cloneBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}
