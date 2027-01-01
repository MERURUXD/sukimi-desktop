// testall runs the repository's tests, sharding the app package across processes.
//
//	go run ./internal/tools/testall         # Full suite and static checks (CGO_ENABLED=0)
//	go run ./internal/tools/testall -quick  # Skip tests marked with heavyTest
//	go run ./internal/tools/testall -race   # Enable race detection (requires a C compiler)
//
// Race runs do not check the dependencies listed in uninstrumented. Use
// go test -race directly to instrument every package.
//
// MyGo's offscreen Tester shares process-level state, so app tests cannot use
// t.Parallel. Compile them once, then let workers pull batches of test names.
// Keep separate timings for full and short runs with and without race
// detection to schedule the slowest batches first.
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

// uninstrumented lists dependencies that race runs compile without -race.
// They spend most of a race run in tight loops or in-process test fixtures:
// MyGo's software renderer and vector/SVG/shader utilities, image and source
// parsing, the in-process Shiki test server, and SQLite, whose memory is
// outside the Go heap and so invisible to the detector anyway. This repository,
// Shiki's client, and the rest of MyGo, including ui, stay instrumented.
//
// A package may be listed only if it hands data between goroutines with
// channels, mutexes or WaitGroups. Uninstrumented atomics do not tell the
// detector about the ordering they create, so a package that shares data
// through them, itself, through sync.Map (whose generic HashTrieMap methods
// would be deduplicated across the binary), or through reflect's caches,
// causes false reports. modernc.org/libc, encoding/json, and archive/zip do.
var uninstrumented = []string{
	"compress/flate",
	"compress/gzip",
	"compress/zlib",
	"github.com/MERURUXD/shiki",
	"github.com/MERURUXD/shiki/api",
	"github.com/MERURUXD/shiki/internal/auth",
	"github.com/MERURUXD/shiki/internal/backup",
	"github.com/MERURUXD/shiki/internal/backup/mihon",
	"github.com/MERURUXD/shiki/internal/chapteralias",
	"github.com/MERURUXD/shiki/internal/chapternum",
	"github.com/MERURUXD/shiki/internal/datadir",
	"github.com/MERURUXD/shiki/internal/events",
	"github.com/MERURUXD/shiki/internal/fsutil",
	"github.com/MERURUXD/shiki/internal/hanzi",
	"github.com/MERURUXD/shiki/internal/httpapi",
	"github.com/MERURUXD/shiki/internal/jobs",
	"github.com/MERURUXD/shiki/internal/model",
	"github.com/MERURUXD/shiki/internal/store",
	"github.com/MERURUXD/shiki/internal/store/storetest",
	"github.com/MERURUXD/shiki/shikitest",
	"github.com/MERURUXD/shiki/workch",
	"github.com/egoist/mygo/internal/gamut",
	"github.com/egoist/mygo/internal/gridlayout",
	"github.com/egoist/mygo/internal/raster",
	"github.com/egoist/mygo/internal/scene",
	"github.com/egoist/mygo/internal/shaderir",
	"github.com/egoist/mygo/internal/shaderir/interp",
	"github.com/egoist/mygo/internal/shaderir/msl",
	"github.com/egoist/mygo/internal/surface",
	"github.com/egoist/mygo/internal/svg",
	"github.com/egoist/mygo/internal/vec",
	"github.com/egoist/mygo/internal/widecolor",
	"github.com/egoist/mygo/plugins/glass",
	"github.com/egoist/mygo/ui/shader",
	"github.com/go-text/typesetting/internal/unicodedata",
	"github.com/go-text/typesetting/language",
	"github.com/go-text/typesetting/segmenter",
	"go/ast",
	"go/parser",
	"go/scanner",
	"golang.org/x/image/bmp",
	"golang.org/x/image/draw",
	"golang.org/x/image/font",
	"golang.org/x/image/font/opentype",
	"golang.org/x/image/font/sfnt",
	"golang.org/x/image/riff",
	"golang.org/x/image/vector",
	"golang.org/x/image/vp8",
	"golang.org/x/image/vp8l",
	"golang.org/x/image/webp",
	"google.golang.org/protobuf/encoding/protowire",
	"hash/adler32",
	"hash/crc32",
	"image",
	"image/color",
	"image/draw",
	"image/gif",
	"image/internal/imageutil",
	"image/jpeg",
	"image/png",
	"modernc.org/mathutil",
	"modernc.org/memory",
	"modernc.org/sqlite/lib",
	"strconv",
	"unicode/utf8",
}

// Match top-level results, not indented subtest results.
var resultLine = regexp.MustCompile(`^--- (PASS|FAIL|SKIP): (\S+) \(([0-9.]+)s\)`)

func main() {
	flag.Parse()
	start := time.Now()
	if err := os.Chdir(moduleRoot()); err != nil {
		fatal(err)
	}
	env := append(os.Environ(), "CGO_ENABLED="+map[bool]string{false: "0", true: "1"}[*race])
	testEnv := env
	var raceArgs, shortArgs []string
	if *race {
		raceArgs, testEnv = raceSetup(env)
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
			cmd := exec.Command("go", append(append(append([]string{"test", "-ldflags=-w"}, raceArgs...), shortArgs...), others...)...)
			cmd.Env = testEnv
			// Let static checks fill the build cache before other packages compile the app.
			if !*race {
				checks.Wait()
			}
			otherOut, otherErr = cmd.CombinedOutput()
		})
	}

	dir, err := os.MkdirTemp("", "sukimi-testall-")
	if err != nil {
		fatal(err)
	}
	defer os.RemoveAll(dir)
	bin := filepath.Join(dir, "app.test.exe")
	// Omit DWARF from the disposable test binary to speed up linking; Go stack
	// traces and race reports use pclntab and keep full file and line info.
	build := exec.Command("go", append(append([]string{"test", "-c", "-ldflags=-w", "-o", bin}, raceArgs...), "./"+appDir)...)
	build.Env, build.Stdout, build.Stderr = testEnv, os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		wg.Wait()
		checks.Wait()
		printChecks(checkFails)
		fatal(fmt.Errorf("could not build app tests: %w", err))
	}

	names := listTests(bin, *run, testEnv)
	if len(names) == 0 {
		wg.Wait()
		fatal(fmt.Errorf("no top-level app tests match -run %q", *run))
	}
	path := timesPath(*race, quickRun)
	times := loadTimes(path)
	workers := max(1, min(*shards, len(names)))
	groups := balance(names, times, workers)

	// With several workers, limit threads per worker unless the caller already set GOMAXPROCS.
	shardEnv := testEnv
	if workers >= 4 && os.Getenv("GOMAXPROCS") == "" {
		shardEnv = append(slices.Clone(testEnv), "GOMAXPROCS=2")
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
	saveTimes(path, times)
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

// raceSetup returns the go test flags and environment for race runs. App tests
// and other packages must share them so dependencies compile only once.
func raceSetup(env []string) (args, testEnv []string) {
	args = []string{"-race"}
	for _, pkg := range uninstrumented {
		// The go command puts these after its own -race, so they win.
		args = append(args, "-gcflags="+pkg+"=-race=false")
	}
	// The compiler builds a package on one core with -race, and nothing can run
	// until the app package is done. Skipping inlining there saves about a quarter
	// of that time and costs the tests almost nothing.
	args = append(args, "-gcflags="+appPkg+"=-l")
	// Without -race the compiler calls size-specialized allocators directly.
	// Those skip the race runtime, so reused memory keeps its previous owner's
	// history and reads of it are reported as races.
	experiment := "nosizespecializedmalloc"
	if set := os.Getenv("GOEXPERIMENT"); set != "" {
		experiment = set + "," + experiment
	}
	// Race binaries sleep for a second before exiting so other threads can finish
	// reporting. Tests already fail on reports as they are made, and a run starts
	// dozens of processes. Options set by the caller come last and win.
	gorace := strings.TrimSpace("atexit_sleep_ms=0 " + os.Getenv("GORACE"))
	return args, append(slices.Clone(env), "GOEXPERIMENT="+experiment, "GORACE="+gorace)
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

func listTests(bin, filter string, env []string) []string {
	// Listing starts the same race binary as a shard, including its exit delay.
	cmd := exec.Command(bin, "-test.list", "^Test")
	cmd.Env = env
	out, err := cmd.Output()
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

// balance assigns the slowest tests first into batches with tapering target
// weights when there are enough tests for multiple waves. Starting with larger
// waves keeps per-process cache warmup low, while smaller tail waves let fast
// cores absorb remaining work on asymmetric (P+E) CPUs without tail stalls.
func balance(names []string, times map[string]float64, workers int) [][]string {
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
	workers = max(1, min(workers, len(sorted)))
	n := workers
	if len(sorted) > workers*4 {
		n = min(len(sorted), workers*3)
	}
	// A filter matching only zero-time tests can share one process.
	// The command length check below still splits oversized selections.
	if len(sorted) > 0 && cost(sorted[0]) == 0 {
		n = 1
	}
	weights := make([]float64, n)
	for i := range n {
		switch i / workers {
		case 0:
			weights[i] = 1.0
		case 1:
			weights[i] = 0.5
		default:
			weights[i] = 0.25
		}
	}
	groups := make([][]string, n)
	load := make([]float64, n)
	for k, name := range sorted {
		// Skips and tests rounded to 0.00s never raise a batch's load.
		// Rotate them so they don't all land in the same command.
		seconds := cost(name)
		if seconds == 0 {
			i := k % n
			groups[i] = append(groups[i], name)
			continue
		}
		i := 0
		bestRatio := load[0] / weights[0]
		for j := 1; j < n; j++ {
			ratio := load[j] / weights[j]
			if ratio < bestRatio || (ratio == bestRatio && load[j] < load[i]) {
				i = j
				bestRatio = ratio
			}
		}
		groups[i] = append(groups[i], name)
		load[i] += seconds
	}
	// Start the heaviest batches first so one slow batch cannot stall the end of the run.
	type batch struct {
		names []string
		load  float64
	}
	// A whole batch becomes one -test.run argument. Split long commands
	// before sorting so small fragments don't delay the heavy batches.
	limit := 128 << 10
	if runtime.GOOS == "windows" {
		limit = windowsArgLimit
	}
	var out []batch
	for _, g := range groups {
		for _, part := range commandGroups(g, limit) {
			var seconds float64
			for _, name := range part {
				seconds += cost(name)
			}
			out = append(out, batch{names: part, load: seconds})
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

// Leave room for the executable and options under Windows' 32,767 UTF-16 unit limit.
const windowsArgLimit = 30000

// commandGroups preserves argument order. For Git paths and test names, UTF-8
// bytes plus a separator and optional quotes bound the Windows command line.
func commandGroups(args []string, limit int) [][]string {
	var groups [][]string
	start, size := 0, 0
	for i, arg := range args {
		n := len(arg) + 3
		if i > start && size+n > limit {
			groups = append(groups, args[start:i])
			start, size = i, 0
		}
		size += n
	}
	if start < len(args) {
		groups = append(groups, args[start:])
	}
	return groups
}

func gofmtChecks(env []string, limit int) []string {
	// Include new Go files, not ignored local copies. Skip deleted files that
	// have not yet been removed from the index.
	cmd := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", "*.go")
	var stderr bytes.Buffer
	cmd.Env, cmd.Stderr = env, &stderr
	ls, err := cmd.Output()
	if err != nil {
		return []string{fmt.Sprintf("gofmt: could not list Go files: %v\n%s", err, bytes.TrimSpace(stderr.Bytes()))}
	}
	var files []string
	for path := range strings.SplitSeq(string(ls), "\x00") {
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			files = append(files, path)
		}
	}
	// gofmt does not expand response files. It processes files concurrently
	// within a batch and exits successfully even when -l lists files.
	var fails []string
	for _, group := range commandGroups(files, limit) {
		cmd := exec.Command("gofmt", append([]string{"-l", "--"}, group...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			fails = append(fails, fmt.Sprintf("gofmt -l failed: %v\n%s", err, bytes.TrimSuffix(out, []byte("\n"))))
		} else if len(out) > 0 {
			fails = append(fails, "gofmt -l failed:\n"+strings.TrimSuffix(string(out), "\n"))
		}
	}
	return fails
}

// staticChecks runs the checks concurrently and returns their failure output.
func staticChecks(env []string) []string {
	return runStaticChecks(func() []string {
		limit := 128 << 10
		if runtime.GOOS == "windows" {
			limit = windowsArgLimit
		}
		return gofmtChecks(env, limit)
	}, func(args ...string) ([]byte, error) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Env = env
		return cmd.CombinedOutput()
	})
}

func runStaticChecks(format func() []string, run func(...string) ([]byte, error)) []string {
	const checkCatalog = "go tool mygo i18n check -generated"
	check := func(name string) string {
		out, err := run(strings.Fields(name)...)
		out = bytes.TrimSpace(out)
		// Missing translations only warn and fall back to the source language.
		missing := name == checkCatalog && bytes.Contains(out, []byte("warning:"))
		if err == nil && !missing {
			return ""
		}
		if len(out) == 0 {
			return fmt.Sprintf("%s failed: %v", name, err)
		}
		return fmt.Sprintf("%s failed:\n%s", name, out)
	}

	var fails []string
	var vet, mygo string
	var wg sync.WaitGroup
	wg.Go(func() { fails = format() })
	wg.Go(func() {
		// MyGo runs go vet ./... before its UI checks. Keep standalone
		// diagnostics if the tool failed before it could run Go vet.
		mygo = check("go tool mygo vet .")
		if mygo != "" {
			vet = check("go vet ./...")
		}
	})
	catalog := check(checkCatalog)
	wg.Wait()
	return slices.DeleteFunc(append(fails, vet, mygo, catalog), func(s string) bool { return s == "" })
}

func printChecks(fails []string) {
	for _, f := range fails {
		fmt.Println("testall:", f)
	}
}

// A short run can record a skipped heavy test as 0.00s. Keep those
// timings separate from full runs even when race detection is on.
func timesFile(race, short bool) string {
	switch {
	case race && !short:
		return "test-times-race-heavy.json"
	case race:
		return "test-times-race.json"
	case short:
		return "test-times-quick.json"
	default:
		return "test-times.json"
	}
}

func timesPath(race, short bool) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "sukimi-desktop", timesFile(race, short))
}

func loadTimes(p string) map[string]float64 {
	times := map[string]float64{}
	if p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &times)
		}
	}
	return times
}

func saveTimes(p string, times map[string]float64) {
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
