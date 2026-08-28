package manifest_test

import (
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/peterbourgon/ff/v3/ffcli"

	asccommand "github.com/rudrankriyam/App-Store-Connect-CLI/cmd"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/cli/shared"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/manifest"
)

func TestLockedSource(t *testing.T) {
	got := manifest.LockedSource()
	if got.Release != "4.10.0" ||
		got.UpstreamCommit != "bdf3f001eb5dfc419f64d70c496c086e2a4d3fcf" ||
		got.UpstreamGo != "1.26.6" ||
		got.LinuxAMD64SHA256 != "c0881f21d0bd7ab53465cd08e92b091a0fd44bd1a2d9cc07a13bd5ee06a5f744" ||
		got.LinuxARM64SHA256 != "9c908776f44febe08a8e84f9c7fa72bbdcc184ca99889c100f5cb36776949598" ||
		got.TagSigned {
		t.Fatalf("source lock = %+v, want reviewed ASC 4.10.0 unsigned release lock", got)
	}
}

func TestCommandManifestDigestLock(t *testing.T) {
	contents, err := os.ReadFile("../../manifests/asc-4.10.0.commands.json")
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprintf("%x", sha256.Sum256(contents))
	if got != manifest.CommandManifestSHA256 {
		t.Fatalf("command manifest SHA-256 = %s, want %s", got, manifest.CommandManifestSHA256)
	}
}

func TestBuildRealRootPinsFullInventoryShape(t *testing.T) {
	inventory := manifest.Build(asccommand.RootCommand(manifest.Release), manifest.LockedSource())
	if got, want := len(inventory.Commands), 1844; got != want {
		t.Fatalf("command count = %d, want %d", got, want)
	}

	tests := []struct {
		id        string
		lifecycle manifest.Lifecycle
		visible   bool
	}{
		{id: "root", lifecycle: manifest.LifecycleStable, visible: true},
		{id: "apps.list", lifecycle: manifest.LifecycleStable, visible: true},
		{id: "ads.v5", lifecycle: manifest.LifecycleDeprecated, visible: false},
		{id: "migrate.metadata", lifecycle: manifest.LifecycleCompatibilityAlias, visible: false},
		{id: "age-rating.audit", lifecycle: manifest.LifecycleExperimental, visible: true},
	}
	for _, test := range tests {
		t.Run(test.id, func(t *testing.T) {
			command := commandByID(t, inventory, test.id)
			if command.Lifecycle != test.lifecycle || command.Visible != test.visible {
				t.Fatalf("command = %+v, want lifecycle %q and visible %t", command, test.lifecycle, test.visible)
			}
		})
	}
	aliases := make([]string, 0)
	for _, command := range inventory.Commands {
		for _, target := range command.Aliases {
			aliases = append(aliases, command.ID+"->"+target)
		}
	}
	if got, want := strings.Join(aliases, ","), "migrate.metadata->metadata,migrate.metadata.pull->metadata.pull,migrate.metadata.push->metadata.push,migrate.metadata.validate->metadata.validate"; got != want {
		t.Fatalf("source command aliases = %q, want %q", got, want)
	}
	if command := commandByID(t, inventory, "migrate.metadata"); command.AliasKind == nil || *command.AliasKind != manifest.AliasKindSubtree {
		t.Fatalf("migrate.metadata alias kind = %v, want subtree", command.AliasKind)
	}
	if command := commandByID(t, inventory, "migrate.metadata.pull"); command.AliasKind == nil || *command.AliasKind != manifest.AliasKindOperation {
		t.Fatalf("migrate.metadata.pull alias kind = %v, want operation", command.AliasKind)
	}
}

func TestBuildRealRootPinsHostInputDescriptorCounts(t *testing.T) {
	inventory := manifest.Build(asccommand.RootCommand(manifest.Release), manifest.LockedSource())
	counts := map[string]int{}
	for _, command := range inventory.Commands {
		for _, commandFlag := range command.Flags {
			if commandFlag.Behavior == nil {
				continue
			}
			counts[*commandFlag.Behavior]++
		}
	}
	if got, want := counts["output"], 2745; got != want {
		t.Fatalf("output descriptor count = %d, want %d", got, want)
	}
	if got, want := counts["compatibility_only"], 6; got != want {
		t.Fatalf("compatibility-only descriptor count = %d, want %d", got, want)
	}
	if got, want := counts["output"]+counts["compatibility_only"], 2751; got != want {
		t.Fatalf("host input descriptor count = %d, want %d", got, want)
	}
	if len(counts) != 2 {
		t.Fatalf("host input behaviors = %#v, want only output and compatibility_only", counts)
	}
}

func TestBuildRealRootUsesStableRuntimeDateDefaults(t *testing.T) {
	inventory := manifest.Build(asccommand.RootCommand(manifest.Release), manifest.LockedSource())
	for _, commandID := range []string{"web.xcode-cloud.usage.days", "web.xcode-cloud.usage.workflows"} {
		command := commandByID(t, inventory, commandID)
		if got := flagByName(t, command, "start").Default; got != "runtime.today_minus_30_days" {
			t.Fatalf("%s --start default = %q", commandID, got)
		}
		if got := flagByName(t, command, "end").Default; got != "runtime.today" {
			t.Fatalf("%s --end default = %q", commandID, got)
		}
	}
}

func TestBuildWalksAndSortsEveryCommandDeterministically(t *testing.T) {
	root := fixtureRoot(t)

	first, err := manifest.Marshal(manifest.Build(root, manifest.LockedSource()))
	if err != nil {
		t.Fatalf("marshal first inventory: %v", err)
	}
	second, err := manifest.Marshal(manifest.Build(root, manifest.LockedSource()))
	if err != nil {
		t.Fatalf("marshal second inventory: %v", err)
	}
	if string(first) != string(second) {
		t.Fatalf("inventory is not deterministic\nfirst:\n%s\nsecond:\n%s", first, second)
	}
	if !strings.HasSuffix(string(first), "\n") {
		t.Fatalf("inventory is missing trailing newline")
	}

	inventory := manifest.Build(root, manifest.LockedSource())
	gotIDs := make([]string, 0, len(inventory.Commands))
	for _, command := range inventory.Commands {
		gotIDs = append(gotIDs, command.ID)
	}
	wantIDs := []string{
		"root",
		"alpha",
		"alpha.beta",
		"alpha.compat",
		"alpha.old",
		"alpha.removed",
		"flags",
		"zeta",
	}
	if strings.Join(gotIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("command IDs = %v, want %v", gotIDs, wantIDs)
	}

	rootRecord := commandByID(t, inventory, "root")
	if rootRecord.CLIPath != "asc" || !rootRecord.Executable || !rootRecord.ExecutableParent {
		t.Fatalf("root record = %+v, want executable root command", rootRecord)
	}
	if rootRecord.Path == nil || len(rootRecord.Path) != 0 {
		t.Fatalf("root path = %#v, want empty array", rootRecord.Path)
	}
	parent := commandByID(t, inventory, "alpha")
	if parent.CLIPath != "asc alpha" || !parent.Executable || !parent.ExecutableParent {
		t.Fatalf("parent record = %+v, want directly executable parent", parent)
	}
	compat := commandByID(t, inventory, "alpha.compat")
	if got, want := strings.Join(compat.Aliases, ","), "alpha.beta"; got != want {
		t.Fatalf("declared aliases = %q, want %q", got, want)
	}
	if compat.AliasKind == nil || *compat.AliasKind != manifest.AliasKindOperation {
		t.Fatalf("declared alias kind = %v, want operation", compat.AliasKind)
	}
	if err := manifest.ValidateSourceAliases(inventory); err != nil {
		t.Fatalf("validate declared aliases: %v", err)
	}
}

func TestBuildClassifiesOnlyExplicitLifecycleAndReplacementGuidance(t *testing.T) {
	inventory := manifest.Build(fixtureRoot(t), manifest.LockedSource())

	tests := []struct {
		id          string
		lifecycle   manifest.Lifecycle
		visible     bool
		replacement string
	}{
		{id: "alpha", lifecycle: manifest.LifecycleStable, visible: true},
		{id: "alpha.beta", lifecycle: manifest.LifecycleExperimental, visible: true},
		{id: "alpha.compat", lifecycle: manifest.LifecycleCompatibilityAlias, visible: false, replacement: "asc alpha beta"},
		{id: "alpha.old", lifecycle: manifest.LifecycleDeprecated, visible: false, replacement: "asc alpha beta"},
		{id: "alpha.removed", lifecycle: manifest.LifecycleRemoved, visible: false},
	}
	for _, test := range tests {
		t.Run(test.id, func(t *testing.T) {
			command := commandByID(t, inventory, test.id)
			if command.Lifecycle != test.lifecycle {
				t.Fatalf("lifecycle = %q, want %q", command.Lifecycle, test.lifecycle)
			}
			if command.Visible != test.visible {
				t.Fatalf("visible = %t, want %t", command.Visible, test.visible)
			}
			if test.replacement == "" {
				if command.Replacement != nil {
					t.Fatalf("replacement = %q, want nil", *command.Replacement)
				}
				return
			}
			if command.Replacement == nil || *command.Replacement != test.replacement {
				t.Fatalf("replacement = %v, want %q", command.Replacement, test.replacement)
			}
		})
	}
}

func TestBuildRecordsFlagEvidenceAndLeavesUnknownMetadataNull(t *testing.T) {
	inventory := manifest.Build(fixtureRoot(t), manifest.LockedSource())
	command := commandByID(t, inventory, "flags")

	gotNames := make([]string, 0, len(command.Flags))
	for _, commandFlag := range command.Flags {
		gotNames = append(gotNames, commandFlag.Name)
	}
	wantNames := []string{"count", "enabled", "hidden-old", "name", "opaque", "tags", "timeout"}
	if strings.Join(gotNames, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("flag names = %v, want %v", gotNames, wantNames)
	}

	tests := []struct {
		name       string
		semantic   string
		takesValue bool
		visible    bool
		deprecated bool
	}{
		{name: "enabled", semantic: "bool", takesValue: false, visible: true},
		{name: "name", semantic: "string", takesValue: true, visible: true},
		{name: "count", semantic: "int", takesValue: true, visible: true},
		{name: "timeout", semantic: "duration", takesValue: true, visible: true},
		{name: "tags", semantic: "string_slice", takesValue: true, visible: true},
		{name: "opaque", semantic: "", takesValue: true, visible: true},
		{name: "hidden-old", semantic: "", takesValue: true, visible: false, deprecated: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			commandFlag := flagByName(t, command, test.name)
			if test.name == "hidden-old" {
				if got := strings.Join(commandFlag.Aliases, ","); got != "name" {
					t.Fatalf("flag aliases = %q, want name", got)
				}
			} else if len(commandFlag.Aliases) != 0 {
				t.Fatalf("flag aliases = %v, want none", commandFlag.Aliases)
			}
			if test.semantic == "" {
				if commandFlag.SemanticType != nil {
					t.Fatalf("semantic type = %q, want nil", *commandFlag.SemanticType)
				}
			} else if commandFlag.SemanticType == nil || *commandFlag.SemanticType != test.semantic {
				t.Fatalf("semantic type = %v, want %q", commandFlag.SemanticType, test.semantic)
			}
			if commandFlag.TakesValue != test.takesValue {
				t.Fatalf("takes value = %t, want %t", commandFlag.TakesValue, test.takesValue)
			}
			if commandFlag.Visible != test.visible {
				t.Fatalf("visible = %t, want %t", commandFlag.Visible, test.visible)
			}
			if commandFlag.Deprecated != test.deprecated {
				t.Fatalf("deprecated = %t, want %t", commandFlag.Deprecated, test.deprecated)
			}
			if commandFlag.Required != nil || commandFlag.Enum != nil || commandFlag.Repeatable != nil || commandFlag.Sensitive != nil || commandFlag.Behavior != nil {
				t.Fatalf("unproven metadata = %+v, want null fields", commandFlag)
			}
		})
	}
	if command.Policy.Status != manifest.ClassificationUnclassified || command.Policy.CredentialType != nil || command.Policy.Executor != nil || command.Policy.RiskLabels != nil {
		t.Fatalf("policy = %+v, want unclassified null policy", command.Policy)
	}
}

func TestBuildRecordsRegisteredHostInputMetadata(t *testing.T) {
	flags := flag.NewFlagSet("outputs", flag.ContinueOnError)
	shared.BindOutputFlagsWithAllowed(flags, "output", "json", "Output format", "json", "table")
	shared.BindDeprecatedStringFlagAlias(flags, "legacy-output", "output")

	canonical := &ffcli.Command{Name: "canonical", FlagSet: flags, Exec: noOp}
	compatibility := shared.DeprecatedAliasLeafCommand(canonical, "legacy", "asc legacy", "asc canonical", "legacy warning")
	root := &ffcli.Command{Name: "asc", Subcommands: []*ffcli.Command{canonical, compatibility}}
	inventory := manifest.Build(root, manifest.LockedSource())

	canonicalOutput := flagByName(t, commandByID(t, inventory, "canonical"), "output")
	assertOutputDescriptor(t, canonicalOutput, "output")

	canonicalPretty := flagByName(t, commandByID(t, inventory, "canonical"), "pretty")
	assertPrettyDescriptor(t, canonicalPretty, "output")

	flagAlias := flagByName(t, commandByID(t, inventory, "canonical"), "legacy-output")
	assertOutputDescriptor(t, flagAlias, "compatibility_only")
	if got, want := strings.Join(flagAlias.Aliases, ","), "output"; got != want {
		t.Fatalf("flag alias targets = %q, want %q", got, want)
	}

	legacyOutput := flagByName(t, commandByID(t, inventory, "legacy"), "output")
	assertOutputDescriptor(t, legacyOutput, "compatibility_only")
	if descriptor := legacyOutput.Behavior; descriptor == nil || *descriptor != "compatibility_only" {
		t.Fatalf("compatibility command output behavior = %v, want compatibility_only", descriptor)
	}
}

func TestBuildCheckedRejectsDescriptorGetterTypeDrift(t *testing.T) {
	flags := flag.NewFlagSet("typed", flag.ContinueOnError)
	flags.Bool("enabled", false, "Enable")
	shared.RegisterHostInputDescriptor(flags.Lookup("enabled"), shared.HostInputDescriptor{
		SemanticType: "string",
		Required:     boolPointer(false),
		Enum:         []string{},
		Behavior:     shared.HostInputOutput,
	})
	root := &ffcli.Command{Name: "asc", Subcommands: []*ffcli.Command{{Name: "typed", FlagSet: flags, Exec: noOp}}}

	_, err := manifest.BuildChecked(root, manifest.LockedSource())
	if err == nil || !strings.Contains(err.Error(), "disagrees with flag.Getter") {
		t.Fatalf("BuildChecked() error = %v, want getter agreement failure", err)
	}
}

func TestValidateSourceAliasesRejectsSelfReferencesCyclesAndUnknownTargets(t *testing.T) {
	operation := manifest.AliasKindOperation
	base := manifest.Inventory{Commands: []manifest.Command{
		{ID: "alpha", Aliases: []string{"beta"}, AliasKind: &operation, Executable: true},
		{ID: "beta", Aliases: []string{"alpha"}, AliasKind: &operation, Executable: true},
	}}
	if err := manifest.ValidateSourceAliases(base); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("cycle error = %v", err)
	}
	base.Commands[1].Aliases = []string{}
	base.Commands[1].AliasKind = nil
	base.Commands[0].Aliases = []string{"alpha"}
	if err := manifest.ValidateSourceAliases(base); err == nil || !strings.Contains(err.Error(), "aliases itself") {
		t.Fatalf("self alias error = %v", err)
	}
	base.Commands[0].Aliases = []string{"missing"}
	if err := manifest.ValidateSourceAliases(base); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("unknown alias error = %v", err)
	}
}

func TestValidateSourceAliasesRejectsFlagSelfReferencesCyclesAndUnknownTargets(t *testing.T) {
	base := manifest.Inventory{Commands: []manifest.Command{{
		ID:      "alpha",
		Aliases: []string{},
		Flags: []manifest.Flag{
			{Name: "old", Aliases: []string{"new"}},
			{Name: "new", Aliases: []string{"old"}},
		},
	}}}
	if err := manifest.ValidateSourceAliases(base); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("cycle error = %v", err)
	}
	base.Commands[0].Flags[1].Aliases = []string{}
	base.Commands[0].Flags[0].Aliases = []string{"old"}
	if err := manifest.ValidateSourceAliases(base); err == nil || !strings.Contains(err.Error(), "aliases itself") {
		t.Fatalf("self alias error = %v", err)
	}
	base.Commands[0].Flags[0].Aliases = []string{"missing"}
	if err := manifest.ValidateSourceAliases(base); err == nil || !strings.Contains(err.Error(), "unknown flag") {
		t.Fatalf("unknown alias error = %v", err)
	}
}

func fixtureRoot(t *testing.T) *ffcli.Command {
	t.Helper()
	flags := flag.NewFlagSet("flags", flag.ContinueOnError)
	flags.Bool("enabled", false, "Enable output")
	flags.String("name", "default", "Display name")
	flags.Int("count", 3, "Count")
	flags.Duration("timeout", 5*time.Second, "Timeout")
	var tags stringSliceValue
	flags.Var(&tags, "tags", "Repeatable tags")
	var opaque opaqueValue
	flags.Var(&opaque, "opaque", "Custom value")
	shared.BindDeprecatedStringFlagAlias(flags, "hidden-old", "name")
	compat := shared.RegisterCommandAlias(&ffcli.Command{
		Name:      "compat",
		ShortHelp: "Compatibility alias: use `asc alpha beta`.",
		Exec:      noOp,
	}, "asc alpha beta")

	return &ffcli.Command{
		Name:       "asc",
		ShortUsage: "asc <subcommand>",
		FlagSet:    flag.NewFlagSet("asc", flag.ContinueOnError),
		Exec:       noOp,
		Subcommands: []*ffcli.Command{
			{Name: "zeta", ShortHelp: "Stable leaf", Exec: noOp},
			{
				Name:      "alpha",
				ShortHelp: "Stable executable parent",
				Exec:      noOp,
				Subcommands: []*ffcli.Command{
					{Name: "removed", ShortHelp: "REMOVED: use asc alpha beta", Exec: noOp},
					{Name: "old", ShortHelp: "DEPRECATED: use `asc alpha beta`.", Exec: noOp},
					compat,
					{Name: "beta", ShortHelp: "Experimental leaf.", Exec: noOp},
				},
			},
			{Name: "flags", ShortHelp: "Flag evidence", FlagSet: flags, Exec: noOp},
		},
	}
}

func commandByID(t *testing.T, inventory manifest.Inventory, id string) manifest.Command {
	t.Helper()
	for _, command := range inventory.Commands {
		if command.ID == id {
			return command
		}
	}
	t.Fatalf("command %q not found", id)
	return manifest.Command{}
}

func flagByName(t *testing.T, command manifest.Command, name string) manifest.Flag {
	t.Helper()
	for _, commandFlag := range command.Flags {
		if commandFlag.Name == name {
			return commandFlag
		}
	}
	t.Fatalf("flag %q not found", name)
	return manifest.Flag{}
}

func assertOutputDescriptor(t *testing.T, commandFlag manifest.Flag, behavior string) {
	t.Helper()
	if commandFlag.SemanticType == nil || *commandFlag.SemanticType != "string" || commandFlag.Required == nil || *commandFlag.Required || commandFlag.Repeatable == nil || *commandFlag.Repeatable || commandFlag.Sensitive == nil || *commandFlag.Sensitive || commandFlag.Behavior == nil || *commandFlag.Behavior != behavior {
		t.Fatalf("output descriptor = %+v, want behavior %q", commandFlag, behavior)
	}
	if got, want := strings.Join(commandFlag.Enum, ","), "json,table"; got != want {
		t.Fatalf("output enum = %q, want %q", got, want)
	}
}

func assertPrettyDescriptor(t *testing.T, commandFlag manifest.Flag, behavior string) {
	t.Helper()
	if commandFlag.SemanticType == nil || *commandFlag.SemanticType != "bool" || commandFlag.Required == nil || *commandFlag.Required || commandFlag.Repeatable == nil || *commandFlag.Repeatable || commandFlag.Sensitive == nil || *commandFlag.Sensitive || commandFlag.Behavior == nil || *commandFlag.Behavior != behavior {
		t.Fatalf("pretty descriptor = %+v, want behavior %q", commandFlag, behavior)
	}
	if commandFlag.Enum == nil || len(commandFlag.Enum) != 0 {
		t.Fatalf("pretty enum = %#v, want explicit open domain", commandFlag.Enum)
	}
}

func boolPointer(value bool) *bool {
	return &value
}

func noOp(context.Context, []string) error { return nil }

type stringSliceValue []string

func (v *stringSliceValue) String() string { return strings.Join(*v, ",") }

func (v *stringSliceValue) Set(value string) error {
	*v = append(*v, value)
	return nil
}

func (v *stringSliceValue) Get() any { return []string(*v) }

type opaqueValue string

func (v *opaqueValue) String() string { return string(*v) }

func (v *opaqueValue) Set(value string) error {
	*v = opaqueValue(value)
	return nil
}
