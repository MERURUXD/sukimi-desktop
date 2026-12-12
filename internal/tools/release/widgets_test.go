package main

import (
	"slices"
	"strings"
	"testing"
)

func TestMacArches(t *testing.T) {
	for in, want := range map[string][]string{
		"darwin/arm64":                   {"arm64"},
		"darwin/universal":               {"arm64", "x86_64"},
		"windows/amd64":                  nil,
		"darwin/arm64, darwin/universal": {"arm64", "x86_64"},
	} {
		if got := macArches(in); !slices.Equal(got, want) {
			t.Errorf("%s：%q，应为 %q", in, got, want)
		}
	}
}

func TestPickIdentity(t *testing.T) {
	list := `  1) 1111111111111111111111111111111111111111 "Apple Development: 虚构 (AAAAAAAAAA)"
  2) 2222222222222222222222222222222222222222 "Developer ID Application: 虚构 (BBBBBBBBBB)"
     2 valid identities found`
	if got := pickIdentity(list); got != "2222222222222222222222222222222222222222" {
		t.Errorf("应先挑 Developer ID，得到 %q", got)
	}
	if got := pickIdentity(list[:strings.Index(list, "\n")]); got != "1111111111111111111111111111111111111111" {
		t.Errorf("只有 Apple Development 时得到 %q", got)
	}
	if got := pickIdentity("     0 valid identities found"); got != "" {
		t.Errorf("没有证书时得到 %q", got)
	}
}

func TestFlagArg(t *testing.T) {
	args := []string{"-platform", "darwin/arm64", "-sign=abc", "--", "-sign", "x"}
	if v, ok := platformArg(args); !ok || v != "darwin/arm64" {
		t.Errorf("platform %q %v", v, ok)
	}
	if v, ok := flagArg(args, "sign"); !ok || v != "abc" {
		t.Errorf("sign %q %v（-- 之后的不算）", v, ok)
	}
}
