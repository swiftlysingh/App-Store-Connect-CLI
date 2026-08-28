package shared

import (
	"testing"

	"github.com/peterbourgon/ff/v3/ffcli"
)

func TestDeprecatedAliasLeafCommandDeclaresCanonicalPath(t *testing.T) {
	alias := DeprecatedAliasLeafCommand(
		&ffcli.Command{Name: "canonical"},
		"legacy",
		"asc parent legacy",
		" asc parent canonical ",
		"test warning",
	)
	target, kind, ok := CommandAliasTarget(alias)
	if !ok || target != "asc parent canonical" || kind != CommandAliasOperation {
		t.Fatalf("CommandAliasTarget() = %q, %q, %t; want asc parent canonical, operation, true", target, kind, ok)
	}
}

func TestRegisterCommandAliasDoesNotInferEmptyTarget(t *testing.T) {
	command := RegisterCommandAlias(&ffcli.Command{Name: "legacy"}, "  ")
	if target, kind, ok := CommandAliasTarget(command); ok || target != "" || kind != "" {
		t.Fatalf("CommandAliasTarget() = %q, %q, %t; want empty, empty, false", target, kind, ok)
	}
}

func TestRegisterCommandSubtreeAliasDeclaresKind(t *testing.T) {
	command := RegisterCommandSubtreeAlias(&ffcli.Command{Name: "legacy"}, "asc canonical")
	target, kind, ok := CommandAliasTarget(command)
	if !ok || target != "asc canonical" || kind != CommandAliasSubtree {
		t.Fatalf("CommandAliasTarget() = %q, %q, %t; want asc canonical, subtree, true", target, kind, ok)
	}
}
