// testall 跑全仓测试，根包按进程分片并行：
//
//	go run ./internal/tools/testall          # 全套，等同 CGO_ENABLED=0 go test ./...
//	go run ./internal/tools/testall -quick   # 快速层：跳过 heavyTest 标出的重测试（-short）
//	go run ./internal/tools/testall -race    # 竞态检测，需要 gcc 在 PATH 里
//
// 根包的界面测试几乎全花在 Tester 的 CPU 光栅化上，单进程串行要 6～7 分钟。
// mygo 的 Tester 共用包级状态（文字排版、窗口按钮），同一进程里 t.Parallel 会数据竞争，
// 所以只编译一次测试程序，起多个进程各跑一份互不重叠的测试。
// 每次跑完把各测试耗时记进用户缓存目录（全套和快速层各一份），下次按耗时均衡分片。
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const rootPkg = "github.com/MERURUXD/sukimi-desktop"

// 没记过耗时的测试按这个估，大多数界面测试在这一档
const unknownCost = 0.3

var (
	shards    = flag.Int("n", max(2, runtime.NumCPU()/3), "根包测试分几个进程")
	race      = flag.Bool("race", false, "开竞态检测；默认同时跳过重测试（等同 -quick）")
	quick     = flag.Bool("quick", false, "快速层：带 -short 跑，跳过重测试")
	run       = flag.String("run", "", "只跑名字匹配的测试（同 go test -run，只作用于根包的顶层测试名；给了它其余包不跑）")
	timeout   = flag.Duration("timeout", 10*time.Minute, "根包每个分片的超时")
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

	pkgs := goList(env)
	var others []string
	for _, p := range pkgs {
		if p != rootPkg {
			others = append(others, p)
		}
	}
	// 其余包和根包同时跑：它们很快，也有 go test 自己的缓存
	var otherOut []byte
	var otherErr error
	var wg sync.WaitGroup
	if *run == "" && len(others) > 0 {
		wg.Go(func() {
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
	bin := filepath.Join(dir, "root.test.exe")
	build := exec.Command("go", append(append([]string{"test", "-c", "-o", bin}, raceArgs...), ".")...)
	build.Env, build.Stdout, build.Stderr = env, os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		wg.Wait()
		fatal(fmt.Errorf("编译根包测试失败：%w", err))
	}

	names := listTests(bin, *run)
	if len(names) == 0 {
		wg.Wait()
		fatal(fmt.Errorf("根包没有名字匹配 -run %q 的测试", *run))
	}
	times := loadTimes()
	groups := balance(names, times, *shards)

	results := make([]shardResult, len(groups))
	for i, g := range groups {
		wg.Go(func() { results[i] = runShard(bin, env, g, quickRun) })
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

	slowest := 0.0
	for _, r := range results {
		slowest = max(slowest, r.wall.Seconds())
	}
	// 选中的测试全被 -short 跳过时 go test 照样退出 0，这里不当作通过
	if ran == 0 {
		failed = true
		fmt.Println("testall: 选中的根包测试全部被跳过（多半是 -quick 下只选中了重测试），没有一个真正运行")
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
		note += "；-run 只作用于根包，其余包未跑"
	}
	fmt.Printf("%s\t%s\t%d 个测试分 %d 个进程%s，最慢一份 %.1fs，总计 %.1fs\n",
		status, rootPkg, len(names), len(groups), note, slowest, time.Since(start).Seconds())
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
		fatal(fmt.Errorf("列不出根包测试：%w", err))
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
	return slices.DeleteFunc(groups, func(g []string) bool { return len(g) == 0 })
}

type shardResult struct {
	out          []byte
	err          error
	wall         time.Duration
	times        map[string]float64
	ran, skipped int // 顶层测试真正跑了（通过或失败）与被跳过的个数
}

func runShard(bin string, env []string, names []string, short bool) shardResult {
	start := time.Now()
	args := []string{"-test.run", "^(" + strings.Join(names, "|") + ")$", "-test.v", "-test.count=1", "-test.timeout=" + timeout.String()}
	if short {
		args = append(args, "-test.short")
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	r := shardResult{out: out, err: err, wall: time.Since(start), times: map[string]float64{}}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if m := resultLine.FindStringSubmatch(sc.Text()); m != nil {
			if m[1] == "SKIP" {
				r.skipped++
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
