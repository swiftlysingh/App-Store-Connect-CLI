package mcpserver

import (
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/hostpolicylock"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/manifest"
)

// PolicyLock identifies the generated hosted-policy artifact, its authoritative
// reviewed overlay, and the visible pending-review state. It is readiness
// metadata only; callers still need the strict execution policy loader.
type PolicyLock struct {
	SHA256                string
	ReviewedOverlaySHA256 string
	Commands              int
	Flags                 int
	ReviewedCommands      int
	PendingCommands       int
	ReviewedFlags         int
	PendingFlags          int
}

// CatalogLock identifies the reviewed ASC source, generated command inventory,
// and hosted-policy state compiled into this MCP package. The upstream tag is
// unsigned.
type CatalogLock struct {
	ASCRelease     string
	UpstreamCommit string
	ManifestSHA256 string
	TagSigned      bool
	Policy         PolicyLock
}

// LockedCatalog returns the immutable source and catalog lock for this build.
func LockedCatalog() CatalogLock {
	source := manifest.LockedSource()
	return CatalogLock{
		ASCRelease:     source.Release,
		UpstreamCommit: source.UpstreamCommit,
		ManifestSHA256: manifest.CommandManifestSHA256,
		TagSigned:      source.TagSigned,
		Policy: PolicyLock{
			SHA256:                hostpolicylock.PolicySHA256,
			ReviewedOverlaySHA256: hostpolicylock.ReviewedOverlaySHA256,
			Commands:              hostpolicylock.Commands,
			Flags:                 hostpolicylock.Flags,
			ReviewedCommands:      hostpolicylock.ReviewedCommands,
			PendingCommands:       hostpolicylock.PendingCommands,
			ReviewedFlags:         hostpolicylock.ReviewedFlags,
			PendingFlags:          hostpolicylock.PendingFlags,
		},
	}
}
