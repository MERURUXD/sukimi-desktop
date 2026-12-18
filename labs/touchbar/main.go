// touchbar builds and runs Touch Bar Lab on macOS. The experiments require a Mac with a Touch Bar.
//
//	go run ./labs/touchbar                        # interactive: select an experiment and use the Touch Bar
//	go run ./labs/touchbar -capture path          # run all experiments, capturing the Touch Bar and measurements
//	go run ./labs/touchbar -only I,C3             # run experiment IDs starting with these prefixes
//	go run ./labs/touchbar -mygo [-capture path]  # MyGo integration experiment in mygo/
//	go run ./labs/touchbar -app-controls on|off   # change the Lab's per-app system preference and restart Control Strip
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

// buildMyGo uses the regular mygo build path to check that the native module is packaged and signed with the app.
// Use the same bundle identifier as the Lab so both builds share its display-mode preference.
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

// autoRun drives capture mode. At each @capture marker, take a screenshot and sample system processes, then resume the app.
// Capture from this process using the Terminal's existing Screen Recording permission.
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
	// The Touch Bar dims after roughly a minute of inactivity, leaving black captures and missing reports.
	awake := exec.Command("caffeinate", "-u", "-d", "-t", "1800")
	if err := awake.Start(); err != nil {
		return fmt.Errorf("caffeinate: %w", err)
	}
	defer func() { _ = awake.Process.Kill(); _ = awake.Wait() }()
	if err := cmd.Start(); err != nil {
		return err
	}
	// On error, kill the app if it is still paused at a capture marker. Closing stdin does not make it exit.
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
		// Calculate CPU usage from cumulative process time since the experiment began or the previous capture.
		now := systemCPU()
		sample := map[string]any{"capture": name, "cpuPercent": now.since(mark)}
		shot := filepath.Join(dir, name+".png")
		// Remove the previous shot of the same name so a failed capture cannot leave an old image in this run's sheet.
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

// cpuMark records cumulative CPU times for the relevant system processes at one instant.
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
			// ps reports cumulative CPU time as minutes:seconds.hundredths.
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

// setAppControls changes only the Lab's own entry, leaving global display mode and other apps intact.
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
		// Ignore deletion errors when the key did not exist.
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
