package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestCommandGroupsKeepAllPaths(t *testing.T) {
	var paths []string
	for i := range 1192 {
		paths = append(paths, fmt.Sprintf("internal/app/书库 卡片 %04d.go", i))
	}
	groups := commandGroups(paths, windowsArgLimit)
	if len(groups) < 2 || !slices.Equal(slices.Concat(groups...), paths) {
		t.Fatal("long command must split without dropping or reordering files")
	}
	for _, group := range groups {
		size := 0
		for _, p := range group {
			size += len(p) + 3
		}
		if size == 0 || size > windowsArgLimit {
			t.Fatalf("invalid argument batch size %d", size)
		}
	}
	if len(commandGroups(nil, windowsArgLimit)) != 0 {
		t.Error("empty input would make gofmt read standard input")
	}
	// A path longer than the budget must still reach gofmt for a diagnostic.
	got := commandGroups([]string{"a.go", "b.go", "longer than the budget.go"}, 14)
	if len(got) != 2 || len(got[0]) != 2 || len(got[1]) != 1 {
		t.Errorf("exact fit and oversized argument grouped as %q", got)
	}
}

func TestGofmtChecksPreservePathsAndDiagnostics(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
	t.Setenv("GIT_WORK_TREE", dir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, ".git", "index"))
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "--quiet")
	for name, src := range map[string]string{
		".gitignore": "ignored.go\n",
		"ignored.go": "package ignored\nvar X=1\n",
		"deleted.go": "package removed\n",
		"clean.go":   "package clean\n",
		"-bad.go":    "package {\n",
		"已跟踪 文件.go":  "package p\nvar X=1\n",
		"新增 文件.go":   "package p\nvar Y=2\n",
	} {
		if err := os.WriteFile(name, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "--", "已跟踪 文件.go", "deleted.go")
	if err := os.Remove("deleted.go"); err != nil {
		t.Fatal(err)
	}
	// Force one file per invocation. A syntax error in the first batch must
	// not hide later formatting diagnostics, including for untracked files.
	fails := gofmtChecks(nil, 1)
	out := strings.Join(fails, "\n")
	if len(fails) != 3 || !strings.Contains(out, "-bad.go:1:") ||
		!strings.Contains(out, "已跟踪 文件.go") || !strings.Contains(out, "新增 文件.go") {
		t.Fatalf("unexpected gofmt diagnostics:\n%s", out)
	}
}

func TestStaticChecks(t *testing.T) {
	const (
		vet     = "go vet ./..."
		mygo    = "go tool mygo vet ."
		catalog = "go tool mygo i18n check -generated"
	)
	type result struct {
		out string
		err error
	}
	failed := errors.New("exit status 1")
	for _, tc := range []struct {
		name     string
		format   []string
		commands map[string]result
		want     []string
	}{
		{
			name:     "MyGo covers Go vet",
			commands: map[string]result{mygo: {}, catalog: {"10 messages\n", nil}},
		},
		{
			name: "native UI and generated catalog",
			commands: map[string]result{
				mygo: {"1 native UI issue\n", failed}, vet: {},
				catalog: {"catalog_gen.go is out of date\n", failed},
			},
			want: []string{mygo + " failed:\n1 native UI issue", catalog + " failed:\ncatalog_gen.go is out of date"},
		},
		{
			name:   "standalone diagnostics when MyGo cannot start",
			format: []string{"gofmt -l failed:\nmain.go"},
			commands: map[string]result{
				mygo:    {"", errors.New("cannot start")},
				vet:     {"self-assignment of x to x\n", failed},
				catalog: {"en.json: warning: missing message\n", nil},
			},
			want: []string{
				"gofmt -l failed:\nmain.go",
				vet + " failed:\nself-assignment of x to x",
				mygo + " failed: cannot start",
				catalog + " failed:\nen.json: warning: missing message",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			got := runStaticChecks(func() []string { return tc.format }, func(args ...string) ([]byte, error) {
				mu.Lock()
				defer mu.Unlock()
				name := strings.Join(args, " ")
				res, ok := tc.commands[name]
				if !ok {
					t.Errorf("unexpected or repeated command %q", name)
				}
				delete(tc.commands, name)
				return []byte(res.out), res.err
			})
			if len(tc.commands) > 0 {
				t.Errorf("missing commands: %v", tc.commands)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("failures = %q, want %q", got, tc.want)
			}
		})
	}
}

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

// -test.list never runs a test body. Let the child report its environment
// as a test name so the test need not measure process startup time.
func init() {
	if want := os.Getenv("SUKIMI_TESTALL_LIST_GORACE"); want != "" && os.Getenv("GORACE") == want {
		fmt.Println("TestListedWithExpectedRaceSettings")
	}
}

func TestListTestsUsesRaceEnvironment(t *testing.T) {
	t.Setenv("GORACE", "halt_on_error=1 atexit_sleep_ms=1")
	_, env := raceSetup(os.Environ())
	env = append(env, "SUKIMI_TESTALL_LIST_GORACE=atexit_sleep_ms=0 halt_on_error=1 atexit_sleep_ms=1")
	if names := listTests(os.Args[0], "^TestListedWithExpectedRaceSettings$", env); len(names) != 1 {
		t.Error("test discovery did not receive the race defaults followed by the caller's settings")
	}
}

func TestTimesFileByMode(t *testing.T) {
	for _, tc := range []struct {
		race, short bool
		want        string
	}{
		{false, false, "test-times.json"},
		{false, true, "test-times-quick.json"},
		{true, true, "test-times-race.json"},
		{true, false, "test-times-race-heavy.json"},
	} {
		if got := timesFile(tc.race, tc.short); got != tc.want {
			t.Errorf("race=%v short=%v: got %q, want %q", tc.race, tc.short, got, tc.want)
		}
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

func TestBalanceSpreadsZeroTimes(t *testing.T) {
	names := make([]string, 3600)
	times := make(map[string]float64)
	for i := range names {
		names[i] = fmt.Sprintf("TestCase%04d", i)
		if i < 2700 {
			times[names[i]] = float64(i%10+1) / 100
		} else {
			times[names[i]] = 0
		}
	}
	timed := balance(names[:2700], times, 3)
	got := balance(names, times, 3)
	if len(got) != 9 || len(timed) != len(got) {
		t.Fatalf("expected nine batches, got %d timed and %d total", len(timed), len(got))
	}
	var fast []string
	for i, group := range got {
		n := len(timed[i])
		if len(group) != n+100 || !slices.Equal(group[:n], timed[i]) {
			t.Fatalf("batch %d should keep %d timed tests and add 100 zero-time tests", i, n)
		}
		fast = append(fast, group[n:]...)
	}
	slices.Sort(fast)
	if !slices.Equal(fast, names[2700:]) {
		t.Fatal("missing or repeated zero-time test")
	}
}

func TestBalanceKeepsZeroTimeFilterTogether(t *testing.T) {
	names := []string{"TestA", "TestB", "TestC", "TestD"}
	times := map[string]float64{"TestA": 0, "TestB": 0, "TestC": 0, "TestD": 0, "TestUnselected": 1}
	if got := balance(names, times, 4); len(got) != 1 || !slices.Equal(got[0], names) {
		t.Fatalf("expected one batch for a small zero-time selection, got %v", got)
	}
}

func TestBalanceSplitsLongCommands(t *testing.T) {
	names := make([]string, 3600)
	prefix := strings.Repeat("LongName", 17)
	zeros := make(map[string]float64)
	for i := range names {
		names[i] = fmt.Sprintf("Test%s%04d", prefix, i)
		zeros[names[i]] = 0
	}
	for _, tc := range []struct {
		workers int
		times   map[string]float64
	}{{1, nil}, {2, nil}, {3, zeros}} {
		groups := balance(names, tc.times, tc.workers)
		for _, group := range groups {
			size := len("^(" + strings.Join(group, "|") + ")$")
			if size >= 128<<10 || runtime.GOOS == "windows" && size >= 32767 {
				t.Fatalf("%d workers: -test.run argument has %d bytes", tc.workers, size)
			}
		}
		got := slices.Concat(groups...)
		slices.Sort(got)
		if !slices.Equal(got, names) {
			t.Fatalf("%d workers: missing or repeated test", tc.workers)
		}
	}
}
