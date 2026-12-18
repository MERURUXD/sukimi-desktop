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

// Compile the widget extension's Swift sources in widgets/Sources directly with swiftc.
// Package build/widgets/SukimiWidgets.appex. mygo.json points to it so MyGo can embed it in Contents/PlugIns.
// Sign the extension ad hoc with widgets/Entitlements.plist first. MyGo re-signs it with the app identity and preserves the entitlements.
const (
	widgetsName   = "SukimiWidgets"
	widgetsMinMac = "14.0" // containerBackground and contentMarginsDisabled require macOS 14.
)

// macArches returns the target macOS CPU architecture names used by swiftc.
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

func buildWidgets(root string, arches []string, version string) error {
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
	if version != "" {
		app.Version = version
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
		// Use Foundation's NSExtensionMain, as Xcode does. It reads Info.plist to identify the extension type, then invokes the @main
		// WidgetBundle. Calling WidgetBundle.main directly fails discovery: ExtensionFoundation asserts because the extension type is unknown.
		// Emit constant values for App Intents metadata extraction below.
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

// Widget buttons using Button(intent:) need Metadata.appintents so the system can find and run the intent in the extension.
// Reproduce Xcode's extraction: swiftc gathers protocol constant values, and appintentsmetadataprocessor reads those values and Swift sources.
// Xcode provides the extractor; the standalone Command Line Tools do not.
const intentProtocols = `["AppIntent","EntityQuery","AppEntity","TransientEntity","AppEnum","AppShortcutProviding",
"AppShortcutsProvider","AnyResolverProviding","AppIntentsPackage","DynamicOptionsProvider","_IntentValueRepresentable",
"IntentValueQuery","Resolver","WidgetConfigurationIntent","ControlConfigurationIntent","SetValueIntent"]`

// developerDir uses the developer directory selected by DEVELOPER_DIR or xcode-select if it has an App Intents extractor.
// Otherwise try /Applications/Xcode.app, such as when Xcode is installed but the Command Line Tools are still selected.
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

// checkExtensionEntry launches the built extension directly. With NSExtensionMain, the XPC service correctly refuses to run standalone.
// A wrong entry point can assert in ExtensionFoundation instead and prevent the widget from appearing in the gallery.
func checkExtensionEntry(exe string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, exe).CombinedOutput()
	if !strings.Contains(string(out), "An XPC Service cannot be run directly.") {
		return fmt.Errorf("macOS cannot load the widget extension because its entry point is incorrect (direct launch output: %q)", strings.TrimSpace(string(out)))
	}
	return nil
}

// Use a minute-based CFBundleVersion so later builds can invalidate the system's cached widget list.
// Builds within the same minute share a value; new widget types may not appear until the bundle version changes.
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

// signingIdentity honors SUKIMI_SIGN_IDENTITY, then tries Developer ID Application and Apple Development.
// Return a discovered certificate's SHA-1 to disambiguate matching names, or an empty string if none is available.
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

// runDev runs a tool with the selected developer directory (the default when dev is empty) and sends both outputs to stderr.
func runDev(dev, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if dev != "" {
		cmd.Env = append(os.Environ(), "DEVELOPER_DIR="+dev)
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}
