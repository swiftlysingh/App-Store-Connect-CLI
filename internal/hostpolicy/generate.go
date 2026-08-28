package hostpolicy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/manifest"
)

// Build materializes a policy sidecar from a decoded command inventory. It
// never calls a command handler. Family and exact rules are non-authoritative
// proposals; only source-derived groups and exact review overlays are reviewed.
func Build(inventory manifest.Inventory, inventoryBytes []byte) Document {
	document := Document{
		SchemaVersion:  SchemaVersion,
		Source:         SourceFromManifest(inventory.Source),
		ManifestSHA256: ManifestDigest(inventoryBytes),
		Commands:       make([]CommandPolicy, 0, len(inventory.Commands)),
		Flags:          make([]FlagPolicy, 0),
	}

	for _, command := range inventory.Commands {
		family := familyOf(command.ID)
		rule, matched, exact := ruleForCommand(command.ID, family)
		policy := CommandPolicy{
			ID:               command.ID,
			Family:           family,
			CLIPath:          command.CLIPath,
			Executable:       command.Executable,
			ExecutableParent: command.ExecutableParent,
			Lifecycle:        string(command.Lifecycle),
			Replacement:      cloneString(command.Replacement),
			Status:           StatusUnclassified,
			Aliases:          []Alias{},
			Evidence:         []string{},
		}
		aliases, aliasOf := sourceCommandAliases(command)
		policy.Aliases = aliases
		policy.AliasOf = aliasOf
		if !command.Executable {
			applyNonExecutableGroupPolicy(&policy)
		} else if matched {
			applyRule(&policy, rule, family, exact)
		} else {
			policy.Status = StatusNeedsReview
			policy.Evidence = append(policy.Evidence, "no exact or family proposal")
		}
		document.Commands = append(document.Commands, policy)

		for _, commandFlag := range command.Flags {
			document.Flags = append(document.Flags, buildFlagPolicy(command.ID, commandFlag))
		}
	}

	sort.Slice(document.Commands, func(i, j int) bool {
		return document.Commands[i].ID < document.Commands[j].ID
	})
	sort.Slice(document.Flags, func(i, j int) bool {
		left := document.Flags[i].CommandID + "\x00" + document.Flags[i].Name
		right := document.Flags[j].CommandID + "\x00" + document.Flags[j].Name
		return left < right
	})
	return document
}

// BuildLocked materializes only the exact release and inventory lock. It is
// used by the checked-in generator and refuses a changed release or manifest.
func BuildLocked(inventory manifest.Inventory, inventoryBytes []byte) (Document, error) {
	expected := manifest.LockedSource()
	if inventory.SchemaVersion != manifest.SchemaVersion {
		return Document{}, fmt.Errorf("command inventory schema %d is not locked schema %d", inventory.SchemaVersion, manifest.SchemaVersion)
	}
	if inventory.Source != expected {
		return Document{}, fmt.Errorf("command inventory source is not locked ASC %s", expected.Release)
	}
	if err := manifest.ValidateSourceAliases(inventory); err != nil {
		return Document{}, fmt.Errorf("validate command inventory aliases: %w", err)
	}
	digest := ManifestDigest(inventoryBytes)
	if digest != manifest.CommandManifestSHA256 {
		return Document{}, fmt.Errorf("command inventory digest %s does not match locked digest", digest)
	}
	document := Build(inventory, inventoryBytes)
	if err := ValidateAgainstInventory(document, inventory, inventoryBytes, false); err != nil {
		return Document{}, err
	}
	return document, nil
}

// DecodeInventory decodes the committed command inventory. Unknown fields
// are ignored intentionally so future discovery-only metadata does not weaken
// this policy boundary.
func DecodeInventory(data []byte) (manifest.Inventory, error) {
	var inventory manifest.Inventory
	if err := json.Unmarshal(data, &inventory); err != nil {
		return manifest.Inventory{}, fmt.Errorf("decode command inventory: %w", err)
	}
	if err := manifest.ValidateSourceAliases(inventory); err != nil {
		return manifest.Inventory{}, fmt.Errorf("validate command inventory aliases: %w", err)
	}
	return inventory, nil
}

// LoadForExecution decodes a policy together with the exact inventory it is
// intended to govern and applies the strict completeness gate. A caller that
// needs a policy for dispatch must use this function; Unmarshal is only for
// inspection and never authorizes execution.
func LoadForExecution(policyBytes, inventoryBytes []byte) (Document, error) {
	inventory, err := DecodeInventory(inventoryBytes)
	if err != nil {
		return Document{}, err
	}
	if inventory.SchemaVersion != manifest.SchemaVersion {
		return Document{}, fmt.Errorf("command inventory schema %d is not locked schema %d", inventory.SchemaVersion, manifest.SchemaVersion)
	}
	if inventory.Source != manifest.LockedSource() {
		return Document{}, fmt.Errorf("command inventory source is not locked ASC %s", manifest.Release)
	}
	if digest := ManifestDigest(inventoryBytes); digest != manifest.CommandManifestSHA256 {
		return Document{}, fmt.Errorf("command inventory digest %s does not match locked digest", digest)
	}
	document, err := unmarshalExecution(policyBytes)
	if err != nil {
		return Document{}, err
	}
	if err := ValidateAgainstInventory(document, inventory, inventoryBytes, true); err != nil {
		return Document{}, err
	}
	return document, nil
}

func unmarshalExecution(data []byte) (Document, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var document Document
	if err := decoder.Decode(&document); err != nil {
		return Document{}, fmt.Errorf("decode executable hosted policy: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return Document{}, fmt.Errorf("decode executable hosted policy: multiple JSON values")
		}
		return Document{}, fmt.Errorf("decode executable hosted policy: trailing JSON: %w", err)
	}
	canonical, err := Marshal(document)
	if err != nil {
		return Document{}, fmt.Errorf("canonicalize executable hosted policy: %w", err)
	}
	if !bytes.Equal(data, canonical) {
		return Document{}, fmt.Errorf("executable hosted policy must use canonical encoding")
	}
	return document, nil
}

func ruleForCommand(id, family string) (familyRule, bool, bool) {
	if exact, ok := exactRules[id]; ok {
		rule := exact.Rule
		if exact.Reason != "" {
			rule.UnavailableReason = exact.Reason
		}
		rule.Evidence = "exact command proposal: " + id
		return rule, true, true
	}
	rule, ok := familyRules[family]
	if !ok {
		return familyRule{}, false, false
	}
	rule.Evidence = "family proposal: " + family
	return rule, true, false
}

func applyRule(policy *CommandPolicy, rule familyRule, family string, exact bool) {
	if policy.Executable && rule.Category == CategoryGroupOnly {
		policy.Status = StatusNeedsReview
		policy.Evidence = []string{"proposal rejected: executable commands cannot be group_only"}
		return
	}
	category := rule.Category
	policy.Category = &category
	policy.Status = StatusNeedsReview
	if category == CategoryUnavailable {
		credential := rule.Credential
		executor := rule.Executor
		policy.CredentialType = &credential
		policy.Executor = &executor
		policy.UnavailableReason = cloneStringValue(rule.UnavailableReason)
	}
	evidence := rule.Evidence
	if evidence == "" {
		evidence = "family: " + family
	}
	if exact {
		policy.Evidence = []string{"proposed exact classification: " + evidence}
		return
	}
	policy.Evidence = []string{"proposed family classification: " + evidence}
}

func applyNonExecutableGroupPolicy(policy *CommandPolicy) {
	rule := reviewedRule(CategoryGroupOnly, CredentialNone)
	category := CategoryGroupOnly
	credential := CredentialNone
	executor := ExecutorNone
	permission := rule.Permission
	dryRun := rule.DryRun
	confirmation := rule.Confirmation
	policy.Status = StatusReviewed
	policy.Category = &category
	policy.CredentialType = &credential
	policy.RequiredPermission = &permission
	policy.RiskLabels = append([]string(nil), rule.RiskLabels...)
	policy.Executor = &executor
	policy.FileArtifactBehavior = cloneStringValue(rule.FileBehavior)
	policy.DryRunSupported = &dryRun
	policy.ConfirmationRequired = &confirmation
	policy.IdempotencyBehavior = cloneStringValue(rule.Idempotency)
	policy.TimeoutLimit = cloneStringValue(rule.Timeout)
	policy.OutputLimit = cloneStringValue(rule.OutputLimit)
	policy.RedactionPolicy = cloneStringValue(rule.Redaction)
	policy.UnavailableReason = nil
	policy.Evidence = []string{"manifest executable=false"}
}

func buildFlagPolicy(commandID string, commandFlag manifest.Flag) FlagPolicy {
	policy := FlagPolicy{
		CommandID:  commandID,
		Name:       commandFlag.Name,
		Status:     StatusNeedsReview,
		Default:    commandFlag.Default,
		TypeSource: "manifest.semantic_type",
		Required:   cloneBool(commandFlag.Required),
		Enum:       cloneStrings(commandFlag.Enum),
		Repeatable: cloneBool(commandFlag.Repeatable),
		Sensitive:  cloneBool(commandFlag.Sensitive),
		Behavior:   cloneString(commandFlag.Behavior),
		Aliases:    []Alias{},
		Evidence:   []string{"manifest default and flag value metadata"},
	}
	policy.Aliases, policy.AliasOf = sourceFlagAliases(commandFlag)
	if commandFlag.SemanticType != nil {
		policy.Type = cloneStringValue(*commandFlag.SemanticType)
	} else {
		policy.Evidence = append(policy.Evidence, "manifest semantic_type=null; custom value semantics require review")
	}
	if commandFlag.Behavior != nil {
		policy.Evidence = append(policy.Evidence, "manifest host input descriptor metadata")
	}
	return policy
}

func sourceCommandAliases(command manifest.Command) ([]Alias, *string) {
	aliases := make([]Alias, 0, len(command.Aliases))
	kind := ""
	if command.AliasKind != nil {
		switch *command.AliasKind {
		case manifest.AliasKindOperation:
			kind = "source_operation_alias"
		case manifest.AliasKindSubtree:
			kind = "source_subtree_alias"
		}
	}
	for _, target := range command.Aliases {
		aliases = append(aliases, Alias{
			ID:       command.ID,
			TargetID: target,
			Kind:     kind,
			Evidence: "manifest command alias metadata",
		})
	}
	if len(command.Aliases) != 1 {
		return aliases, nil
	}
	target := command.Aliases[0]
	return aliases, &target
}

func sourceFlagAliases(commandFlag manifest.Flag) ([]Alias, *string) {
	aliases := make([]Alias, 0, len(commandFlag.Aliases))
	for _, target := range commandFlag.Aliases {
		aliases = append(aliases, Alias{
			ID:       commandFlag.Name,
			TargetID: target,
			Kind:     "source_flag_alias",
			Evidence: "manifest flag alias metadata",
		})
	}
	if len(commandFlag.Aliases) != 1 {
		return aliases, nil
	}
	target := commandFlag.Aliases[0]
	return aliases, &target
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func cloneStringValue(value string) *string {
	return &value
}
