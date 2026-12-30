package app

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	shikiserver "github.com/MERURUXD/shiki"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func localShelfHarness(t *testing.T) *harness {
	t.Helper()
	srv, err := shikiserver.New(t.Context(), shikiserver.Options{DataDir: t.TempDir(), Embedded: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	se := shiki.NewLocal(srv.Handler())
	if err := se.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.a.conn = se
	act(func() { h.a.screen = screenMain; h.a.section = sectionBrowse; h.a.openBrowse() })()
	h.until("source list", func() bool { return h.a.browse.srcState.loaded && h.a.browse.extState.loaded })
	return h
}

func TestLocalShelfFirstFolder(t *testing.T) {
	h := localShelfHarness(t)
	root := t.TempDir()
	if runtime.GOOS != "windows" {
		// The sibling without the trailing space must not be indexed.
		root = filepath.Join(root, "Books")
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		root += " "
	}
	dir := filepath.Join(root, "雪原来信", "1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "01.png")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 32, 48))); err != nil {
		t.Fatal(err)
	}
	f.Close()
	h.a.shell.openFile = func(o mygo.OpenDialogOptions) ([]string, error) {
		if !o.Directory {
			t.Error("expected folder picker")
		}
		return []string{root}, nil
	}
	h.click(zh.BrowseOpenSource(zh.LocalShelfTitle()))
	h.until("empty shelf", func() bool { return h.tt.HasText(zh.LocalShelfEmpty()) })
	h.a.localComics.pollInterval = time.Millisecond
	h.tt.Advance(time.Second)
	// Simulate opening a cached row before a pre-registration list returns.
	b := h.a.browse
	b.srcState.loading = true
	h.click(zh.LocalShelfAdd())
	h.until("scan completed", func() bool {
		st := h.a.localComics
		return len(st.roots) == 1 && st.scan(st.roots[0].ID) != nil && st.scan(st.roots[0].ID).phase == localScanSucceeded
	})
	act(func() { h.a.takeSources(b, nil, nil) })()
	h.until("first indexed comic", func() bool { return h.tt.HasText("雪原来信") })
	p := h.a.browse.open
	if p.src.id == localSetupID || len(p.items) != 1 || h.a.browse.setup != nil {
		t.Fatal("source was not resolved")
	}
	h.click(zh.LocalShelfFolders())
	h.tt.Advance(time.Second)
	h.until("folder actions", func() bool { return hasLabel(h, zh.LocalShelfRemove(root)) && !h.a.localComics.busy() })
	h.click(zh.LocalShelfScan(root))
	h.until("rescan", func() bool {
		return !h.a.localComics.busy() && !h.a.localComics.scan(h.a.localComics.roots[0].ID).active() && !p.loading
	})
	if len(p.items) != 1 {
		t.Fatal("rescan duplicated or lost the book")
	}
	h.click(zh.LocalShelfRemove(root))
	h.tt.Advance(repeatClickTime)
	h.click(zh.LocalShelfConfirm())
	h.until("empty again", func() bool { return len(p.items) == 0 && !p.loading && len(h.a.localComics.roots) == 0 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("closed", func() bool { return !p.folders.open })
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
}

func TestLocalShelfRemotePath(t *testing.T) {
	h := localShelfHarness(t)
	c := newFakeLocalComicsConn(false)
	c.Conn = h.a.conn
	c.scanRootFn = func(context.Context, string) (backend.LocalScanJob, error) { return nil, backend.ErrRejected }
	h.a.conn = c
	h.a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) {
		t.Error("remote session opened a local picker")
		return nil, nil
	}
	h.click(zh.BrowseOpenSource(zh.LocalShelfTitle()))
	h.until("remote shelf", func() bool { return h.tt.HasText(zh.LocalShelfEmpty()) })
	h.tt.Advance(time.Second)
	h.click(zh.LocalShelfRemote())
	h.until("server input", func() bool { return hasLabel(h, zh.LocalShelfPath()) && !h.a.localComics.busy() })
	h.tt.Advance(time.Second)
	const path = "/srv/fiction/volumes"
	h.typeInto(zh.LocalShelfPath(), path)
	h.click(zh.LocalShelfAddRemote())
	h.until("retryable scan", func() bool { return h.tt.HasText(zh.LocalShelfFailed()) && hasLabel(h, zh.LocalShelfScan(path)) })
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastAddedPath != path || c.addCalls.Load() != 1 {
		t.Fatal("server path changed or repeated")
	}
}

func TestLocalShelfPickerCannotCrossSessions(t *testing.T) {
	h := localShelfHarness(t)
	h.click(zh.BrowseOpenSource(zh.LocalShelfTitle()))
	h.until("empty shelf", func() bool { return h.tt.HasText(zh.LocalShelfEmpty()) })
	local := h.a.localComics
	remote := newFakeLocalComicsConn(false)
	remote.Conn = h.a.conn
	release := make(chan struct{})
	h.a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) {
		<-release
		return []string{"/fictional/private"}, nil
	}
	h.a.pickComicFolder(local)
	h.a.resetLocalComics()
	h.a.conn = remote
	h.a.localComicsState()
	close(release)
	h.until("picker returned", func() bool { return h.a.inflight.Load() == 0 })
	if remote.addCalls.Load() != 0 {
		t.Fatal("sent local folder to remote session")
	}
}

func TestLocalShelfAccessFeedback(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{backend.ErrNotSupported, zh.LocalShelfOld()},
		{backend.ErrForbidden, zh.LocalShelfDenied()},
		{backend.ErrNotFound, zh.LocalShelfDisabled()},
	} {
		t.Run(tc.want, func(t *testing.T) {
			h := localShelfHarness(t)
			c := newFakeLocalComicsConn(false)
			c.Conn = h.a.conn
			c.rootsFn = func(context.Context) ([]backend.LocalRoot, error) { return nil, tc.err }
			h.a.conn = c
			h.click(zh.BrowseOpenSource(zh.LocalShelfTitle()))
			h.until("access feedback", func() bool { return h.tt.HasText(tc.want) })
			if hasLabel(h, zh.LocalShelfPath()) || hasLabel(h, zh.LocalShelfAddRemote()) {
				t.Fatal("unexpected mutation controls")
			}
		})
	}
}

func TestLocalShelfRemoveConfirmGuardsRepeatClick(t *testing.T) {
	h := localShelfHarness(t)
	rootA := filepath.Join(t.TempDir(), "shelf-a")
	rootB := filepath.Join(t.TempDir(), "shelf-b")
	for _, r := range []string{rootA, rootB} {
		if err := os.MkdirAll(r, 0700); err != nil {
			t.Fatal(err)
		}
	}
	next := 0
	roots := []string{rootA, rootB}
	h.a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) {
		p := roots[next]
		next++
		return []string{p}, nil
	}
	h.click(zh.BrowseOpenSource(zh.LocalShelfTitle()))
	h.until("empty shelf", func() bool { return h.tt.HasText(zh.LocalShelfEmpty()) })
	h.a.localComics.pollInterval = time.Millisecond
	h.tt.Advance(time.Second)

	h.click(zh.LocalShelfAdd())
	h.until("first root added", func() bool { return len(h.a.localComics.roots) == 1 && !h.a.localComics.busy() })
	h.click(zh.LocalShelfFolders())
	h.tt.Advance(time.Second)
	h.until("folder panel ready", func() bool { return hasLabel(h, zh.LocalShelfAdd()) && !h.a.localComics.busy() })
	h.click(zh.LocalShelfAdd())
	h.until("two roots added", func() bool { return len(h.a.localComics.roots) == 2 && !h.a.localComics.busy() })
	h.until("scans idle", func() bool {
		if h.a.localComics.busy() {
			return false
		}
		for _, r := range h.a.localComics.roots {
			s := h.a.localComics.scan(r.ID)
			if s == nil || s.active() {
				return false
			}
		}
		return true
	})
	h.settle()

	// 1. Pointer click within repeatClickTime is ignored; after repeatClickTime it removes the root.
	h.click(zh.LocalShelfRemove(rootA))
	h.tt.Frame()
	h.tt.Advance(100 * time.Millisecond)
	h.click(zh.LocalShelfConfirm())
	h.tt.Frame()
	if len(h.a.localComics.roots) != 2 || len(h.a.localComics.removing) != 0 {
		t.Fatalf("rapid repeat pointer click removed local root: roots=%d removing=%d", len(h.a.localComics.roots), len(h.a.localComics.removing))
	}
	h.tt.Advance(repeatClickTime)
	h.click(zh.LocalShelfConfirm())
	h.until("first root removed", func() bool { return len(h.a.localComics.roots) == 1 && !h.a.localComics.busy() })

	// 2. Keyboard activation confirms immediately without waiting repeatClickTime.
	h.click(zh.LocalShelfRemove(rootB))
	h.tt.Frame()
	h.tt.Advance(50 * time.Millisecond)
	for range 12 {
		if h.tt.Focused(zh.LocalShelfConfirm()) {
			break
		}
		h.tt.Key(0, ui.KeyTab)
	}
	if !h.tt.Focused(zh.LocalShelfConfirm()) {
		t.Fatal("could not focus local shelf confirm button via keyboard")
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("second root removed by keyboard", func() bool { return len(h.a.localComics.roots) == 0 && !h.a.localComics.busy() })
}
