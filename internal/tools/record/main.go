// record runs the app's screenshot and video tests with their frames drawn on the GPU:
//
//	SUKIMI_PEEK_VIDEO=/tmp/peek go run ./internal/tools/record -run '^TestReaderSettingsPeekVideo$'
//
// Set the environment variable the test asks for, as with go test. Videos also need ffmpeg.
//
// MyGo's Tester only renders on the CPU, where the real glass shaders take seconds a frame. Its offscreen Metal and
// Direct3D renderers are internal, so this keeps a copy of the pinned MyGo in the user cache, replaces Tester.Image in it,
// and tests against that copy through a temporary -modfile. The repository, go.mod and normal builds stay untouched.
//
// Painter.Accelerated reports true in these runs, so tests draw what the app draws in a window. Without a GPU a run fails
// rather than fall back. Keep pixel assertions on go test or testall.
package main

import (
	"bytes"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	mygoPath = "github.com/egoist/mygo"
	appPkg   = "./internal/app"

	testerFile = "ui/tester.go"
	imageFunc  = "func (t *Tester) Image() *image.RGBA {"
	cpuFunc    = "func (t *Tester) cpuImage() *image.RGBA {"
)

//go:embed patch/*.txt
var patches embed.FS

func main() {
	log.SetFlags(0)
	log.SetPrefix("record: ")
	run := flag.String("run", "", "Run matching app tests (required)")
	timeout := flag.Duration("timeout", 10*time.Minute, "Timeout for the test run")
	flag.Parse()
	if *run == "" || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := record(*run, *timeout); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(1) // go test already said why.
		}
		log.Fatal(err)
	}
}

func record(run string, timeout time.Duration) error {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return fmt.Errorf("no GPU renderer set up for %s", runtime.GOOS)
	}
	gomod, err := output("go", "env", "GOMOD")
	if err != nil {
		return err
	}
	root := filepath.Dir(gomod)
	src, version, err := pinned()
	if err != nil {
		return err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	// A stable path keeps Go's build cache valid between runs.
	dir := filepath.Join(cache, "sukimi-record", "mygo-"+version)
	if err := prepare(src, dir); err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "sukimi-record-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for from, to := range map[string]string{"go.mod": "record.mod", "go.sum": "record.sum"} {
		b, err := os.ReadFile(filepath.Join(root, from))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(tmp, to), b, 0o644); err != nil {
			return err
		}
	}
	mod := filepath.Join(tmp, "record.mod")
	if _, err := output("go", "mod", "edit", "-replace", mygoPath+"="+dir, mod); err != nil {
		return err
	}
	cmd := exec.Command("go", "test", "-modfile="+mod, "-count=1", "-v", "-timeout", timeout.String(), "-run", run, appPkg)
	cmd.Dir, cmd.Stdout, cmd.Stderr = root, os.Stdout, os.Stderr
	return cmd.Run()
}

// pinned returns the directory and version of the MyGo that go.mod names.
func pinned() (dir, version string, err error) {
	out, err := output("go", "list", "-m", "-f", "{{.Dir}}\n{{.Version}}", mygoPath)
	if err != nil {
		return "", "", err
	}
	dir, version, ok := strings.Cut(out, "\n")
	if !ok || dir == "" || version == "" {
		return "", "", fmt.Errorf("cannot locate %s: %q", mygoPath, out)
	}
	return dir, strings.TrimSpace(version), nil
}

// prepare copies src to dir once, then brings its patches up to date.
func prepare(src, dir string) error {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		log.Printf("copying MyGo to %s", dir)
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return err
		}
		tmp, err := os.MkdirTemp(filepath.Dir(dir), "copy-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		if err := os.CopyFS(filepath.Join(tmp, "mygo"), os.DirFS(src)); err != nil {
			return err
		}
		// Another run may have finished its copy first.
		if err := os.Rename(filepath.Join(tmp, "mygo"), dir); err != nil {
			if _, statErr := os.Stat(dir); statErr != nil {
				return err
			}
		}
	} else if err != nil {
		return err
	}
	tester, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(testerFile)))
	if err != nil {
		return err
	}
	if tester, err = patchTester(tester); err != nil {
		return err
	}
	if err := update(filepath.Join(dir, filepath.FromSlash(testerFile)), tester); err != nil {
		return err
	}
	names, err := fs.Glob(patches, "patch/*.txt")
	if err != nil {
		return err
	}
	for _, name := range names {
		b, err := patches.ReadFile(name)
		if err != nil {
			return err
		}
		to := strings.TrimSuffix(filepath.Base(name), ".txt")
		if err := update(filepath.Join(dir, "ui", to), b); err != nil {
			return err
		}
	}
	return nil
}

// patchTester makes way for the Image of patch/sukimi_image.go.txt.
func patchTester(src []byte) ([]byte, error) {
	if n := bytes.Count(src, []byte(imageFunc)); n != 1 {
		return nil, fmt.Errorf("%s of the pinned MyGo has %d of %q; update internal/tools/record", testerFile, n, imageFunc)
	}
	return bytes.Replace(src, []byte(imageFunc), []byte(cpuFunc), 1), nil
}

// update replaces path in one step, so that a run compiling the copy never reads half a file.
func update(path string, b []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), "record-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func output(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}
