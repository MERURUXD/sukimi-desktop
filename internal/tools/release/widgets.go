package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// 小组件扩展：widgets/Sources 下的 Swift 用 swiftc 直接编（不需要 Xcode），
// 包成 build/widgets/SukimiWidgets.appex，mygo.json 的 macos.extensions 指向它，mygo build 嵌进 Contents/PlugIns。
// 先带着 widgets/Entitlements.plist 临时签名，mygo 再用应用的证书重签并保留这些权限。
const (
	widgetsName   = "SukimiWidgets"
	widgetsMinMac = "14.0" // containerBackground、contentMarginsDisabled 要 macOS 14
)

// macArches 是 platforms 里各个 macOS 目标要的 CPU 架构（swiftc 的写法）。
func macArches(platforms string) []string {
	var out []string
	for p := range strings.SplitSeq(platforms, ",") {
		var add []string
		switch strings.TrimSpace(p) {
		case "darwin/arm64":
			add = []string{"arm64"}
		case "darwin/amd64":
			add = []string{"x86_64"}
		case "darwin/universal":
			add = []string{"arm64", "x86_64"}
		}
		for _, a := range add {
			if !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
	}
	return out
}

func buildWidgets(root string, arches []string) error {
	var app struct {
		Identifier string `json:"identifier"`
		Version    string `json:"version"`
	}
	raw, err := os.ReadFile(filepath.Join(root, "mygo.json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &app); err != nil {
		return fmt.Errorf("mygo.json: %w", err)
	}
	src := filepath.Join(root, "widgets")
	sources, err := filepath.Glob(filepath.Join(src, "Sources", "*.swift"))
	if err != nil || len(sources) == 0 {
		return fmt.Errorf("no Swift source files found in widgets/Sources")
	}
	appex := filepath.Join(root, "build", "widgets", widgetsName+".appex")
	if err := os.RemoveAll(appex); err != nil {
		return err
	}
	contents := filepath.Join(appex, "Contents")
	if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "sukimi-widgets-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dev, err := developerDir()
	if err != nil {
		return err
	}
	protocols := filepath.Join(tmp, "protocols.json")
	if err := os.WriteFile(protocols, []byte(intentProtocols), 0o644); err != nil {
		return err
	}
	var slicesOut []string
	for _, arch := range arches {
		out := filepath.Join(tmp, arch)
		// 入口须是 Foundation 的 NSExtensionMain（同 Xcode 给扩展加的 -e）：由它按 Info.plist 认出扩展类型再交给 @main 的
		// WidgetBundle。直接从 WidgetBundle.main 起，ExtensionFoundation 认不出类型，一启动就断言崩溃，小组件库里也就没有它。
		// 常量表（-emit-const-values-path）供下面提取 App Intents 元数据。
		args := append([]string{"swiftc", "-O", "-wmo", "-parse-as-library", "-application-extension",
			"-target", arch + "-apple-macos" + widgetsMinMac, "-module-name", widgetsName,
			"-emit-const-values-path", out + ".swiftconstvalues",
			"-Xfrontend", "-const-gather-protocols-file", "-Xfrontend", protocols,
			"-Xlinker", "-e", "-Xlinker", "_NSExtensionMain", "-o", out}, sources...)
		if err := runDev(dev, "xcrun", args...); err != nil {
			return fmt.Errorf("compile the widget extension for %s: %w", arch, err)
		}
		slicesOut = append(slicesOut, out)
	}
	exe := filepath.Join(contents, "MacOS", widgetsName)
	if len(slicesOut) == 1 {
		err = os.Rename(slicesOut[0], exe)
	} else {
		err = runTool("lipo", append([]string{"-create", "-output", exe}, slicesOut...)...)
	}
	if err != nil {
		return err
	}
	if err := runTool("cp", "-R", filepath.Join(src, "Resources"), filepath.Join(contents, "Resources")); err != nil {
		return err
	}
	if err := extractIntents(dev, tmp, sources, slicesOut[0]+".swiftconstvalues", arches[0], filepath.Join(contents, "Resources")); err != nil {
		return fmt.Errorf("extract widget App Intents metadata: %w", err)
	}
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), widgetsInfoPlist(app.Identifier, app.Version, buildNumber(time.Now())), 0o644); err != nil {
		return err
	}
	if err := runTool("codesign", "--force", "--sign", "-", "--entitlements", filepath.Join(src, "Entitlements.plist"), appex); err != nil {
		return err
	}
	return checkExtensionEntry(exe)
}

// 按钮（Button(intent:)）要扩展里带 Metadata.appintents：系统按它找到 AppIntent 再在扩展里执行，少了它按钮点了没反应。
// Xcode 编译时自动提取，这里照它的步骤：swiftc 按下列协议导出常量表，appintentsmetadataprocessor 读源码与常量表写出元数据。
// 提取工具只随 Xcode 提供，命令行工具里没有，所以编小组件要装 Xcode。
const intentProtocols = `["AppIntent","EntityQuery","AppEntity","TransientEntity","AppEnum","AppShortcutProviding",
"AppShortcutsProvider","AnyResolverProviding","AppIntentsPackage","DynamicOptionsProvider","_IntentValueRepresentable",
"IntentValueQuery","Resolver","WidgetConfigurationIntent","ControlConfigurationIntent","SetValueIntent"]`

// developerDir 找带 App Intents 提取工具的开发者目录：DEVELOPER_DIR 或 xcode-select 选中的那个有就用它，
// 否则用 /Applications/Xcode.app（装了 Xcode 但 xcode-select 仍指着命令行工具，是常见情形）。
func developerDir() (string, error) {
	var tried []string
	for _, dir := range []string{os.Getenv("DEVELOPER_DIR"), "/Applications/Xcode.app/Contents/Developer"} {
		cmd := exec.Command("xcrun", "--find", "appintentsmetadataprocessor")
		if dir != "" {
			cmd.Env = append(os.Environ(), "DEVELOPER_DIR="+dir)
		}
		if cmd.Run() == nil {
			return dir, nil
		}
		tried = append(tried, cmp.Or(dir, "xcode-select"))
	}
	return "", fmt.Errorf("building the widget extension requires Xcode for the App Intents metadata processor (searched: %s)", strings.Join(tried, ", "))
}

func extractIntents(dev, tmp string, sources []string, constValues, arch, resources string) error {
	sourceList, valuesList := filepath.Join(tmp, "sources.txt"), filepath.Join(tmp, "constvalues.txt")
	if err := os.WriteFile(sourceList, []byte(strings.Join(sources, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(valuesList, []byte(constValues+"\n"), 0o644); err != nil {
		return err
	}
	query := func(args ...string) (string, error) {
		cmd := exec.Command("xcrun", args...)
		if dev != "" {
			cmd.Env = append(os.Environ(), "DEVELOPER_DIR="+dev)
		}
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	sdk, err := query("--sdk", "macosx", "--show-sdk-path")
	if err != nil {
		return err
	}
	swiftc, err := query("--find", "swiftc")
	if err != nil {
		return err
	}
	xcode, err := query("xcodebuild", "-version")
	if err != nil {
		return err
	}
	build := xcode[strings.LastIndex(xcode, " ")+1:]
	toolchain := filepath.Dir(filepath.Dir(filepath.Dir(swiftc))) // …/XcodeDefault.xctoolchain/usr/bin/swiftc
	if err := runDev(dev, "xcrun", "appintentsmetadataprocessor", "--quiet-warnings",
		"--output", resources, "--toolchain-dir", toolchain, "--module-name", widgetsName, "--sdk-root", sdk,
		"--xcode-version", build, "--platform-family", "macOS", "--deployment-target", widgetsMinMac,
		"--target-triple", arch+"-apple-macos"+widgetsMinMac,
		"--source-file-list", sourceList, "--swift-const-vals-list", valuesList); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(resources, "Metadata.appintents", "extract.actionsdata")); err != nil {
		return fmt.Errorf("widget metadata extraction did not produce Metadata.appintents: %w", err)
	}
	return nil
}

// checkExtensionEntry 直接运行编好的扩展：入口是 NSExtensionMain 时它认出自己是扩展、拒绝独立运行并退出；
// 入口不对时会在 ExtensionFoundation 里断言崩溃，系统同样起不来它，小组件库里就没有。
func checkExtensionEntry(exe string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, exe).CombinedOutput()
	if !strings.Contains(string(out), "An XPC Service cannot be run directly.") {
		return fmt.Errorf("macOS cannot load the widget extension because its entry point is incorrect (direct launch output: %q)", strings.TrimSpace(string(out)))
	}
	return nil
}

// buildNumber 是扩展的 CFBundleVersion，每次打包递增：系统按它判断扩展有没有更新，没变就沿用缓存的小组件列表，
// 新加的小组件不进小组件库（12-12 实测）。按打包时刻的分钟数取，单调递增即可。
func buildNumber(t time.Time) string {
	return fmt.Sprint(t.Unix() / 60)
}

func widgetsInfoPlist(identifier, version, build string) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
`)
	str := func(k, v string) { fmt.Fprintf(&b, "\t<key>%s</key>\n\t<string>%s</string>\n", k, v) }
	str("CFBundleIdentifier", identifier+".widgets")
	str("CFBundleExecutable", widgetsName)
	str("CFBundleName", widgetsName)
	str("CFBundleDisplayName", "Sukimi")
	str("CFBundlePackageType", "XPC!")
	str("CFBundleInfoDictionaryVersion", "6.0")
	str("CFBundleShortVersionString", version)
	str("CFBundleVersion", build)
	str("CFBundleDevelopmentRegion", "zh-Hans")
	str("LSMinimumSystemVersion", widgetsMinMac)
	b.WriteString(`	<key>CFBundleLocalizations</key>
	<array>
		<string>zh-Hans</string>
		<string>en</string>
	</array>
	<key>CFBundleSupportedPlatforms</key>
	<array>
		<string>MacOSX</string>
	</array>
	<key>NSExtension</key>
	<dict>
		<key>NSExtensionPointIdentifier</key>
		<string>com.apple.widgetkit-extension</string>
	</dict>
</dict>
</plist>
`)
	return []byte(b.String())
}

var identityLine = regexp.MustCompile(`^\s*\d+\) ([0-9A-F]{40}) "([^"]+)"`)

// signingIdentity 挑签名证书：SUKIMI_SIGN_IDENTITY 优先，其次 Developer ID Application，再次 Apple Development。
// 返回证书的 SHA-1（同名证书有多张时不歧义），找不到为空。
func signingIdentity() string {
	if id := os.Getenv("SUKIMI_SIGN_IDENTITY"); id != "" {
		return id
	}
	out, err := exec.Command("security", "find-identity", "-v", "-p", "codesigning").Output()
	if err != nil {
		return ""
	}
	return pickIdentity(string(out))
}

func pickIdentity(list string) string {
	for _, prefix := range []string{"Developer ID Application:", "Apple Development:"} {
		for line := range strings.SplitSeq(list, "\n") {
			if m := identityLine.FindStringSubmatch(line); m != nil && strings.HasPrefix(m[2], prefix) {
				return m[1]
			}
		}
	}
	return ""
}

func runTool(name string, args ...string) error {
	return runDev("", name, args...)
}

// runDev 在开发者目录 dev（空为系统选中的）下运行工具，输出转到 stderr。
func runDev(dev, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if dev != "" {
		cmd.Env = append(os.Environ(), "DEVELOPER_DIR="+dev)
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}
