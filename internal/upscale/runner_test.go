package upscale

import (
	"strings"
	"testing"
)

func TestSummarizeWorkerStderr(t *testing.T) {
	if got := summarizeWorkerStderr("\n  \n"); got != "" {
		t.Fatalf("空白日志应返回空串，实际 %q", got)
	}
	got := summarizeWorkerStderr("line one\n\n  line two  \n")
	if got != "line one; line two" {
		t.Fatalf("摘要格式不对：%q", got)
	}
	long := strings.Repeat("a", 300)
	if truncated := summarizeWorkerStderr(long); len([]rune(truncated)) != 240 || !strings.HasSuffix(truncated, "…") {
		t.Fatalf("超长错误应截断到 240 字符：len=%d", len([]rune(truncated)))
	}
}
