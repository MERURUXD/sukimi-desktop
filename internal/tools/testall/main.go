// testall 跑全仓测试，应用包（internal/app）按进程分片并行：
//
//	go run ./internal/tools/testall          # 全套，等同 CGO_ENABLED=0 go test ./...
//	go run ./internal/tools/testall -quick   # 快速层：跳过 heavyTest 标出的重测试（-short）
//	go run ./internal/tools/testall -race    # 竞态检测，需要 gcc 在 PATH 里
//
// 应用包的界面测试（含 CPU 着色器与文字排版）因 mygo 的 Tester 共用进程级信号图与包级状态，
// 同一进程里不能 t.Parallel，所以只编译一次测试程序，起多个进程动态领取互不重叠的测试批。
// 每次跑完把各测试耗时记进用户缓存目录（全套、快速层与竞态各一份），下次按耗时从重到轻分批，
// 快核自动多领批，避免大小核或长尾单测拖慢整轮。
//
// 测试之外同时跑静态检查（gofmt、go vet、mygo vet、消息目录检查），任一不过整体算失败；
// 快速层还列出没标 heavyTest 却跑得慢的测试。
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

// 没记过耗时的测试按这个估，大多数界面测试在这一档
const unknownCost = 0.3

// 该标 heavyTest 的标准是单跑约 0.8 s。分片并行时各测试一起变慢、慢多少随机器忙闲差几倍，
// 绝对秒数会大批误报，所以按这一轮的中位数比：超过中位数 heavyRatio 倍（且不到 0.8 s 的不算）才提示。
// 测试太少时中位数不可靠，不提示。
const (
	heavyRatio    = 6
	heavyFloor    = 0.8
	heavyMinTests = 100
)

var (
	shards    = flag.Int("n", max(2, min(runtime.NumCPU(), 12)), "应用包测试并行的进程数")
	race      = flag.Bool("race", false, "开竞态检测；默认同时跳过重测试（等同 -quick）")
	quick     = flag.Bool("quick", false, "快速层：带 -short 跑，跳过重测试")
	run       = flag.String("run", "", "只跑名字匹配的测试（同 go test -run，只作用于应用包的顶层测试名；给了它其余包不跑）")
	timeout   = flag.Duration("timeout", 10*time.Minute, "应用包每个分片的超时")
	raceHeavy = flag.Bool("race-heavy", false, "竞态检测下也跑重测试（排查用，会很慢，每个分片要吃掉十几分钟）")
)

// 顶层测试的结果行；子测试的行带缩进，不匹配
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
	// 竞态检测默认跳过重测试：它们多是动画与逐像素比对，-race 下慢 6~10 倍，一个就能吃掉整个分片；
	// 显式打印出来，免得以后有人以为 -race 跑到的是全套。要连重测试一起测用 -race-heavy。
	quickRun := *quick || *race && !*raceHeavy
	if quickRun {
		shortArgs = []string{"-short"}
	}
	if *race && !*quick {
		fmt.Println("testall: -race 已隐含 -quick，重测试（heavyTest）跳过；要连它们一起测用 -race-heavy")
	}

	var checkFails []string
	var checks sync.WaitGroup
	checks.Go(func() { checkFails = staticChecks(env) })

	// 其余包和应用包编译同时起：go list 与子包测试不挡住应用包编译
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
		fatal(fmt.Errorf("编译应用包测试失败：%w", err))
	}

	names := listTests(bin, *run)
	if len(names) == 0 {
		wg.Wait()
		fatal(fmt.Errorf("应用包没有名字匹配 -run %q 的测试", *run))
	}
	times := loadTimes()
	workers := max(1, min(*shards, len(names)))
	batchCount := workers
	if len(names) > workers*4 {
		batchCount = min(len(names), workers*3)
	}
	groups := balance(names, times, batchCount)

	// 多进程并行跑应用包时给每个子进程收紧 GOMAXPROCS，避免 N×CPU 个线程争抢核心与 GC 抖动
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
		// 不筛选时重建记录，删掉的测试不再留着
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
	// 选中的测试全被 -short 跳过时 go test 照样退出 0，这里不当作通过
	if ran == 0 {
		failed = true
		fmt.Println("testall: 选中的应用包测试全部被跳过（多半是 -quick 下只选中了重测试），没有一个真正运行")
	}
	status := "ok"
	if failed {
		status = "FAIL"
	}
	note := ""
	if skipped > 0 {
		note = fmt.Sprintf("（跳过 %d 个）", skipped)
	}
	if *run != "" {
		note += "；-run 只作用于应用包，其余包未跑"
	}
	fmt.Printf("%s\t%s\t%d 个测试分 %d 个进程%s，最慢一份 %.1fs，总计 %.1fs\n",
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
		fatal(fmt.Errorf("列不出应用包测试：%w", err))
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

// balance 按上次耗时从长到短，每个放进当前最轻的一份（LPT 贪心）。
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
	// 按预估总耗时降序排批：最重的批先开跑，轻批填尾，避免长尾测试落到最后一批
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
	ran, skipped int // 顶层测试真正跑了（通过或失败）与被跳过的个数
}

func runShard(bin string, env []string, names []string, short bool) shardResult {
	start := time.Now()
	args := []string{"-test.run", "^(" + strings.Join(names, "|") + ")$", "-test.v", "-test.count=1", "-test.timeout=" + timeout.String()}
	if short {
		args = append(args, "-test.short")
	}
	cmd := exec.Command(bin, args...)
	// 同 go test：测试在包目录里跑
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

// failureOutput 去掉 -test.v 的过程行，只留日志、失败和崩溃信息。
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
		fmt.Fprintf(&b, "测试进程异常退出：%v\n", r.err)
	}
	return b.Bytes()
}

// printHeavyHint 列出快速层里没被跳过、却明显比别的测试慢的测试。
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
		fmt.Printf("testall: 这些测试没标 heavyTest，却超过这一轮中位数的 %d 倍（%.1fs），开头加 heavyTest(t)：\n\t%s\n",
			heavyRatio, limit, strings.Join(slow, "\n\t"))
	}
}

// staticChecks 并行跑各项静态检查，返回没通过的那几项（名字加输出）。
func staticChecks(env []string) []string {
	// gofmt 按 Git 认得的文件查（含未跟踪的新文件），不扫 .gitignore 里的本地工作区副本；
	// 删了还没暂存的文件仍在索引里，跳过磁盘上已不存在的
	ls, err := exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard", "*.go").Output()
	if err != nil {
		return []string{fmt.Sprintf("gofmt：列不出 Go 文件：%v", err)}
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
			// gofmt -l 有格式不对的文件时只列文件名、仍退出 0；
			// i18n check 对缺翻译只报警告、仍退出 0，而缺了的那条在英文界面里会回退成中文
			bad := c.name == "gofmt -l" && len(bytes.TrimSpace(out)) > 0 ||
				c.name == checkCatalog && bytes.Contains(out, []byte("warning:"))
			if err != nil || bad {
				fails[i] = fmt.Sprintf("%s 未通过：\n%s", c.name, bytes.TrimSpace(out))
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
	// 每层各自一份耗时：-race 下同一测试慢 6~10 倍，混用会把分片算歪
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
