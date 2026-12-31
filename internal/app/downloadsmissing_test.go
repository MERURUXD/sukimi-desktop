package app

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

// missingFilesConn is a server that holds its queue because it finds none of its downloaded files.
type missingFilesConn struct {
	backend.Conn
	user bool // The account is not an admin.

	mu      sync.Mutex
	missing bool
	mounted bool // The files are back, which the server notices on resume.
	resumes int
	forgets int
}

func (c *missingFilesConn) Admin() bool { return !c.user }

func (c *missingFilesConn) DownloadQueue(ctx context.Context) (backend.DownloadQueue, error) {
	q, err := c.Conn.DownloadQueue(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	q.Running, q.FilesMissing = !c.missing, c.missing
	return q, err
}

func (c *missingFilesConn) SetDownloading(_ context.Context, running bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if running {
		c.resumes++
		if c.missing && !c.mounted {
			return backend.ErrDownloadsMissing
		}
		c.missing = false
	}
	return nil
}

func (c *missingFilesConn) ForgetMissingDownloads(context.Context) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forgets++
	c.missing = false
	return 3, nil
}

func (c *missingFilesConn) calls() (resumes, forgets int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resumes, c.forgets
}

func missingFilesHarness(t *testing.T, user bool) (*harness, *missingFilesConn) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	c := &missingFilesConn{Conn: h.a.conn, user: user, missing: true}
	h.a.conn = c
	h.click(zh.NavDownloads())
	h.until("queue", func() bool { return h.a.downloads != nil && h.a.downloads.missing })
	h.settle()
	return h, c
}

func TestMissingDownloadsRecheck(t *testing.T) {
	h, c := missingFilesHarness(t, false)
	if !h.tt.HasText(zh.DownloadsMissingTitle()) || !h.tt.HasText(zh.DownloadsMissingHint()) {
		t.Fatal("the page does not say that the files are missing")
	}
	if n, ok := h.tt.AccessByRole(ui.RoleButton, zh.DownloadsResumeAll()); !ok || !n.Disabled {
		t.Fatalf("resume found %v, disabled %v; it cannot work while the files are missing", ok, n.Disabled)
	}
	h.click(zh.DownloadsMissingRecheck())
	waitDownload(h, zh.DownloadsMissingStill())
	if !h.tt.HasText(zh.DownloadsMissingTitle()) {
		t.Fatal("the notice went away with the files still missing")
	}
	c.mu.Lock()
	c.mounted = true
	c.mu.Unlock()
	h.click(zh.DownloadsMissingRecheck())
	waitDownload(h, zh.DownloadsMissingRecheckSuccess())
	h.settle()
	if h.tt.HasText(zh.DownloadsMissingTitle()) || !h.tt.HasText(zh.DownloadsPauseAll()) {
		t.Fatal("the page did not return to normal")
	}
	if resumes, forgets := c.calls(); resumes != 2 || forgets != 0 {
		t.Fatalf("resumed %d times, forgot %d times", resumes, forgets)
	}
}

func TestMissingDownloadsHoldAndResumeStatus(t *testing.T) {
	h, c := missingFilesHarness(t, false)
	q := h.a.downloads
	paused := zh.DownloadsPausedRemaining(5) + " · " + zh.DownloadsStatusFailed(1)
	active := zh.DownloadsStatusDownloading(1) + " · " + zh.DownloadsStatusQueued(4) + " · " + zh.DownloadsStatusFailed(1)
	check := func(held bool) {
		t.Helper()
		want, stale := paused, active
		group := zh.DownloadsGroupAccessible("虚构作品 2", 2)
		if held {
			group = joinNonEmpty(" · ", group, zh.DownloadsStatusPaused())
		} else {
			want, stale = active, paused
		}
		if !h.tt.HasText(want) || h.tt.HasText(stale) {
			t.Errorf("held=%v: expected %q, stale %q visible=%v", held, want, stale, h.tt.HasText(stale))
		}
		if _, ok := h.tt.AccessByRole(ui.RoleDisclosure, group); !ok {
			t.Errorf("held=%v: missing group name %q", held, group)
		}
		for _, d := range q.queue {
			if d.state != backend.DownloadDownloading && d.state != backend.DownloadQueued {
				continue
			}
			got, _ := homeDownloadState(zh, q, d)
			if (got == zh.HomeDownloadPaused()) != held {
				t.Errorf("held=%v: home chapter %d status %q", held, d.chapter, got)
			}
		}
	}
	check(true)
	c.mu.Lock()
	c.mounted = true
	c.mu.Unlock()
	h.click(zh.DownloadsMissingRecheck())
	waitDownload(h, zh.DownloadsMissingRecheckSuccess())
	h.settle()
	check(false)
}

func TestMissingDownloadsForgetNeedsConfirmation(t *testing.T) {
	h, c := missingFilesHarness(t, false)
	h.click(zh.DownloadsMissingForget())
	h.settle()
	if !h.tt.HasText(zh.DownloadsMissingConfirmTitle()) || !h.tt.HasText(zh.DownloadsMissingConfirmHint()) {
		t.Fatal("no confirmation")
	}
	h.click(zh.CommonCancel())
	h.settle()
	if _, forgets := c.calls(); forgets != 0 || !h.tt.HasText(zh.DownloadsMissingTitle()) {
		t.Fatalf("forgot %d times after a cancel", forgets)
	}
	h.click(zh.DownloadsMissingForget())
	h.settle()
	reads := h.a.libraryQuery
	h.click(zh.DownloadsMissingConfirm())
	waitDownload(h, zh.DownloadsCommandForgetSuccess())
	// No event stream here: the client reloads downloaded flags on its own.
	h.until("library reload", func() bool { return h.a.libraryQuery > reads && !h.a.busy })
	h.settle()
	if _, forgets := c.calls(); forgets != 1 || h.tt.HasText(zh.DownloadsMissingTitle()) || h.a.downloads.forgetAsk {
		t.Fatalf("forgot %d times; the notice should be gone", forgets)
	}
}

func TestMissingDownloadsForNonAdmin(t *testing.T) {
	h, _ := missingFilesHarness(t, true)
	if !h.tt.HasText(zh.DownloadsMissingHintUser()) || !h.tt.HasText(zh.DownloadsMissingRecheck()) {
		t.Fatal("a reader should see the problem and be able to check again")
	}
	if h.tt.HasText(zh.DownloadsMissingForget()) {
		t.Fatal("a reader is offered to clear records")
	}
}

// TestDownloadsMissingShots exports the Downloads page while the server's files are missing.
func TestDownloadsMissingShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_DOWNLOADS_SHOTS")
	if dir == "" {
		t.Skip("Run only when exporting Downloads screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	h, _ := missingFilesHarness(t, false)
	shot := func(name string, w float32, dark bool) {
		h.tt.Resize(w, 700)
		h.tt.SetDark(dark)
		settingsShot(t, h, dir, name)
	}
	shot("missing-1280-light", 1280, false)
	shot("missing-1280-dark", 1280, true)
	shot("missing-900-light", 900, false)
	h.click(zh.DownloadsMissingForget())
	shot("missing-confirm-1280-light", 1280, false)
	shot("missing-confirm-900-dark", 900, true)
}
