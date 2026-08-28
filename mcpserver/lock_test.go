package mcpserver

import "testing"

func TestLockedCatalog(t *testing.T) {
	got := LockedCatalog()
	if got.ASCRelease != "4.10.0" ||
		got.UpstreamCommit != "bdf3f001eb5dfc419f64d70c496c086e2a4d3fcf" ||
		got.ManifestSHA256 != "350fa118539fc8b828d3ba47866d40722239a182777d3e3995d8ca8065b5bc8f" ||
		got.TagSigned {
		t.Fatalf("LockedCatalog() = %+v", got)
	}
	if got.Policy.SHA256 != "a61f7119daa2d6454d9c5694680cd16f14167211c37fe850aedafc1f6468e741" ||
		got.Policy.ReviewedOverlaySHA256 != "e3e7ac10ebe478bfa7d0e977420c8340149dad8552fe4f7bc32faa3c3424cbc0" ||
		got.Policy.Commands != 1844 || got.Policy.Flags != 8963 ||
		got.Policy.ReviewedCommands != 51 || got.Policy.PendingCommands != 1793 ||
		got.Policy.ReviewedFlags != 0 || got.Policy.PendingFlags != 8963 {
		t.Fatalf("LockedCatalog().Policy = %+v", got.Policy)
	}
}
