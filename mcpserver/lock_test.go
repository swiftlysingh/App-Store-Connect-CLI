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
	if got.Policy.SHA256 != "488378b469d6c87943e22acf27780247dca98bed2d12157432f78ead371e2489" ||
		got.Policy.ReviewedOverlaySHA256 != "2c8623d1097c6849055f23f38c8bfb641d2abd9311110365a44a67e15c43a146" ||
		got.Policy.Commands != 1844 || got.Policy.Flags != 8963 ||
		got.Policy.ReviewedCommands != 55 || got.Policy.PendingCommands != 1789 ||
		got.Policy.ReviewedFlags != 0 || got.Policy.PendingFlags != 8963 {
		t.Fatalf("LockedCatalog().Policy = %+v", got.Policy)
	}
}
