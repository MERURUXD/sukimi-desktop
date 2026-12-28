package app

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// demoUpdates opens Updates on the demo works: single chapters beside groups of 2, 3 and 24, on two days.
func demoUpdates(t *testing.T) *harness {
	t.Helper()
	dir := os.Getenv("SUKIMI_DEMO_DATA")
	if dir == "" {
		t.Skip("demo assets are unavailable")
	}
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 4, 3
	h.fake.CoverWidth, h.fake.CoverHeight = 300, 400
	if err := useDemoData(h.fake, dir); err != nil {
		t.Fatal(err)
	}
	h.fake.Now = testerNow(h.tt)
	h.tt.Resize(1280, 820)
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) >= 14 })
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool { return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) > 0 })
	now := testerNow(h.tt)
	at := max(now.Unix()-600, localDayStart(now, time.Local).Unix()+180)
	var rows []update
	add := func(manga, first, last, read int, source string) {
		for k := last; k >= first; k-- {
			rows = append(rows, update{id: 700000 + manga*1000 + k, manga: manga, name: "第" + strconv.Itoa(k) + "话",
				title: h.a.mangaByID(manga).title, source: source, fetched: at, read: k < first+read, downloaded: k == first})
		}
		at -= 60
	}
	add(1, 58, 58, 0, "北岸漫画")
	add(2, 139, 141, 1, "纸鸢漫画")
	add(3, 12, 13, 0, "北岸漫画")
	add(4, 1, 24, 2, "纸鸢漫画")
	add(5, 7, 7, 0, "北岸漫画")
	add(6, 38, 40, 0, "北岸漫画")
	add(7, 88, 88, 1, "纸鸢漫画")
	at -= 24 * 3600
	add(8, 4, 5, 0, "纸鸢漫画")
	add(9, 20, 20, 0, "北岸漫画")
	add(10, 31, 33, 0, "北岸漫画")
	h.setUpdates(rows...)
	h.settle()
	h.motionOn()
	return h
}

// SUKIMI_FEED_SHEET_SHOTS names a directory for screenshots of Updates with its cells shut and open.
func TestFeedSheetShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_FEED_SHEET_SHOTS")
	if dir == "" {
		t.Skip("set SUKIMI_FEED_SHEET_SHOTS to a directory")
	}
	for name, dark := range map[string]bool{"light": false, "dark": true} {
		t.Run(name, func(t *testing.T) {
			h := demoUpdates(t)
			h.tt.SetDark(dark)
			shot := func(what string) {
				t.Helper()
				// One frame at a time, as a window draws.
				for range 40 {
					h.tt.Advance(20 * time.Millisecond)
					h.tt.Image()
				}
				h.settle()
				var buf bytes.Buffer
				if err := png.Encode(&buf, h.tt.Image()); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, name+"-"+what+".png"), buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			away := ui.Point{X: 1279, Y: 819}
			title := func(id int) string { return h.a.mangaByID(id).title }
			h.tt.MoveTo(away)
			shot("shut")
			h.click(title(2))
			h.tt.MoveTo(away)
			shot("three")
			h.click(title(2))
			h.tt.Advance(time.Second)
			h.click(title(4))
			h.tt.MoveTo(away)
			shot("many")
			h.click(title(4))
			h.tt.Advance(time.Second)
			h.tt.Resize(860, 820)
			h.tt.Advance(time.Second)
			h.click(title(2))
			h.tt.MoveTo(away)
			shot("narrow")
		})
	}
}

// SUKIMI_FEED_SHEET_VIDEO names a directory for a video at normal speed: open, shut, turn back half way, go to another
// cell, scroll a long one, and open one near the bottom of the window.
func TestFeedSheetVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_FEED_SHEET_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_FEED_SHEET_VIDEO to a directory")
	}
	h := demoUpdates(t)
	const fps = 60
	frames, n := t.TempDir(), 0
	record := func(d time.Duration) {
		t.Helper()
		for range int(d * fps / time.Second) {
			var buf bytes.Buffer
			if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, h.tt.Image()); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(frames, fmt.Sprintf("%04d.png", n)), buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			n++
			h.drain("frame", func() bool { return true })
			h.tt.Advance(time.Second / fps)
		}
	}
	title := func(id int) string { return h.a.mangaByID(id).title }
	record(500 * time.Millisecond)
	h.click(title(2))
	record(900 * time.Millisecond)
	h.click(title(2))
	record(700 * time.Millisecond)
	h.click(title(2))
	record(100 * time.Millisecond)
	h.click(title(2)) // Turned back on the way.
	record(700 * time.Millisecond)
	h.click(title(3))
	record(800 * time.Millisecond)
	h.click(title(4)) // From one cell to another.
	record(900 * time.Millisecond)
	r, _ := h.tt.Find(title(4))
	for range 20 {
		h.tt.Scroll(ui.Point{X: r.X + 20, Y: r.Y + 200}, 0, 12)
		record(time.Second / fps)
	}
	record(500 * time.Millisecond)
	h.tt.Key(0, ui.KeyEscape)
	record(700 * time.Millisecond)
	h.tt.Resize(1280, 700)
	record(300 * time.Millisecond)
	h.click(title(6)) // Near the bottom: the page comes along.
	record(1200 * time.Millisecond)
	h.tt.ClickAt(ui.Point{X: r.X + 100, Y: 20})
	record(700 * time.Millisecond)
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", strconv.Itoa(fps), "-i", filepath.Join(frames, "%04d.png"),
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", filepath.Join(dir, "updates-sheet.mp4"))
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, msg)
	}
}
