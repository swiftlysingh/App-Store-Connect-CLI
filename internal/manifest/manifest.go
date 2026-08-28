// Package manifest derives a deterministic inventory from ASC's materialized
// command tree. It deliberately records only facts that the tree can prove.
package manifest

import (
	"encoding/json"
	"flag"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v3/ffcli"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/cli/shared"
)

const SchemaVersion = 1

const (
	Release                                         = "4.10.0"
	UpstreamCommit                                  = "bdf3f001eb5dfc419f64d70c496c086e2a4d3fcf"
	UpstreamGoVersion                               = "1.26.6"
	LinuxAMD64SHA256                                = "c0881f21d0bd7ab53465cd08e92b091a0fd44bd1a2d9cc07a13bd5ee06a5f744"
	LinuxARM64SHA256                                = "9c908776f44febe08a8e84f9c7fa72bbdcc184ca99889c100f5cb36776949598"
	CommandManifestSHA256                           = "14a59d791599d82474448e3d48ca5275e7955b7d8e5bd3292729a6c07577ab7a"
	ClassificationUnclassified ClassificationStatus = "unclassified"
)

var (
	replacementPattern      = regexp.MustCompile("(?i)\\buse\\s+`([^`]+)`")
	deprecatedWordPattern   = regexp.MustCompile(`(?i)\bdeprecated\b`)
	experimentalWordPattern = regexp.MustCompile(`(?i)\bexperimental\b`)
)

// SourceLock identifies the reviewed, unsigned upstream release that produced
// an inventory. It is provenance metadata, not a signature claim.
type SourceLock struct {
	Release          string `json:"release"`
	UpstreamCommit   string `json:"upstream_commit"`
	UpstreamGo       string `json:"upstream_go"`
	LinuxAMD64SHA256 string `json:"linux_amd64_sha256"`
	LinuxARM64SHA256 string `json:"linux_arm64_sha256"`
	TagSigned        bool   `json:"tag_signed"`
}

// LockedSource returns the initial ASC 4.10.0 integrity lock.
func LockedSource() SourceLock {
	return SourceLock{
		Release:          Release,
		UpstreamCommit:   UpstreamCommit,
		UpstreamGo:       UpstreamGoVersion,
		LinuxAMD64SHA256: LinuxAMD64SHA256,
		LinuxARM64SHA256: LinuxARM64SHA256,
		TagSigned:        false,
	}
}

// Inventory is source-derived discovery data. Operation policy remains
// explicitly unclassified until a reviewed descriptor supplies it.
type Inventory struct {
	SchemaVersion int        `json:"schema_version"`
	Source        SourceLock `json:"source"`
	Commands      []Command  `json:"commands"`
}

// Lifecycle is the command lifecycle signaled by explicit help text.
type Lifecycle string

const (
	LifecycleStable             Lifecycle = "stable"
	LifecycleExperimental       Lifecycle = "experimental"
	LifecycleDeprecated         Lifecycle = "deprecated"
	LifecycleRemoved            Lifecycle = "removed"
	LifecycleCompatibilityAlias Lifecycle = "compatibility_alias"
)

// ClassificationStatus states whether an operation has a reviewed hosting
// classification. The command tree alone can only establish unclassified.
type ClassificationStatus string

// Policy contains later-reviewed execution fields. Every field is null in a
// source-derived inventory because ffcli does not expose those facts.
type Policy struct {
	Status               ClassificationStatus `json:"status"`
	CredentialType       *string              `json:"credential_type"`
	RequiredPermission   *string              `json:"required_permission"`
	RiskLabels           []string             `json:"risk_labels"`
	Executor             *string              `json:"executor"`
	FileArtifactBehavior *string              `json:"file_artifact_behavior"`
	DryRunSupported      *bool                `json:"dry_run_supported"`
	ConfirmationRequired *bool                `json:"confirmation_required"`
	IdempotencyBehavior  *string              `json:"idempotency_behavior"`
	TimeoutLimit         *string              `json:"timeout_limit"`
	OutputLimit          *string              `json:"output_limit"`
	RedactionPolicy      *string              `json:"redaction_policy"`
}

// Command is one materialized ffcli node. Compatibility aliases remain
// separate nodes because ffcli does not expose an alias relationship.
type Command struct {
	ID               string    `json:"id"`
	Path             []string  `json:"path"`
	CLIPath          string    `json:"cli_path"`
	Aliases          []string  `json:"aliases"`
	Executable       bool      `json:"executable"`
	ExecutableParent bool      `json:"executable_parent"`
	Lifecycle        Lifecycle `json:"lifecycle"`
	Visible          bool      `json:"visible"`
	ShortHelp        string    `json:"short_help"`
	LongHelp         string    `json:"long_help"`
	Usage            string    `json:"usage"`
	Replacement      *string   `json:"replacement"`
	Flags            []Flag    `json:"flags"`
	Policy           Policy    `json:"policy"`
}

// Flag is the metadata directly exposed by flag.Flag and its value interfaces.
// Metadata that needs command-specific validation remains null rather than
// being inferred from a spelling or help prose.
type Flag struct {
	Name         string   `json:"name"`
	Usage        string   `json:"usage"`
	Default      string   `json:"default"`
	SemanticType *string  `json:"semantic_type"`
	TakesValue   bool     `json:"takes_value"`
	Visible      bool     `json:"visible"`
	Deprecated   bool     `json:"deprecated"`
	Required     *bool    `json:"required"`
	Enum         []string `json:"enum"`
	Repeatable   *bool    `json:"repeatable"`
	Sensitive    *bool    `json:"sensitive"`
}

// Build walks root and all descendants without executing any command. It does
// not infer provider, credential, or execution behavior from names or help.
func Build(root *ffcli.Command, source SourceLock) Inventory {
	inventory := Inventory{
		SchemaVersion: SchemaVersion,
		Source:        source,
		Commands:      make([]Command, 0),
	}
	if root == nil {
		return inventory
	}

	var visit func(*ffcli.Command, []string)
	visit = func(node *ffcli.Command, path []string) {
		if node == nil {
			return
		}
		inventory.Commands = append(inventory.Commands, buildCommand(node, path))
		for _, child := range node.Subcommands {
			if child == nil {
				continue
			}
			childPath := append(append([]string(nil), path...), strings.TrimSpace(child.Name))
			visit(child, childPath)
		}
	}
	visit(root, nil)

	sort.Slice(inventory.Commands, func(i, j int) bool {
		if inventory.Commands[i].ID == "root" {
			return true
		}
		if inventory.Commands[j].ID == "root" {
			return false
		}
		return inventory.Commands[i].ID < inventory.Commands[j].ID
	})
	return inventory
}

func buildCommand(node *ffcli.Command, path []string) Command {
	lifecycle := commandLifecycle(node.ShortHelp, node.LongHelp)
	return Command{
		ID:               commandID(path),
		Path:             append([]string{}, path...),
		CLIPath:          cliPath(path),
		Aliases:          nil,
		Executable:       node.Exec != nil,
		ExecutableParent: node.Exec != nil && len(node.Subcommands) > 0,
		Lifecycle:        lifecycle,
		Visible:          commandVisible(lifecycle),
		ShortHelp:        node.ShortHelp,
		LongHelp:         node.LongHelp,
		Usage:            node.ShortUsage,
		Replacement:      replacement(node.ShortHelp, node.LongHelp),
		Flags:            buildFlags(node.FlagSet),
		Policy: Policy{
			Status: ClassificationUnclassified,
		},
	}
}

func commandID(path []string) string {
	if len(path) == 0 {
		return "root"
	}
	return strings.Join(path, ".")
}

func cliPath(path []string) string {
	if len(path) == 0 {
		return "asc"
	}
	return "asc " + strings.Join(path, " ")
}

func commandLifecycle(shortHelp, longHelp string) Lifecycle {
	shortHelp = strings.TrimSpace(shortHelp)
	switch {
	case strings.HasPrefix(shortHelp, "Compatibility alias:"), strings.HasPrefix(shortHelp, "Compatibility aliases "):
		return LifecycleCompatibilityAlias
	case strings.HasPrefix(shortHelp, "REMOVED:"):
		return LifecycleRemoved
	case deprecatedWordPattern.MatchString(shortHelp):
		return LifecycleDeprecated
	case experimentalWordPattern.MatchString(shortHelp), strings.Contains(longHelp, "[experimental]"):
		return LifecycleExperimental
	default:
		return LifecycleStable
	}
}

func commandVisible(lifecycle Lifecycle) bool {
	return lifecycle == LifecycleStable || lifecycle == LifecycleExperimental
}

func replacement(help ...string) *string {
	for _, text := range help {
		matches := replacementPattern.FindStringSubmatch(text)
		if len(matches) != 2 {
			continue
		}
		candidate := strings.TrimSpace(matches[1])
		if candidate == "" {
			continue
		}
		return &candidate
	}
	return nil
}

func buildFlags(fs *flag.FlagSet) []Flag {
	if fs == nil {
		return []Flag{}
	}
	visible := make(map[*flag.Flag]struct{})
	for _, commandFlag := range shared.VisibleHelpFlags(fs) {
		visible[commandFlag] = struct{}{}
	}
	flags := make([]Flag, 0)
	fs.VisitAll(func(commandFlag *flag.Flag) {
		_, isVisible := visible[commandFlag]
		flags = append(flags, Flag{
			Name:         commandFlag.Name,
			Usage:        commandFlag.Usage,
			Default:      commandFlag.DefValue,
			SemanticType: semanticType(commandFlag),
			TakesValue:   flagTakesValue(commandFlag),
			Visible:      isVisible,
			Deprecated:   deprecatedFlag(commandFlag.Usage),
		})
	})
	sort.Slice(flags, func(i, j int) bool {
		return flags[i].Name < flags[j].Name
	})
	return flags
}

func flagTakesValue(commandFlag *flag.Flag) bool {
	if commandFlag == nil || commandFlag.Value == nil {
		return false
	}
	boolValue, isBool := commandFlag.Value.(interface{ IsBoolFlag() bool })
	return !isBool || !boolValue.IsBoolFlag()
}

func semanticType(commandFlag *flag.Flag) *string {
	if commandFlag == nil || commandFlag.Value == nil {
		return nil
	}
	getter, ok := commandFlag.Value.(flag.Getter)
	if !ok {
		return nil
	}

	var semantic string
	switch getter.Get().(type) {
	case bool:
		semantic = "bool"
	case string:
		semantic = "string"
	case int:
		semantic = "int"
	case int8:
		semantic = "int8"
	case int16:
		semantic = "int16"
	case int32:
		semantic = "int32"
	case int64:
		semantic = "int64"
	case uint:
		semantic = "uint"
	case uint8:
		semantic = "uint8"
	case uint16:
		semantic = "uint16"
	case uint32:
		semantic = "uint32"
	case uint64:
		semantic = "uint64"
	case float32:
		semantic = "float32"
	case float64:
		semantic = "float64"
	case time.Duration:
		semantic = "duration"
	case []string:
		semantic = "string_slice"
	case []int:
		semantic = "int_slice"
	default:
		return nil
	}
	return &semantic
}

func deprecatedFlag(usage string) bool {
	normalized := strings.ToLower(strings.TrimSpace(usage))
	return strings.HasPrefix(normalized, "deprecated") ||
		strings.HasPrefix(normalized, "[deprecated") ||
		strings.HasSuffix(normalized, " (deprecated)")
}

// Marshal serializes an inventory in a stable, reviewable JSON form.
func Marshal(inventory Inventory) ([]byte, error) {
	data, err := json.MarshalIndent(inventory, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
