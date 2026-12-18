// release builds the Windows and macOS distribution packages:
//
//	go run ./internal/tools/release                          # host platform
//	go run ./internal/tools/release -platform darwin/arm64   # pass remaining arguments through to mygo build
//
// Build with mygo_nowebview to exclude the Windows WebView2 dependency. Remove this tag before embedding web content.
// For darwin/arm64 or darwin/universal, stage the verified ONNX Runtime files in resources/darwin/upscale.
// The universal app shares these resources between slices; Intel does not load this runtime. Remove staged files after the build.
//
// macOS builds also compile the Swift desktop widget extension (see widgets.go), which MyGo puts in Contents/PlugIns.
// macOS does not show widgets from ad hoc-signed apps, so look for a code signing identity when -sign is omitted.
// Prefer SUKIMI_SIGN_IDENTITY, then Developer ID Application, then Apple Development; warn when falling back to ad hoc signing.
package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	ortVersion = "1.24.4"
	ortDigest  = "93787795f47e1eee369182e43ed51b9e5da0878ab0346aecf4258979b8bba989"
)

var macTarget = regexp.MustCompile(`^darwin/(arm64|universal)$`)

func main() {
	if err := run(os.Args[1:]); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func goOutput(args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// platformArg reads -platform from the arguments passed to MyGo and stops at --.
func platformArg(args []string) (value string, ok bool) { return flagArg(args, "platform") }

func flagArg(args []string, name string) (value string, ok bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		for _, prefix := range []string{"-" + name + "=", "--" + name + "="} {
			if v, found := strings.CutPrefix(a, prefix); found {
				value, ok = v, true
			}
		}
		if (a == "-"+name || a == "--"+name) && i+1 < len(args) {
			i++
			value, ok = args[i], true
		}
	}
	return value, ok
}

func run(args []string) error {
	gomod, err := goOutput("env", "GOMOD")
	if err != nil {
		return err
	}
	if gomod == "" || gomod == os.DevNull {
		return errors.New("run this command from within the repository")
	}
	root := filepath.Dir(gomod)

	platforms, ok := platformArg(args)
	if !ok {
		hostOS, err := goOutput("env", "GOHOSTOS")
		if err != nil {
			return err
		}
		hostArch, err := goOutput("env", "GOHOSTARCH")
		if err != nil {
			return err
		}
		platforms = hostOS + "/" + hostArch
	}

	if needsMacRuntime(platforms) {
		stage := filepath.Join(root, "resources", "darwin", "upscale")
		defer os.RemoveAll(stage)
		if err := stageMacRuntime(stage); err != nil {
			return err
		}
	}
	if arches := macArches(platforms); len(arches) > 0 {
		// The extension's short version must match the app's, including a -version override such as a Dev build's.
		version, _ := flagArg(args, "version")
		if err := buildWidgets(root, arches, strings.TrimPrefix(version, "v")); err != nil {
			return err
		}
		if _, given := flagArg(args, "sign"); !given {
			if id := signingIdentity(); id != "" {
				args = append([]string{"-sign", id}, args...)
			} else {
				fmt.Fprintln(os.Stderr, "release: no code signing identity found in the keychain; using ad hoc signing. macOS will not show widgets from an ad hoc-signed app.")
			}
		}
	}

	// Let MyGo handle Ctrl+C. Ignore it here so the wrapper can still run its deferred cleanup.
	signal.Ignore(os.Interrupt)
	cmd := exec.Command("go", append([]string{"tool", "mygo", "build"}, args...)...)
	cmd.Dir = root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	flags := strings.TrimSpace(os.Getenv("GOFLAGS") + " -tags=mygo_nowebview")
	cmd.Env = append(os.Environ(), "GOFLAGS="+flags)
	return cmd.Run()
}

func needsMacRuntime(platforms string) bool {
	for p := range strings.SplitSeq(platforms, ",") {
		if macTarget.MatchString(strings.TrimSpace(p)) {
			return true
		}
	}
	return false
}

// stageMacRuntime downloads macOS arm64 ONNX Runtime, verifies SHA-256, and stages only the four required files.
func stageMacRuntime(stage string) error {
	asset := "onnxruntime-osx-arm64-" + ortVersion
	url := fmt.Sprintf("https://github.com/microsoft/onnxruntime/releases/download/v%s/%s.tgz", ortVersion, asset)

	tmp, err := os.MkdirTemp("", "sukimi-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	archive := filepath.Join(tmp, asset+".tgz")
	if err := download(url, archive); err != nil {
		return err
	}

	// Use fixed destination names and ship the corresponding license notices with the app.
	files := map[string]string{
		asset + "/lib/libonnxruntime." + ortVersion + ".dylib": "libonnxruntime." + ortVersion + ".dylib",
		asset + "/LICENSE":               "LICENSE-onnxruntime.txt",
		asset + "/ThirdPartyNotices.txt": "ThirdPartyNotices-onnxruntime.txt",
		asset + "/Privacy.md":            "Privacy-onnxruntime.md",
	}
	if err := os.MkdirAll(filepath.Dir(stage), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(stage, 0o755); err != nil {
		return err
	}
	return extract(archive, stage, files)
}

func download(url, dest string) error {
	client := &http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("download ONNX Runtime: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download ONNX Runtime: %s", resp.Status)
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), resp.Body); err != nil {
		return fmt.Errorf("download ONNX Runtime: %w", err)
	}
	if hex.EncodeToString(h.Sum(nil)) != ortDigest {
		return errors.New("ONNX Runtime archive SHA-256 does not match")
	}
	return nil
}

// extract copies only the mapped archive paths to their matching names in dir and fails if an expected entry is missing.
func extract(archive, dir string, files map[string]string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("extract ONNX Runtime: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	done := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("extract ONNX Runtime: %w", err)
		}
		name, want := files[hdr.Name]
		if !want || hdr.Typeflag != tar.TypeReg {
			continue
		}
		out, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_EXCL, os.FileMode(hdr.Mode).Perm()|0o600)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, tr)
		if err := errors.Join(copyErr, out.Close()); err != nil {
			return fmt.Errorf("extract ONNX Runtime: %w", err)
		}
		done[hdr.Name] = true
	}
	for name := range files {
		if !done[name] {
			return fmt.Errorf("ONNX Runtime archive is missing %s", name)
		}
	}
	return nil
}
