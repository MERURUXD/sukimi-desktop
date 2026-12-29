package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo"
)

type backupExportStub struct {
	backend.Backups
	write func(io.Writer) error
}

func (s backupExportStub) CreateBackup(_ context.Context, dst io.Writer) (int, error) {
	return 0, s.write(dst)
}

func TestBackupExportOwnsTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "example.tachibk")
	for name, data := range map[string]string{path: "original", path + ".part": "unrelated"} {
		if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name, want string) {
		t.Helper()
		if got, err := os.ReadFile(name); err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
	start := func(ctx context.Context, write func(io.Writer) error) func() *backupView {
		post := make(chan func(), 1)
		a := &app{
			sessionCtx: ctx,
			post:       func(fn func()) { post <- fn },
			backupView: &backupView{ctrl: &backupController{client: backupExportStub{write: write}}},
		}
		a.shell.saveCover = func(mygo.SaveDialogOptions) (string, error) { return path, nil }
		a.createBackup()
		return func() *backupView {
			runPosts(t, post, "backup export", func() bool { return !a.backupView.creating })
			return a.backupView
		}
	}

	// A backend may finish successfully after its session was canceled.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled := start(ctx, func(w io.Writer) error {
		_, err := io.WriteString(w, "obsolete")
		cancel()
		return err
	})
	if canceled().notice != nil {
		t.Fatal("canceled export reported success")
	}
	check(path, "original")
	check(path+".part", "unrelated")

	ready := make(chan struct{})
	gate, release := newReleaseGate(t)
	first := start(t.Context(), func(w io.Writer) error {
		_, err := io.WriteString(w, "complete")
		close(ready)
		<-gate
		return err
	})
	waitSignal(t, ready, "first backup write")
	second := start(t.Context(), func(w io.Writer) error {
		_, _ = io.WriteString(w, "partial")
		return errors.New("interrupted")
	})
	if second().problem == nil {
		t.Fatal("failed export did not report a problem")
	}
	check(path, "original")
	release()
	if first().notice == nil {
		t.Fatal("concurrent failure prevented successful export")
	}
	check(path, "complete")
	check(path+".part", "unrelated")
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatalf("unexpected files after export: %v, %v", entries, err)
	}
}
