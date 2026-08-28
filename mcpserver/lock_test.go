package mcpserver

import "testing"

func TestLockedCatalog(t *testing.T) {
	got := LockedCatalog()
	if got.ASCRelease != "4.10.0" ||
		got.UpstreamCommit != "bdf3f001eb5dfc419f64d70c496c086e2a4d3fcf" ||
		got.ManifestSHA256 != "14a59d791599d82474448e3d48ca5275e7955b7d8e5bd3292729a6c07577ab7a" ||
		got.TagSigned {
		t.Fatalf("LockedCatalog() = %+v", got)
	}
}
