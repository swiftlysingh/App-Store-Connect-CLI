package mcpserver

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	_ "embed"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The catalog is generated from the locked command inventory and hosted policy
// by cmd/asc-catalog. It is loaded once when New constructs a server, never at
// request time, and is not an execution registry.
//
//go:generate go run ../cmd/asc-catalog --root ..
//go:embed catalog.json.gz
var embeddedCatalogJSON []byte

const (
	catalogSchemaVersion = 1
	catalogDataSHA256    = generatedCatalogDataSHA256

	catalogSearchOperation = "catalog.search"
	commandSpecOperation   = "catalog.command_spec"
	capabilitiesOperation  = "catalog.capabilities"

	maxCatalogQueryLength  = 128
	maxCatalogFilterLength = 64
	maxCatalogPageItems    = 100
	defaultCatalogPageSize = 25
	maxCatalogOutputBytes  = 256 << 10
	maxCatalogSourceText   = 4096
	maxCatalogPolicyText   = 1024
	maxCatalogEvidenceText = 1024
	maxCatalogListItems    = 128
)

// CatalogSearchInput searches only the fixed operation ID, CLI path, family,
// lifecycle, and short summary fields in the locked catalog. Query matching is
// literal and case-insensitive; regular expressions are not accepted.
type CatalogSearchInput struct {
	Query     string `json:"query,omitempty"`
	Field     string `json:"field,omitempty"`
	Family    string `json:"family,omitempty"`
	Lifecycle string `json:"lifecycle,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
}

// CatalogSearchItem is the intentionally small search result shape.
type CatalogSearchItem struct {
	OperationID  string `json:"operation_id"`
	CLIPath      string `json:"cli_path"`
	Family       string `json:"family"`
	Lifecycle    string `json:"lifecycle"`
	ShortSummary string `json:"short_summary"`
}

// CatalogSearchOutput is a bounded page of deterministic catalog results.
type CatalogSearchOutput struct {
	Results []CatalogSearchItem `json:"results"`
	Cursor  string              `json:"cursor,omitempty"`
}

// CommandSpecInput requests one exact operation ID. It accepts command groups,
// aliases, and executable operations because the catalog describes the entire
// locked command surface, not only currently executable operations.
type CommandSpecInput struct {
	OperationID string `json:"operation_id"`
}

// CatalogAlias is an exact source- or policy-proven alias relation.
type CatalogAlias struct {
	ID       string `json:"id"`
	TargetID string `json:"target_id"`
	Kind     string `json:"kind"`
	Evidence string `json:"evidence"`
}

// CatalogCommandPolicy exposes the reviewed status and all hosted policy
// fields without exposing provider or credential material.
type CatalogCommandPolicy struct {
	Status               string         `json:"status"`
	Category             *string        `json:"category"`
	AliasOf              *string        `json:"alias_of"`
	Aliases              []CatalogAlias `json:"aliases"`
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

// CatalogCommandSource contains exact command facts derived from the source
// manifest. It deliberately omits long help from this compact MCP response;
// the operation ID and CLI path identify the locked source node.
type CatalogCommandSource struct {
	OperationID      string   `json:"operation_id"`
	Path             []string `json:"path"`
	CLIPath          string   `json:"cli_path"`
	Usage            string   `json:"usage"`
	Family           string   `json:"family"`
	Executable       bool     `json:"executable"`
	ExecutableParent bool     `json:"executable_parent"`
	Lifecycle        string   `json:"lifecycle"`
	Visible          bool     `json:"visible"`
	ShortSummary     string   `json:"short_summary"`
	Replacement      *string  `json:"replacement"`
	Aliases          []string `json:"aliases"`
	AliasKind        *string  `json:"alias_kind"`
}

// CatalogFlagSource contains the exact flag facts that are safe to expose.
type CatalogFlagSource struct {
	Name         string   `json:"name"`
	Aliases      []string `json:"aliases"`
	Usage        string   `json:"usage"`
	Default      string   `json:"default"`
	SemanticType *string  `json:"semantic_type"`
	TakesValue   bool     `json:"takes_value"`
	Visible      bool     `json:"visible"`
	Deprecated   bool     `json:"deprecated"`
	Behavior     *string  `json:"behavior"`
}

// CatalogFlagPolicy exposes exact review fields for one command flag.
type CatalogFlagPolicy struct {
	Status     string         `json:"status"`
	Type       *string        `json:"type"`
	TypeSource string         `json:"type_source"`
	Default    string         `json:"default"`
	Required   *bool          `json:"required"`
	Enum       []string       `json:"enum"`
	Repeatable *bool          `json:"repeatable"`
	Sensitive  *bool          `json:"sensitive"`
	Behavior   *string        `json:"behavior"`
	Aliases    []CatalogAlias `json:"aliases"`
	AliasOf    *string        `json:"alias_of"`
	Evidence   []string       `json:"evidence"`
}

// CatalogFlagSpec joins source facts and hosted policy for one exact flag.
type CatalogFlagSpec struct {
	Source       CatalogFlagSource `json:"source"`
	HostedPolicy CatalogFlagPolicy `json:"hosted_policy"`
}

// CommandSpecOutput is the exact, read-only description of one catalog node.
type CommandSpecOutput struct {
	Source       CatalogCommandSource `json:"source"`
	HostedPolicy CatalogCommandPolicy `json:"hosted_policy"`
	Flags        []CatalogFlagSpec    `json:"flags"`
}

// CapabilitiesInput is intentionally empty. Capabilities are derived from the
// build lock and do not accept a command, URL, path, or provider argument.
type CapabilitiesInput struct{}

// CatalogCounts reports the complete inventory and its visible policy state.
type CatalogCounts struct {
	Commands         int `json:"commands"`
	Flags            int `json:"flags"`
	ReviewedCommands int `json:"reviewed_commands"`
	PendingCommands  int `json:"pending_commands"`
	ReviewedFlags    int `json:"reviewed_flags"`
	PendingFlags     int `json:"pending_flags"`
}

// CatalogUnavailable reports exact operations explicitly unavailable in the
// hosted policy. The IDs are static catalog data, not user-controlled paths.
type CatalogUnavailable struct {
	Commands        int      `json:"commands"`
	OperationIDs    []string `json:"operation_ids"`
	ReasonsProvided bool     `json:"reasons_provided"`
}

// CatalogCapabilities describes this server's locked surface and known gaps.
type CatalogCapabilities struct {
	ASCRelease            string             `json:"asc_release"`
	UpstreamCommit        string             `json:"upstream_commit"`
	ManifestSHA256        string             `json:"manifest_sha256"`
	PolicySHA256          string             `json:"policy_sha256"`
	ReviewedOverlaySHA256 string             `json:"reviewed_overlay_sha256"`
	TagSigned             bool               `json:"tag_signed"`
	Counts                CatalogCounts      `json:"counts"`
	CanonicalProtocol     string             `json:"canonical_protocol"`
	SupportedProtocols    []string           `json:"supported_protocols"`
	NamedTools            []string           `json:"named_tools"`
	Unavailable           CatalogUnavailable `json:"unavailable"`
}

// CapabilitiesOutput wraps capability metadata so the structured result has a
// stable top-level name, like the existing app tools.
type CapabilitiesOutput struct {
	Capabilities CatalogCapabilities `json:"capabilities"`
}

type catalogEnvelope struct {
	SchemaVersion         int                    `json:"schema_version"`
	ASCRelease            string                 `json:"asc_release"`
	UpstreamCommit        string                 `json:"upstream_commit"`
	ManifestSHA256        string                 `json:"manifest_sha256"`
	PolicySHA256          string                 `json:"policy_sha256"`
	ReviewedOverlaySHA256 string                 `json:"reviewed_overlay_sha256"`
	Counts                CatalogCounts          `json:"counts"`
	Commands              []catalogCommandRecord `json:"commands"`
}

type catalogCommandRecord struct {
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
	Policy           CatalogCommandPolicy `json:"policy"`
	Flags            []catalogFlagRecord  `json:"flags"`
}

type catalogFlagRecord struct {
	Name         string            `json:"name"`
	Aliases      []string          `json:"aliases"`
	Usage        string            `json:"usage"`
	Default      string            `json:"default"`
	SemanticType *string           `json:"semantic_type"`
	TakesValue   bool              `json:"takes_value"`
	Visible      bool              `json:"visible"`
	Deprecated   bool              `json:"deprecated"`
	Behavior     *string           `json:"behavior"`
	Policy       CatalogFlagPolicy `json:"policy"`
}

type catalogIndex struct {
	envelope catalogEnvelope
	byID     map[string]int
}

func loadCatalog(data []byte) (*catalogIndex, error) {
	if len(data) == 0 || len(data) > 8<<20 {
		return nil, fmt.Errorf("catalog data has invalid size")
	}
	if catalogDataSHA256 == "" {
		return nil, fmt.Errorf("catalog data digest is not locked")
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != catalogDataSHA256 {
		return nil, fmt.Errorf("catalog data digest does not match lock")
	}
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("open catalog data: %w", err)
	}
	decompressed, err := io.ReadAll(io.LimitReader(reader, (16<<20)+1))
	closeErr := reader.Close()
	if err != nil {
		return nil, fmt.Errorf("read catalog data: %w", err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close catalog data: %w", closeErr)
	}
	if len(decompressed) > 16<<20 {
		return nil, fmt.Errorf("catalog data is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(decompressed))
	decoder.DisallowUnknownFields()
	var envelope catalogEnvelope
	if err := decoder.Decode(&envelope); err != nil {
		return nil, fmt.Errorf("decode catalog data: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("decode catalog data: multiple JSON values")
		}
		return nil, fmt.Errorf("decode catalog data: trailing JSON: %w", err)
	}
	lock := LockedCatalog()
	if envelope.SchemaVersion != catalogSchemaVersion || envelope.ASCRelease != lock.ASCRelease || envelope.UpstreamCommit != lock.UpstreamCommit || envelope.ManifestSHA256 != lock.ManifestSHA256 || envelope.PolicySHA256 != lock.Policy.SHA256 || envelope.ReviewedOverlaySHA256 != lock.Policy.ReviewedOverlaySHA256 {
		return nil, fmt.Errorf("catalog source or policy lock drifted")
	}
	if envelope.Counts.Commands != lock.Policy.Commands || envelope.Counts.Flags != lock.Policy.Flags || envelope.Counts.ReviewedCommands != lock.Policy.ReviewedCommands || envelope.Counts.PendingCommands != lock.Policy.PendingCommands || envelope.Counts.ReviewedFlags != lock.Policy.ReviewedFlags || envelope.Counts.PendingFlags != lock.Policy.PendingFlags {
		return nil, fmt.Errorf("catalog counts drifted from lock")
	}
	if len(envelope.Commands) != envelope.Counts.Commands {
		return nil, fmt.Errorf("catalog command count is inconsistent")
	}
	byID := make(map[string]int, len(envelope.Commands))
	flags := 0
	lastID := ""
	for index := range envelope.Commands {
		command := &envelope.Commands[index]
		if command.OperationID == "" || command.OperationID <= lastID || !validCatalogIdentifier(command.OperationID) {
			return nil, fmt.Errorf("catalog command order or identifier is invalid")
		}
		lastID = command.OperationID
		if _, exists := byID[command.OperationID]; exists {
			return nil, fmt.Errorf("catalog command %q is duplicated", command.OperationID)
		}
		byID[command.OperationID] = index
		if err := validateCatalogCommand(command); err != nil {
			return nil, err
		}
		lastFlag := ""
		for _, commandFlag := range command.Flags {
			if commandFlag.Name == "" || commandFlag.Name <= lastFlag || !validCatalogFlag(commandFlag) {
				return nil, fmt.Errorf("catalog flag order or source data is invalid for %q", command.OperationID)
			}
			lastFlag = commandFlag.Name
			flags++
		}
	}
	if flags != envelope.Counts.Flags {
		return nil, fmt.Errorf("catalog flag count is inconsistent")
	}
	return &catalogIndex{envelope: envelope, byID: byID}, nil
}

func validateCatalogCommand(command *catalogCommandRecord) error {
	if !validCatalogText(command.CLIPath, 512) || (command.CLIPath != "asc" && !strings.HasPrefix(command.CLIPath, "asc ")) {
		return fmt.Errorf("catalog command %q contains invalid cli path", command.OperationID)
	}
	if !validCatalogText(command.Usage, maxCatalogSourceText) || !validCatalogText(command.ShortSummary, maxCatalogSourceText) {
		return fmt.Errorf("catalog command %q contains invalid source text", command.OperationID)
	}
	if command.Family == "" || !validCatalogFilter(command.Family) || !validCatalogLifecycle(command.Lifecycle) {
		return fmt.Errorf("catalog command %q has invalid family or lifecycle", command.OperationID)
	}
	if len(command.Path) > 32 {
		return fmt.Errorf("catalog command %q has too many path segments", command.OperationID)
	}
	for _, segment := range command.Path {
		if !validCatalogFlagName(segment) {
			return fmt.Errorf("catalog command %q has an invalid path segment", command.OperationID)
		}
	}
	if !validCatalogStrings(command.Aliases, maxCatalogListItems, 128, validCatalogIdentifier) || !validCatalogOptionalText(command.Replacement, maxCatalogSourceText) {
		return fmt.Errorf("catalog command %q has invalid aliases or replacement", command.OperationID)
	}
	if command.AliasKind != nil && !slices.Contains([]string{"operation", "subtree"}, *command.AliasKind) {
		return fmt.Errorf("catalog command %q has invalid alias kind", command.OperationID)
	}
	if err := validateCatalogCommandPolicy(command.Policy); err != nil {
		return fmt.Errorf("catalog command %q policy: %w", command.OperationID, err)
	}
	if command.Policy.Status == "reviewed" && command.Policy.Category != nil && *command.Policy.Category == "unavailable_raw" && (command.Policy.UnavailableReason == nil || strings.TrimSpace(*command.Policy.UnavailableReason) == "") {
		return fmt.Errorf("catalog unavailable command %q has no reason", command.OperationID)
	}
	return nil
}

func validCatalogFlag(commandFlag catalogFlagRecord) bool {
	if !validCatalogFlagName(commandFlag.Name) || !validCatalogStrings(commandFlag.Aliases, maxCatalogListItems, 128, validCatalogFlagName) || !validCatalogText(commandFlag.Usage, maxCatalogSourceText) || !validCatalogText(commandFlag.Default, maxCatalogSourceText) || !validCatalogOptionalText(commandFlag.SemanticType, maxCatalogPolicyText) || !validCatalogOptionalBehavior(commandFlag.Behavior) {
		return false
	}
	return validateCatalogFlagPolicy(commandFlag.Policy) == nil
}

func validateCatalogCommandPolicy(policy CatalogCommandPolicy) error {
	if !slices.Contains([]string{"reviewed", "needs_review", "unclassified"}, policy.Status) {
		return fmt.Errorf("invalid status")
	}
	if policy.Category != nil && !slices.Contains([]string{"group_only", "render_api", "render_job", "local_only", "unavailable_raw", "host_owned_web"}, *policy.Category) {
		return fmt.Errorf("invalid category")
	}
	if !validCatalogOptionalIdentifier(policy.AliasOf) || !validCatalogAliases(policy.Aliases) || !validCatalogOptionalText(policy.CredentialType, maxCatalogPolicyText) || !validCatalogOptionalText(policy.RequiredPermission, maxCatalogPolicyText) || !validCatalogStrings(policy.RiskLabels, maxCatalogListItems, maxCatalogPolicyText, func(value string) bool { return validCatalogText(value, maxCatalogPolicyText) }) || !validCatalogOptionalText(policy.Executor, maxCatalogPolicyText) || !validCatalogOptionalText(policy.FileArtifactBehavior, maxCatalogPolicyText) || !validCatalogOptionalText(policy.IdempotencyBehavior, maxCatalogPolicyText) || !validCatalogOptionalText(policy.TimeoutLimit, maxCatalogPolicyText) || !validCatalogOptionalText(policy.OutputLimit, maxCatalogPolicyText) || !validCatalogOptionalText(policy.RedactionPolicy, maxCatalogPolicyText) || !validCatalogOptionalText(policy.UnavailableReason, maxCatalogSourceText) || !validCatalogStrings(policy.Evidence, maxCatalogListItems, maxCatalogEvidenceText, func(value string) bool { return validCatalogText(value, maxCatalogEvidenceText) }) {
		return fmt.Errorf("invalid policy text")
	}
	return nil
}

func validateCatalogFlagPolicy(policy CatalogFlagPolicy) error {
	if !slices.Contains([]string{"reviewed", "needs_review", "unclassified"}, policy.Status) || !validCatalogOptionalText(policy.Type, maxCatalogPolicyText) || !validCatalogText(policy.TypeSource, maxCatalogPolicyText) || !validCatalogText(policy.Default, maxCatalogSourceText) || !validCatalogStrings(policy.Enum, maxCatalogListItems, maxCatalogSourceText, func(value string) bool { return validCatalogText(value, maxCatalogSourceText) }) || !validCatalogOptionalBehavior(policy.Behavior) || !validCatalogAliases(policy.Aliases) || !validCatalogOptionalIdentifier(policy.AliasOf) || !validCatalogStrings(policy.Evidence, maxCatalogListItems, maxCatalogEvidenceText, func(value string) bool { return validCatalogText(value, maxCatalogEvidenceText) }) {
		return fmt.Errorf("invalid flag policy text")
	}
	return nil
}

func validCatalogAliases(values []CatalogAlias) bool {
	if len(values) > maxCatalogListItems {
		return false
	}
	for _, value := range values {
		if !validCatalogIdentifier(value.ID) || !validCatalogIdentifier(value.TargetID) || !validCatalogText(value.Kind, maxCatalogPolicyText) || !validCatalogText(value.Evidence, maxCatalogEvidenceText) {
			return false
		}
	}
	return true
}

func validCatalogStrings(values []string, maxItems, maxLength int, valid func(string) bool) bool {
	if len(values) > maxItems {
		return false
	}
	for _, value := range values {
		if len(value) > maxLength || !valid(value) {
			return false
		}
	}
	return true
}

func validCatalogOptionalIdentifier(value *string) bool {
	return value == nil || validCatalogIdentifier(*value)
}

func validCatalogOptionalText(value *string, maxLength int) bool {
	return value == nil || validCatalogText(*value, maxLength)
}

func validCatalogOptionalBehavior(value *string) bool {
	if value == nil {
		return true
	}
	return slices.Contains([]string{"provider_input", "server_owned", "output", "pagination", "credential", "artifact", "workspace", "raw_unavailable", "compatibility_only"}, *value)
}

func validCatalogText(value string, maxLength int) bool {
	if len(value) > maxLength || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

func validCatalogLifecycle(value string) bool {
	return slices.Contains([]string{"stable", "experimental", "deprecated", "removed", "compatibility_alias"}, value)
}

func validCatalogIdentifier(value string) bool {
	if len(value) == 0 || len(value) > 128 || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') && (character < 'A' || character > 'Z') && (character < '0' || character > '9') && character != '_' && character != '-' && character != '.' {
			return false
		}
	}
	return true
}

func validCatalogFlagName(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') && (character < 'A' || character > 'Z') && (character < '0' || character > '9') && character != '_' && character != '-' {
			return false
		}
	}
	return true
}

func newCatalogSchemas() (*jsonschema.Schema, *jsonschema.Schema, *jsonschema.Schema, error) {
	search, err := jsonschema.For[CatalogSearchInput](nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("catalog search schema: %w", err)
	}
	search.Properties["query"].MaxLength = jsonschema.Ptr(maxCatalogQueryLength)
	search.Properties["field"].Enum = []any{"operation_id", "cli_path", "family", "lifecycle", "short_summary"}
	search.Properties["field"].MaxLength = jsonschema.Ptr(maxCatalogFilterLength)
	search.Properties["family"].MaxLength = jsonschema.Ptr(maxCatalogFilterLength)
	search.Properties["lifecycle"].Enum = []any{"stable", "experimental", "deprecated", "removed", "compatibility_alias"}
	search.Properties["cursor"].MinLength = jsonschema.Ptr(1)
	search.Properties["cursor"].MaxLength = jsonschema.Ptr(maxCursorSize)
	search.Properties["limit"].Minimum = jsonschema.Ptr(1.0)
	search.Properties["limit"].Maximum = jsonschema.Ptr(float64(maxCatalogPageItems))

	spec, err := jsonschema.For[CommandSpecInput](nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("command spec schema: %w", err)
	}
	spec.Properties["operation_id"].MinLength = jsonschema.Ptr(1)
	spec.Properties["operation_id"].MaxLength = jsonschema.Ptr(128)

	capabilities, err := jsonschema.For[CapabilitiesInput](nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("capabilities schema: %w", err)
	}
	return search, spec, capabilities, nil
}

func (s *server) searchCatalog(ctx context.Context, _ *mcp.CallToolRequest, input CatalogSearchInput) (*mcp.CallToolResult, CatalogSearchOutput, error) {
	var output CatalogSearchOutput
	var principal Principal
	err := s.executeCredentialless(ctx, catalogSearchDescriptor, func(authenticated Principal) *safeError {
		principal = authenticated
		if err := validateCatalogSearchInput(input); err != nil {
			return newSafeError(codeInvalidInput)
		}
		start := 0
		if input.Cursor != "" {
			value, err := s.cursors.open(principal, catalogSearchOperation, input.Cursor)
			if err != nil {
				return newSafeError(codeInvalidInput)
			}
			parsed, err := parseCatalogCursor(value, input)
			if err != nil {
				return newSafeError(codeInvalidInput)
			}
			start = parsed
		}
		if start > len(s.catalog.envelope.Commands) {
			return newSafeError(codeInvalidInput)
		}
		limit := catalogPageSize(input)
		items := make([]CatalogSearchItem, 0, limit)
		nextOffset := start
		for nextOffset < len(s.catalog.envelope.Commands) && len(items) < limit {
			command := s.catalog.envelope.Commands[nextOffset]
			nextOffset++
			if !catalogMatches(command, input) {
				continue
			}
			items = append(items, CatalogSearchItem{OperationID: command.OperationID, CLIPath: command.CLIPath, Family: command.Family, Lifecycle: command.Lifecycle, ShortSummary: command.ShortSummary})
		}
		output.Results = items
		if nextOffset < len(s.catalog.envelope.Commands) && catalogHasMatch(s.catalog.envelope.Commands, nextOffset, input) {
			cursor, err := s.cursors.seal(principal, catalogSearchOperation, catalogCursorValue(nextOffset, input))
			if err != nil {
				return newSafeError(codeProviderFailed)
			}
			output.Cursor = cursor
		}
		if encoded, err := json.Marshal(output); err != nil || len(encoded) > maxCatalogOutputBytes {
			return newSafeError(codeProviderFailed)
		}
		return nil
	}, func(context.Context) *safeError { return nil })
	if err != nil {
		return nil, CatalogSearchOutput{}, err
	}
	return &mcp.CallToolResult{}, output, nil
}

func (s *server) commandSpec(ctx context.Context, _ *mcp.CallToolRequest, input CommandSpecInput) (*mcp.CallToolResult, CommandSpecOutput, error) {
	var output CommandSpecOutput
	err := s.executeCredentialless(ctx, commandSpecDescriptor, func(Principal) *safeError {
		if _, err := validateCatalogOperationID(input.OperationID); err != nil {
			return newSafeError(codeInvalidInput)
		}
		index, ok := s.catalog.byID[input.OperationID]
		if !ok {
			return newSafeError(codeInvalidInput)
		}
		command := s.catalog.envelope.Commands[index]
		output = CommandSpecOutput{
			Source: CatalogCommandSource{
				OperationID: command.OperationID, Path: append([]string{}, command.Path...), CLIPath: command.CLIPath, Usage: command.Usage, Family: command.Family,
				Executable: command.Executable, ExecutableParent: command.ExecutableParent,
				Lifecycle: command.Lifecycle, Visible: command.Visible, ShortSummary: command.ShortSummary,
				Replacement: cloneString(command.Replacement), Aliases: append([]string{}, command.Aliases...), AliasKind: cloneString(command.AliasKind),
			},
			HostedPolicy: command.Policy,
			Flags:        make([]CatalogFlagSpec, 0, len(command.Flags)),
		}
		for _, commandFlag := range command.Flags {
			output.Flags = append(output.Flags, CatalogFlagSpec{
				Source:       CatalogFlagSource{Name: commandFlag.Name, Aliases: append([]string{}, commandFlag.Aliases...), Usage: commandFlag.Usage, Default: commandFlag.Default, SemanticType: cloneString(commandFlag.SemanticType), TakesValue: commandFlag.TakesValue, Visible: commandFlag.Visible, Deprecated: commandFlag.Deprecated, Behavior: cloneString(commandFlag.Behavior)},
				HostedPolicy: commandFlag.Policy,
			})
		}
		encoded, err := json.Marshal(output)
		if err != nil || len(encoded) > maxCatalogOutputBytes {
			return newSafeError(codeProviderFailed)
		}
		return nil
	}, func(context.Context) *safeError { return nil })
	if err != nil {
		return nil, CommandSpecOutput{}, err
	}
	return &mcp.CallToolResult{}, output, nil
}

func (s *server) capabilities(ctx context.Context, _ *mcp.CallToolRequest, _ CapabilitiesInput) (*mcp.CallToolResult, CapabilitiesOutput, error) {
	var output CapabilitiesOutput
	err := s.executeCredentialless(ctx, capabilitiesDescriptor, func(Principal) *safeError {
		unavailable := make([]string, 0)
		reasonsProvided := true
		for _, command := range s.catalog.envelope.Commands {
			if command.Policy.Status == "reviewed" && command.Policy.Category != nil && *command.Policy.Category == "unavailable_raw" {
				unavailable = append(unavailable, command.OperationID)
				if command.Policy.UnavailableReason == nil || strings.TrimSpace(*command.Policy.UnavailableReason) == "" {
					reasonsProvided = false
				}
			}
		}
		slices.Sort(unavailable)
		lock := LockedCatalog()
		output = CapabilitiesOutput{Capabilities: CatalogCapabilities{
			ASCRelease: lock.ASCRelease, UpstreamCommit: lock.UpstreamCommit, ManifestSHA256: lock.ManifestSHA256,
			PolicySHA256: lock.Policy.SHA256, ReviewedOverlaySHA256: lock.Policy.ReviewedOverlaySHA256, TagSigned: lock.TagSigned,
			Counts:            CatalogCounts{Commands: lock.Policy.Commands, Flags: lock.Policy.Flags, ReviewedCommands: lock.Policy.ReviewedCommands, PendingCommands: lock.Policy.PendingCommands, ReviewedFlags: lock.Policy.ReviewedFlags, PendingFlags: lock.Policy.PendingFlags},
			CanonicalProtocol: "2026-07-28", SupportedProtocols: []string{"2026-07-28"},
			NamedTools:  []string{"asc_apps_list", "asc_apps_view", "asc_builds_beta_detail_view", "asc_builds_info", "asc_builds_list", "asc_builds_uploads_list", "asc_builds_uploads_view", "asc_versions_list", "asc_versions_view", "asc_localizations_list", "asc_testflight_groups_list", "asc_testflight_groups_view", "asc_testflight_prerelease_list", "asc_testflight_prerelease_view", "asc_testflight_prerelease_builds_list", "asc_catalog_search", "asc_command_spec", "asc_capabilities"},
			Unavailable: CatalogUnavailable{Commands: len(unavailable), OperationIDs: unavailable, ReasonsProvided: reasonsProvided},
		}}
		return nil
	}, func(context.Context) *safeError { return nil })
	if err != nil {
		return nil, CapabilitiesOutput{}, err
	}
	return &mcp.CallToolResult{}, output, nil
}

func validateCatalogSearchInput(input CatalogSearchInput) error {
	if len(input.Query) > maxCatalogQueryLength || len(input.Family) > maxCatalogFilterLength || len(input.Lifecycle) > maxCatalogFilterLength || len(input.Cursor) > maxCursorSize {
		return fmt.Errorf("catalog search input is too long")
	}
	if strings.ContainsAny(input.Query, "\x00\r\n") {
		return fmt.Errorf("catalog search query contains control characters")
	}
	if input.Limit < 0 || input.Limit > maxCatalogPageItems {
		return fmt.Errorf("catalog search limit is invalid")
	}
	if input.Field != "" && !slices.Contains([]string{"operation_id", "cli_path", "family", "lifecycle", "short_summary"}, input.Field) {
		return fmt.Errorf("catalog search field is invalid")
	}
	if input.Lifecycle != "" && !slices.Contains([]string{"stable", "experimental", "deprecated", "removed", "compatibility_alias"}, input.Lifecycle) {
		return fmt.Errorf("catalog search lifecycle is invalid")
	}
	if input.Family != "" && !validCatalogFilter(input.Family) {
		return fmt.Errorf("catalog search family is invalid")
	}
	return nil
}

func validCatalogFilter(value string) bool {
	if value == "" || len(value) > maxCatalogFilterLength {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') && character != '-' {
			return false
		}
	}
	return true
}

func validateCatalogOperationID(value string) (string, error) {
	if !validCatalogIdentifier(value) {
		return "", fmt.Errorf("operation ID is invalid")
	}
	return value, nil
}

func catalogMatches(command catalogCommandRecord, input CatalogSearchInput) bool {
	if input.Family != "" && command.Family != input.Family {
		return false
	}
	if input.Lifecycle != "" && command.Lifecycle != input.Lifecycle {
		return false
	}
	query := strings.ToLower(input.Query)
	if query == "" {
		return true
	}
	fields := catalogSearchFields(command, input.Field)
	for _, value := range fields {
		if strings.Contains(strings.ToLower(value), query) {
			return true
		}
	}
	return false
}

func catalogHasMatch(commands []catalogCommandRecord, start int, input CatalogSearchInput) bool {
	for index := start; index < len(commands); index++ {
		if catalogMatches(commands[index], input) {
			return true
		}
	}
	return false
}

func catalogSearchFields(command catalogCommandRecord, field string) []string {
	switch field {
	case "operation_id":
		return []string{command.OperationID}
	case "cli_path":
		return []string{command.CLIPath}
	case "family":
		return []string{command.Family}
	case "lifecycle":
		return []string{command.Lifecycle}
	case "short_summary":
		return []string{command.ShortSummary}
	default:
		return []string{command.OperationID, command.CLIPath, command.Family, command.Lifecycle, command.ShortSummary}
	}
}

func catalogCursorValue(offset int, input CatalogSearchInput) string {
	digest := sha256.Sum256([]byte(input.Field + "\x00" + input.Query + "\x00" + input.Family + "\x00" + input.Lifecycle + "\x00" + strconv.Itoa(catalogPageSize(input)) + "\x00" + catalogDataSHA256))
	return "catalog:v1:" + hex.EncodeToString(digest[:]) + ":" + strconv.Itoa(offset)
}

func catalogPageSize(input CatalogSearchInput) int {
	if input.Limit == 0 {
		return defaultCatalogPageSize
	}
	return input.Limit
}

func parseCatalogCursor(value string, input CatalogSearchInput) (int, error) {
	prefix := "catalog:v1:"
	if !strings.HasPrefix(value, prefix) {
		return 0, fmt.Errorf("catalog cursor is invalid")
	}
	parts := strings.Split(value[len(prefix):], ":")
	if len(parts) != 2 || len(parts[0]) != sha256.Size*2 {
		return 0, fmt.Errorf("catalog cursor is invalid")
	}
	expected := catalogCursorValue(0, input)
	expectedParts := strings.Split(expected[len(prefix):], ":")
	if len(expectedParts) != 2 || parts[0] != expectedParts[0] {
		return 0, fmt.Errorf("catalog cursor filter does not match")
	}
	offset, err := strconv.Atoi(parts[1])
	if err != nil || offset < 0 {
		return 0, fmt.Errorf("catalog cursor offset is invalid")
	}
	return offset, nil
}

func cloneString[T ~string](value *T) *string {
	if value == nil {
		return nil
	}
	copyValue := string(*value)
	return &copyValue
}
