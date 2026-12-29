package app

import (
	"context"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func TestTrackingRejectsReusedRecordID(t *testing.T) {
	for _, op := range []string{"edit", "refresh", "unlink", "delete", "push", "pull"} {
		t.Run(op, func(t *testing.T) {
			h := trackingHarness(t)
			m := h.a.mangaTracking(1)
			old := *h.a.trackView(1).record(1)
			if op == "unlink" || op == "delete" {
				h.a.askUnbindTrack(1, old)
				if op == "delete" {
					h.a.askDeleteRemoteTrack(1)
				}
				if m.confirmation == nil || m.confirmation.deleteRemote != (op == "delete") {
					t.Fatal("missing confirmation")
				}
			}
			next := fakeTrack(11, 1, 1)
			next.RemoteID = "9007199254740994"
			h.fake.SetTracks([]apitest.Track{next, fakeTrack(12, 2, 1)})
			switch op {
			case "edit":
				h.a.updateTrack(1, old, trackPatch{status: new(2)})
			case "refresh":
				h.a.fetchTrack(1, old)
			case "push":
				h.fake.SetChapter(1001, apitest.Chapter{Read: true})
				h.a.pushTrackProgress(1)
			case "pull":
				h.a.pullTrackProgress(1)
			default:
				// A repaint before the final click must not change what was confirmed.
				h.a.reloadMangaTracks(1)
				h.until("new binding visible", func() bool { return !m.loading })
				h.a.confirmUnbindTrack(1, m.confirmation)
			}
			waitTracking(h)
			if h.fake.Requests("UpdateTrack")+h.fake.Requests("FetchTrack")+h.fake.Requests("UnbindTrack") != 0 || m.result.message.text(zh) == "" || h.a.libraryWriting {
				t.Fatal("changed binding was used or the command did not fail cleanly")
			}
			if got := h.a.trackView(1).record(1); got == nil || got.RemoteID != next.RemoteID {
				t.Fatal("did not retain fresh binding")
			}
		})
	}
}

func TestWorkTrackingDoesNotUnlinkReplacement(t *testing.T) {
	f := newWorkTrackFake(nil, nil)
	f.bind("88", 3, 1, 2)
	old := backend.Track{ID: 1, MangaID: 2, TrackerID: 5, RemoteID: "77"}
	out := runTrackCommand(context.Background(), f, 2, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(old)}, []backend.Track{old}, true, []backend.Tracker{workTrackTracker}, true)
	if out.err == nil || len(f.tracks) != 1 || len(out.records) != 1 || out.records[0].RemoteID != "88" {
		t.Fatalf("replacement binding lost: %+v", out)
	}
}

func TestQueuedTrackEditKeepsOriginalBinding(t *testing.T) {
	h := trackingHarness(t)
	old := *h.a.trackView(1).record(1)
	ready, release := gateDownloadResponse(t, h, "FetchTrack")
	h.a.fetchTrack(1, old)
	waitGatedResponse(t, ready)
	h.a.updateTrack(1, old, trackPatch{score: new("2")})
	replacement := fakeTrack(11, 1, 1)
	replacement.RemoteID = "8"
	h.fake.SetTracks([]apitest.Track{replacement})
	close(release)
	waitTracking(h)
	if h.fake.Requests("UpdateTrack") != 0 || h.a.mangaTracking(1).result.message.text(zh) == "" {
		t.Fatal("queued score was applied to a replacement")
	}
}

func TestTrackEditorNeverFallsBackToAnotherBinding(t *testing.T) {
	h := trackingHarness(t)
	h.a.openTrackSheet(trackSheetEdit, 1, 1, 11)
	sh := h.a.trackSheet
	if sh.remoteID != fakeTrack(11, 1, 1).RemoteID {
		t.Fatal("editor lost its target")
	}
	v := trackView{records: []backend.Track{{ID: 12, TrackerID: 1}, {ID: 11, TrackerID: 2}}}
	if v.recordByID(sh.recordID, sh.trackerID) != nil {
		t.Fatal("editor switched bindings")
	}
}

func TestTrackBindRejectsNewBindingWhileSearchOpen(t *testing.T) {
	h := trackingHarness(t)
	h.fake.SetTrackSearch(1, "星", []apitest.TrackSearch{{ID: 7, RemoteID: "7", Title: "虚构星海"}})
	h.fake.SetTracks(nil)
	h.a.reloadMangaTracks(1)
	h.until("no bindings", func() bool { return !h.a.mangaTracking(1).loading })
	h.fake.SetTracks([]apitest.Track{fakeTrack(11, 1, 1)})
	h.a.bindTrack(1, 1, "7", []string{"星"}, nil)
	waitTracking(h)
	if h.fake.Requests("BindTrack") != 0 || h.a.mangaTracking(1).result.message.text(zh) == "" {
		t.Fatal("overwrote a new binding")
	}
}
