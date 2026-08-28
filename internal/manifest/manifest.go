// Package manifest derives a deterministic inventory from ASC's materialized
// command tree. It deliberately records only facts that the tree can prove.
package manifest

import (
	"encoding/json"
	"flag"
	"fmt"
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
	CommandManifestSHA256                           = "1caf5a7e7ee6c2aab7fb2fb7e76a52d0825157e9f266ca02f9fee041b66029fe"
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

// Command is one materialized ffcli node. Aliases records exact canonical
// command IDs declared by the command factory. It never derives aliases from
// help text or command spelling.
type Command struct {
	ID               string     `json:"id"`
	Path             []string   `json:"path"`
	CLIPath          string     `json:"cli_path"`
	Aliases          []string   `json:"aliases"`
	AliasKind        *AliasKind `json:"alias_kind"`
	Executable       bool       `json:"executable"`
	ExecutableParent bool       `json:"executable_parent"`
	Lifecycle        Lifecycle  `json:"lifecycle"`
	Visible          bool       `json:"visible"`
	ShortHelp        string     `json:"short_help"`
	LongHelp         string     `json:"long_help"`
	Usage            string     `json:"usage"`
	Replacement      *string    `json:"replacement"`
	Flags            []Flag     `json:"flags"`
	Policy           Policy     `json:"policy"`
}

// Flag combines facts exposed by flag.Flag with compiler-owned descriptors
// registered at binding time. Metadata without either source remains null
// rather than being inferred from a spelling or help prose.
type Flag struct {
	Name         string   `json:"name"`
	Aliases      []string `json:"aliases"`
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
	Behavior     *string  `json:"behavior"`
}

// AliasKind records whether source declared a compatibility command as an
// executable operation alias or a command-subtree alias.
type AliasKind string

const (
	AliasKindOperation AliasKind = "operation"
	AliasKindSubtree   AliasKind = "subtree"
)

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
	type aliasTarget struct {
		path string
		kind AliasKind
	}
	aliasTargets := make(map[string]aliasTarget)

	var visit func(*ffcli.Command, []string)
	visit = func(node *ffcli.Command, path []string) {
		if node == nil {
			return
		}
		command := buildCommand(node, path)
		if target, kind, ok := shared.CommandAliasTarget(node); ok {
			aliasTargets[command.ID] = aliasTarget{path: target, kind: AliasKind(kind)}
		}
		inventory.Commands = append(inventory.Commands, command)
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
	idsByCLIPath := make(map[string]string, len(inventory.Commands))
	for _, command := range inventory.Commands {
		idsByCLIPath[command.CLIPath] = command.ID
	}
	for index := range inventory.Commands {
		command := &inventory.Commands[index]
		target, ok := aliasTargets[command.ID]
		if !ok {
			continue
		}
		command.AliasKind = &target.kind
		if targetID, found := idsByCLIPath[strings.TrimSpace(target.path)]; found {
			command.Aliases = []string{targetID}
		} else {
			// Preserve the explicit source declaration so validation can reject
			// a target that does not exist in this inventory.
			command.Aliases = []string{strings.TrimSpace(target.path)}
		}
		markCompatibilityOnlyFlags(command.Flags)
	}
	return inventory
}

// BuildChecked materializes the same source inventory as Build, but first
// verifies descriptor types against flag.Getter where a value exposes one.
// The manifest command uses this compiler gate before it writes a lock.
func BuildChecked(root *ffcli.Command, source SourceLock) (Inventory, error) {
	if err := ValidateHostInputDescriptors(root); err != nil {
		return Inventory{}, err
	}
	return Build(root, source), nil
}

// ValidateHostInputDescriptors checks only compiler-owned metadata registered
// against concrete flags. It never derives a descriptor from a flag name or
// usage string. Values without flag.Getter have no runtime type to compare.
func ValidateHostInputDescriptors(root *ffcli.Command) error {
	if root == nil {
		return nil
	}
	var problems []string
	var visit func(*ffcli.Command, []string)
	visit = func(node *ffcli.Command, path []string) {
		if node == nil {
			return
		}
		if node.FlagSet != nil {
			node.FlagSet.VisitAll(func(commandFlag *flag.Flag) {
				descriptor := shared.HostInputDescriptorFor(commandFlag)
				if descriptor == nil {
					return
				}
				getterType := semanticType(commandFlag)
				if getterType != nil && *getterType != descriptor.SemanticType {
					problems = append(problems, fmt.Sprintf("command %q flag --%s descriptor semantic_type %q disagrees with flag.Getter type %q", commandID(path), commandFlag.Name, descriptor.SemanticType, *getterType))
				}
			})
		}
		for _, child := range node.Subcommands {
			if child == nil {
				continue
			}
			visit(child, append(append([]string(nil), path...), strings.TrimSpace(child.Name)))
		}
	}
	visit(root, nil)
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("host input descriptor validation failed: %s", strings.Join(problems, "; "))
}

func buildCommand(node *ffcli.Command, path []string) Command {
	lifecycle := commandLifecycle(node.ShortHelp, node.LongHelp)
	return Command{
		ID:               commandID(path),
		Path:             append([]string{}, path...),
		CLIPath:          cliPath(path),
		Aliases:          []string{},
		AliasKind:        nil,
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

// ValidateSourceAliases proves that the inventory contains only exact,
// acyclic command and flag aliases whose targets are present in the same
// command inventory.
func ValidateSourceAliases(inventory Inventory) error {
	commands := make(map[string]Command, len(inventory.Commands))
	for _, command := range inventory.Commands {
		if _, exists := commands[command.ID]; exists {
			return fmt.Errorf("inventory contains duplicate command id %q", command.ID)
		}
		commands[command.ID] = command
	}

	links := make(map[string]string)
	for _, command := range inventory.Commands {
		if command.Aliases == nil {
			return fmt.Errorf("command %q has null aliases", command.ID)
		}
		if len(command.Aliases) > 1 {
			return fmt.Errorf("command %q has %d aliases; source aliases must have one exact target", command.ID, len(command.Aliases))
		}
		if len(command.Aliases) == 0 {
			if command.AliasKind != nil {
				return fmt.Errorf("command %q has alias_kind without an alias", command.ID)
			}
			continue
		}
		if command.AliasKind == nil || (*command.AliasKind != AliasKindOperation && *command.AliasKind != AliasKindSubtree) {
			return fmt.Errorf("command %q has an invalid alias_kind", command.ID)
		}
		target := command.Aliases[0]
		if target == "" {
			return fmt.Errorf("command %q has an empty alias target", command.ID)
		}
		if target == command.ID {
			return fmt.Errorf("command %q aliases itself", command.ID)
		}
		targetCommand, exists := commands[target]
		if !exists {
			return fmt.Errorf("command %q aliases unknown command %q", command.ID, target)
		}
		if *command.AliasKind == AliasKindOperation && (!command.Executable || !targetCommand.Executable) {
			return fmt.Errorf("operation alias %q and target %q must both be executable", command.ID, target)
		}
		if *command.AliasKind == AliasKindSubtree && (!hasCommandDescendant(commands, command.ID) || !hasCommandDescendant(commands, target)) {
			return fmt.Errorf("subtree alias %q and target %q must both have descendants", command.ID, target)
		}
		links[command.ID] = target
	}
	if cycle := aliasCycle(links); len(cycle) > 0 {
		return fmt.Errorf("command alias cycle: %s", strings.Join(cycle, " -> "))
	}

	for _, command := range inventory.Commands {
		flags := make(map[string]Flag, len(command.Flags))
		for _, commandFlag := range command.Flags {
			if _, exists := flags[commandFlag.Name]; exists {
				return fmt.Errorf("command %q contains duplicate flag %q", command.ID, commandFlag.Name)
			}
			flags[commandFlag.Name] = commandFlag
		}
		flagLinks := make(map[string]string)
		for _, commandFlag := range command.Flags {
			if commandFlag.Aliases == nil {
				return fmt.Errorf("command %q flag %q has null aliases", command.ID, commandFlag.Name)
			}
			if len(commandFlag.Aliases) > 1 {
				return fmt.Errorf("command %q flag %q has %d aliases; source aliases must have one exact target", command.ID, commandFlag.Name, len(commandFlag.Aliases))
			}
			if len(commandFlag.Aliases) == 0 {
				continue
			}
			target := commandFlag.Aliases[0]
			if target == "" {
				return fmt.Errorf("command %q flag %q has an empty alias target", command.ID, commandFlag.Name)
			}
			if target == commandFlag.Name {
				return fmt.Errorf("command %q flag %q aliases itself", command.ID, commandFlag.Name)
			}
			if _, exists := flags[target]; !exists {
				return fmt.Errorf("command %q flag %q aliases unknown flag %q", command.ID, commandFlag.Name, target)
			}
			flagLinks[commandFlag.Name] = target
		}
		if cycle := aliasCycle(flagLinks); len(cycle) > 0 {
			return fmt.Errorf("command %q flag alias cycle: %s", command.ID, strings.Join(cycle, " -> "))
		}
	}
	return nil
}

func hasCommandDescendant(commands map[string]Command, id string) bool {
	prefix := id + "."
	for candidate := range commands {
		if strings.HasPrefix(candidate, prefix) {
			return true
		}
	}
	return false
}

func aliasCycle(links map[string]string) []string {
	starts := make([]string, 0, len(links))
	for start := range links {
		starts = append(starts, start)
	}
	sort.Strings(starts)
	finished := make(map[string]struct{}, len(links))
	for _, start := range starts {
		if _, done := finished[start]; done {
			continue
		}
		path := make([]string, 0)
		index := make(map[string]int)
		for current := start; current != ""; current = links[current] {
			if position, found := index[current]; found {
				cycle := append([]string(nil), path[position:]...)
				return append(cycle, current)
			}
			if _, done := finished[current]; done {
				break
			}
			index[current] = len(path)
			path = append(path, current)
		}
		for _, command := range path {
			finished[command] = struct{}{}
		}
	}
	return nil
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
		aliases := []string{}
		if target, ok := shared.FlagAliasTarget(commandFlag); ok {
			aliases = []string{target}
		}
		defaultValue := commandFlag.DefValue
		if expression, ok := shared.ManifestDefaultExpressionFor(commandFlag); ok {
			defaultValue = expression
		}
		commandMetadata := Flag{
			Name:         commandFlag.Name,
			Aliases:      aliases,
			Usage:        commandFlag.Usage,
			Default:      defaultValue,
			SemanticType: semanticType(commandFlag),
			TakesValue:   flagTakesValue(commandFlag),
			Visible:      isVisible,
			Deprecated:   deprecatedFlag(commandFlag.Usage),
		}
		applyHostInputDescriptor(&commandMetadata, shared.HostInputDescriptorFor(commandFlag))
		flags = append(flags, commandMetadata)
	})
	flagsByName := make(map[string]*Flag, len(flags))
	for index := range flags {
		flagsByName[flags[index].Name] = &flags[index]
	}
	for index := range flags {
		commandFlag := &flags[index]
		if len(commandFlag.Aliases) != 1 {
			continue
		}
		canonical, ok := flagsByName[commandFlag.Aliases[0]]
		if !ok || canonical.Behavior == nil {
			continue
		}
		inheritCompatibilityDescriptor(commandFlag, canonical)
	}
	sort.Slice(flags, func(i, j int) bool {
		return flags[i].Name < flags[j].Name
	})
	return flags
}

func applyHostInputDescriptor(commandFlag *Flag, descriptor *shared.HostInputDescriptor) {
	if commandFlag == nil || descriptor == nil {
		return
	}
	semanticType := descriptor.SemanticType
	commandFlag.SemanticType = &semanticType
	commandFlag.Required = cloneOptionalBool(descriptor.Required)
	commandFlag.Enum = append([]string{}, descriptor.Enum...)
	repeatable := descriptor.Repeatable
	sensitive := descriptor.Sensitive
	behavior := string(descriptor.Behavior)
	commandFlag.Repeatable = &repeatable
	commandFlag.Sensitive = &sensitive
	commandFlag.Behavior = &behavior
}

func inheritCompatibilityDescriptor(destination, canonical *Flag) {
	if destination == nil || canonical == nil || canonical.Behavior == nil {
		return
	}
	destination.SemanticType = cloneOptionalString(canonical.SemanticType)
	destination.Required = cloneOptionalBool(canonical.Required)
	destination.Enum = append([]string{}, canonical.Enum...)
	destination.Repeatable = cloneOptionalBool(canonical.Repeatable)
	destination.Sensitive = cloneOptionalBool(canonical.Sensitive)
	behavior := string(shared.HostInputCompatibilityOnly)
	destination.Behavior = &behavior
}

func markCompatibilityOnlyFlags(flags []Flag) {
	for index := range flags {
		if flags[index].Behavior == nil {
			continue
		}
		behavior := string(shared.HostInputCompatibilityOnly)
		flags[index].Behavior = &behavior
	}
}

func cloneOptionalString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneOptionalBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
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
