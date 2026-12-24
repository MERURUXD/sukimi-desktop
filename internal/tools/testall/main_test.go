package main

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// The go command ignores -gcflags patterns that match nothing, so a package
// moved by a dependency update would silently make race runs slow again.
func TestUninstrumentedPackagesAreAppDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-test", appPkg).Output()
	if err != nil {
		t.Fatal(err)
	}
	deps := strings.Fields(string(out))
	for _, pkg := range uninstrumented {
		if !slices.Contains(deps, pkg) {
			t.Errorf("%s is not a dependency of the app tests; update uninstrumented", pkg)
		}
		if strings.HasPrefix(pkg, strings.TrimSuffix(appPkg, appDir)) {
			t.Errorf("%s belongs to this repository and must stay instrumented", pkg)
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
