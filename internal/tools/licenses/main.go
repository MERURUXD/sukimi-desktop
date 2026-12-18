// licenses generates resources/third-party-licenses.txt for the dependencies included in the Windows/amd64 build:
//
//	go run ./internal/tools/licenses          # regenerate
//	go run ./internal/tools/licenses -check   # check whether the list is current
//
// Resolve dependencies for Windows/amd64 regardless of the host platform.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	licenseFile = "resources/third-party-licenses.txt"
	selfCommand = "go run ./internal/tools/licenses"
	ownModule   = "github.com/meruruxd/"
)

var licenseName = regexp.MustCompile(`(?i)^(LICEN[CS]E|COPYING|NOTICE|PATENTS|COPYRIGHT|OFL)(\.|$)`)

// Components outside the Go dependency graph: ported code, embedded fonts, and dictionary data.
var extraComponents = map[string]string{
	"github.com/kubai087/glasswork (ported code)":               "resources/ported/glasswork",
	"github.com/kubai087/kubai-icons (icons and ported motion)": "resources/ported/kubai-icons",
	"Space Grotesk (font)":                                      "resources/fonts/spacegrotesk",
	"Noto Sans SC (font, subset)":                               "resources/fonts/notosanssc",
	"OpenCC (dictionary data)":                                  "internal/hanzi/opencc",
}

func main() {
	check := flag.Bool("check", false, "check whether the embedded license list is up to date without writing it")
	flag.Parse()
	if err := run(*check); err != nil {
		fmt.Fprintln(os.Stderr, "licenses:", err)
		os.Exit(1)
	}
}

// compareFold sorts case-insensitively like the previous PowerShell Sort-Object script, so changing tools does not reorder the list.
func compareFold(a, b string) int {
	if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func goOutput(args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// collector records license files per component as relative paths mapped to absolute paths. Scan each directory only once.
type collector struct {
	licenses map[string]map[string]string
	seen     map[string]bool
}

func (c *collector) addDir(component, dir, base string) error {
	if c.seen[dir] {
		return nil
	}
	c.seen[dir] = true
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !licenseName.MatchString(e.Name()) {
			continue
		}
		full := filepath.Join(dir, e.Name())
		rel, err := filepath.Rel(base, full)
		if err != nil {
			return err
		}
		c.licenses[component][filepath.ToSlash(rel)] = full
	}
	return nil
}

// goLicense locates the Go distribution license. Homebrew puts it one directory above GOROOT (libexec).
func goLicense(goroot string) (string, error) {
	for _, dir := range []string{goroot, filepath.Dir(goroot)} {
		path := filepath.Join(dir, "LICENSE")
		_, err := os.Stat(path)
		if err == nil {
			return path, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("Go LICENSE not found in %s or its parent directory", goroot)
}

func run(check bool) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return fmt.Errorf("run this command from the repository root: %w", err)
	}
	goRoot, err := goOutput("env", "GOROOT")
	if err != nil {
		return err
	}
	version, err := goOutput("env", "GOVERSION")
	if err != nil {
		return err
	}
	listing, err := goOutput("list", "-deps", "-mod=readonly", "-buildvcs=false",
		"-f", "{{.ImportPath}}|{{.Dir}}{{with .Module}}{{if not .Main}}|{{.Path}}|{{.Version}}|{{.Dir}}{{end}}{{end}}", ".")
	if err != nil {
		return fmt.Errorf("resolve application dependencies: %w", err)
	}

	goComponent := "Go " + version
	c := &collector{
		licenses: map[string]map[string]string{goComponent: {}},
		seen:     map[string]bool{},
	}
	if err := c.addDir(goComponent, goRoot, goRoot); err != nil {
		return err
	}
	license, err := goLicense(goRoot)
	if err != nil {
		return err
	}
	c.licenses[goComponent]["LICENSE"] = license
	vendor := filepath.Join(goRoot, "src", "vendor")
	for line := range strings.SplitSeq(listing, "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) < 2 {
			continue
		}
		importPath, dir := f[0], filepath.FromSlash(f[1])
		var component, boundary, base string
		switch {
		case len(f) >= 5 && strings.HasPrefix(strings.ToLower(f[2]), ownModule):
			// Our own modules, including embedded Shiki, are not third-party; their dependencies are still listed.
			continue
		case len(f) >= 5:
			component = f[2] + " " + f[3]
			boundary, base = f[4], f[4]
			if c.licenses[component] == nil {
				c.licenses[component] = map[string]string{}
			}
		case strings.HasPrefix(importPath, "vendor/"):
			component, boundary, base = goComponent, vendor, goRoot
		default:
			continue
		}
		for dir != "" && strings.HasPrefix(dir, boundary) {
			if err := c.addDir(component, dir, base); err != nil {
				return err
			}
			if dir == boundary {
				break
			}
			dir = filepath.Dir(dir)
		}
	}
	for component, rel := range extraComponents {
		c.licenses[component] = map[string]string{}
		dir := filepath.Join(root, filepath.FromSlash(rel))
		if err := c.addDir(component, dir, dir); err != nil {
			return err
		}
	}

	var text strings.Builder
	text.WriteString("Sukimi Desktop - Third-party licenses (Windows/amd64)\n")
	fmt.Fprintf(&text, "Generated by %s. Do not edit.\n", selfCommand)
	components := make([]string, 0, len(c.licenses))
	for k := range c.licenses {
		components = append(components, k)
	}
	slices.SortFunc(components, compareFold)
	for _, component := range components {
		files := c.licenses[component]
		if len(files) == 0 {
			return fmt.Errorf("no license files found for %s", component)
		}
		fmt.Fprintf(&text, "\n===== %s =====\n", component)
		names := make([]string, 0, len(files))
		for k := range files {
			names = append(names, k)
		}
		slices.SortFunc(names, compareFold)
		for _, rel := range names {
			data, err := os.ReadFile(files[rel])
			if err != nil {
				return err
			}
			if !utf8.Valid(data) {
				return fmt.Errorf("%s is not valid UTF-8", files[rel])
			}
			body := strings.TrimRight(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
			fmt.Fprintf(&text, "\n--- %s ---\n%s\n", rel, body)
		}
	}

	target := filepath.Join(root, filepath.FromSlash(licenseFile))
	if check {
		old, err := os.ReadFile(target)
		if err != nil || !bytes.Equal(old, []byte(text.String())) {
			return fmt.Errorf("the embedded license list is out of date; run %s", selfCommand)
		}
		return nil
	}
	return os.WriteFile(target, []byte(text.String()), 0o644)
}
