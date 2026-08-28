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
	if got.Policy.SHA256 != "086ac4107b0f591e431378e01d1ee4959f1072523d0a33a41197edd87c42bf0c" ||
		got.Policy.ReviewedOverlaySHA256 != "53d2f729bc8a38f4c4d547114b6267997aca7517c91583eb44af7ec54754aa24" ||
		got.Policy.Commands != 1844 || got.Policy.Flags != 8963 ||
		got.Policy.ReviewedCommands != 61 || got.Policy.PendingCommands != 1783 ||
		got.Policy.ReviewedFlags != 2751 || got.Policy.PendingFlags != 6212 {
		t.Fatalf("LockedCatalog().Policy = %+v", got.Policy)
	}
}
