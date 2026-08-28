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
	if got.Policy.SHA256 != "8483b085ff03c6d1b188bfedf6caa16927fd2acaf2e3d15099a25bcfb0385cad" ||
		got.Policy.ReviewedOverlaySHA256 != "3bc4708e69fb55060028ade14b241dc2f3801f533b9494413888e107d4a9e291" ||
		got.Policy.Commands != 1844 || got.Policy.Flags != 8963 ||
		got.Policy.ReviewedCommands != 56 || got.Policy.PendingCommands != 1788 ||
		got.Policy.ReviewedFlags != 2751 || got.Policy.PendingFlags != 6212 {
		t.Fatalf("LockedCatalog().Policy = %+v", got.Policy)
	}
}
