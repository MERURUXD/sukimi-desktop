// touchbar 构建并运行 Touch Bar Lab（macOS，需要带 Touch Bar 的机型才能看到结果）。
//
//	go run ./labs/touchbar                        # 交互模式：左侧选实验，手指在 Touch Bar 上操作
//	go run ./labs/touchbar -capture <目录>         # 自动轮播全部实验，逐个截取 Touch Bar 并记录读数
//	go run ./labs/touchbar -only I,C3             # 只跑 id 以这些前缀开头的实验
//	go run ./labs/touchbar -mygo [-capture <目录>] # MyGo 集成实验（mygo/）
//	go run ./labs/touchbar -app-controls on|off   # 只为 Lab 打开 / 撤销「App 控制」显示方式（改系统偏好，重启控制条）
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	bundleID   = "io.github.meruruxd.sukimi.touchbarlab"
	agent      = "com.apple.touchbar.agent"
	perAppKey  = "PresentationModePerApp"
	minimumMac = "14.0"
)

const infoPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>` + bundleID + `</string>
<key>CFBundleName</key><string>Touch Bar Lab</string>
<key>CFBundleExecutable</key><string>TouchBarLab</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>NSPrincipalClass</key><string>NSApplication</string>
<key>NSHighResolutionCapable</key><true/>
<key>LSMinimumSystemVersion</key><string>` + minimumMac + `</string>
</dict></plist>
`

func main() {
	capture := flag.String("capture", "", "run the experiments automatically and save screenshots and logs to this directory")
	only := flag.String("only", "", "run only experiments matching these comma-separated ID prefixes")
	appControls := flag.String("app-controls", "", "set or remove the Lab's App Controls preference (on or off)")
	buildOnly := flag.Bool("build", false, "build without launching the lab")
	mygoSpike := flag.Bool("mygo", false, "build and run the MyGo integration experiment")
	flag.Parse()
	if err := run(*capture, *only, *appControls, *buildOnly, *mygoSpike); err != nil {
		fmt.Fprintln(os.Stderr, "touchbar:", err)
		os.Exit(1)
	}
}

func run(capture, only, appControls string, buildOnly, mygoSpike bool) error {
	if runtime.GOOS != "darwin" {
		return errors.New("Touch Bar Lab requires macOS")
	}
	switch appControls {
	case "":
	case "on":
		return setAppControls(true)
	case "off":
		return setAppControls(false)
	default:
		return errors.New("-app-controls accepts only on or off")
	}
	if mygoSpike && only != "" {
		return errors.New("-only cannot be combined with -mygo because the integration steps depend on each other")
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	builder := build
	if mygoSpike {
		builder = buildMyGo
	}
	binary, err := builder(root)
	if err != nil || buildOnly {
		return err
	}
	if capture != "" {
		return autoRun(binary, capture, only)
	}
	logDir := filepath.Join(root, "build", "touchbarlab", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return err
	}
	logPath := filepath.Join(logDir, time.Now().Format("20060102-150405")+".jsonl")
	fmt.Println("Writing logs to", logPath)
	args := []string{"--log", logPath}
	if only != "" {
		args = append(args, "--only", only)
	}
	cmd := exec.Command(binary, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func repoRoot() (string, error) {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		return "", err
	}
	mod := strings.TrimSpace(string(out))
	if mod == "" || mod == os.DevNull {
		return "", errors.New("run this command from within the repository")
	}
	return filepath.Dir(mod), nil
}

func build(root string) (string, error) {
	sources, err := filepath.Glob(filepath.Join(root, "labs", "touchbar", "Sources", "*.swift"))
	if err != nil || len(sources) == 0 {
		return "", fmt.Errorf("no Swift source files found (glob error: %v)", err)
	}
	app := filepath.Join(root, "build", "touchbarlab", "TouchBarLab.app")
	binary := filepath.Join(app, "Contents", "MacOS", "TouchBarLab")
	if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(infoPlist), 0o644); err != nil {
		return "", err
	}
	args := []string{"swiftc", "-swift-version", "5", "-O", "-target", runtimeTarget(), "-o", binary}
	if err := passthrough("xcrun", append(args, sources...)...); err != nil {
		return "", err
	}
	return binary, passthrough("codesign", "--force", "--sign", "-", app)
}

// buildMyGo 走正式的 mygo build，顺带验证原生模块能随应用打包签名。
// 标识与 Lab 相同，共用那一条显示方式设置。
func buildMyGo(root string) (string, error) {
	cmd := exec.Command("go", "tool", "mygo", "build", "-skip-dmg")
	cmd.Dir = filepath.Join(root, "labs", "touchbar", "mygo")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("mygo build: %w", err)
	}
	app := filepath.Join(root, "build", "touchbarlab", "mygo", "darwin-"+runtime.GOARCH, "TouchBarMyGo.app")
	matches, err := filepath.Glob(filepath.Join(app, "Contents", "MacOS", "*"))
	if err != nil || len(matches) != 1 {
		return "", fmt.Errorf("could not identify the executable in %s", app)
	}
	return matches[0], nil
}

func runtimeTarget() string {
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x86_64"
	}
	return arch + "-apple-macos" + minimumMac
}

func passthrough(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// autoRun 驱动自动模式：应用每到一个状态打印 @capture，这里截屏、采系统进程占用，再放它走下一步。
// 截屏由本进程做，借用终端已有的屏幕录制授权。
func autoRun(binary, dir, only string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	args := []string{"--auto", "--log", filepath.Join(dir, "lab.jsonl")}
	if only != "" {
		args = append(args, "--only", only)
	}
	cmd := exec.Command(binary, args...)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	host, err := os.Create(filepath.Join(dir, "host.jsonl"))
	if err != nil {
		return err
	}
	defer host.Close()
	// 闲置约一分钟 Touch Bar 会熄屏，截到的是全黑且各项报告不可见
	awake := exec.Command("caffeinate", "-u", "-d", "-t", "1800")
	if err := awake.Start(); err != nil {
		return fmt.Errorf("caffeinate: %w", err)
	}
	defer func() { _ = awake.Process.Kill(); _ = awake.Wait() }()
	if err := cmd.Start(); err != nil {
		return err
	}
	// 中途出错返回时应用还停在截屏点，标准输入关闭也不会让它退出
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	finished := false
	var names, failed []string
	var mark cpuMark
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		if strings.HasPrefix(lines.Text(), "@begin ") {
			mark = systemCPU()
			continue
		}
		name, ok := strings.CutPrefix(lines.Text(), "@capture ")
		if !ok {
			if lines.Text() == "@done" {
				finished = true
			} else {
				fmt.Println(lines.Text())
			}
			continue
		}
		// 系统进程的占用按累计 CPU 时间差算，从装上实验或上一次截屏起
		now := systemCPU()
		sample := map[string]any{"capture": name, "cpuPercent": now.since(mark)}
		shot := filepath.Join(dir, name+".png")
		// 先删掉上一轮的同名图，截屏失败时旧图不会混进这一轮的对照图
		if err := os.Remove(shot); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		err := passthrough("screencapture", "-b", shot)
		if err == nil {
			_, err = os.Stat(shot)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "Screenshot failed:", name, err)
			failed = append(failed, name)
		} else {
			fmt.Println("captured", name)
		}
		if err := json.NewEncoder(host).Encode(sample); err != nil {
			return err
		}
		names = append(names, name)
		mark = systemCPU()
		if _, err := io.WriteString(in, "next\n"); err != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		return err
	}
	if !finished {
		return errors.New("the lab exited before all experiments finished")
	}
	if err := writeSheets(dir, names); err != nil {
		return err
	}
	if len(failed) > 0 {
		return fmt.Errorf("screenshot failures (%d): %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
}

// cpuMark 是某一刻几个系统进程的累计 CPU 时间。
type cpuMark struct {
	at   time.Time
	used map[string]time.Duration
}

func systemCPU() cpuMark {
	mark := cpuMark{at: time.Now(), used: map[string]time.Duration{}}
	out, err := exec.Command("ps", "-axo", "time=,comm=").Output()
	if err != nil {
		return mark
	}
	for line := range strings.Lines(string(out)) {
		spent, path, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		switch name := filepath.Base(strings.TrimSpace(path)); name {
		case "TouchBarServer", "WindowServer", "ControlStrip":
			// ps 的累计时间形如 分:秒.百分秒
			var minutes int
			var seconds float64
			if _, err := fmt.Sscanf(spent, "%d:%f", &minutes, &seconds); err == nil {
				mark.used[name] = time.Duration(minutes)*time.Minute + time.Duration(seconds*float64(time.Second))
			}
		}
	}
	return mark
}

func (now cpuMark) since(start cpuMark) map[string]float64 {
	result := map[string]float64{}
	wall := now.at.Sub(start.at)
	if start.used == nil || wall <= 0 {
		return result
	}
	for name, used := range now.used {
		result[name] = math.Round(float64(used-start.used[name])/float64(wall)*1000) / 10
	}
	return result
}

// setAppControls 只增删 Lab 自己的那一条，不碰全局显示方式和其他应用的设置。
func setAppControls(on bool) error {
	modes := map[string]string{}
	exported, err := exec.Command("defaults", "export", agent, "-").Output()
	if err != nil {
		return fmt.Errorf("could not read Touch Bar preferences: %w", err)
	}
	extract := exec.Command("plutil", "-extract", perAppKey, "json", "-o", "-", "-")
	extract.Stdin = bytes.NewReader(exported)
	if raw, err := extract.Output(); err == nil {
		if err := json.Unmarshal(raw, &modes); err != nil {
			return fmt.Errorf("unrecognized format for %s; no changes made: %w", perAppKey, err)
		}
	}
	if on {
		modes[bundleID] = "appWithControlStrip"
	} else {
		delete(modes, bundleID)
	}
	if len(modes) == 0 {
		// 原本就没有这个键时删除会报错，忽略
		_ = exec.Command("defaults", "delete", agent, perAppKey).Run()
	} else {
		args := []string{"write", agent, perAppKey, "-dict"}
		for k, v := range modes {
			args = append(args, k, v)
		}
		if err := passthrough("defaults", args...); err != nil {
			return err
		}
	}
	return passthrough("killall", "ControlStrip")
}
