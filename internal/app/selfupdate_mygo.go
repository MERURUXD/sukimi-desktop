package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

// mygoFeed reads the Dev feed that mygo.json's updates configures. MyGo verifies the Ed25519 signature over the
// app identifier, target, version and SHA-256 of each archive with the key built into the app, refuses versions not
// newer than the running one, and swaps the files in only after that, keeping the previous version for rollback.
type mygoFeed struct{}

func (mygoFeed) Enabled() bool { return mygo.Updater.Enabled() }

func (mygoFeed) Check(ctx context.Context) (updateOffer, error) {
	up, err := mygo.Updater.Check(ctx)
	// MyGo reports a missing manifest only as text: "GET <url>: 404 Not Found".
	if err != nil && strings.HasSuffix(err.Error(), ": 404 Not Found") {
		return nil, fmt.Errorf("%w: %w", errNoDevBuild, err)
	}
	if err != nil || up == nil {
		return nil, err
	}
	return mygoOffer{up}, nil
}

type mygoOffer struct{ up *mygo.Update }

func (o mygoOffer) Version() string { return o.up.Version }
func (o mygoOffer) Notes() string   { return o.up.Notes }

func (o mygoOffer) Install(ctx context.Context, progress func(done, total int64)) error {
	if runtime.GOOS != "darwin" {
		return o.up.Install(ctx, progress)
	}
	installed, err := installedBundle()
	if err != nil {
		return err
	}
	// Check the signing identity before downloading, so a missing certificate costs no download.
	if _, _, _, err := resignIdentityFor(ctx, execSign, installed); err != nil {
		return err
	}
	if err := o.up.Install(ctx, progress); err != nil {
		return err
	}
	// Signing is not cancelled with the download: a quit mid-way leaves the bundle hidden from MyGo's exit helper.
	return resignStaged(context.WithoutCancel(ctx), execSign, installed, o.up.Version, bundleVersion)
}

func installedBundle() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if !strings.HasSuffix(bundle, ".app") {
		return "", errors.New("the running executable is not inside an app bundle")
	}
	return bundle, nil
}

func execSign(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

func bundleVersion(bundle string) string {
	out, err := exec.Command("plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", filepath.Join(bundle, "Contents", "Info.plist")).Output()
	if err != nil {
		return ""
	}
	return string(bytes.TrimSpace(out))
}
