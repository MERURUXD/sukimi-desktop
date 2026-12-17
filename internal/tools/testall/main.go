// testall runs the repository's tests, sharding the app package across processes.
//
//	go run ./internal/tools/testall         # Full suite and static checks (CGO_ENABLED=0)
//	go run ./internal/tools/testall -quick  # Skip tests marked with heavyTest
//	go run ./internal/tools/testall -race   # Enable race detection (requires a C compiler)
//
// MyGo's offscreen Tester shares process-level state, so app tests cannot use
// t.Parallel. Compile them once, then let workers pull batches of test names.
// Store per-test times in separate caches for full, quick and race runs to
// schedule the slowest batches first.
//
// A failed gofmt, go vet, MyGo vet or catalog check also fails the run.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	appDir = "internal/app"
	appPkg = "github.com/MERURUXD/sukimi-desktop/" + appDir
)

// Initial cost for tests without recorded times.
const unknownCost = 0.3

// Mark tests that take about 0.8 s or longer in isolation with heavyTest.
// Times under parallel load are noisier. Only flag tests beyond both the floor
// and a multiple of the median, when the run has enough samples.
const (
	heavyRatio    = 6
	heavyFloor    = 0.8
	heavyMinTests = 100
)

var (
	shards    = flag.Int("n", max(2, min(runtime.NumCPU(), 12)), "Number of app test worker processes")
	race      = flag.Bool("race", false, "Enable race detection; skip heavy tests unless -race-heavy is set")
	quick     = flag.Bool("quick", false, "Run with -short, skipping tests marked with heavyTest")
	run       = flag.String("run", "", "Run matching top-level app tests only; skip tests in other packages")
	timeout   = flag.Duration("timeout", 10*time.Minute, "Timeout for each app test batch")
	raceHeavy = flag.Bool("race-heavy", false, "Include heavy tests with -race; may take several minutes per batch")
)

// Match top-level results, not indented subtest results.
var resultLine = regexp.MustCompile(`^--- (PASS|FAIL|SKIP): (\S+) \(([0-9.]+)s\)`)

func main() {
	flag.Parse()
	start := time.Now()
	if err := os.Chdir(moduleRoot()); err != nil {
		fatal(err)
	}
	env := append(os.Environ(), "CGO_ENABLED="+map[bool]string{false: "0", true: "1"}[*race])
	var raceArgs, shortArgs []string
	if *race {
		raceArgs = []string{"-race"}
	}
	// Animation and pixel comparisons can be much slower with -race.
	// Make it clear when -race alone is using the quick suite.
	quickRun := *quick || *race && !*raceHeavy
	if quickRun {
		shortArgs = []string{"-short"}
	}
	if *race && !*quick && !*raceHeavy {
		fmt.Println("testall: -race skips heavy tests by default. Add -race-heavy to include them.")
	}

	var checkFails []string
	var checks sync.WaitGroup
	checks.Go(func() { checkFails = staticChecks(env) })

	// Test the other packages while the app test binary builds.
	var otherOut []byte
	var otherErr error
	var wg sync.WaitGroup
	if *run == "" {
		wg.Go(func() {
			pkgs := goList(env)
			var others []string
			for _, p := range pkgs {
				if p != appPkg {
					others = append(others, p)
				}
			}
			if len(others) == 0 {
				return
			}
			cmd := exec.Command("go", append(append(append([]string{"test"}, raceArgs...), shortArgs...), others...)...)
			cmd.Env = env
			otherOut, otherErr = cmd.CombinedOutput()
		})
	}

	dir, err := os.MkdirTemp("", "sukimi-testall-")
	if err != nil {
		fatal(err)
	}
	defer os.RemoveAll(dir)
	bin := filepath.Join(dir, "app.test.exe")
	build := exec.Command("go", append(append([]string{"test", "-c", "-o", bin}, raceArgs...), "./"+appDir)...)
	build.Env, build.Stdout, build.Stderr = env, os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		wg.Wait()
		checks.Wait()
		printChecks(checkFails)
		fatal(fmt.Errorf("could not build app tests: %w", err))
	}

	names := listTests(bin, *run)
	if len(names) == 0 {
		wg.Wait()
		fatal(fmt.Errorf("no top-level app tests match -run %q", *run))
	}
	times := loadTimes()
	workers := max(1, min(*shards, len(names)))
	batchCount := workers
	if len(names) > workers*4 {
		batchCount = min(len(names), workers*3)
	}
	groups := balance(names, times, batchCount)

	// With several workers, limit threads per worker unless the caller already set GOMAXPROCS.
	shardEnv := env
	if workers >= 4 && os.Getenv("GOMAXPROCS") == "" {
		shardEnv = append(slices.Clone(env), "GOMAXPROCS=2")
	}

	results := make([]shardResult, len(groups))
	workerWall := make([]time.Duration, workers)
	var nextBatch atomic.Int32
	for w := range workers {
		wg.Go(func() {
			wStart := time.Now()
			for {
				i := int(nextBatch.Add(1)) - 1
				if i >= len(groups) {
					break
				}
				results[i] = runShard(bin, shardEnv, groups[i], quickRun)
			}
			workerWall[w] = time.Since(wStart)
		})
	}
	wg.Wait()

	if *run == "" {
		// On an unfiltered run, drop timings for tests that no longer exist.
		times = map[string]float64{}
	}
	failed, ran, skipped := false, 0, 0
	for _, r := range results {
		ran, skipped = ran+r.ran, skipped+r.skipped
		for name, secs := range r.times {
			times[name] = secs
		}
		if r.err != nil {
			failed = true
			os.Stdout.Write(r.failureOutput())
		}
	}
	saveTimes(times)
	if len(otherOut) > 0 {
		os.Stdout.Write(otherOut)
	}
	if otherErr != nil {
		failed = true
	}
	if quickRun && !*race {
		printHeavyHint(results)
	}
	checks.Wait()
	if len(checkFails) > 0 {
		failed = true
		printChecks(checkFails)
	}

	slowest := 0.0
	for _, w := range workerWall {
		slowest = max(slowest, w.Seconds())
	}
	// Unlike go test -short, fail if every selected app test was skipped.
	if ran == 0 {
		failed = true
		fmt.Println("testall: no selected app tests ran. Check whether -quick or -race skipped all matches.")
	}
	status := "ok"
	if failed {
		status = "FAIL"
	}
	note := ""
	if skipped > 0 {
		note = fmt.Sprintf(" (%d skipped)", skipped)
	}
	if *run != "" {
		note += "; -run skipped tests outside the app package"
	}
	fmt.Printf("%s\t%s\t%d tests across %d workers%s; slowest worker %.1fs; total %.1fs\n",
		status, appPkg, len(names), workers, note, slowest, time.Since(start).Seconds())
	if failed {
		os.Exit(1)
	}
}

func moduleRoot() string {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		fatal(err)
	}
	return filepath.Dir(strings.TrimSpace(string(out)))
}

func goList(env []string) []string {
	cmd := exec.Command("go", "list", "./...")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		fatal(err)
	}
	return strings.Fields(string(out))
}

func listTests(bin, filter string) []string {
	out, err := exec.Command(bin, "-test.list", "^Test").Output()
	if err != nil {
		fatal(fmt.Errorf("could not list app tests: %w", err))
	}
	var match *regexp.Regexp
	if filter != "" {
		if match, err = regexp.Compile(filter); err != nil {
			fatal(err)
		}
	}
	var names []string
	for _, l := range strings.Fields(string(out)) {
		if strings.HasPrefix(l, "Test") && (match == nil || match.MatchString(l)) {
			names = append(names, l)
		}
	}
	return names
}

// balance assigns the slowest tests first to the batch with the least estimated work.
func balance(names []string, times map[string]float64, n int) [][]string {
	cost := func(name string) float64 {
		if s, ok := times[name]; ok {
			return s
		}
		return unknownCost
	}
	sorted := slices.Clone(names)
	slices.SortStableFunc(sorted, func(a, b string) int {
		ca, cb := cost(a), cost(b)
		switch {
		case ca > cb:
			return -1
		case ca < cb:
			return 1
		}
		return strings.Compare(a, b)
	})
	n = max(1, min(n, len(sorted)))
	groups := make([][]string, n)
	load := make([]float64, n)
	for _, name := range sorted {
		i := 0
		for j := range load {
			if load[j] < load[i] {
				i = j
			}
		}
		groups[i] = append(groups[i], name)
		load[i] += cost(name)
	}
	// Start the heaviest batches first so one slow batch cannot stall the end of the run.
	type batch struct {
		names []string
		load  float64
	}
	var out []batch
	for i, g := range groups {
		if len(g) > 0 {
			out = append(out, batch{names: g, load: load[i]})
		}
	}
	slices.SortStableFunc(out, func(a, b batch) int {
		switch {
		case a.load > b.load:
			return -1
		case a.load < b.load:
			return 1
		}
		return 0
	})
	res := make([][]string, len(out))
	for i, b := range out {
		res[i] = b.names
	}
	return res
}

type shardResult struct {
	out          []byte
	err          error
	wall         time.Duration
	times        map[string]float64
	skippedNames map[string]bool
	ran, skipped int // Top-level tests that ran (pass or fail), and tests skipped.
}

func runShard(bin string, env []string, names []string, short bool) shardResult {
	start := time.Now()
	args := []string{"-test.run", "^(" + strings.Join(names, "|") + ")$", "-test.v", "-test.count=1", "-test.timeout=" + timeout.String()}
	if short {
		args = append(args, "-test.short")
	}
	cmd := exec.Command(bin, args...)
	// Run from the package directory, as go test does.
	cmd.Dir, cmd.Env = appDir, env
	out, err := cmd.CombinedOutput()
	r := shardResult{out: out, err: err, wall: time.Since(start), times: map[string]float64{}, skippedNames: map[string]bool{}}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if m := resultLine.FindStringSubmatch(sc.Text()); m != nil {
			if m[1] == "SKIP" {
				r.skipped++
				r.skippedNames[m[2]] = true
			} else {
				r.ran++
			}
			if s, err := strconv.ParseFloat(m[3], 64); err == nil {
				r.times[m[2]] = s
			}
		}
	}
	return r
}

// failureOutput filters out routine verbose lines, keeping logs, failures and crashes.
func (r shardResult) failureOutput() []byte {
	var b bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(r.out))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		l := sc.Text()
		t := strings.TrimLeft(l, " ")
		if strings.HasPrefix(t, "=== ") || strings.HasPrefix(t, "--- PASS") || strings.HasPrefix(t, "--- SKIP") {
			continue
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	if r.err != nil && !bytes.Contains(r.out, []byte("FAIL")) {
		fmt.Fprintf(&b, "app test process exited unexpectedly: %v\n", r.err)
	}
	return b.Bytes()
}

// printHeavyHint lists slow tests still running in the quick suite.
func printHeavyHint(results []shardResult) {
	ran := map[string]float64{}
	for _, r := range results {
		for name, secs := range r.times {
			if !r.skippedNames[name] {
				ran[name] = secs
			}
		}
	}
	if len(ran) < heavyMinTests {
		return
	}
	secs := slices.Sorted(maps.Values(ran))
	limit := max(heavyFloor, heavyRatio*secs[len(secs)/2])
	var slow []string
	for name, s := range ran {
		if s > limit {
			slow = append(slow, fmt.Sprintf("%s (%.1fs)", name, s))
		}
	}
	if len(slow) > 0 {
		slices.Sort(slow)
		fmt.Printf("testall: these quick tests exceeded %dx the median (cutoff %.1fs). If slow in isolation, mark them with heavyTest(t):\n\t%s\n",
			heavyRatio, limit, strings.Join(slow, "\n\t"))
	}
}

// staticChecks runs the checks concurrently and returns their failure output.
func staticChecks(env []string) []string {
	// Include new Go files, not ignored local copies. Skip deleted files that
	// have not yet been removed from the index.
	ls, err := exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard", "*.go").Output()
	if err != nil {
		return []string{fmt.Sprintf("gofmt: could not list Go files: %v", err)}
	}
	files := slices.DeleteFunc(strings.Fields(string(ls)), func(p string) bool {
		_, err := os.Stat(p)
		return err != nil
	})
	const checkCatalog = "go tool mygo i18n check -generated"
	cmds := []struct {
		name string
		args []string
	}{
		{"gofmt -l", append([]string{"gofmt", "-l"}, files...)},
		{"go vet ./...", []string{"go", "vet", "./..."}},
		{"go tool mygo vet .", []string{"go", "tool", "mygo", "vet", "."}},
		{checkCatalog, strings.Fields(checkCatalog)},
	}
	fails := make([]string, len(cmds))
	var wg sync.WaitGroup
	for i, c := range cmds {
		wg.Go(func() {
			cmd := exec.Command(c.args[0], c.args[1:]...)
			cmd.Env = env
			out, err := cmd.CombinedOutput()
			// gofmt -l exits successfully even when it lists files.
			// Missing translations also only warn; they would fall back to the source language.
			bad := c.name == "gofmt -l" && len(bytes.TrimSpace(out)) > 0 ||
				c.name == checkCatalog && bytes.Contains(out, []byte("warning:"))
			if err != nil || bad {
				fails[i] = fmt.Sprintf("%s failed:\n%s", c.name, bytes.TrimSpace(out))
			}
		})
	}
	wg.Wait()
	return slices.DeleteFunc(fails, func(s string) bool { return s == "" })
}

func printChecks(fails []string) {
	for _, f := range fails {
		fmt.Println("testall:", f)
	}
}

func timesPath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	// Keep separate timings: race tests can take much longer than normal tests.
	name := "test-times.json"
	switch {
	case *quick:
		name = "test-times-quick.json"
	case *race:
		name = "test-times-race.json"
	}
	return filepath.Join(dir, "sukimi-desktop", name)
}

func loadTimes() map[string]float64 {
	times := map[string]float64{}
	if p := timesPath(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &times)
		}
	}
	return times
}

func saveTimes(times map[string]float64) {
	p := timesPath()
	if p == "" {
		return
	}
	b, err := json.MarshalIndent(times, "", "\t")
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(p), 0o755) == nil {
		_ = os.WriteFile(p, b, 0o644)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "testall:", err)
	os.Exit(1)
}
