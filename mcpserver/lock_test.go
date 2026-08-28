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
	if got.Policy.SHA256 != "6b90651b5bdcf0f43e073c29b6531b5f6eaf78cce325f1c5d28ae12ba09180bd" ||
		got.Policy.ReviewedOverlaySHA256 != "699623908029c5187b03eeeeccd5a761c9c1e04601ee3751849822b8299ef84d" ||
		got.Policy.Commands != 1844 || got.Policy.Flags != 8963 ||
		got.Policy.ReviewedCommands != 55 || got.Policy.PendingCommands != 1789 ||
		got.Policy.ReviewedFlags != 2751 || got.Policy.PendingFlags != 6212 {
		t.Fatalf("LockedCatalog().Policy = %+v", got.Policy)
	}
}
