package mcpserver

import "testing"

func TestLockedCatalog(t *testing.T) {
	got := LockedCatalog()
	if got.ASCRelease != "4.10.0" ||
		got.UpstreamCommit != "bdf3f001eb5dfc419f64d70c496c086e2a4d3fcf" ||
		got.ManifestSHA256 != "1caf5a7e7ee6c2aab7fb2fb7e76a52d0825157e9f266ca02f9fee041b66029fe" ||
		got.TagSigned {
		t.Fatalf("LockedCatalog() = %+v", got)
	}
	if got.Policy.SHA256 != "1a72ffe9eff436db2a309b3558939a8b7eb1fc8b4018d985a2d5e620d87262f7" ||
		got.Policy.ReviewedOverlaySHA256 != "de564705acff140e609e5f6c04a841a8870e072baa5ccc407f57fa46825c32c3" ||
		got.Policy.Commands != 1844 || got.Policy.Flags != 8963 ||
		got.Policy.ReviewedCommands != 63 || got.Policy.PendingCommands != 1781 ||
		got.Policy.ReviewedFlags != 2751 || got.Policy.PendingFlags != 6212 {
		t.Fatalf("LockedCatalog().Policy = %+v", got.Policy)
	}
}
