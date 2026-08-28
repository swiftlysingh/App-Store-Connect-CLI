package shared

import (
	"flag"
	"testing"
)

func TestOutputBindingsRegisterExactHostInputDescriptors(t *testing.T) {
	fs := flag.NewFlagSet("output", flag.ContinueOnError)
	BindOutputFlagsWithAllowed(fs, "render", "json", "Output format", "json", "table")

	selector := HostInputDescriptorFor(fs.Lookup("render"))
	if selector == nil {
		t.Fatal("output selector descriptor = nil")
	}
	if selector.SemanticType != "string" || selector.Required == nil || *selector.Required || selector.Repeatable || selector.Sensitive || selector.Behavior != HostInputOutput {
		t.Fatalf("output selector descriptor = %+v", selector)
	}
	if got, want := len(selector.Enum), 2; got != want || selector.Enum[0] != "json" || selector.Enum[1] != "table" {
		t.Fatalf("output selector enum = %q, want [json table]", selector.Enum)
	}

	pretty := HostInputDescriptorFor(fs.Lookup("pretty"))
	if pretty == nil {
		t.Fatal("pretty descriptor = nil")
	}
	if pretty.SemanticType != "bool" || pretty.Required == nil || *pretty.Required || pretty.Repeatable || pretty.Sensitive || pretty.Behavior != HostInputOutput {
		t.Fatalf("pretty descriptor = %+v", pretty)
	}
	if pretty.Enum == nil || len(pretty.Enum) != 0 {
		t.Fatalf("pretty enum = %#v, want explicit open domain", pretty.Enum)
	}

	plain := fs.String("plain", "", "Plain string")
	if descriptor := HostInputDescriptorFor(fs.Lookup("plain")); descriptor != nil {
		t.Fatalf("unregistered flag descriptor = %+v, want nil", descriptor)
	}
	if *plain != "" {
		t.Fatalf("plain default = %q, want empty", *plain)
	}
}

func TestCloneFlagSetPreservesHostInputDescriptor(t *testing.T) {
	fs := flag.NewFlagSet("canonical", flag.ContinueOnError)
	BindOutputFlagsWithAllowed(fs, "output", "json", "Output format", "json", "table")

	clone := cloneFlagSet(fs)
	for _, name := range []string{"output", "pretty"} {
		original := HostInputDescriptorFor(fs.Lookup(name))
		copied := HostInputDescriptorFor(clone.Lookup(name))
		if original == nil || copied == nil {
			t.Fatalf("%s descriptor original=%+v clone=%+v", name, original, copied)
		}
		if original.SemanticType != copied.SemanticType || original.Required == nil || copied.Required == nil || *original.Required != *copied.Required || original.Repeatable != copied.Repeatable || original.Sensitive != copied.Sensitive || original.Behavior != copied.Behavior {
			t.Fatalf("%s descriptor changed during clone: original=%+v clone=%+v", name, original, copied)
		}
		if len(original.Enum) != len(copied.Enum) {
			t.Fatalf("%s enum changed during clone: original=%q clone=%q", name, original.Enum, copied.Enum)
		}
	}
}

func TestHostInputDescriptorIsDefensiveAndFailClosed(t *testing.T) {
	fs := flag.NewFlagSet("descriptor", flag.ContinueOnError)
	_ = fs.String("value", "", "Value")
	_ = fs.String("unknown", "", "Unknown")
	required := false
	enum := []string{"one", "two"}
	RegisterHostInputDescriptor(fs.Lookup("value"), HostInputDescriptor{
		SemanticType: "string",
		Required:     &required,
		Enum:         enum,
		Behavior:     HostInputProviderInput,
	})
	enum[0] = "mutated"
	required = true
	descriptor := HostInputDescriptorFor(fs.Lookup("value"))
	if descriptor == nil || descriptor.Required == nil || *descriptor.Required || descriptor.Enum[0] != "one" {
		t.Fatalf("stored descriptor = %+v, want immutable registration copy", descriptor)
	}
	descriptor.Enum[0] = "changed"
	*descriptor.Required = true
	stored := HostInputDescriptorFor(fs.Lookup("value"))
	if stored == nil || stored.Required == nil || *stored.Required || stored.Enum[0] != "one" {
		t.Fatalf("stored descriptor mutated through lookup = %+v", stored)
	}

	RegisterHostInputDescriptor(fs.Lookup("unknown"), HostInputDescriptor{
		SemanticType: "string",
		Required:     boolPointerForDescriptorTest(false),
		Enum:         []string{},
		Behavior:     HostInputBehavior("unknown"),
	})
	if descriptor := HostInputDescriptorFor(fs.Lookup("unknown")); descriptor != nil {
		t.Fatalf("unknown behavior descriptor = %+v, want nil", descriptor)
	}
}

func TestManifestDefaultExpressionIsBoundToTheExactFlag(t *testing.T) {
	fs := flag.NewFlagSet("dynamic", flag.ContinueOnError)
	fs.String("start", "2026-07-30", "Start date")
	fs.String("end", "2026-08-29", "End date")

	RegisterManifestDefaultExpression(fs.Lookup("start"), "runtime.today_minus_30_days")
	if got, ok := ManifestDefaultExpressionFor(fs.Lookup("start")); !ok || got != "runtime.today_minus_30_days" {
		t.Fatalf("start expression = %q, %t", got, ok)
	}
	if _, ok := ManifestDefaultExpressionFor(fs.Lookup("end")); ok {
		t.Fatal("unregistered end flag inherited a manifest default expression")
	}
	RegisterManifestDefaultExpression(fs.Lookup("end"), "invalid expression")
	if _, ok := ManifestDefaultExpressionFor(fs.Lookup("end")); ok {
		t.Fatal("invalid manifest default expression was registered")
	}
}

func boolPointerForDescriptorTest(value bool) *bool {
	return &value
}
