package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The go command ignores -gcflags patterns that match nothing, so a package
// moved by a dependency update would silently make race runs slow again.
// Also verify no uninstrumented package uses sync.Map (on any platform), whose
// generic HashTrieMap methods would be compiled without -race and deduplicated
// across the binary, breaking sync.Map synchronization in reflect and json.
func TestUninstrumentedPackagesAreAppDependencies(t *testing.T) {
	// Some are built for one platform only, such as the Metal shader compiler.
	// Race flags for a package outside the build are ignored.
	var deps []string
	for _, goos := range []string{"darwin", "windows"} {
		cmd := exec.Command("go", "list", "-deps", "-test", appPkg)
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH=arm64", "CGO_ENABLED=0")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		deps = append(deps, strings.Fields(string(out))...)
	}
	for _, pkg := range uninstrumented {
		if !slices.Contains(deps, pkg) {
			t.Errorf("%s is not a dependency of the app tests; update uninstrumented", pkg)
		}
		if strings.HasPrefix(pkg, strings.TrimSuffix(appPkg, appDir)) {
			t.Errorf("%s belongs to this repository and must stay instrumented", pkg)
		}
	}

	jout, err := exec.Command("go", append([]string{"list", "-json"}, uninstrumented...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(jout))
	for {
		var pkg struct {
			ImportPath     string
			Dir            string
			GoFiles        []string
			IgnoredGoFiles []string
		}
		if err := dec.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		for _, f := range append(pkg.GoFiles, pkg.IgnoredGoFiles...) {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(filepath.Join(pkg.Dir, f))
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(src, []byte("sync.Map")) {
				t.Errorf("%s (%s) uses sync.Map and must stay instrumented", pkg.ImportPath, f)
			}
		}
	}
}

func TestRaceSetupKeepsCallerSettings(t *testing.T) {
	t.Setenv("GOEXPERIMENT", "fictional")
	t.Setenv("GORACE", "halt_on_error=1")
	args, env := raceSetup([]string{"CGO_ENABLED=1"})
	if args[0] != "-race" || len(args) != 2+len(uninstrumented) {
		t.Errorf("race flags = %q", args)
	}
	if want := []string{
		"CGO_ENABLED=1",
		"GOEXPERIMENT=fictional,nosizespecializedmalloc",
		"GORACE=atexit_sleep_ms=0 halt_on_error=1",
	}; !slices.Equal(env, want) {
		t.Errorf("race environment = %q; want %q", env, want)
	}
}

func TestBalanceTaperingCoversAllTests(t *testing.T) {
	var names []string
	times := map[string]float64{}
	for i := range 200 {
		name := "Test" + string(rune('A'+i%26)) + string(rune('a'+i/26))
		names = append(names, name)
		times[name] = float64(1+i%10) * 0.1
	}
	groups := balance(names, times, 4)
	if len(groups) != 12 {
		t.Fatalf("len(groups) = %d; want 12", len(groups))
	}
	seen := map[string]int{}
	var loads []float64
	for _, g := range groups {
		if len(g) == 0 {
			t.Fatal("empty batch produced")
		}
		sum := 0.0
		for _, name := range g {
			seen[name]++
			sum += times[name]
		}
		loads = append(loads, sum)
	}
	if len(seen) != len(names) {
		t.Fatalf("covered %d tests; want %d", len(seen), len(names))
	}
	for name, c := range seen {
		if c != 1 {
			t.Fatalf("%s appeared %d times", name, c)
		}
	}
	// First batch should be heavier than the tail batch so fast cores finish tail work cleanly.
	if loads[0] <= loads[len(loads)-1]*2 {
		t.Errorf("expected tapering batch loads, got first=%.2fs last=%.2fs", loads[0], loads[len(loads)-1])
	}
}
