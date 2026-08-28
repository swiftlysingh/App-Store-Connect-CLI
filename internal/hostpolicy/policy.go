// Package hostpolicy contains the reviewed, hosted-execution policy for the
// ASC command inventory. The command inventory is discovery data; this
// package is the explicit authorization and execution boundary for a host.
package hostpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/manifest"
)

const SchemaVersion = 1

const (
	StatusReviewed     ClassificationStatus = "reviewed"
	StatusUnclassified ClassificationStatus = "unclassified"
	StatusNeedsReview  ClassificationStatus = "needs_review"

	CategoryGroupOnly    Category = "group_only"
	CategoryRenderAPI    Category = "render_api"
	CategoryRenderJob    Category = "render_job"
	CategoryLocalOnly    Category = "local_only"
	CategoryUnavailable  Category = "unavailable_raw"
	CategoryHostOwnedWeb Category = "host_owned_web"
)

const (
	CredentialNone       CredentialType = "none"
	CredentialASCAPI     CredentialType = "asc_api"
	CredentialAppleAds   CredentialType = "apple_ads"
	CredentialStoreKit   CredentialType = "storekit"
	CredentialWebSession CredentialType = "apple_web_session"
	CredentialSigning    CredentialType = "signing_assets"
	CredentialMixed      CredentialType = "mixed"
)

const (
	ExecutorNone      Executor = "none"
	ExecutorRenderAPI Executor = "render_api"
	ExecutorRenderJob Executor = "render_worker"
	ExecutorMacWorker Executor = "mac_worker"
)

// ClassificationStatus deliberately has a separate pending state. A pending
// policy is never executable, even when a proposed category is present.
type ClassificationStatus string

// Category identifies where a hosted operation may execute. It is not a
// permission grant; callers must also require StatusReviewed and validate the
// remaining fields.
type Category string

// CredentialType identifies the isolated credential profile used by an
// operation. Credential values never appear in this package's data.
type CredentialType string

// Executor identifies the only executor allowed to handle an operation.
type Executor string

// SourceLock is copied into the sidecar so a policy cannot be detached from
// the exact reviewed ASC release.
type SourceLock struct {
	Release          string `json:"release"`
	UpstreamCommit   string `json:"upstream_commit"`
	UpstreamGo       string `json:"upstream_go"`
	LinuxAMD64SHA256 string `json:"linux_amd64_sha256"`
	LinuxARM64SHA256 string `json:"linux_arm64_sha256"`
	TagSigned        bool   `json:"tag_signed"`
}

// Alias records a relation proven by source evidence. ID is an exact command
// or flag key, not a glob or a spelling pattern.
type Alias struct {
	ID       string `json:"id"`
	TargetID string `json:"target_id"`
	Kind     string `json:"kind"`
	Evidence string `json:"evidence"`
}

// CommandPolicy is one exact command-node policy. Nil fields mean the record
// is pending review and must be rejected by StrictValidate.
type CommandPolicy struct {
	ID                   string               `json:"id"`
	Family               string               `json:"family"`
	CLIPath              string               `json:"cli_path"`
	Executable           bool                 `json:"executable"`
	ExecutableParent     bool                 `json:"executable_parent"`
	Lifecycle            string               `json:"lifecycle"`
	Replacement          *string              `json:"replacement"`
	Status               ClassificationStatus `json:"classification_status"`
	Category             *Category            `json:"category"`
	Aliases              []Alias              `json:"aliases"`
	AliasOf              *string              `json:"alias_of"`
	CredentialType       *CredentialType      `json:"credential_type"`
	RequiredPermission   *string              `json:"required_permission"`
	RiskLabels           []string             `json:"risk_labels"`
	Executor             *Executor            `json:"executor"`
	FileArtifactBehavior *string              `json:"file_artifact_behavior"`
	DryRunSupported      *bool                `json:"dry_run_supported"`
	ConfirmationRequired *bool                `json:"confirmation_required"`
	IdempotencyBehavior  *string              `json:"idempotency_behavior"`
	TimeoutLimit         *string              `json:"timeout_limit"`
	OutputLimit          *string              `json:"output_limit"`
	RedactionPolicy      *string              `json:"redaction_policy"`
	UnavailableReason    *string              `json:"unavailable_reason"`
	Evidence             []string             `json:"evidence"`
}

// FlagPolicy is one exact (command ID, flag name) policy. Source-derived
// fields are retained even while review fields are pending. This makes missing
// policy visible without pretending a requiredness, enum, repeatability, or
// sensitivity decision was made.
type FlagPolicy struct {
	CommandID  string               `json:"command_id"`
	Name       string               `json:"name"`
	Status     ClassificationStatus `json:"classification_status"`
	Type       *string              `json:"type"`
	TypeSource string               `json:"type_source"`
	Default    string               `json:"default"`
	Required   *bool                `json:"required"`
	Enum       []string             `json:"enum"`
	Repeatable *bool                `json:"repeatable"`
	Sensitive  *bool                `json:"sensitive"`
	Behavior   *string              `json:"behavior"`
	Aliases    []Alias              `json:"aliases"`
	AliasOf    *string              `json:"alias_of"`
	Evidence   []string             `json:"evidence"`
}

// Document is the complete sidecar. Commands and flags are sorted by their
// exact keys before serialization, producing stable bytes across machines.
type Document struct {
	SchemaVersion  int             `json:"schema_version"`
	Source         SourceLock      `json:"source"`
	ManifestSHA256 string          `json:"manifest_sha256"`
	Commands       []CommandPolicy `json:"commands"`
	Flags          []FlagPolicy    `json:"flags"`
}

// ReviewOverlay contains only exact, reviewer-supplied fields. Source facts
// and alias links remain owned by the generated inventory-derived document, so
// a review cannot silently rewrite the command surface it approves.
type ReviewOverlay struct {
	SchemaVersion  int             `json:"schema_version"`
	Source         SourceLock      `json:"source"`
	ManifestSHA256 string          `json:"manifest_sha256"`
	Commands       []CommandReview `json:"commands"`
	Flags          []FlagReview    `json:"flags"`
}

// CommandReview is a complete reviewed descriptor for one executable command.
// Its exact ID must already exist in the locked inventory.
type CommandReview struct {
	ID                   string               `json:"id"`
	Status               ClassificationStatus `json:"classification_status"`
	Category             Category             `json:"category"`
	CredentialType       CredentialType       `json:"credential_type"`
	RequiredPermission   string               `json:"required_permission"`
	RiskLabels           []string             `json:"risk_labels"`
	Executor             Executor             `json:"executor"`
	FileArtifactBehavior string               `json:"file_artifact_behavior"`
	DryRunSupported      bool                 `json:"dry_run_supported"`
	ConfirmationRequired bool                 `json:"confirmation_required"`
	IdempotencyBehavior  string               `json:"idempotency_behavior"`
	TimeoutLimit         string               `json:"timeout_limit"`
	OutputLimit          string               `json:"output_limit"`
	RedactionPolicy      string               `json:"redaction_policy"`
	UnavailableReason    *string              `json:"unavailable_reason"`
	Evidence             []string             `json:"evidence"`
}

// FlagReview is a complete reviewed descriptor for one exact command flag.
type FlagReview struct {
	CommandID  string               `json:"command_id"`
	Name       string               `json:"name"`
	Status     ClassificationStatus `json:"classification_status"`
	Type       string               `json:"type"`
	TypeSource string               `json:"type_source"`
	Required   bool                 `json:"required"`
	Enum       []string             `json:"enum"`
	Repeatable bool                 `json:"repeatable"`
	Sensitive  bool                 `json:"sensitive"`
	Evidence   []string             `json:"evidence"`
}

// Summary is useful for CI and review dashboards without exposing command
// help, provider data, or any credential material.
type Summary struct {
	Commands             int              `json:"commands"`
	Flags                int              `json:"flags"`
	ReviewedCommands     int              `json:"reviewed_commands"`
	UnclassifiedCommands int              `json:"unclassified_commands"`
	ReviewedFlags        int              `json:"reviewed_flags"`
	UnclassifiedFlags    int              `json:"unclassified_flags"`
	Categories           map[Category]int `json:"categories"`
}

// SourceFromManifest converts the source lock without sharing mutable slices
// or implementation types with the discovery package.
func SourceFromManifest(source manifest.SourceLock) SourceLock {
	return SourceLock{
		Release:          source.Release,
		UpstreamCommit:   source.UpstreamCommit,
		UpstreamGo:       source.UpstreamGo,
		LinuxAMD64SHA256: source.LinuxAMD64SHA256,
		LinuxARM64SHA256: source.LinuxARM64SHA256,
		TagSigned:        source.TagSigned,
	}
}

// ManifestDigest returns the SHA-256 digest of the exact committed inventory
// bytes. The digest is part of the policy lock and must not be recomputed from
// a decoded/re-encoded document.
func ManifestDigest(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// Marshal serializes the policy sidecar in a stable, reviewable JSON form.
func Marshal(document Document) ([]byte, error) {
	copyDocument := cloneDocument(document)
	sort.Slice(copyDocument.Commands, func(i, j int) bool {
		return copyDocument.Commands[i].ID < copyDocument.Commands[j].ID
	})
	sort.Slice(copyDocument.Flags, func(i, j int) bool {
		left := copyDocument.Flags[i].CommandID + "\x00" + copyDocument.Flags[i].Name
		right := copyDocument.Flags[j].CommandID + "\x00" + copyDocument.Flags[j].Name
		return left < right
	})
	data, err := json.MarshalIndent(copyDocument, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// MarshalReviewOverlay serializes exact reviewed descriptors deterministically.
func MarshalReviewOverlay(overlay ReviewOverlay) ([]byte, error) {
	copyOverlay := cloneReviewOverlay(overlay)
	sort.Slice(copyOverlay.Commands, func(i, j int) bool {
		return copyOverlay.Commands[i].ID < copyOverlay.Commands[j].ID
	})
	sort.Slice(copyOverlay.Flags, func(i, j int) bool {
		left := copyOverlay.Flags[i].CommandID + "\x00" + copyOverlay.Flags[i].Name
		right := copyOverlay.Flags[j].CommandID + "\x00" + copyOverlay.Flags[j].Name
		return left < right
	})
	data, err := json.MarshalIndent(copyOverlay, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func cloneDocument(document Document) Document {
	copyDocument := document
	copyDocument.Commands = cloneCommandPolicies(document.Commands)
	copyDocument.Flags = cloneFlagPolicies(document.Flags)
	for index := range copyDocument.Commands {
		command := &copyDocument.Commands[index]
		command.Aliases = cloneAliases(command.Aliases)
		command.RiskLabels = cloneStrings(command.RiskLabels)
		command.Evidence = cloneStrings(command.Evidence)
		sortAliases(command.Aliases)
		sort.Strings(command.RiskLabels)
		sort.Strings(command.Evidence)
	}
	for index := range copyDocument.Flags {
		commandFlag := &copyDocument.Flags[index]
		commandFlag.Enum = cloneStrings(commandFlag.Enum)
		commandFlag.Behavior = cloneString(commandFlag.Behavior)
		commandFlag.Aliases = cloneAliases(commandFlag.Aliases)
		commandFlag.Evidence = cloneStrings(commandFlag.Evidence)
		sortAliases(commandFlag.Aliases)
		sort.Strings(commandFlag.Evidence)
	}
	return copyDocument
}

func cloneReviewOverlay(overlay ReviewOverlay) ReviewOverlay {
	copyOverlay := overlay
	copyOverlay.Commands = cloneCommandReviews(overlay.Commands)
	copyOverlay.Flags = cloneFlagReviews(overlay.Flags)
	for index := range copyOverlay.Commands {
		command := &copyOverlay.Commands[index]
		command.RiskLabels = cloneStrings(command.RiskLabels)
		command.Evidence = cloneStrings(command.Evidence)
		sort.Strings(command.RiskLabels)
		sort.Strings(command.Evidence)
	}
	for index := range copyOverlay.Flags {
		commandFlag := &copyOverlay.Flags[index]
		commandFlag.Enum = cloneStrings(commandFlag.Enum)
		commandFlag.Evidence = cloneStrings(commandFlag.Evidence)
		sort.Strings(commandFlag.Evidence)
	}
	return copyOverlay
}

func cloneCommandPolicies(values []CommandPolicy) []CommandPolicy {
	if values == nil {
		return nil
	}
	return append([]CommandPolicy{}, values...)
}

func cloneFlagPolicies(values []FlagPolicy) []FlagPolicy {
	if values == nil {
		return nil
	}
	return append([]FlagPolicy{}, values...)
}

func cloneCommandReviews(values []CommandReview) []CommandReview {
	if values == nil {
		return nil
	}
	return append([]CommandReview{}, values...)
}

func cloneFlagReviews(values []FlagReview) []FlagReview {
	if values == nil {
		return nil
	}
	return append([]FlagReview{}, values...)
}

func cloneAliases(values []Alias) []Alias {
	if values == nil {
		return nil
	}
	return append([]Alias{}, values...)
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string{}, values...)
}

func sortAliases(aliases []Alias) {
	sort.Slice(aliases, func(i, j int) bool {
		if aliases[i].ID != aliases[j].ID {
			return aliases[i].ID < aliases[j].ID
		}
		if aliases[i].TargetID != aliases[j].TargetID {
			return aliases[i].TargetID < aliases[j].TargetID
		}
		if aliases[i].Kind != aliases[j].Kind {
			return aliases[i].Kind < aliases[j].Kind
		}
		return aliases[i].Evidence < aliases[j].Evidence
	})
}

// Unmarshal parses a policy document without weakening any later validation.
func Unmarshal(data []byte) (Document, error) {
	var document Document
	if err := json.Unmarshal(data, &document); err != nil {
		return Document{}, fmt.Errorf("decode hosted policy: %w", err)
	}
	return document, nil
}

// LookupCommand performs an exact ID lookup. It never falls back to family or
// prefix matching.
func (document Document) LookupCommand(id string) (CommandPolicy, bool) {
	for _, command := range document.Commands {
		if command.ID == id {
			return command, true
		}
	}
	return CommandPolicy{}, false
}

// LookupFlag performs an exact (command ID, flag name) lookup.
func (document Document) LookupFlag(commandID, name string) (FlagPolicy, bool) {
	for _, commandFlag := range document.Flags {
		if commandFlag.CommandID == commandID && commandFlag.Name == name {
			return commandFlag, true
		}
	}
	return FlagPolicy{}, false
}

func (document Document) Summary() Summary {
	result := Summary{
		Commands:   len(document.Commands),
		Flags:      len(document.Flags),
		Categories: make(map[Category]int),
	}
	for _, command := range document.Commands {
		if command.Status == StatusReviewed {
			result.ReviewedCommands++
		} else {
			result.UnclassifiedCommands++
		}
		if command.Category != nil {
			result.Categories[*command.Category]++
		}
	}
	for _, commandFlag := range document.Flags {
		if commandFlag.Status == StatusReviewed {
			result.ReviewedFlags++
		} else {
			result.UnclassifiedFlags++
		}
	}
	return result
}
