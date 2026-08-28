package shared

import (
	"flag"
	"slices"
	"sync"
)

// HostInputBehavior states how a known flag participates in a future hosted
// request. The zero value is deliberately unclassified and must not be treated
// as an accepted hosted input.
type HostInputBehavior string

const (
	HostInputUnclassified      HostInputBehavior = ""
	HostInputProviderInput     HostInputBehavior = "provider_input"
	HostInputServerOwned       HostInputBehavior = "server_owned"
	HostInputOutput            HostInputBehavior = "output"
	HostInputPagination        HostInputBehavior = "pagination"
	HostInputCredential        HostInputBehavior = "credential"
	HostInputArtifact          HostInputBehavior = "artifact"
	HostInputWorkspace         HostInputBehavior = "workspace"
	HostInputRawUnavailable    HostInputBehavior = "raw_unavailable"
	HostInputCompatibilityOnly HostInputBehavior = "compatibility_only"
)

// HostInputDescriptor records source facts attached by the code that binds a
// flag. Required is nil when the binding cannot prove unconditional
// requiredness. Enum is always non-nil for a registered descriptor; an empty
// array means the accepted domain is open.
type HostInputDescriptor struct {
	SemanticType string
	Required     *bool
	Enum         []string
	Repeatable   bool
	Sensitive    bool
	Behavior     HostInputBehavior
}

var hostInputDescriptorRegistry sync.Map

// RegisterHostInputDescriptor attaches compiler-owned input metadata to one
// concrete flag. It never decorates flag.Value, so existing flag interfaces
// and parsing behavior stay intact. Invalid and unset behavior values are not
// registered and remain fail-closed.
func RegisterHostInputDescriptor(commandFlag *flag.Flag, descriptor HostInputDescriptor) {
	if commandFlag == nil || descriptor.SemanticType == "" || !descriptor.Behavior.classified() {
		return
	}
	hostInputDescriptorRegistry.Store(commandFlag, cloneHostInputDescriptor(descriptor))
}

// HostInputDescriptorFor returns only metadata explicitly registered for this
// exact flag. It does not inspect a flag name, help text, or value type.
func HostInputDescriptorFor(commandFlag *flag.Flag) *HostInputDescriptor {
	if commandFlag == nil {
		return nil
	}
	value, ok := hostInputDescriptorRegistry.Load(commandFlag)
	if !ok {
		return nil
	}
	descriptor, ok := value.(HostInputDescriptor)
	if !ok || !descriptor.Behavior.classified() || descriptor.SemanticType == "" {
		return nil
	}
	copy := cloneHostInputDescriptor(descriptor)
	return &copy
}

func (behavior HostInputBehavior) classified() bool {
	switch behavior {
	case HostInputProviderInput,
		HostInputServerOwned,
		HostInputOutput,
		HostInputPagination,
		HostInputCredential,
		HostInputArtifact,
		HostInputWorkspace,
		HostInputRawUnavailable,
		HostInputCompatibilityOnly:
		return true
	default:
		return false
	}
}

func cloneHostInputDescriptor(descriptor HostInputDescriptor) HostInputDescriptor {
	copy := descriptor
	if descriptor.Required != nil {
		required := *descriptor.Required
		copy.Required = &required
	}
	copy.Enum = slices.Clone(descriptor.Enum)
	if copy.Enum == nil {
		copy.Enum = []string{}
	}
	return copy
}

func optionalHostInputRequired(value bool) *bool {
	return &value
}
