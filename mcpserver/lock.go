package mcpserver

import "github.com/rudrankriyam/App-Store-Connect-CLI/internal/manifest"

// CatalogLock identifies the reviewed ASC source and generated command
// inventory compiled into this MCP package. The upstream tag is unsigned.
type CatalogLock struct {
	ASCRelease     string
	UpstreamCommit string
	ManifestSHA256 string
	TagSigned      bool
}

// LockedCatalog returns the immutable source and catalog lock for this build.
func LockedCatalog() CatalogLock {
	source := manifest.LockedSource()
	return CatalogLock{
		ASCRelease:     source.Release,
		UpstreamCommit: source.UpstreamCommit,
		ManifestSHA256: manifest.CommandManifestSHA256,
		TagSigned:      source.TagSigned,
	}
}
