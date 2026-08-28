package hostpolicy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/manifest"
)

// BuildLockedWithOverlay materializes the source-derived policy and applies
// only checked-in exact reviewed descriptors. Family and exact proposals never
// become executable policy without this overlay.
func BuildLockedWithOverlay(inventory manifest.Inventory, inventoryBytes, overlayBytes []byte) (Document, error) {
	base, err := BuildLocked(inventory, inventoryBytes)
	if err != nil {
		return Document{}, err
	}
	overlay, err := DecodeReviewOverlay(overlayBytes)
	if err != nil {
		return Document{}, err
	}
	if err := ValidateReviewOverlay(overlay, inventory, inventoryBytes); err != nil {
		return Document{}, err
	}
	document, err := ApplyReviewOverlay(base, overlay)
	if err != nil {
		return Document{}, err
	}
	if err := ValidateAgainstInventory(document, inventory, inventoryBytes, false); err != nil {
		return Document{}, err
	}
	return document, nil
}

// DecodeReviewOverlay accepts only the canonical, generated JSON encoding.
// Canonical bytes reject duplicate fields, case variants, reordered fields,
// whitespace drift, and trailing values before a reviewer descriptor is used.
func DecodeReviewOverlay(data []byte) (ReviewOverlay, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var overlay ReviewOverlay
	if err := decoder.Decode(&overlay); err != nil {
		return ReviewOverlay{}, fmt.Errorf("decode reviewed policy overlay: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return ReviewOverlay{}, fmt.Errorf("decode reviewed policy overlay: multiple JSON values")
		}
		return ReviewOverlay{}, fmt.Errorf("decode reviewed policy overlay: trailing JSON: %w", err)
	}
	canonical, err := MarshalReviewOverlay(overlay)
	if err != nil {
		return ReviewOverlay{}, fmt.Errorf("canonicalize reviewed policy overlay: %w", err)
	}
	if !bytes.Equal(data, canonical) {
		return ReviewOverlay{}, fmt.Errorf("reviewed policy overlay must use canonical encoding")
	}
	return overlay, nil
}

// ValidateReviewOverlay verifies the exact release lock, source keys, and all
// required reviewed fields before merge. A descriptor cannot review a missing
// key or replace source-derived non-executable group policy.
func ValidateReviewOverlay(overlay ReviewOverlay, inventory manifest.Inventory, inventoryBytes []byte) error {
	issues := &ValidationError{}
	if overlay.Commands == nil {
		issues.add("review overlay commands must be an array")
	}
	if overlay.Flags == nil {
		issues.add("review overlay flags must be an array")
	}
	if overlay.SchemaVersion != SchemaVersion {
		issues.add("review overlay schema_version=%d, want %d", overlay.SchemaVersion, SchemaVersion)
	}
	expectedSource := SourceFromManifest(inventory.Source)
	if overlay.Source != expectedSource {
		issues.add("review overlay source lock does not match command inventory")
	}
	expectedDigest := ManifestDigest(inventoryBytes)
	if !validDigest(overlay.ManifestSHA256) {
		issues.add("review overlay manifest_sha256 must be a lowercase 32-byte hexadecimal digest")
	} else if overlay.ManifestSHA256 != expectedDigest {
		issues.add("review overlay manifest_sha256 drifted from committed command inventory")
	}
	if err := manifest.ValidateSourceAliases(inventory); err != nil {
		issues.add("invalid inventory aliases: %v", err)
	}

	commands := make(map[string]manifest.Command, len(inventory.Commands))
	for _, command := range inventory.Commands {
		commands[command.ID] = command
	}
	commandReviews := make(map[string]struct{}, len(overlay.Commands))
	for index, review := range overlay.Commands {
		if review.ID == "" {
			issues.add("review overlay commands[%d] has empty id", index)
			continue
		}
		if _, exists := commandReviews[review.ID]; exists {
			issues.add("review overlay has duplicate command id %q", review.ID)
			continue
		}
		commandReviews[review.ID] = struct{}{}
		command, exists := commands[review.ID]
		if !exists {
			issues.add("review overlay contains unknown command id %q", review.ID)
			continue
		}
		if !command.Executable {
			issues.add("review overlay cannot replace non-executable command %q", review.ID)
			continue
		}
		if isSourceOperationAlias(sourceCommandAliasesForReview(command)) {
			issues.add("review overlay cannot directly review operation alias %q; review its canonical target", review.ID)
			continue
		}
		if review.Status != StatusReviewed {
			issues.add("review overlay command %q must have classification_status %q", review.ID, StatusReviewed)
		}
		validateCommand(issues, commandReviewPolicy(review))
	}

	flags := make(map[string]manifest.Flag)
	for _, command := range inventory.Commands {
		for _, commandFlag := range command.Flags {
			flags[flagKey(command.ID, commandFlag.Name)] = commandFlag
		}
	}
	flagReviews := make(map[string]struct{}, len(overlay.Flags))
	for index, review := range overlay.Flags {
		key := flagKey(review.CommandID, review.Name)
		if review.CommandID == "" || review.Name == "" {
			issues.add("review overlay flags[%d] has empty command_id or name", index)
			continue
		}
		if _, exists := flagReviews[key]; exists {
			issues.add("review overlay has duplicate flag key %q", key)
			continue
		}
		flagReviews[key] = struct{}{}
		commandFlag, exists := flags[key]
		if !exists {
			issues.add("review overlay contains unknown flag key %q", key)
			continue
		}
		if len(commandFlag.Aliases) != 0 {
			issues.add("review overlay cannot directly review flag alias %q; review its canonical target", key)
			continue
		}
		if review.Status != StatusReviewed {
			issues.add("review overlay flag %q must have classification_status %q", key, StatusReviewed)
		}
		validateFlag(issues, flagReviewPolicy(review))
	}
	if len(issues.Issues) > 0 {
		return issues
	}
	return nil
}

// ApplyReviewOverlay merges exact reviewed fields while preserving all source
// facts, defaults, and alias links from the generated base document.
func ApplyReviewOverlay(base Document, overlay ReviewOverlay) (Document, error) {
	result := cloneDocument(base)
	commandIndex := make(map[string]int, len(result.Commands))
	for index, command := range result.Commands {
		commandIndex[command.ID] = index
	}
	flagIndex := make(map[string]int, len(result.Flags))
	for index, commandFlag := range result.Flags {
		flagIndex[flagKey(commandFlag.CommandID, commandFlag.Name)] = index
	}
	issues := &ValidationError{}
	seenCommands := make(map[string]struct{}, len(overlay.Commands))
	for _, review := range overlay.Commands {
		if _, exists := seenCommands[review.ID]; exists {
			issues.add("review overlay has duplicate command id %q", review.ID)
			continue
		}
		seenCommands[review.ID] = struct{}{}
		index, exists := commandIndex[review.ID]
		if !exists {
			issues.add("review overlay contains unknown command id %q", review.ID)
			continue
		}
		if !result.Commands[index].Executable {
			issues.add("review overlay cannot replace non-executable command %q", review.ID)
			continue
		}
		if isSourceOperationAlias(result.Commands[index].Aliases) {
			issues.add("review overlay cannot directly review operation alias %q; review its canonical target", review.ID)
			continue
		}
		if review.Status != StatusReviewed {
			issues.add("review overlay command %q must have classification_status %q", review.ID, StatusReviewed)
			continue
		}
		result.Commands[index] = mergeCommandReview(result.Commands[index], review)
	}
	seenFlags := make(map[string]struct{}, len(overlay.Flags))
	for _, review := range overlay.Flags {
		key := flagKey(review.CommandID, review.Name)
		if _, exists := seenFlags[key]; exists {
			issues.add("review overlay has duplicate flag key %q", key)
			continue
		}
		seenFlags[key] = struct{}{}
		index, exists := flagIndex[key]
		if !exists {
			issues.add("review overlay contains unknown flag key %q", key)
			continue
		}
		if isSourceFlagAlias(result.Flags[index].Aliases) {
			issues.add("review overlay cannot directly review flag alias %q; review its canonical target", key)
			continue
		}
		if review.Status != StatusReviewed {
			issues.add("review overlay flag %q must have classification_status %q", key, StatusReviewed)
			continue
		}
		result.Flags[index] = mergeFlagReview(result.Flags[index], review)
	}
	if len(issues.Issues) > 0 {
		return Document{}, issues
	}
	if err := deriveAliasSecurityPolicies(&result, commandIndex, flagIndex); err != nil {
		return Document{}, err
	}
	return result, nil
}

func sourceCommandAliasesForReview(command manifest.Command) []Alias {
	aliases, _ := sourceCommandAliases(command)
	return aliases
}

func isSourceOperationAlias(aliases []Alias) bool {
	return len(aliases) == 1 && aliases[0].Kind == "source_operation_alias"
}

func isSourceFlagAlias(aliases []Alias) bool {
	return len(aliases) == 1 && aliases[0].Kind == "source_flag_alias"
}

func deriveAliasSecurityPolicies(result *Document, commandIndex, flagIndex map[string]int) error {
	for index := range result.Commands {
		alias := &result.Commands[index]
		if !isSourceOperationAlias(alias.Aliases) {
			continue
		}
		targetIndex, err := canonicalCommandPolicyIndex(result.Commands, commandIndex, index)
		if err != nil {
			return err
		}
		target := result.Commands[targetIndex]
		if target.Status != StatusReviewed {
			continue
		}
		copyCommandSecurityPolicy(alias, target)
		alias.Evidence = append(alias.Evidence, "security policy derived from canonical operation "+target.ID)
	}

	for index := range result.Flags {
		alias := &result.Flags[index]
		if !isSourceFlagAlias(alias.Aliases) {
			continue
		}
		targetIndex, err := canonicalFlagPolicyIndex(result.Flags, flagIndex, index)
		if err != nil {
			return err
		}
		target := result.Flags[targetIndex]
		if target.Status != StatusReviewed {
			continue
		}
		copyFlagSecurityPolicy(alias, target)
		alias.Evidence = append(alias.Evidence, "security policy derived from canonical flag "+flagKey(target.CommandID, target.Name))
	}
	return nil
}

func canonicalCommandPolicyIndex(commands []CommandPolicy, indexes map[string]int, start int) (int, error) {
	seen := make(map[string]struct{})
	current := start
	for isSourceOperationAlias(commands[current].Aliases) {
		id := commands[current].ID
		if _, exists := seen[id]; exists {
			return 0, fmt.Errorf("command alias cycle while deriving policy for %q", commands[start].ID)
		}
		seen[id] = struct{}{}
		target, exists := indexes[commands[current].Aliases[0].TargetID]
		if !exists {
			return 0, fmt.Errorf("command alias %q targets unknown command %q", id, commands[current].Aliases[0].TargetID)
		}
		current = target
	}
	return current, nil
}

func canonicalFlagPolicyIndex(flags []FlagPolicy, indexes map[string]int, start int) (int, error) {
	seen := make(map[string]struct{})
	current := start
	for isSourceFlagAlias(flags[current].Aliases) {
		key := flagKey(flags[current].CommandID, flags[current].Name)
		if _, exists := seen[key]; exists {
			return 0, fmt.Errorf("flag alias cycle while deriving policy for %q", flagKey(flags[start].CommandID, flags[start].Name))
		}
		seen[key] = struct{}{}
		targetKey := flagKey(flags[current].CommandID, flags[current].Aliases[0].TargetID)
		target, exists := indexes[targetKey]
		if !exists {
			return 0, fmt.Errorf("flag alias %q targets unknown flag %q", key, targetKey)
		}
		current = target
	}
	return current, nil
}

func copyCommandSecurityPolicy(destination *CommandPolicy, source CommandPolicy) {
	destination.Status = source.Status
	destination.Category = cloneCategory(source.Category)
	destination.CredentialType = cloneCredential(source.CredentialType)
	destination.RequiredPermission = cloneString(source.RequiredPermission)
	destination.RiskLabels = cloneStrings(source.RiskLabels)
	destination.Executor = cloneExecutor(source.Executor)
	destination.FileArtifactBehavior = cloneString(source.FileArtifactBehavior)
	destination.DryRunSupported = cloneBool(source.DryRunSupported)
	destination.ConfirmationRequired = cloneBool(source.ConfirmationRequired)
	destination.IdempotencyBehavior = cloneString(source.IdempotencyBehavior)
	destination.TimeoutLimit = cloneString(source.TimeoutLimit)
	destination.OutputLimit = cloneString(source.OutputLimit)
	destination.RedactionPolicy = cloneString(source.RedactionPolicy)
	destination.UnavailableReason = cloneString(source.UnavailableReason)
}

func copyFlagSecurityPolicy(destination *FlagPolicy, source FlagPolicy) {
	destination.Status = source.Status
	destination.Type = cloneString(source.Type)
	destination.TypeSource = source.TypeSource
	destination.Required = cloneBool(source.Required)
	destination.Enum = cloneStrings(source.Enum)
	destination.Repeatable = cloneBool(source.Repeatable)
	destination.Sensitive = cloneBool(source.Sensitive)
}

func cloneCategory(value *Category) *Category {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func cloneCredential(value *CredentialType) *CredentialType {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func cloneExecutor(value *Executor) *Executor {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func cloneBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func commandReviewPolicy(review CommandReview) CommandPolicy {
	category := review.Category
	credential := review.CredentialType
	permission := review.RequiredPermission
	executor := review.Executor
	fileBehavior := review.FileArtifactBehavior
	dryRun := review.DryRunSupported
	confirmation := review.ConfirmationRequired
	idempotency := review.IdempotencyBehavior
	timeout := review.TimeoutLimit
	output := review.OutputLimit
	redaction := review.RedactionPolicy
	return CommandPolicy{
		ID:                   review.ID,
		Family:               "reviewed",
		CLIPath:              "asc reviewed",
		Executable:           true,
		Status:               review.Status,
		Category:             &category,
		Aliases:              []Alias{},
		CredentialType:       &credential,
		RequiredPermission:   &permission,
		RiskLabels:           cloneStrings(review.RiskLabels),
		Executor:             &executor,
		FileArtifactBehavior: &fileBehavior,
		DryRunSupported:      &dryRun,
		ConfirmationRequired: &confirmation,
		IdempotencyBehavior:  &idempotency,
		TimeoutLimit:         &timeout,
		OutputLimit:          &output,
		RedactionPolicy:      &redaction,
		UnavailableReason:    cloneString(review.UnavailableReason),
		Evidence:             cloneStrings(review.Evidence),
	}
}

func flagReviewPolicy(review FlagReview) FlagPolicy {
	typeName := review.Type
	required := review.Required
	repeatable := review.Repeatable
	sensitive := review.Sensitive
	return FlagPolicy{
		CommandID:  review.CommandID,
		Name:       review.Name,
		Status:     review.Status,
		Type:       &typeName,
		TypeSource: review.TypeSource,
		Required:   &required,
		Enum:       cloneStrings(review.Enum),
		Repeatable: &repeatable,
		Sensitive:  &sensitive,
		Aliases:    []Alias{},
		Evidence:   cloneStrings(review.Evidence),
	}
}

func mergeCommandReview(base CommandPolicy, review CommandReview) CommandPolicy {
	merged := commandReviewPolicy(review)
	merged.Family = base.Family
	merged.CLIPath = base.CLIPath
	merged.Executable = base.Executable
	merged.ExecutableParent = base.ExecutableParent
	merged.Lifecycle = base.Lifecycle
	merged.Replacement = cloneString(base.Replacement)
	merged.Aliases = cloneAliases(base.Aliases)
	merged.AliasOf = cloneString(base.AliasOf)
	return merged
}

func mergeFlagReview(base FlagPolicy, review FlagReview) FlagPolicy {
	merged := flagReviewPolicy(review)
	merged.Default = base.Default
	merged.Behavior = cloneString(base.Behavior)
	merged.Aliases = cloneAliases(base.Aliases)
	merged.AliasOf = cloneString(base.AliasOf)
	return merged
}
