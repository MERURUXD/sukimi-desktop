package main

import (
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
		return fmt.Errorf("widgets/Sources 下没有 Swift 源码")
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
	var slicesOut []string
	for _, arch := range arches {
		out := filepath.Join(tmp, arch)
		// 入口须是 Foundation 的 NSExtensionMain（同 Xcode 给扩展加的 -e）：由它按 Info.plist 认出扩展类型再交给 @main 的
		// WidgetBundle。直接从 WidgetBundle.main 起，ExtensionFoundation 认不出类型，一启动就断言崩溃，小组件库里也就没有它。
		args := append([]string{"swiftc", "-O", "-parse-as-library", "-application-extension",
			"-target", arch + "-apple-macos" + widgetsMinMac, "-module-name", widgetsName,
			"-Xlinker", "-e", "-Xlinker", "_NSExtensionMain", "-o", out}, sources...)
		if err := runTool("xcrun", args...); err != nil {
			return fmt.Errorf("编译小组件扩展（%s）失败: %w", arch, err)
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
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), widgetsInfoPlist(app.Identifier, app.Version), 0o644); err != nil {
		return err
	}
	if err := runTool("codesign", "--force", "--sign", "-", "--entitlements", filepath.Join(src, "Entitlements.plist"), appex); err != nil {
		return err
	}
	return checkExtensionEntry(exe)
}

// checkExtensionEntry 直接运行编好的扩展：入口是 NSExtensionMain 时它认出自己是扩展、拒绝独立运行并退出；
// 入口不对时会在 ExtensionFoundation 里断言崩溃，系统同样起不来它，小组件库里就没有。
func checkExtensionEntry(exe string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, exe).CombinedOutput()
	if !strings.Contains(string(out), "An XPC Service cannot be run directly.") {
		return fmt.Errorf("小组件扩展的入口不对，系统无法加载它（直接运行时输出 %q）", strings.TrimSpace(string(out)))
	}
	return nil
}

func widgetsInfoPlist(identifier, version string) []byte {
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
	str("CFBundleVersion", version)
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
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}
