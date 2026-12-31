package offline

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestSelectedLocationDisconnectAndRecovery(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "volume")
	loc := SelectedLocation(root, nil)
	if _, err := loc.Open(server, addr); !errors.Is(err, ErrLocationUnavailable) {
		t.Fatalf("missing drive opened with empty inventory: %v", err)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	st, err := loc.Open(server, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, st, 7, 71, "original")
	writer, err := st.Begin(7, 72)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Add([]byte("staged")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root, root+".away"); err != nil {
		t.Fatal(err)
	}
	lost := st.CheckLocation()
	if !errors.Is(lost, ErrLocationUnavailable) {
		t.Fatalf("stale inventory accepted: %v", lost)
	}
	check := func(err error) {
		t.Helper()
		if !errors.Is(err, ErrLocationUnavailable) {
			t.Fatalf("unexpected result while unplugged: %v", err)
		}
	}
	check(st.PutManga(work(), 2))
	check(st.SaveCover(7, []byte("cover")))
	_, err = st.Begin(7, 73)
	check(err)
	check(st.StartDownloads(time.Now().UnixNano(), backend.ChapterTasks([]int{73})))
	check(st.Record(Progress{Chapter: 71, Page: 1, At: 2}, true))
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("drive recreated: %v", err)
	}

	// A new directory appeared under the same name. Do not read, write,
	// or remove its files using paths from the original manifest.
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	retry := SelectedLocation(root, lost)
	_, err = retry.Open(server, addr)
	check(err)
	_, err = st.Page(71, 0)
	check(err)
	check(st.Delete(71))
	check(writer.Commit(3))
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatalf("changed replacement folder: %v, %v", files, err)
	}
	if err := os.Rename(root, root+".replacement"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root+".away", root); err != nil {
		t.Fatal(err)
	}
	st, err = retry.Open(server, addr)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := st.Page(71, 0); err != nil || string(b) != "original" || st.Has(72) {
		t.Fatalf("original volume not recovered correctly: %q, %v", b, err)
	}
}

func TestDefaultLocationDoesNotRequireAnExistingFolder(t *testing.T) {
	base := filepath.Join(t.TempDir(), "appdata")
	st := open(t, base)
	if _, err := os.Stat(base); !os.IsNotExist(err) {
		t.Fatalf("initial open should be lazy: %v", err)
	}
	if err := st.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, st, 7, 71, "page")
	if !open(t, base).Has(71) {
		t.Fatal("default location did not create its data folder")
	}
}
