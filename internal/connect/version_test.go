package connect

import (
	"strings"
	"testing"
)

// Use the dependency module version unless an explicit version was set through ldflags.
func TestEmbeddedShikiVersion(t *testing.T) {
	if got := embeddedShikiVersion("dev"); got == "dev" || !strings.HasPrefix(got, "v") {
		t.Fatalf("Version without an override = %q", got)
	}
	if got := embeddedShikiVersion("v1.2.3"); got != "v1.2.3" {
		t.Fatalf("Explicit version was replaced with %q", got)
	}
}
