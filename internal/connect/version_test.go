package connect

import (
	"strings"
	"testing"
)

// 没用 ldflags 设版本号时取依赖的模块版本，设了的照用。
func TestEmbeddedShikiVersion(t *testing.T) {
	if got := embeddedShikiVersion("dev"); got == "dev" || !strings.HasPrefix(got, "v") {
		t.Fatalf("没设版本号时得到 %q", got)
	}
	if got := embeddedShikiVersion("v1.2.3"); got != "v1.2.3" {
		t.Fatalf("设了版本号却被换成 %q", got)
	}
}
