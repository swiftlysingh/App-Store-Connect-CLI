package hostpolicy_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/hostpolicy"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/hostpolicylock"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/manifest"
)

func TestBuildLockedCoversEveryCommandAndFlag(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	document, err := hostpolicy.BuildLocked(inventory, inventoryBytes)
	if err != nil {
		t.Fatalf("build locked policy: %v", err)
	}
	if got, want := len(document.Commands), 1844; got != want {
		t.Fatalf("commands = %d, want %d", got, want)
	}
	if got, want := len(document.Flags), 8963; got != want {
		t.Fatalf("flags = %d, want %d", got, want)
	}
	if document.ManifestSHA256 != manifest.CommandManifestSHA256 {
		t.Fatalf("manifest digest = %q, want locked digest %q", document.ManifestSHA256, manifest.CommandManifestSHA256)
	}
	summary := document.Summary()
	if got, want := summary.ReviewedCommands, 51; got != want {
		t.Fatalf("reviewed commands = %d, want only %d source-proven group nodes", got, want)
	}
	if got, want := summary.UnclassifiedCommands, 1793; got != want {
		t.Fatalf("pending commands = %d, want %d exact descriptors still pending", got, want)
	}
	if got := summary.UnclassifiedFlags; got != 8963 {
		t.Fatalf("pending flags = %d, want all source flags pending until exact review", got)
	}

	for _, id := range []string{"apps.list", "ads.api.request", "webhooks.serve", "xcode.build"} {
		if _, ok := document.LookupCommand(id); !ok {
			t.Fatalf("missing exact command lookup for %q", id)
		}
	}
	if _, ok := document.LookupCommand("apps"); !ok {
		t.Fatal("missing apps command")
	}
	if _, ok := document.LookupCommand("apps."); ok {
		t.Fatal("prefix-like command lookup unexpectedly matched")
	}
	if _, ok := document.LookupFlag("apps.list", "name"); !ok {
		t.Fatal("missing exact flag lookup")
	}
	if _, ok := document.LookupFlag("apps", "app"); ok {
		t.Fatal("flag lookup crossed command boundary")
	}
	aliasCommand, ok := document.LookupCommand("migrate.metadata")
	if !ok || aliasCommand.AliasOf == nil || *aliasCommand.AliasOf != "metadata" || len(aliasCommand.Aliases) != 1 || aliasCommand.Aliases[0].Kind != "source_subtree_alias" {
		t.Fatalf("source command alias = %+v, want migrate.metadata -> metadata", aliasCommand)
	}
	for _, id := range []string{"pull", "push", "validate"} {
		alias, ok := document.LookupCommand("migrate.metadata." + id)
		if !ok || alias.AliasOf == nil || *alias.AliasOf != "metadata."+id || len(alias.Aliases) != 1 || alias.Aliases[0].Kind != "source_operation_alias" {
			t.Fatalf("source operation alias = %+v, want migrate.metadata.%s -> metadata.%s", alias, id, id)
		}
	}
	flagAliasCount := 0
	for _, commandFlag := range document.Flags {
		if commandFlag.AliasOf != nil {
			flagAliasCount++
		}
	}
	if flagAliasCount != 38 {
		t.Fatalf("source flag alias count = %d, want 38 BindDeprecated* aliases", flagAliasCount)
	}
	aliasFlag, ok := document.LookupFlag("builds.add-groups", "build")
	if !ok || aliasFlag.AliasOf != nil || len(aliasFlag.Aliases) != 0 {
		t.Fatalf("flag aliases must not be inferred from help text: %+v", aliasFlag)
	}
	contextFlag, ok := document.LookupFlag("builds.add-groups", "build-number")
	if !ok {
		t.Fatal("missing build-number flag")
	}
	if contextFlag.AliasOf != nil {
		t.Fatalf("context prose was incorrectly treated as an alias: %+v", contextFlag)
	}
	for _, command := range document.Commands {
		if command.Executable {
			if command.Category != nil && *command.Category == hostpolicy.CategoryGroupOnly {
				t.Fatalf("executable command was proposed as group_only: %+v", command)
			}
			continue
		}
		if command.Status != hostpolicy.StatusReviewed || command.Category == nil || *command.Category != hostpolicy.CategoryGroupOnly || command.CredentialType == nil || *command.CredentialType != hostpolicy.CredentialNone || command.Executor == nil || *command.Executor != hostpolicy.ExecutorNone {
			t.Fatalf("non-executable command must be reviewed group_only/none/none: %+v", command)
		}
	}
}

func TestBuildLockedIsByteDeterministic(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	first, err := hostpolicy.Marshal(mustBuildLocked(t, inventory, inventoryBytes))
	if err != nil {
		t.Fatalf("marshal first: %v", err)
	}
	second, err := hostpolicy.Marshal(mustBuildLocked(t, inventory, inventoryBytes))
	if err != nil {
		t.Fatalf("marshal second: %v", err)
	}
	if string(first) != string(second) {
		t.Fatal("policy serialization is not deterministic")
	}
	if !strings.HasSuffix(string(first), "\n") {
		t.Fatal("policy serialization is missing trailing newline")
	}
}

func TestBuildProjectsHostInputMetadataWithoutReviewingFlags(t *testing.T) {
	output := "output"
	compatibilityOnly := "compatibility_only"
	semanticType := "string"
	required := false
	repeatable := false
	sensitive := false
	inventory := manifest.Inventory{Source: manifest.LockedSource(), Commands: []manifest.Command{{
		ID: "canonical", CLIPath: "asc canonical", Executable: true, Lifecycle: manifest.LifecycleStable,
		Flags: []manifest.Flag{{
			Name: "output", Aliases: []string{}, Default: "json", SemanticType: &semanticType,
			Required: &required, Enum: []string{"json", "table"}, Repeatable: &repeatable, Sensitive: &sensitive, Behavior: &output,
		}},
	}, {
		ID: "legacy", CLIPath: "asc legacy", Executable: true, Lifecycle: manifest.LifecycleCompatibilityAlias,
		Flags: []manifest.Flag{{
			Name: "output", Aliases: []string{}, Default: "json", SemanticType: &semanticType,
			Required: &required, Enum: []string{"json", "table"}, Repeatable: &repeatable, Sensitive: &sensitive, Behavior: &compatibilityOnly,
		}},
	}}}
	document := hostpolicy.Build(inventory, []byte("synthetic inventory"))

	canonical, ok := document.LookupFlag("canonical", "output")
	if !ok || canonical.Status != hostpolicy.StatusNeedsReview || canonical.Behavior == nil || *canonical.Behavior != output || canonical.Required == nil || *canonical.Required || canonical.Repeatable == nil || *canonical.Repeatable || canonical.Sensitive == nil || *canonical.Sensitive || canonical.Type == nil || *canonical.Type != semanticType || strings.Join(canonical.Enum, ",") != "json,table" {
		t.Fatalf("canonical host input policy = %+v", canonical)
	}
	legacy, ok := document.LookupFlag("legacy", "output")
	if !ok || legacy.Status != hostpolicy.StatusNeedsReview || legacy.Behavior == nil || *legacy.Behavior != compatibilityOnly {
		t.Fatalf("compatibility host input policy = %+v", legacy)
	}
}

func TestBuildLockedWithOverlayIsByteDeterministic(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	overlayBytes, err := hostpolicy.MarshalReviewOverlay(emptyOverlay(inventory, inventoryBytes))
	if err != nil {
		t.Fatalf("marshal reviewed overlay: %v", err)
	}
	firstDocument, err := hostpolicy.BuildLockedWithOverlay(inventory, inventoryBytes, overlayBytes)
	if err != nil {
		t.Fatalf("build first policy: %v", err)
	}
	secondDocument, err := hostpolicy.BuildLockedWithOverlay(inventory, inventoryBytes, overlayBytes)
	if err != nil {
		t.Fatalf("build second policy: %v", err)
	}
	first, err := hostpolicy.Marshal(firstDocument)
	if err != nil {
		t.Fatalf("marshal first policy: %v", err)
	}
	second, err := hostpolicy.Marshal(secondDocument)
	if err != nil {
		t.Fatalf("marshal second policy: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("merged policy serialization is not deterministic")
	}
}

func TestLockedPolicyArtifactsMatchGeneratedLock(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	overlayBytes := readArtifact(t, "asc-4.10.0.hosted-policy.reviewed.json")
	if got := hostpolicy.ManifestDigest(overlayBytes); got != hostpolicylock.ReviewedOverlaySHA256 {
		t.Fatalf("reviewed overlay SHA-256 = %s, want %s", got, hostpolicylock.ReviewedOverlaySHA256)
	}
	document, err := hostpolicy.BuildLockedWithOverlay(inventory, inventoryBytes, overlayBytes)
	if err != nil {
		t.Fatalf("build locked policy: %v", err)
	}
	generated, err := hostpolicy.Marshal(document)
	if err != nil {
		t.Fatalf("marshal locked policy: %v", err)
	}
	policyBytes := readArtifact(t, "asc-4.10.0.hosted-policy.json")
	if got := hostpolicy.ManifestDigest(policyBytes); got != hostpolicylock.PolicySHA256 {
		t.Fatalf("hosted policy SHA-256 = %s, want %s", got, hostpolicylock.PolicySHA256)
	}
	if !bytes.Equal(policyBytes, generated) {
		t.Fatal("locked hosted policy differs from generated overlay merge")
	}
	summary := document.Summary()
	if summary.Commands != hostpolicylock.Commands || summary.Flags != hostpolicylock.Flags ||
		summary.ReviewedCommands != hostpolicylock.ReviewedCommands || summary.UnclassifiedCommands != hostpolicylock.PendingCommands ||
		summary.ReviewedFlags != hostpolicylock.ReviewedFlags || summary.UnclassifiedFlags != hostpolicylock.PendingFlags {
		t.Fatalf("locked policy summary = %+v", summary)
	}
}

func TestReviewedOverlayCoversExactlySourceDescribedOutputFlags(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	overlayBytes := readArtifact(t, "asc-4.10.0.hosted-policy.reviewed.json")
	overlay, err := hostpolicy.DecodeReviewOverlay(overlayBytes)
	if err != nil {
		t.Fatalf("decode reviewed overlay: %v", err)
	}

	eligible := make(map[string]manifest.Flag)
	for _, command := range inventory.Commands {
		for _, commandFlag := range command.Flags {
			if commandFlag.Behavior == nil || (*commandFlag.Behavior != "output" && *commandFlag.Behavior != "compatibility_only") || commandFlag.SemanticType == nil || commandFlag.Required == nil || commandFlag.Enum == nil || commandFlag.Repeatable == nil || commandFlag.Sensitive == nil || len(commandFlag.Aliases) != 0 {
				continue
			}
			eligible[command.ID+"\x00"+commandFlag.Name] = commandFlag
		}
	}
	if got, want := len(eligible), 2751; got != want {
		t.Fatalf("source-described output flag count = %d, want %d", got, want)
	}
	if got, want := len(overlay.Flags), 2751; got != want {
		t.Fatalf("reviewed output flag count = %d, want %d", got, want)
	}

	seen := make(map[string]struct{}, len(overlay.Flags))
	for _, review := range overlay.Flags {
		key := review.CommandID + "\x00" + review.Name
		source, ok := eligible[key]
		if !ok {
			t.Fatalf("overlay reviewed flag outside source-described set: %s.%s", review.CommandID, review.Name)
		}
		if _, duplicate := seen[key]; duplicate {
			t.Fatalf("overlay repeated reviewed flag %s.%s", review.CommandID, review.Name)
		}
		seen[key] = struct{}{}
		if review.Status != hostpolicy.StatusReviewed || review.Type != *source.SemanticType || review.TypeSource != "manifest.semantic_type" || review.Required != *source.Required || !slices.Equal(review.Enum, source.Enum) || review.Repeatable != *source.Repeatable || review.Sensitive != *source.Sensitive {
			t.Fatalf("reviewed flag %s.%s does not mirror source metadata: review=%+v source=%+v", review.CommandID, review.Name, review, source)
		}
	}
	if got := len(seen); got != len(eligible) {
		t.Fatalf("reviewed output flag key count = %d, want %d", got, len(eligible))
	}

	document, err := hostpolicy.BuildLockedWithOverlay(inventory, inventoryBytes, overlayBytes)
	if err != nil {
		t.Fatalf("build locked policy: %v", err)
	}
	summary := document.Summary()
	if summary.ReviewedCommands != 58 || summary.UnclassifiedCommands != 1786 || summary.ReviewedFlags != 2751 || summary.UnclassifiedFlags != 6212 {
		t.Fatalf("policy summary = %+v, want 58/1786 commands and 2751/6212 flags", summary)
	}
	for _, id := range []string{"migrate.metadata.pull", "migrate.metadata.push", "migrate.metadata.validate"} {
		command, ok := document.LookupCommand(id)
		if !ok || command.Status == hostpolicy.StatusReviewed {
			t.Fatalf("operation alias %q was authorized without a canonical command review: %+v", id, command)
		}
	}
}

func TestReviewedOutputFlagOverlayRejectsSourceDriftAndAliases(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	overlayBytes := readArtifact(t, "asc-4.10.0.hosted-policy.reviewed.json")
	overlay, err := hostpolicy.DecodeReviewOverlay(overlayBytes)
	if err != nil {
		t.Fatalf("decode reviewed overlay: %v", err)
	}

	drifted := overlay
	drifted.Flags = append([]hostpolicy.FlagReview(nil), overlay.Flags...)
	for index := range drifted.Flags {
		if drifted.Flags[index].Type == "string" {
			drifted.Flags[index].Type = "bool"
			assertOverlayRejected(t, inventory, inventoryBytes, drifted, "policy type drifted")
			break
		}
	}

	for _, command := range inventory.Commands {
		for _, commandFlag := range command.Flags {
			if len(commandFlag.Aliases) == 0 {
				continue
			}
			aliasReview := hostpolicy.FlagReview{
				CommandID: command.ID, Name: commandFlag.Name, Status: hostpolicy.StatusReviewed,
				Type: "string", TypeSource: "test", Enum: []string{}, Evidence: []string{"test"},
			}
			aliased := overlay
			aliased.Flags = append([]hostpolicy.FlagReview(nil), overlay.Flags...)
			aliased.Flags = append(aliased.Flags, aliasReview)
			assertOverlayRejected(t, inventory, inventoryBytes, aliased, "cannot directly review flag alias")
			return
		}
	}
	t.Fatal("locked inventory contains no source flag alias")
}

func TestStrictValidateRejectsPendingCommandAndFlag(t *testing.T) {
	source := manifest.LockedSource()
	document := hostpolicy.Document{
		SchemaVersion:  hostpolicy.SchemaVersion,
		Source:         hostpolicy.SourceFromManifest(source),
		ManifestSHA256: strings.Repeat("0", 64),
		Commands: []hostpolicy.CommandPolicy{{
			ID:      "apps.list",
			Family:  "apps",
			Status:  hostpolicy.StatusNeedsReview,
			Aliases: []hostpolicy.Alias{},
		}},
		Flags: []hostpolicy.FlagPolicy{{
			CommandID:  "apps.list",
			Name:       "app",
			Status:     hostpolicy.StatusNeedsReview,
			TypeSource: "manifest.semantic_type",
			Aliases:    []hostpolicy.Alias{},
		}},
	}
	err := hostpolicy.StrictValidate(document, hostpolicy.SourceFromManifest(source), document.ManifestSHA256)
	if err == nil {
		t.Fatal("strict validation unexpectedly accepted pending policy")
	}
	if !strings.Contains(err.Error(), "apps.list") || !strings.Contains(err.Error(), "app") {
		t.Fatalf("validation error = %v, want command and flag diagnostics", err)
	}
}

func TestStrictValidateRejectsSourceAndDigestDrift(t *testing.T) {
	source := hostpolicy.SourceFromManifest(manifest.LockedSource())
	goodDigest := strings.Repeat("a", 64)
	document := hostpolicy.Document{
		SchemaVersion:  hostpolicy.SchemaVersion,
		Source:         source,
		ManifestSHA256: goodDigest,
		Commands:       []hostpolicy.CommandPolicy{},
		Flags:          []hostpolicy.FlagPolicy{},
	}
	wrongSource := source
	wrongSource.Release = "4.9.0"
	err := hostpolicy.Validate(document, wrongSource, strings.Repeat("b", 64), false)
	if err == nil {
		t.Fatal("source/digest drift unexpectedly accepted")
	}
	if !strings.Contains(err.Error(), "source lock") || !strings.Contains(err.Error(), "manifest_sha256") {
		t.Fatalf("validation error = %v, want source and digest diagnostics", err)
	}
}

func TestStrictValidateRequiresAllReviewedFields(t *testing.T) {
	source := hostpolicy.SourceFromManifest(manifest.LockedSource())
	category := hostpolicy.CategoryRenderAPI
	document := hostpolicy.Document{
		SchemaVersion:  hostpolicy.SchemaVersion,
		Source:         source,
		ManifestSHA256: strings.Repeat("a", 64),
		Commands: []hostpolicy.CommandPolicy{{
			ID:       "apps.list",
			Family:   "apps",
			Status:   hostpolicy.StatusReviewed,
			Category: &category,
			Aliases:  []hostpolicy.Alias{},
		}},
		Flags: []hostpolicy.FlagPolicy{},
	}
	err := hostpolicy.Validate(document, source, document.ManifestSHA256, false)
	if err == nil || !strings.Contains(err.Error(), "credential_type") {
		t.Fatalf("validation error = %v, want missing reviewed fields", err)
	}
}

func TestValidateReviewedWithoutCategoryDoesNotPanic(t *testing.T) {
	source := hostpolicy.SourceFromManifest(manifest.LockedSource())
	document := hostpolicy.Document{
		SchemaVersion:  hostpolicy.SchemaVersion,
		Source:         source,
		ManifestSHA256: strings.Repeat("a", 64),
		Commands: []hostpolicy.CommandPolicy{{
			ID:       "apps.list",
			Family:   "apps",
			Status:   hostpolicy.StatusReviewed,
			Aliases:  []hostpolicy.Alias{},
			Evidence: []string{"test"},
		}},
		Flags: []hostpolicy.FlagPolicy{},
	}
	if err := hostpolicy.Validate(document, source, document.ManifestSHA256, false); err == nil {
		t.Fatal("validation unexpectedly accepted reviewed command without category")
	}
}

func TestLoadForExecutionRejectsPendingSidecar(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	document := mustBuildLocked(t, inventory, inventoryBytes)
	policyBytes, err := hostpolicy.Marshal(document)
	if err != nil {
		t.Fatalf("marshal policy: %v", err)
	}
	if _, err := hostpolicy.LoadForExecution(policyBytes, inventoryBytes); err == nil {
		t.Fatal("LoadForExecution unexpectedly accepted pending policy")
	}
	unknownField := append([]byte(`{"unknown":true,`), policyBytes[1:]...)
	if _, err := hostpolicy.LoadForExecution(unknownField, inventoryBytes); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("LoadForExecution accepted unknown policy field: %v", err)
	}
}

func TestReviewedOverlayCanCompleteLockedInventoryAndLoadForExecution(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	overlayBytes, err := hostpolicy.MarshalReviewOverlay(syntheticReviewedOverlay(inventory, inventoryBytes))
	if err != nil {
		t.Fatalf("marshal reviewed overlay: %v", err)
	}
	document, err := hostpolicy.BuildLockedWithOverlay(inventory, inventoryBytes, overlayBytes)
	if err != nil {
		t.Fatalf("build locked policy with complete overlay: %v", err)
	}
	summary := document.Summary()
	if summary.ReviewedCommands != len(inventory.Commands) || summary.ReviewedFlags != 8963 || summary.UnclassifiedCommands != 0 || summary.UnclassifiedFlags != 0 {
		t.Fatalf("complete overlay summary = %+v", summary)
	}
	policyBytes, err := hostpolicy.Marshal(document)
	if err != nil {
		t.Fatalf("marshal complete policy: %v", err)
	}
	loaded, err := hostpolicy.LoadForExecution(policyBytes, inventoryBytes)
	if err != nil {
		t.Fatalf("load canonical complete policy: %v", err)
	}
	if got, want := len(loaded.Commands), len(inventory.Commands); got != want {
		t.Fatalf("loaded command count = %d, want %d", got, want)
	}
	aliasCommand, _ := loaded.LookupCommand("migrate.metadata.pull")
	targetCommand, _ := loaded.LookupCommand("metadata.pull")
	if aliasCommand.AliasOf == nil || *aliasCommand.AliasOf != targetCommand.ID ||
		aliasCommand.RequiredPermission == nil || targetCommand.RequiredPermission == nil ||
		*aliasCommand.RequiredPermission != *targetCommand.RequiredPermission ||
		aliasCommand.Category == nil || targetCommand.Category == nil || *aliasCommand.Category != *targetCommand.Category {
		t.Fatalf("operation alias policy was not derived from canonical target: alias=%+v target=%+v", aliasCommand, targetCommand)
	}
	for _, command := range inventory.Commands {
		for _, commandFlag := range command.Flags {
			if len(commandFlag.Aliases) != 1 {
				continue
			}
			aliasFlag, _ := loaded.LookupFlag(command.ID, commandFlag.Name)
			targetFlag, _ := loaded.LookupFlag(command.ID, commandFlag.Aliases[0])
			if aliasFlag.AliasOf == nil || *aliasFlag.AliasOf != targetFlag.Name || aliasFlag.Type == nil || targetFlag.Type == nil || *aliasFlag.Type != *targetFlag.Type || aliasFlag.TypeSource != targetFlag.TypeSource {
				t.Fatalf("flag alias policy was not derived from canonical target: alias=%+v target=%+v", aliasFlag, targetFlag)
			}
			goto aliasChecked
		}
	}
	t.Fatal("locked inventory contains no source flag alias")
aliasChecked:

	for name, mutated := range map[string][]byte{
		"duplicate key": bytes.Replace(policyBytes, []byte("  \"schema_version\": 1,\n"), []byte("  \"schema_version\": 1,\n  \"schema_version\": 1,\n"), 1),
		"case variant":  bytes.Replace(policyBytes, []byte("\"schema_version\""), []byte("\"SCHEMA_VERSION\""), 1),
		"whitespace":    append([]byte("\n"), policyBytes...),
		"trailing data": append(append([]byte{}, policyBytes...), []byte("{}")...),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := hostpolicy.LoadForExecution(mutated, inventoryBytes); err == nil {
				t.Fatal("LoadForExecution accepted non-canonical policy bytes")
			}
		})
	}
}

func TestValidateRejectsReviewedAliasSecurityDivergence(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	overlayBytes, err := hostpolicy.MarshalReviewOverlay(syntheticReviewedOverlay(inventory, inventoryBytes))
	if err != nil {
		t.Fatalf("marshal reviewed overlay: %v", err)
	}
	document, err := hostpolicy.BuildLockedWithOverlay(inventory, inventoryBytes, overlayBytes)
	if err != nil {
		t.Fatalf("build complete policy: %v", err)
	}

	driftedCommand := document
	driftedCommand.Commands = append([]hostpolicy.CommandPolicy(nil), document.Commands...)
	for index := range driftedCommand.Commands {
		if driftedCommand.Commands[index].ID == "migrate.metadata.pull" {
			permission := "asc:mcp:write"
			driftedCommand.Commands[index].RequiredPermission = &permission
			break
		}
	}
	if err := hostpolicy.ValidateAgainstInventory(driftedCommand, inventory, inventoryBytes, false); err == nil || !strings.Contains(err.Error(), "security policy differs") {
		t.Fatalf("command alias divergence error = %v", err)
	}

	driftedFlag := document
	driftedFlag.Flags = append([]hostpolicy.FlagPolicy(nil), document.Flags...)
	drifted := false
	for index := range driftedFlag.Flags {
		if driftedFlag.Flags[index].AliasOf == nil {
			continue
		}
		typeName := "different"
		driftedFlag.Flags[index].Type = &typeName
		drifted = true
		break
	}
	if !drifted {
		t.Fatal("locked inventory contains no source flag alias")
	}
	if err := hostpolicy.ValidateAgainstInventory(driftedFlag, inventory, inventoryBytes, false); err == nil || !strings.Contains(err.Error(), "security policy differs") {
		t.Fatalf("flag alias divergence error = %v", err)
	}
}

func TestReviewOverlayRejectsDriftAndInvalidKeys(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	valid := emptyOverlay(inventory, inventoryBytes)
	validBytes, err := hostpolicy.MarshalReviewOverlay(valid)
	if err != nil {
		t.Fatalf("marshal valid overlay: %v", err)
	}
	if _, err := hostpolicy.BuildLockedWithOverlay(inventory, inventoryBytes, validBytes); err != nil {
		t.Fatalf("build with empty exact overlay: %v", err)
	}

	wrongDigest := valid
	wrongDigest.ManifestSHA256 = strings.Repeat("0", 64)
	assertOverlayRejected(t, inventory, inventoryBytes, wrongDigest, "manifest_sha256")

	wrongSource := valid
	wrongSource.Source.Release = "4.9.0"
	assertOverlayRejected(t, inventory, inventoryBytes, wrongSource, "source lock")

	nullArrays := valid
	nullArrays.Commands = nil
	nullArrays.Flags = nil
	assertOverlayRejected(t, inventory, inventoryBytes, nullArrays, "commands must be an array")

	unknown := valid
	unknown.Commands = []hostpolicy.CommandReview{syntheticCommandReview("missing.command")}
	assertOverlayRejected(t, inventory, inventoryBytes, unknown, "unknown command id")

	nonExecutable := valid
	for _, command := range inventory.Commands {
		if !command.Executable {
			nonExecutable.Commands = []hostpolicy.CommandReview{syntheticCommandReview(command.ID)}
			break
		}
	}
	assertOverlayRejected(t, inventory, inventoryBytes, nonExecutable, "cannot replace non-executable")

	duplicate := valid
	duplicate.Commands = []hostpolicy.CommandReview{syntheticCommandReview("apps.list"), syntheticCommandReview("apps.list")}
	assertOverlayRejected(t, inventory, inventoryBytes, duplicate, "duplicate command id")

	unknownFlag := valid
	unknownFlag.Flags = []hostpolicy.FlagReview{{
		CommandID: "apps.list", Name: "missing", Status: hostpolicy.StatusReviewed, Type: "string", TypeSource: "test", Enum: []string{}, Evidence: []string{"test"},
	}}
	assertOverlayRejected(t, inventory, inventoryBytes, unknownFlag, "unknown flag key")

	operationAlias := valid
	operationAlias.Commands = []hostpolicy.CommandReview{syntheticCommandReview("migrate.metadata.pull")}
	assertOverlayRejected(t, inventory, inventoryBytes, operationAlias, "cannot directly review operation alias")

	for _, command := range inventory.Commands {
		for _, commandFlag := range command.Flags {
			if len(commandFlag.Aliases) != 1 {
				continue
			}
			flagAlias := valid
			flagAlias.Flags = []hostpolicy.FlagReview{{
				CommandID: command.ID, Name: commandFlag.Name, Status: hostpolicy.StatusReviewed,
				Type: "string", TypeSource: "test", Enum: []string{}, Evidence: []string{"test"},
			}}
			assertOverlayRejected(t, inventory, inventoryBytes, flagAlias, "cannot directly review flag alias")
			goto flagAliasChecked
		}
	}
	t.Fatal("locked inventory contains no source flag alias")
flagAliasChecked:

	invalidPermission := valid
	invalidPermission.Commands = []hostpolicy.CommandReview{syntheticCommandReview("apps.list")}
	invalidPermission.Commands[0].RequiredPermission = "asc:not-real"
	assertOverlayRejected(t, inventory, inventoryBytes, invalidPermission, "invalid required_permission")

	for name, labels := range map[string][]string{
		"blank":            {"R0", " "},
		"missing primary":  {"provider_read"},
		"multiple primary": {"R0", "R1"},
	} {
		t.Run("risk "+name, func(t *testing.T) {
			invalidRisk := valid
			invalidRisk.Commands = []hostpolicy.CommandReview{syntheticCommandReview("apps.list")}
			invalidRisk.Commands[0].RiskLabels = labels
			assertOverlayRejected(t, inventory, inventoryBytes, invalidRisk, "risk")
		})
	}

	executableGroup := valid
	executableGroup.Commands = []hostpolicy.CommandReview{syntheticCommandReview("apps.list")}
	executableGroup.Commands[0].Category = hostpolicy.CategoryGroupOnly
	executableGroup.Commands[0].CredentialType = hostpolicy.CredentialNone
	executableGroup.Commands[0].Executor = hostpolicy.ExecutorNone
	assertOverlayRejected(t, inventory, inventoryBytes, executableGroup, "cannot use category")

	unavailable := valid
	unavailable.Commands = []hostpolicy.CommandReview{syntheticCommandReview("apps.list")}
	unavailable.Commands[0].Category = hostpolicy.CategoryUnavailable
	unavailable.Commands[0].CredentialType = hostpolicy.CredentialNone
	unavailable.Commands[0].Executor = hostpolicy.ExecutorNone
	unavailable.Commands[0].UnavailableReason = nil
	assertOverlayRejected(t, inventory, inventoryBytes, unavailable, "no unavailable_reason")

	for name, mutated := range map[string][]byte{
		"duplicate key": bytes.Replace(validBytes, []byte("  \"schema_version\": 1,\n"), []byte("  \"schema_version\": 1,\n  \"schema_version\": 1,\n"), 1),
		"case variant":  bytes.Replace(validBytes, []byte("\"schema_version\""), []byte("\"SCHEMA_VERSION\""), 1),
		"whitespace":    append([]byte("\n"), validBytes...),
		"trailing data": append(append([]byte{}, validBytes...), []byte("{}")...),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := hostpolicy.BuildLockedWithOverlay(inventory, inventoryBytes, mutated); err == nil {
				t.Fatal("BuildLockedWithOverlay accepted non-canonical overlay bytes")
			}
		})
	}
}

func TestValidateRejectsAliasSelfReferenceAndCycles(t *testing.T) {
	source := hostpolicy.SourceFromManifest(manifest.LockedSource())
	digest := strings.Repeat("a", 64)
	alphaTarget := "beta"
	betaTarget := "alpha"
	document := hostpolicy.Document{
		SchemaVersion:  hostpolicy.SchemaVersion,
		Source:         source,
		ManifestSHA256: digest,
		Commands: []hostpolicy.CommandPolicy{
			{
				ID: "alpha", Family: "alpha", CLIPath: "asc alpha", Executable: true, Status: hostpolicy.StatusNeedsReview,
				Aliases: []hostpolicy.Alias{{ID: "alpha", TargetID: "beta", Kind: "test", Evidence: "test"}}, AliasOf: &alphaTarget, Evidence: []string{"test"},
			},
			{
				ID: "beta", Family: "beta", CLIPath: "asc beta", Executable: true, Status: hostpolicy.StatusNeedsReview,
				Aliases: []hostpolicy.Alias{{ID: "beta", TargetID: "alpha", Kind: "test", Evidence: "test"}}, AliasOf: &betaTarget, Evidence: []string{"test"},
			},
		},
		Flags: []hostpolicy.FlagPolicy{},
	}
	if err := hostpolicy.Validate(document, source, digest, false); err == nil || !strings.Contains(err.Error(), "command alias cycle") {
		t.Fatalf("cycle validation error = %v", err)
	}

	self := document
	self.Commands = append([]hostpolicy.CommandPolicy{}, document.Commands[:1]...)
	selfTarget := "alpha"
	self.Commands[0].Aliases = []hostpolicy.Alias{{ID: "alpha", TargetID: "alpha", Kind: "test", Evidence: "test"}}
	self.Commands[0].AliasOf = &selfTarget
	if err := hostpolicy.Validate(self, source, digest, false); err == nil || !strings.Contains(err.Error(), "aliases itself") {
		t.Fatalf("self alias validation error = %v", err)
	}
}

func TestValidateAgainstInventoryRejectsSourceAliasDrift(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	document := mustBuildLocked(t, inventory, inventoryBytes)
	for index := range document.Commands {
		if document.Commands[index].ID != "migrate.metadata" {
			continue
		}
		drifted := "apps"
		document.Commands[index].AliasOf = &drifted
		document.Commands[index].Aliases[0].TargetID = drifted
		break
	}
	if err := hostpolicy.ValidateAgainstInventory(document, inventory, inventoryBytes, false); err == nil || !strings.Contains(err.Error(), "aliases drifted") {
		t.Fatalf("source alias drift error = %v", err)
	}
}

func TestValidateAgainstInventoryRejectsHostInputMetadataDrift(t *testing.T) {
	inventoryBytes := readInventory(t)
	inventory, err := hostpolicy.DecodeInventory(inventoryBytes)
	if err != nil {
		t.Fatalf("decode inventory: %v", err)
	}
	document := mustBuildLocked(t, inventory, inventoryBytes)
	drifted := false
	for index := range document.Flags {
		if document.Flags[index].Behavior == nil {
			continue
		}
		document.Flags[index].Behavior = nil
		drifted = true
		break
	}
	if !drifted {
		t.Fatal("locked inventory contains no host input metadata")
	}
	if err := hostpolicy.ValidateAgainstInventory(document, inventory, inventoryBytes, false); err == nil || !strings.Contains(err.Error(), "policy behavior drifted") {
		t.Fatalf("host input metadata drift error = %v", err)
	}
}

func assertOverlayRejected(t *testing.T, inventory manifest.Inventory, inventoryBytes []byte, overlay hostpolicy.ReviewOverlay, want string) {
	t.Helper()
	data, err := hostpolicy.MarshalReviewOverlay(overlay)
	if err != nil {
		t.Fatalf("marshal invalid overlay: %v", err)
	}
	_, err = hostpolicy.BuildLockedWithOverlay(inventory, inventoryBytes, data)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("overlay error = %v, want %q", err, want)
	}
}

func emptyOverlay(inventory manifest.Inventory, inventoryBytes []byte) hostpolicy.ReviewOverlay {
	return hostpolicy.ReviewOverlay{
		SchemaVersion:  hostpolicy.SchemaVersion,
		Source:         hostpolicy.SourceFromManifest(inventory.Source),
		ManifestSHA256: hostpolicy.ManifestDigest(inventoryBytes),
		Commands:       []hostpolicy.CommandReview{},
		Flags:          []hostpolicy.FlagReview{},
	}
}

func syntheticReviewedOverlay(inventory manifest.Inventory, inventoryBytes []byte) hostpolicy.ReviewOverlay {
	overlay := emptyOverlay(inventory, inventoryBytes)
	for _, command := range inventory.Commands {
		if command.Executable && (command.AliasKind == nil || *command.AliasKind != manifest.AliasKindOperation) {
			overlay.Commands = append(overlay.Commands, syntheticCommandReview(command.ID))
		}
		for _, commandFlag := range command.Flags {
			if len(commandFlag.Aliases) != 0 {
				continue
			}
			overlay.Flags = append(overlay.Flags, hostpolicy.FlagReview{
				CommandID: command.ID, Name: commandFlag.Name, Status: hostpolicy.StatusReviewed,
				Type: "string", TypeSource: "synthetic_test", Required: false, Enum: []string{}, Repeatable: false, Sensitive: false,
				Evidence: []string{"synthetic complete overlay test"},
			})
		}
	}
	return overlay
}

func syntheticCommandReview(id string) hostpolicy.CommandReview {
	return hostpolicy.CommandReview{
		ID: id, Status: hostpolicy.StatusReviewed, Category: hostpolicy.CategoryRenderAPI, CredentialType: hostpolicy.CredentialASCAPI,
		RequiredPermission: "asc:mcp:read", RiskLabels: []string{"R0"}, Executor: hostpolicy.ExecutorRenderAPI,
		FileArtifactBehavior: "none", DryRunSupported: true, ConfirmationRequired: false, IdempotencyBehavior: "not_applicable",
		TimeoutLimit: "1s", OutputLimit: "64KiB", RedactionPolicy: "synthetic_test", Evidence: []string{"synthetic complete overlay test"},
	}
}

func readInventory(t *testing.T) []byte {
	t.Helper()
	return readArtifact(t, "asc-4.10.0.commands.json")
}

func readArtifact(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "manifests", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read inventory %s: %v", path, err)
	}
	return data
}

func mustBuildLocked(t *testing.T, inventory manifest.Inventory, inventoryBytes []byte) hostpolicy.Document {
	t.Helper()
	document, err := hostpolicy.BuildLocked(inventory, inventoryBytes)
	if err != nil {
		t.Fatalf("build locked policy: %v", err)
	}
	return document
}
