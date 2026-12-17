package upscale

import (
	"strings"
	"testing"
)

func TestSummarizeWorkerStderr(t *testing.T) {
	if got := summarizeWorkerStderr("\n  \n"); got != "" {
		t.Fatalf("blank log should return an empty string; got %q", got)
	}
	got := summarizeWorkerStderr("line one\n\n  line two  \n")
	if got != "line one; line two" {
		t.Fatalf("incorrect summary format: %q", got)
	}
	long := strings.Repeat("a", 300)
	if truncated := summarizeWorkerStderr(long); len([]rune(truncated)) != 240 || !strings.HasSuffix(truncated, "…") {
		t.Fatalf("oversized error should be truncated to 240 characters; len=%d", len([]rune(truncated)))
	}
}
