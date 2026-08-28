package mcpserver

import "testing"

func TestLockedCatalog(t *testing.T) {
	got := LockedCatalog()
	if got.ASCRelease != "4.10.0" ||
		got.UpstreamCommit != "bdf3f001eb5dfc419f64d70c496c086e2a4d3fcf" ||
		got.ManifestSHA256 != "cf3f647eb8c07afc1195810d01bcb69e33f2defeed7696ba52cbe36074d35265" ||
		got.TagSigned {
		t.Fatalf("LockedCatalog() = %+v", got)
	}
	if got.Policy.SHA256 != "61546e5267a52c98e3acd1ba33243154d1b325cb31a3bff7839686f56c0f8ba6" ||
		got.Policy.ReviewedOverlaySHA256 != "7d65c5e041cb3046e3d147297c2620252efcfaf0f49c8329befdbe071c4cc0b9" ||
		got.Policy.Commands != 1844 || got.Policy.Flags != 8963 ||
		got.Policy.ReviewedCommands != 51 || got.Policy.PendingCommands != 1793 ||
		got.Policy.ReviewedFlags != 0 || got.Policy.PendingFlags != 8963 {
		t.Fatalf("LockedCatalog().Policy = %+v", got.Policy)
	}
}
