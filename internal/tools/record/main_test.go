package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A MyGo update that moves Tester.Image must fail here rather than at the next recording.
func TestPatchFitsPinnedMyGo(t *testing.T) {
	src, _, err := pinned()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(testerFile)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := patchTester(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), imageFunc) || !strings.Contains(string(got), cpuFunc) {
		t.Error("Tester.Image was not replaced")
	}
	if _, err := patchTester(got); err == nil {
		t.Error("a source without Tester.Image was accepted")
	}
}
