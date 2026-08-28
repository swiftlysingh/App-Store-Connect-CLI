package hostpolicy

import (
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/manifest"
)

var validCategories = map[Category]struct{}{
	CategoryGroupOnly:    {},
	CategoryRenderAPI:    {},
	CategoryRenderJob:    {},
	CategoryLocalOnly:    {},
	CategoryUnavailable:  {},
	CategoryHostOwnedWeb: {},
}

var validStatuses = map[ClassificationStatus]struct{}{
	StatusReviewed:     {},
	StatusUnclassified: {},
	StatusNeedsReview:  {},
}

var validCredentials = map[CredentialType]struct{}{
	CredentialNone:       {},
	CredentialASCAPI:     {},
	CredentialAppleAds:   {},
	CredentialStoreKit:   {},
	CredentialWebSession: {},
	CredentialSigning:    {},
	CredentialMixed:      {},
}

var validExecutors = map[Executor]struct{}{
	ExecutorNone:      {},
	ExecutorRenderAPI: {},
	ExecutorRenderJob: {},
	ExecutorMacWorker: {},
}

var validFlagBehaviors = map[string]struct{}{
	"provider_input":     {},
	"server_owned":       {},
	"output":             {},
	"pagination":         {},
	"credential":         {},
	"artifact":           {},
	"workspace":          {},
	"raw_unavailable":    {},
	"compatibility_only": {},
}

var validPermissions = map[string]struct{}{
	"asc:mcp:read":           {},
	"asc:mcp:write":          {},
	"asc:release:write":      {},
	"asc:destructive":        {},
	"asc:credentials:manage": {},
	"asc:usage:read":         {},
	"asc:audit:read":         {},
	"asc:workers:manage":     {},
}

var primaryRiskLabels = map[string]struct{}{
	"R0": {},
	"R1": {},
	"R2": {},
	"R3": {},
	"R4": {},
}

var (
	commandIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*(\.[a-z0-9][a-z0-9-]*)*$`)
	flagNamePattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

// ValidationError aggregates all policy defects so a review gets one useful
// report instead of discovering one missing command or flag at a time.
type ValidationError struct {
	Issues []string
}

func (e *ValidationError) Error() string {
	if len(e.Issues) == 0 {
		return "hosted policy validation failed"
	}
	return fmt.Sprintf("hosted policy validation failed (%d issues): %s", len(e.Issues), strings.Join(e.Issues, "; "))
}

func (e *ValidationError) add(format string, args ...any) {
	e.Issues = append(e.Issues, fmt.Sprintf(format, args...))
}

// Validate checks structural integrity, exact source locks, and optionally
// completeness. It does not infer policy from command names.
func Validate(document Document, expected SourceLock, expectedManifestDigest string, requireComplete bool) error {
	issues := &ValidationError{}
	if document.SchemaVersion != SchemaVersion {
		issues.add("schema_version=%d, want %d", document.SchemaVersion, SchemaVersion)
	}
	if document.Source != expected {
		issues.add("source lock does not match expected ASC release")
	}
	if !validDigest(document.ManifestSHA256) {
		issues.add("manifest_sha256 must be a lowercase 32-byte hexadecimal digest")
	} else if expectedManifestDigest != "" && document.ManifestSHA256 != expectedManifestDigest {
		issues.add("manifest_sha256 drifted from committed command inventory")
	}

	commands := make(map[string]CommandPolicy, len(document.Commands))
	for index, command := range document.Commands {
		if command.ID == "" {
			issues.add("commands[%d] has empty id", index)
			continue
		}
		if _, exists := commands[command.ID]; exists {
			issues.add("duplicate command id %q", command.ID)
			continue
		}
		commands[command.ID] = command
		validateCommand(issues, command)
	}

	flags := make(map[string]FlagPolicy, len(document.Flags))
	for index, commandFlag := range document.Flags {
		key := flagKey(commandFlag.CommandID, commandFlag.Name)
		if commandFlag.CommandID == "" || commandFlag.Name == "" {
			issues.add("flags[%d] has empty command_id or name", index)
			continue
		}
		if _, exists := commands[commandFlag.CommandID]; !exists {
			issues.add("flag %q refers to unknown command %q", commandFlag.Name, commandFlag.CommandID)
		}
		if _, exists := flags[key]; exists {
			issues.add("duplicate flag key %q", key)
			continue
		}
		flags[key] = commandFlag
		validateFlag(issues, commandFlag)
	}

	validateCommandAliases(issues, document.Commands, commands)
	validateFlagAliases(issues, document.Flags, flags)

	if requireComplete {
		for _, command := range document.Commands {
			if command.Status != StatusReviewed {
				issues.add("command %q is %s", command.ID, displayStatus(command.Status))
			}
		}
		for _, commandFlag := range document.Flags {
			if commandFlag.Status != StatusReviewed {
				issues.add("flag %q is %s", flagKey(commandFlag.CommandID, commandFlag.Name), displayStatus(commandFlag.Status))
			}
		}
	}

	if len(issues.Issues) > 0 {
		return issues
	}
	return nil
}

// StrictValidate is the CI gate. It rejects a sidecar containing any pending
// command or flag, as well as release, inventory, or structural drift.
func StrictValidate(document Document, expected SourceLock, expectedManifestDigest string) error {
	return Validate(document, expected, expectedManifestDigest, true)
}

// ValidateAgainstInventory adds exact coverage and source-fact checks to
// Validate. It rejects both missing and extra command/flag keys, so a policy
// cannot accidentally cover only the convenient subset of the CLI.
func ValidateAgainstInventory(document Document, inventory manifest.Inventory, inventoryBytes []byte, requireComplete bool) error {
	expected := SourceFromManifest(inventory.Source)
	issues := &ValidationError{}
	if err := Validate(document, expected, ManifestDigest(inventoryBytes), requireComplete); err != nil {
		var validationErr *ValidationError
		if !errors.As(err, &validationErr) {
			issues.add("%v", err)
		} else {
			issues.Issues = append(issues.Issues, validationErr.Issues...)
		}
	}
	if err := manifest.ValidateSourceAliases(inventory); err != nil {
		issues.add("invalid inventory aliases: %v", err)
	}

	commands := make(map[string]manifest.Command, len(inventory.Commands))
	for _, command := range inventory.Commands {
		if _, exists := commands[command.ID]; exists {
			issues.add("inventory contains duplicate command id %q", command.ID)
			continue
		}
		commands[command.ID] = command
	}
	policies := make(map[string]CommandPolicy, len(document.Commands))
	for _, command := range document.Commands {
		policies[command.ID] = command
		if _, exists := commands[command.ID]; !exists {
			issues.add("policy contains extra command id %q", command.ID)
		}
	}
	for id, command := range commands {
		policy, exists := policies[id]
		if !exists {
			issues.add("policy is missing command id %q", id)
			continue
		}
		if policy.Family != familyOf(command.ID) {
			issues.add("policy family drifted for command %q", id)
		}
		if policy.CLIPath != command.CLIPath || policy.Executable != command.Executable || policy.ExecutableParent != command.ExecutableParent || policy.Lifecycle != string(command.Lifecycle) || !sameOptionalString(policy.Replacement, command.Replacement) {
			issues.add("policy source facts drifted for command %q", id)
		}
		expectedAliases, expectedAliasOf := sourceCommandAliases(command)
		if !sameAliases(policy.Aliases, expectedAliases) || !sameOptionalString(policy.AliasOf, expectedAliasOf) {
			issues.add("policy aliases drifted for command %q", id)
		}
	}

	flags := make(map[string]manifest.Flag, len(inventory.Commands))
	for _, command := range inventory.Commands {
		for _, commandFlag := range command.Flags {
			key := flagKey(command.ID, commandFlag.Name)
			if _, exists := flags[key]; exists {
				issues.add("inventory contains duplicate flag key %q", key)
				continue
			}
			flags[key] = commandFlag
		}
	}
	flagPolicies := make(map[string]FlagPolicy, len(document.Flags))
	for _, commandFlag := range document.Flags {
		key := flagKey(commandFlag.CommandID, commandFlag.Name)
		flagPolicies[key] = commandFlag
		if _, exists := flags[key]; !exists {
			issues.add("policy contains extra flag key %q", key)
		}
	}
	for key, commandFlag := range flags {
		policy, exists := flagPolicies[key]
		if !exists {
			issues.add("policy is missing flag key %q", key)
			continue
		}
		if policy.Default != commandFlag.Default {
			issues.add("policy default drifted for flag %q", key)
		}
		// A pending generated record mirrors the source semantic type. Once a
		// reviewer supplies a custom type, TypeSource changes and that exact
		// reviewed override is allowed to differ from a null source type.
		if policy.TypeSource == "manifest.semantic_type" && !sameOptionalString(policy.Type, commandFlag.SemanticType) {
			issues.add("policy type drifted for flag %q", key)
		}
		if !sameOptionalString(policy.Behavior, commandFlag.Behavior) {
			issues.add("policy behavior drifted for flag %q", key)
		}
		if policy.Status != StatusReviewed && (!sameOptional(policy.Required, commandFlag.Required) || !slices.Equal(policy.Enum, commandFlag.Enum) || !sameOptional(policy.Repeatable, commandFlag.Repeatable) || !sameOptional(policy.Sensitive, commandFlag.Sensitive)) {
			issues.add("policy host input metadata drifted for flag %q", key)
		}
		expectedAliases, expectedAliasOf := sourceFlagAliases(commandFlag)
		if !sameAliases(policy.Aliases, expectedAliases) || !sameOptionalString(policy.AliasOf, expectedAliasOf) {
			issues.add("policy aliases drifted for flag %q", key)
		}
	}

	if len(issues.Issues) > 0 {
		return issues
	}
	return nil
}

func sameOptionalString(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func sameAliases(left, right []Alias) bool {
	if len(left) != len(right) {
		return false
	}
	leftCopy := append([]Alias(nil), left...)
	rightCopy := append([]Alias(nil), right...)
	sortAliases(leftCopy)
	sortAliases(rightCopy)
	for index := range leftCopy {
		if leftCopy[index] != rightCopy[index] {
			return false
		}
	}
	return true
}

func validateCommand(issues *ValidationError, command CommandPolicy) {
	if !commandIDPattern.MatchString(command.ID) {
		issues.add("command %q has an invalid exact id", command.ID)
	}
	if command.Family == "" {
		issues.add("command %q has empty family", command.ID)
	}
	if strings.TrimSpace(command.CLIPath) == "" {
		issues.add("command %q has empty cli_path", command.ID)
	}
	if command.Aliases == nil {
		issues.add("command %q has null aliases; use an empty array when none are proven", command.ID)
	}
	if len(command.Evidence) == 0 {
		issues.add("command %q has no evidence", command.ID)
	}
	if _, ok := validStatuses[command.Status]; !ok {
		issues.add("command %q has invalid classification status %q", command.ID, command.Status)
	}
	if command.Category != nil {
		if _, ok := validCategories[*command.Category]; !ok {
			issues.add("command %q has invalid category %q", command.ID, *command.Category)
		}
	}
	if command.Executable && command.Category != nil && *command.Category == CategoryGroupOnly {
		issues.add("executable command %q cannot use category %q", command.ID, CategoryGroupOnly)
	}
	if command.Category != nil && *command.Category == CategoryUnavailable {
		if command.UnavailableReason == nil || strings.TrimSpace(*command.UnavailableReason) == "" {
			issues.add("unavailable command %q has no unavailable_reason", command.ID)
		}
		if command.CredentialType == nil || *command.CredentialType != CredentialNone {
			issues.add("unavailable command %q requires credential_type %q", command.ID, CredentialNone)
		}
		if command.Executor == nil || *command.Executor != ExecutorNone {
			issues.add("unavailable command %q requires executor %q", command.ID, ExecutorNone)
		}
	} else if command.UnavailableReason != nil {
		issues.add("available command %q cannot have unavailable_reason", command.ID)
	}
	if command.Status == StatusReviewed {
		if command.Category == nil {
			issues.add("command %q is reviewed without a category", command.ID)
		}
		if command.CredentialType == nil || !validCredential(command.CredentialType) {
			issues.add("command %q has invalid credential_type", command.ID)
		}
		if command.RequiredPermission == nil {
			issues.add("command %q has no required_permission", command.ID)
		} else if _, ok := validPermissions[*command.RequiredPermission]; !ok {
			issues.add("command %q has invalid required_permission %q", command.ID, *command.RequiredPermission)
		}
		primaryRiskCount := 0
		for _, label := range command.RiskLabels {
			if strings.TrimSpace(label) == "" {
				issues.add("command %q has a blank risk label", command.ID)
			}
			if _, primary := primaryRiskLabels[label]; primary {
				primaryRiskCount++
			}
		}
		if primaryRiskCount != 1 {
			issues.add("command %q must have exactly one primary risk label R0-R4", command.ID)
		}
		if command.Executor == nil || !validExecutor(command.Executor) {
			issues.add("command %q has invalid executor", command.ID)
		}
		if command.FileArtifactBehavior == nil || strings.TrimSpace(*command.FileArtifactBehavior) == "" {
			issues.add("command %q has no file_artifact_behavior", command.ID)
		}
		if command.DryRunSupported == nil {
			issues.add("command %q has no dry_run_supported", command.ID)
		}
		if command.ConfirmationRequired == nil {
			issues.add("command %q has no confirmation_required", command.ID)
		}
		if command.IdempotencyBehavior == nil || strings.TrimSpace(*command.IdempotencyBehavior) == "" {
			issues.add("command %q has no idempotency_behavior", command.ID)
		}
		if command.TimeoutLimit == nil || strings.TrimSpace(*command.TimeoutLimit) == "" {
			issues.add("command %q has no timeout_limit", command.ID)
		}
		if command.OutputLimit == nil || strings.TrimSpace(*command.OutputLimit) == "" {
			issues.add("command %q has no output_limit", command.ID)
		}
		if command.RedactionPolicy == nil || strings.TrimSpace(*command.RedactionPolicy) == "" {
			issues.add("command %q has no redaction_policy", command.ID)
		}
		validateExecutionShape(issues, command)
	}
	if !command.Executable {
		if command.Status != StatusReviewed {
			issues.add("non-executable command %q must be reviewed as group_only", command.ID)
		}
		if command.Category == nil || *command.Category != CategoryGroupOnly {
			issues.add("non-executable command %q requires category %q", command.ID, CategoryGroupOnly)
		}
		if command.CredentialType == nil || *command.CredentialType != CredentialNone {
			issues.add("non-executable command %q requires credential_type %q", command.ID, CredentialNone)
		}
		if command.Executor == nil || *command.Executor != ExecutorNone {
			issues.add("non-executable command %q requires executor %q", command.ID, ExecutorNone)
		}
	}
}

func validateExecutionShape(issues *ValidationError, command CommandPolicy) {
	if command.Category == nil || command.Executor == nil || command.CredentialType == nil {
		return
	}
	switch *command.Category {
	case CategoryGroupOnly, CategoryUnavailable:
		if *command.Executor != ExecutorNone {
			issues.add("command %q category %q requires executor %q", command.ID, *command.Category, ExecutorNone)
		}
		if *command.CredentialType != CredentialNone {
			issues.add("command %q category %q requires credential_type %q", command.ID, *command.Category, CredentialNone)
		}
	case CategoryRenderAPI:
		if *command.Executor != ExecutorRenderAPI {
			issues.add("command %q category %q requires executor %q", command.ID, *command.Category, ExecutorRenderAPI)
		}
	case CategoryRenderJob:
		if *command.Executor != ExecutorRenderJob {
			issues.add("command %q category %q requires executor %q", command.ID, *command.Category, ExecutorRenderJob)
		}
	case CategoryLocalOnly:
		if *command.Executor != ExecutorMacWorker {
			issues.add("command %q category %q requires executor %q", command.ID, *command.Category, ExecutorMacWorker)
		}
	case CategoryHostOwnedWeb:
		if *command.Executor != ExecutorMacWorker {
			issues.add("command %q category %q requires executor %q", command.ID, *command.Category, ExecutorMacWorker)
		}
		if *command.CredentialType != CredentialWebSession {
			issues.add("command %q category %q requires credential_type %q", command.ID, *command.Category, CredentialWebSession)
		}
	}
}

func validateFlag(issues *ValidationError, commandFlag FlagPolicy) {
	if !commandIDPattern.MatchString(commandFlag.CommandID) {
		issues.add("flag %q has an invalid exact command_id", flagKey(commandFlag.CommandID, commandFlag.Name))
	}
	if !flagNamePattern.MatchString(commandFlag.Name) {
		issues.add("flag %q has an invalid exact name", flagKey(commandFlag.CommandID, commandFlag.Name))
	}
	if _, ok := validStatuses[commandFlag.Status]; !ok {
		issues.add("flag %q has invalid classification status %q", flagKey(commandFlag.CommandID, commandFlag.Name), commandFlag.Status)
	}
	if commandFlag.TypeSource == "" {
		issues.add("flag %q has empty type_source", flagKey(commandFlag.CommandID, commandFlag.Name))
	}
	if commandFlag.Aliases == nil {
		issues.add("flag %q has null aliases; use an empty array when none are proven", flagKey(commandFlag.CommandID, commandFlag.Name))
	}
	if len(commandFlag.Evidence) == 0 {
		issues.add("flag %q has no evidence", flagKey(commandFlag.CommandID, commandFlag.Name))
	}
	if commandFlag.Behavior != nil {
		if _, ok := validFlagBehaviors[*commandFlag.Behavior]; !ok {
			issues.add("flag %q has invalid behavior %q", flagKey(commandFlag.CommandID, commandFlag.Name), *commandFlag.Behavior)
		}
	}
	if commandFlag.Status == StatusReviewed {
		if commandFlag.Type == nil || strings.TrimSpace(*commandFlag.Type) == "" {
			issues.add("flag %q is reviewed without type", flagKey(commandFlag.CommandID, commandFlag.Name))
		}
		if commandFlag.Required == nil {
			issues.add("flag %q is reviewed without required", flagKey(commandFlag.CommandID, commandFlag.Name))
		}
		if commandFlag.Repeatable == nil {
			issues.add("flag %q is reviewed without repeatable", flagKey(commandFlag.CommandID, commandFlag.Name))
		}
		if commandFlag.Sensitive == nil {
			issues.add("flag %q is reviewed without sensitive", flagKey(commandFlag.CommandID, commandFlag.Name))
		}
		if commandFlag.Enum == nil {
			issues.add("flag %q is reviewed with null enum", flagKey(commandFlag.CommandID, commandFlag.Name))
		}
	}
}

func validateAlias(issues *ValidationError, owner string, alias Alias) {
	if alias.ID == "" || alias.TargetID == "" {
		issues.add("%s contains an alias with an empty ID or target", owner)
	}
	if strings.ContainsAny(alias.ID, "*?[\n\r\t ") || strings.ContainsAny(alias.TargetID, "*?[\n\r\t ") {
		issues.add("%s contains a non-exact alias %q -> %q", owner, alias.ID, alias.TargetID)
	}
	if strings.TrimSpace(alias.Kind) == "" || strings.TrimSpace(alias.Evidence) == "" {
		issues.add("%s contains alias %q -> %q without kind or evidence", owner, alias.ID, alias.TargetID)
	}
}

func validateCommandAliases(issues *ValidationError, policies []CommandPolicy, commands map[string]CommandPolicy) {
	links := make(map[string]string)
	for _, policy := range policies {
		if policy.ID == "" {
			continue
		}
		if len(policy.Aliases) > 1 {
			issues.add("command %q has %d aliases; exact source aliases have one target", policy.ID, len(policy.Aliases))
		}
		seenTargets := make(map[string]struct{}, len(policy.Aliases))
		for _, alias := range policy.Aliases {
			validateAlias(issues, "command "+policy.ID, alias)
			if alias.ID != policy.ID {
				issues.add("command %q alias id %q must equal its owner", policy.ID, alias.ID)
			}
			if alias.TargetID == policy.ID {
				issues.add("command %q aliases itself", policy.ID)
			}
			if _, exists := commands[alias.TargetID]; !exists && alias.TargetID != "" {
				issues.add("command %q alias %q targets unknown command %q", policy.ID, alias.ID, alias.TargetID)
			}
			if _, exists := seenTargets[alias.TargetID]; exists {
				issues.add("command %q repeats alias target %q", policy.ID, alias.TargetID)
			}
			seenTargets[alias.TargetID] = struct{}{}
		}
		if policy.AliasOf == nil {
			if len(policy.Aliases) != 0 {
				issues.add("command %q has aliases without alias_of", policy.ID)
			}
			continue
		}
		target := strings.TrimSpace(*policy.AliasOf)
		if target == "" {
			issues.add("command %q has an empty alias_of", policy.ID)
			continue
		}
		if target == policy.ID {
			issues.add("command %q aliases itself", policy.ID)
			continue
		}
		if _, exists := commands[target]; !exists {
			issues.add("command %q alias_of targets unknown command %q", policy.ID, target)
			continue
		}
		if len(policy.Aliases) != 1 || policy.Aliases[0].TargetID != target || policy.Aliases[0].ID != policy.ID {
			issues.add("command %q alias_of does not match its exact alias record", policy.ID)
		}
		links[policy.ID] = target
	}
	if cycle := aliasCycle(links); len(cycle) > 0 {
		issues.add("command alias cycle: %s", strings.Join(cycle, " -> "))
	}
	for _, policy := range policies {
		if !isSourceOperationAlias(policy.Aliases) || policy.AliasOf == nil {
			continue
		}
		target, exists := commands[*policy.AliasOf]
		if !exists {
			continue
		}
		if policy.Status != target.Status {
			issues.add("operation alias %q classification status differs from target %q", policy.ID, target.ID)
			continue
		}
		if policy.Status == StatusReviewed && !sameCommandSecurityPolicy(policy, target) {
			issues.add("operation alias %q security policy differs from target %q", policy.ID, target.ID)
		}
	}
}

func validateFlagAliases(issues *ValidationError, policies []FlagPolicy, flags map[string]FlagPolicy) {
	links := make(map[string]string)
	for _, policy := range policies {
		key := flagKey(policy.CommandID, policy.Name)
		if policy.CommandID == "" || policy.Name == "" {
			continue
		}
		if len(policy.Aliases) > 1 {
			issues.add("flag %q has %d aliases; exact source aliases have one target", key, len(policy.Aliases))
		}
		seenTargets := make(map[string]struct{}, len(policy.Aliases))
		for _, alias := range policy.Aliases {
			validateAlias(issues, "flag "+key, alias)
			if alias.ID != policy.Name {
				issues.add("flag %q alias id %q must equal its owner", key, alias.ID)
			}
			if alias.TargetID == policy.Name {
				issues.add("flag %q aliases itself", key)
			}
			targetKey := flagKey(policy.CommandID, alias.TargetID)
			if _, exists := flags[targetKey]; !exists && alias.TargetID != "" {
				issues.add("flag %q alias %q targets unknown flag %q", key, alias.ID, alias.TargetID)
			}
			if _, exists := seenTargets[alias.TargetID]; exists {
				issues.add("flag %q repeats alias target %q", key, alias.TargetID)
			}
			seenTargets[alias.TargetID] = struct{}{}
		}
		if policy.AliasOf == nil {
			if len(policy.Aliases) != 0 {
				issues.add("flag %q has aliases without alias_of", key)
			}
			continue
		}
		target := strings.TrimSpace(*policy.AliasOf)
		if target == "" {
			issues.add("flag %q has an empty alias_of", key)
			continue
		}
		if target == policy.Name {
			issues.add("flag %q aliases itself", key)
			continue
		}
		if _, exists := flags[flagKey(policy.CommandID, target)]; !exists {
			issues.add("flag %q alias_of targets unknown flag %q", key, target)
			continue
		}
		if len(policy.Aliases) != 1 || policy.Aliases[0].TargetID != target || policy.Aliases[0].ID != policy.Name {
			issues.add("flag %q alias_of does not match its exact alias record", key)
		}
		links[key] = flagKey(policy.CommandID, target)
	}
	if cycle := aliasCycle(links); len(cycle) > 0 {
		issues.add("flag alias cycle: %s", strings.Join(cycle, " -> "))
	}
	for _, policy := range policies {
		if !isSourceFlagAlias(policy.Aliases) || policy.AliasOf == nil {
			continue
		}
		target, exists := flags[flagKey(policy.CommandID, *policy.AliasOf)]
		if !exists {
			continue
		}
		if policy.Status != target.Status {
			issues.add("flag alias %q classification status differs from target %q", flagKey(policy.CommandID, policy.Name), flagKey(target.CommandID, target.Name))
			continue
		}
		if policy.Status == StatusReviewed && !sameFlagSecurityPolicy(policy, target) {
			issues.add("flag alias %q security policy differs from target %q", flagKey(policy.CommandID, policy.Name), flagKey(target.CommandID, target.Name))
		}
	}
}

func sameCommandSecurityPolicy(left, right CommandPolicy) bool {
	return left.Status == right.Status &&
		sameOptional(left.Category, right.Category) &&
		sameOptional(left.CredentialType, right.CredentialType) &&
		sameOptional(left.RequiredPermission, right.RequiredPermission) &&
		slices.Equal(left.RiskLabels, right.RiskLabels) &&
		sameOptional(left.Executor, right.Executor) &&
		sameOptional(left.FileArtifactBehavior, right.FileArtifactBehavior) &&
		sameOptional(left.DryRunSupported, right.DryRunSupported) &&
		sameOptional(left.ConfirmationRequired, right.ConfirmationRequired) &&
		sameOptional(left.IdempotencyBehavior, right.IdempotencyBehavior) &&
		sameOptional(left.TimeoutLimit, right.TimeoutLimit) &&
		sameOptional(left.OutputLimit, right.OutputLimit) &&
		sameOptional(left.RedactionPolicy, right.RedactionPolicy) &&
		sameOptional(left.UnavailableReason, right.UnavailableReason)
}

func sameFlagSecurityPolicy(left, right FlagPolicy) bool {
	return left.Status == right.Status &&
		sameOptional(left.Type, right.Type) &&
		left.TypeSource == right.TypeSource &&
		sameOptional(left.Required, right.Required) &&
		slices.Equal(left.Enum, right.Enum) &&
		sameOptional(left.Repeatable, right.Repeatable) &&
		sameOptional(left.Sensitive, right.Sensitive)
}

func sameOptional[T comparable](left, right *T) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

// aliasCycle walks links iteratively. Policy files are untrusted at execution
// load time, so validation must reject a cycle without recursive traversal.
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
		positions := make(map[string]int)
		for current := start; current != ""; current = links[current] {
			if position, found := positions[current]; found {
				cycle := append([]string(nil), path[position:]...)
				return append(cycle, current)
			}
			if _, done := finished[current]; done {
				break
			}
			positions[current] = len(path)
			path = append(path, current)
		}
		for _, key := range path {
			finished[key] = struct{}{}
		}
	}
	return nil
}

func validCredential(value *CredentialType) bool {
	if value == nil {
		return false
	}
	_, ok := validCredentials[*value]
	return ok
}

func validExecutor(value *Executor) bool {
	if value == nil {
		return false
	}
	_, ok := validExecutors[*value]
	return ok
}

func validDigest(value string) bool {
	if len(value) != 64 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func flagKey(commandID, name string) string {
	return commandID + "\x00" + name
}

func displayStatus(status ClassificationStatus) string {
	if status == "" {
		return "unclassified"
	}
	return string(status)
}

var _ error = (*ValidationError)(nil)
