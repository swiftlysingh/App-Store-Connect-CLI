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
	if got.Policy.SHA256 != "3f5545c025a277703dab7804b3ac146c6af5cd25bc9622cd6db26a8568de0147" ||
		got.Policy.ReviewedOverlaySHA256 != "c1d46f9eb1602017c80bdc4a32bf4440f1d86700c392d5f5561bd1d6f57c5a18" ||
		got.Policy.Commands != 1844 || got.Policy.Flags != 8963 ||
		got.Policy.ReviewedCommands != 54 || got.Policy.PendingCommands != 1790 ||
		got.Policy.ReviewedFlags != 0 || got.Policy.PendingFlags != 8963 {
		t.Fatalf("LockedCatalog().Policy = %+v", got.Policy)
	}
}
