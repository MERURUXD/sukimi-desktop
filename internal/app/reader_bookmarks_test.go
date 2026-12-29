package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func readerMarksRig(t *testing.T) (*galleryTestRig, *detail) {
	rig := newGalleryTestRig(t, newFakeBookmarkConn())
	d := &detail{m: &manga{id: 1}, fresh: true, chapters: []chapter{{id: 11, pageMarks: []int{2}}}}
	rig.a.reader = &reader{d: d}
	rig.a.screen = screenReader
	rig.a.changes.armed = true // Drive the coalescing window explicitly.
	return rig, d
}

func TestReaderMetaFencesLatePageMarks(t *testing.T) {
	rig, d := readerMarksRig(t)
	a, c := rig.a, rig.conn
	reads := make(chan []int, 2)
	c.detailFn = func(ctx context.Context, _ int, _ bool) (backend.MangaDetail, error) {
		select {
		case pages := <-reads:
			return backend.MangaDetail{Chapters: []backend.Chapter{{ID: 11, PageBookmarks: pages}}}, nil
		case <-ctx.Done():
			return backend.MangaDetail{}, ctx.Err()
		}
	}
	a.refreshDetail(d)
	a.changed(backend.Change{Meta: true})
	if a.pageMarksWritable(d) {
		t.Fatal("old list writable before coalescing")
	}
	a.togglePageBookmark(d, 11, 2)
	a.applyChanges()
	reads <- []int{2}
	rig.waitUntil("follow-up read", func() bool { return d.listed > 0 && d.refreshing })
	if a.pageMarksWritable(d) {
		t.Fatal("late read restored trust")
	}
	reads <- []int{2, 5}
	rig.settle()
	if !a.pageMarksWritable(d) || len(c.setMarksCalls) != 0 || !a.changes.Meta {
		t.Fatal("refresh lost the deferred event or allowed a stale write")
	}
	a.togglePageBookmark(d, 11, 2)
	rig.settle()
	if len(c.setMarksCalls) != 1 || !slices.Equal(c.setMarksCalls[0].pages, []int{5}) {
		t.Fatalf("writes = %v", c.setMarksCalls)
	}
}

func TestReaderMetaEchoWaitsForWrite(t *testing.T) {
	rig, d := readerMarksRig(t)
	a, c := rig.a, rig.conn
	release := make(chan struct{})
	c.setMarksFn = func(ctx context.Context, _ int, _ []int) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	c.detailFn = func(context.Context, int, bool) (backend.MangaDetail, error) {
		return backend.MangaDetail{Chapters: []backend.Chapter{{ID: 11, PageBookmarks: []int{5}}}}, nil
	}
	a.togglePageBookmark(d, 11, 2)
	for range 2 {
		a.changed(backend.Change{Meta: true})
		a.applyChanges()
	}
	a.togglePageBookmark(d, 11, 5)
	if d.refreshing || a.pageMarksWritable(d) {
		t.Fatal("refresh raced a pending write")
	}
	close(release)
	rig.settle()
	if !a.pageMarksWritable(d) || !slices.Equal(d.chapters[0].pageMarks, []int{5}) {
		t.Fatal("write confirmation replaced newer server bookmarks")
	}
	a.changed(backend.Change{Manga: []int{1}})
	a.applyChanges()
	rig.settle()
	if len(c.detailCalls) != 1 || len(c.setMarksCalls) != 1 {
		t.Fatalf("reads=%v writes=%v", c.detailCalls, c.setMarksCalls)
	}
}

func TestReaderMetaRefreshFailureStops(t *testing.T) {
	rig, d := readerMarksRig(t)
	a, c := rig.a, rig.conn
	c.detailFn = func(context.Context, int, bool) (backend.MangaDetail, error) {
		return backend.MangaDetail{}, errors.New("offline")
	}
	a.refreshDetail(d)
	a.changed(backend.Change{Meta: true})
	a.applyChanges()
	rig.settle()
	a.applyChanges()
	rig.settle()
	if a.pageMarksWritable(d) || len(c.detailCalls) != 2 {
		t.Fatalf("failed refresh retried or trusted stale data: %v", c.detailCalls)
	}
}
