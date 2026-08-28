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
	if got.Policy.SHA256 != "96cae51bf780547d4be090e8c4be6ab7800b2cfea1e0cef48abee010803b2a8f" ||
		got.Policy.ReviewedOverlaySHA256 != "145431a936839982b7388821d617e6f49ad84fd15a75e8d2561cc94eb01d3c6c" ||
		got.Policy.Commands != 1844 || got.Policy.Flags != 8963 ||
		got.Policy.ReviewedCommands != 58 || got.Policy.PendingCommands != 1786 ||
		got.Policy.ReviewedFlags != 2751 || got.Policy.PendingFlags != 6212 {
		t.Fatalf("LockedCatalog().Policy = %+v", got.Policy)
	}
}
