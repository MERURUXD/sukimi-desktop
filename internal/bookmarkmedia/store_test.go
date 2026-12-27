package bookmarkmedia

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

func init() {
	storage.SetSkipFileSyncForTest(true)
}

var (
	fakeJPEG = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
	fakePNG  = append([]byte("\x89PNG\r\n\x1a\n"), []byte("fictional-png-payload")...)
	fakeGIF  = []byte("GIF89a\x01\x00\x01\x00fictional-gif")
	fakeWEBP = []byte("RIFF\x18\x00\x00\x00WEBPfictional-webp")
	fakeAVIF = []byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00fictional")
	fakeRaw  = []byte("fictional-raw-bytes-payload")
)

func openTestStore(t *testing.T, root, owner string) *Store {
	t.Helper()
	s, err := Open(root, owner)
	if err != nil {
		t.Fatalf("Open(%q, %q): %v", root, owner, err)
	}
	return s
}

func fixedClock(ts time.Time) func() time.Time {
	return func() time.Time { return ts }
}

func TestOpenValidationAndDirectoryIsolation(t *testing.T) {
	root := t.TempDir()

	for _, tc := range []struct {
		name  string
		root  string
		owner string
	}{
		{name: "empty root", root: "", owner: "acct-a"},
		{name: "whitespace root", root: "   ", owner: "acct-a"},
		{name: "empty owner", root: root, owner: ""},
		{name: "whitespace owner", root: root, owner: "\t\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Open(tc.root, tc.owner); !errors.Is(err, ErrNoLocation) {
				t.Fatalf("expected ErrNoLocation, got %v", err)
			}
		})
	}

	if got := Dir("", "acct-a"); got != "" {
		t.Fatalf("Dir empty root = %q, want empty", got)
	}
	if got := Dir("   ", "acct-a"); got != "" {
		t.Fatalf("Dir whitespace root = %q, want empty", got)
	}
	if got := Dir(root, ""); got != "" {
		t.Fatalf("Dir empty owner = %q, want empty", got)
	}
	if got := Dir(root, "\t\n"); got != "" {
		t.Fatalf("Dir whitespace owner = %q, want empty", got)
	}
	if got, want := Dir("  "+root+"  ", "  acct-a  "), Dir(root, "acct-a"); got != want {
		t.Fatalf("Dir trimmed = %q, want %q", got, want)
	}

	dirA := Dir(root, "acct-a")
	wantParent := filepath.Join(root, "bookmark-media")
	if filepath.Dir(dirA) != wantParent {
		t.Fatalf("store dir %q not directly under %q", dirA, wantParent)
	}
	if strings.Contains(dirA, "offline") || strings.Contains(dirA, "diskcache") || strings.Contains(dirA, "covers") {
		t.Fatalf("store dir %q overlaps cache/offline namespace", dirA)
	}
	if strings.Contains(filepath.Base(dirA), "acct-a") {
		t.Fatalf("store dir %q should hash owner key, not embed it verbatim", dirA)
	}
	// Open must be lazy and avoid creating directories until the first write.
	s := openTestStore(t, root, "acct-a")
	if _, err := os.Stat(s.Dir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected lazy dir creation, stat err = %v", err)
	}
}

func TestSaveValidation(t *testing.T) {
	s := openTestStore(t, t.TempDir(), "acct-a")

	invalidKeys := []Key{
		{MangaID: 0, ChapterID: 1, Page: 0},
		{MangaID: -1, ChapterID: 1, Page: 0},
		{MangaID: 1, ChapterID: 0, Page: 0},
		{MangaID: 1, ChapterID: -5, Page: 0},
		{MangaID: 1, ChapterID: 1, Page: -1},
	}
	for _, k := range invalidKeys {
		if _, _, err := s.Save(k, Meta{}, fakePNG); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("Save(%+v) err = %v, want ErrInvalidKey", k, err)
		}
		if s.Has(k) {
			t.Fatalf("Has(%+v) = true, want false", k)
		}
		if _, ok := s.Lookup(k); ok {
			t.Fatalf("Lookup(%+v) = true, want false", k)
		}
		if _, _, err := s.OpenImage(k); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("OpenImage(%+v) err = %v, want ErrInvalidKey", k, err)
		}
		if _, err := s.ImageConfig(k); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("ImageConfig(%+v) err = %v, want ErrInvalidKey", k, err)
		}
	}

	valid := Key{MangaID: 1, ChapterID: 1, Page: 0}
	for _, data := range [][]byte{nil, {}} {
		if _, _, err := s.Save(valid, Meta{}, data); !errors.Is(err, ErrEmptyImage) {
			t.Fatalf("Save(empty len=%d) err = %v, want ErrEmptyImage", len(data), err)
		}
	}
}

func TestSaveLookupOpenImageAndMetadataSanitization(t *testing.T) {
	root := t.TempDir()
	s := openTestStore(t, root, "acct-a")
	t0 := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	s.now = fixedClock(t0)

	cases := []struct {
		name      string
		key       Key
		meta      Meta
		data      []byte
		wantExt   string
		wantSrcID string
	}{
		{
			name:      "sniff jpeg",
			key:       Key{MangaID: 10, ChapterID: 100, Page: 0},
			meta:      Meta{WorkID: 500, SourceID: "98765432109876543210"},
			data:      fakeJPEG,
			wantExt:   ".jpg",
			wantSrcID: "98765432109876543210",
		},
		{
			name:      "sniff png",
			key:       Key{MangaID: 10, ChapterID: 100, Page: 1},
			meta:      Meta{WorkID: 500, SourceID: "src_alpha-1.0"},
			data:      fakePNG,
			wantExt:   ".png",
			wantSrcID: "src_alpha-1.0",
		},
		{
			name:      "sniff gif",
			key:       Key{MangaID: 10, ChapterID: 100, Page: 2},
			meta:      Meta{SourceID: "https://example.invalid/token=secret"},
			data:      fakeGIF,
			wantExt:   ".gif",
			wantSrcID: "",
		},
		{
			name:      "sniff webp with disallowed ext",
			key:       Key{MangaID: 10, ChapterID: 100, Page: 3},
			meta:      Meta{Ext: ".svg", SourceID: "Bearer fake-token-value"},
			data:      fakeWEBP,
			wantExt:   ".bin",
			wantSrcID: "",
		},
		{
			name:      "sniff avif",
			key:       Key{MangaID: 10, ChapterID: 100, Page: 4},
			meta:      Meta{SourceID: "cookie=session123"},
			data:      fakeAVIF,
			wantExt:   ".avif",
			wantSrcID: "",
		},
		{
			name:      "normalize explicit ext without dot",
			key:       Key{MangaID: 10, ChapterID: 100, Page: 5},
			meta:      Meta{Ext: "JPEG", SourceID: "../../raw/server/path"},
			data:      fakeRaw,
			wantExt:   ".jpeg",
			wantSrcID: "",
		},
		{
			name:      "traversal ext falls back to bin",
			key:       Key{MangaID: 10, ChapterID: 100, Page: 6},
			meta:      Meta{Ext: "../png"},
			data:      fakePNG,
			wantExt:   ".bin",
			wantSrcID: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entry, created, err := s.Save(tc.key, tc.meta, tc.data)
			if err != nil {
				t.Fatalf("Save: %v", err)
			}
			if !created {
				t.Fatalf("created = false, want true")
			}
			if entry.Key != tc.key {
				t.Fatalf("entry.Key = %+v, want %+v", entry.Key, tc.key)
			}
			if entry.Ext != tc.wantExt {
				t.Fatalf("entry.Ext = %q, want %q", entry.Ext, tc.wantExt)
			}
			if entry.SourceID != tc.wantSrcID {
				t.Fatalf("entry.SourceID = %q, want %q", entry.SourceID, tc.wantSrcID)
			}
			if entry.Bytes != int64(len(tc.data)) {
				t.Fatalf("entry.Bytes = %d, want %d", entry.Bytes, len(tc.data))
			}
			if entry.SHA256 != sha256Hex(tc.data) {
				t.Fatalf("entry.SHA256 mismatch")
			}
			if !entry.SavedAt.Equal(t0) {
				t.Fatalf("entry.SavedAt = %v, want %v", entry.SavedAt, t0)
			}
			if !s.Has(tc.key) {
				t.Fatalf("Has = false, want true")
			}
			gotEntry, ok := s.Lookup(tc.key)
			if !ok || gotEntry != entry {
				t.Fatalf("Lookup = (%+v, %v), want (%+v, true)", gotEntry, ok, entry)
			}
			gotData, openEntry, err := s.OpenImage(tc.key)
			if err != nil {
				t.Fatalf("OpenImage: %v", err)
			}
			if openEntry != entry || !bytes.Equal(gotData, tc.data) {
				t.Fatalf("OpenImage returned unexpected payload or entry")
			}
		})
	}

	rawManifest, err := os.ReadFile(s.manifestPath())
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	for _, forbidden := range []string{"https://", "example.invalid", "Bearer", "fake-token", "cookie=", "../../raw", ".svg", "../png"} {
		if strings.Contains(string(rawManifest), forbidden) {
			t.Fatalf("manifest leaked forbidden string %q:\n%s", forbidden, rawManifest)
		}
	}
}

func TestSaveIdempotencyOverwriteAndSelfHeal(t *testing.T) {
	s := openTestStore(t, t.TempDir(), "acct-a")
	t1 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	key := Key{MangaID: 42, ChapterID: 7, Page: 3}

	first, created, err := s.Save(key, Meta{WorkID: 99, SavedAt: t1, Ext: ".jpg"}, fakeJPEG)
	if err != nil || !created {
		t.Fatalf("first Save = (%+v, %v, %v), want created=true", first, created, err)
	}
	firstFile := filepath.Join(s.filesDir(), s.entries[key].File)

	// Duplicate save with matching SHA-256 and valid disk file is a no-op.
	dup, created, err := s.Save(key, Meta{WorkID: 123, SavedAt: t2, Ext: ".png"}, fakeJPEG)
	if err != nil || created {
		t.Fatalf("duplicate Save = (%+v, %v, %v), want created=false", dup, created, err)
	}
	if dup != first {
		t.Fatalf("duplicate returned %+v, want original %+v", dup, first)
	}

	// Overwrite with different bytes and extension replaces entry and removes old file.
	replaced, created, err := s.Save(key, Meta{WorkID: 99, SavedAt: t2, Ext: ".png"}, fakePNG)
	if err != nil || !created {
		t.Fatalf("overwrite Save = (%+v, %v, %v), want created=true", replaced, created, err)
	}
	if replaced.SHA256 != sha256Hex(fakePNG) || replaced.Ext != ".png" || !replaced.SavedAt.Equal(t2) {
		t.Fatalf("unexpected replaced entry: %+v", replaced)
	}
	if _, err := os.Stat(firstFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old backing file %q still exists (err=%v)", firstFile, err)
	}

	// Corrupt the backing file on disk; re-saving the same bytes must heal it.
	curFile := filepath.Join(s.filesDir(), s.entries[key].File)
	corruptBytes := bytes.Repeat([]byte("X"), len(fakePNG))
	if err := os.WriteFile(curFile, corruptBytes, 0o600); err != nil {
		t.Fatalf("corrupt file: %v", err)
	}
	if _, _, err := s.OpenImage(key); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("OpenImage on bit-flipped file = %v, want ErrCorrupt", err)
	}
	healed, created, err := s.Save(key, Meta{WorkID: 99, SavedAt: t2, Ext: ".png"}, fakePNG)
	if err != nil || !created {
		t.Fatalf("heal Save = (%+v, %v, %v), want created=true", healed, created, err)
	}
	got, _, err := s.OpenImage(key)
	if err != nil || !bytes.Equal(got, fakePNG) {
		t.Fatalf("OpenImage after heal = (len=%d, %v), want original bytes", len(got), err)
	}
}

func TestListDeleteStatsAndPersistence(t *testing.T) {
	root := t.TempDir()
	s := openTestStore(t, root, "acct-a")

	emptyStats := s.Stats()
	if emptyStats.Count != 0 || emptyStats.TotalBytes != 0 || emptyStats.MissingFiles != 0 {
		t.Fatalf("unexpected empty stats: %+v", emptyStats)
	}
	if emptyStats.ByWork == nil || emptyStats.ByManga == nil {
		t.Fatalf("empty stats maps must be non-nil")
	}

	t1 := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	k1 := Key{MangaID: 2, ChapterID: 1, Page: 0}
	k2 := Key{MangaID: 1, ChapterID: 1, Page: 1}
	k3 := Key{MangaID: 1, ChapterID: 1, Page: 0}
	k4 := Key{MangaID: 3, ChapterID: 2, Page: 0} // standalone (WorkID == 0)

	if _, _, err := s.Save(k1, Meta{WorkID: 100, SavedAt: t1}, fakeJPEG); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Save(k2, Meta{WorkID: 100, SavedAt: t2}, fakePNG); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Save(k3, Meta{WorkID: 200, SavedAt: t2}, fakeGIF); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Save(k4, Meta{WorkID: 0, SavedAt: t2}, fakeWEBP); err != nil {
		t.Fatal(err)
	}

	// Ordering: newest first (t2), then MangaID, ChapterID, Page ascending.
	all := s.List(Filter{})
	gotKeys := make([]Key, len(all))
	for i, e := range all {
		gotKeys[i] = e.Key
	}
	wantKeys := []Key{k3, k2, k4, k1}
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("List order = %+v, want %+v", gotKeys, wantKeys)
	}
	// Filtering.
	byWork := s.List(Filter{WorkID: 100})
	if len(byWork) != 2 || byWork[0].Key != k2 || byWork[1].Key != k1 {
		t.Fatalf("List(WorkID=100) = %+v", byWork)
	}
	byBoth := s.List(Filter{WorkID: 100, MangaID: 1})
	if len(byBoth) != 1 || byBoth[0].Key != k2 {
		t.Fatalf("List(WorkID=100, MangaID=1) = %+v", byBoth)
	}

	// Simulate missing file for k1 and truncated file for k2.
	if err := os.Remove(filepath.Join(s.filesDir(), s.entries[k1].File)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.filesDir(), s.entries[k2].File), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s.Has(k1) || s.Has(k2) {
		t.Fatalf("Has must return false for missing or truncated files")
	}
	if _, _, err := s.OpenImage(k1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("OpenImage(missing) = %v, want ErrNotFound", err)
	}
	if _, _, err := s.OpenImage(k2); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("OpenImage(truncated) = %v, want ErrCorrupt", err)
	}
	st := s.Stats()
	if st.Count != 4 || st.MissingFiles != 2 {
		t.Fatalf("Stats = %+v, want Count=4 MissingFiles=2", st)
	}
	wantBytes := int64(len(fakeGIF) + len(fakeWEBP))
	if st.TotalBytes != wantBytes {
		t.Fatalf("Stats.TotalBytes = %d, want %d", st.TotalBytes, wantBytes)
	}
	if _, hasZero := st.ByWork[0]; hasZero {
		t.Fatalf("ByWork must omit standalone WorkID=0")
	}
	if ws := st.ByWork[100]; ws.Count != 2 || ws.MissingFiles != 2 || ws.TotalBytes != 0 {
		t.Fatalf("ByWork[100] = %+v", ws)
	}
	if ms := st.ByManga[1]; ms.Count != 2 || ms.MissingFiles != 1 || ms.TotalBytes != int64(len(fakeGIF)) {
		t.Fatalf("ByManga[1] = %+v", ms)
	}

	// Re-open (simulating process restart) and verify persisted manifest.
	s2 := openTestStore(t, root, "acct-a")
	if got := len(s2.List(Filter{})); got != 4 {
		t.Fatalf("reopened List len = %d, want 4", got)
	}
	gotK3, _, err := s2.OpenImage(k3)
	if err != nil || !bytes.Equal(gotK3, fakeGIF) {
		t.Fatalf("reopened OpenImage(k3) failed: err=%v", err)
	}

	// Batch delete including duplicates, missing, and invalid keys.
	missing := Key{MangaID: 999, ChapterID: 1, Page: 0}
	invalid := Key{MangaID: 0, ChapterID: 1, Page: 0}
	deleted, err := s2.Delete(k1, k3, k3, missing, invalid)
	if err != nil || deleted != 2 {
		t.Fatalf("Delete = (%d, %v), want (2, nil)", deleted, err)
	}
	if got := len(s2.List(Filter{})); got != 2 {
		t.Fatalf("after Delete List len = %d, want 2", got)
	}
	deleted, err = s2.Delete(k1, missing)
	if err != nil || deleted != 0 {
		t.Fatalf("idempotent Delete = (%d, %v), want (0, nil)", deleted, err)
	}
}

func TestAccountIsolation(t *testing.T) {
	root := t.TempDir()
	a := openTestStore(t, root, "shiki\ninst-1\n1")
	b := openTestStore(t, root, "shiki\ninst-1\n2")

	if a.Dir() == b.Dir() {
		t.Fatalf("distinct owners must have distinct directories")
	}

	key := Key{MangaID: 1, ChapterID: 1, Page: 0}
	if _, _, err := a.Save(key, Meta{WorkID: 7}, fakePNG); err != nil {
		t.Fatal(err)
	}

	if b.Has(key) {
		t.Fatalf("account B can see account A image via Has")
	}
	if _, ok := b.Lookup(key); ok {
		t.Fatalf("account B can see account A image via Lookup")
	}
	if _, _, err := b.OpenImage(key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("account B OpenImage = %v, want ErrNotFound", err)
	}
	if len(b.List(Filter{})) != 0 {
		t.Fatalf("account B List is non-empty")
	}
	if deleted, err := b.Delete(key); err != nil || deleted != 0 {
		t.Fatalf("account B Delete = (%d, %v), want (0, nil)", deleted, err)
	}
	if !a.Has(key) {
		t.Fatalf("account A image disappeared after account B Delete")
	}
	if a.Stats().Count != 1 || b.Stats().Count != 0 {
		t.Fatalf("stats leaked across accounts: a=%+v b=%+v", a.Stats(), b.Stats())
	}
}

func TestExportSanitizationAndCollisions(t *testing.T) {
	s := openTestStore(t, t.TempDir(), "acct-a")
	dest := filepath.Join(t.TempDir(), "exports")
	key := Key{MangaID: 5, ChapterID: 9, Page: 2}
	if _, _, err := s.Save(key, Meta{Ext: ".png"}, fakePNG); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Export(key, "", "ok"); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("empty destDir err = %v, want ErrInvalidExport", err)
	}
	if _, err := s.Export(Key{MangaID: 99, ChapterID: 1, Page: 0}, dest, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key export err = %v, want ErrNotFound", err)
	}

	tests := []struct {
		name      string
		suggested string
		wantBase  string
	}{
		{name: "empty fallback", suggested: "", wantBase: "bookmark-m5-c9-p2.png"},
		{name: "dots fallback", suggested: " ... ", wantBase: "bookmark-m5-c9-p2.png"},
		{name: "posix traversal", suggested: "../../etc/passwd", wantBase: "passwd.png"},
		{name: "windows traversal", suggested: `..\..\secret\page.jpg`, wantBase: "page.png"},
		{name: "absolute path", suggested: "/tmp/evil/sample.webp", wantBase: "sample.png"},
		{name: "disallowed ext preserved as stem", suggested: "evil.exe", wantBase: "evil.exe.png"},
		{name: "meaningful dot preserved", suggested: "vol.1", wantBase: "vol.1.png"},
		{name: "invalid chars replaced", suggested: "作品:第一话<>\"|?*\x00名.png", wantBase: "作品_第一话_______名.png"},
		{name: "reserved CON", suggested: "CON", wantBase: "_CON.png"},
		{name: "reserved NUL with dot", suggested: "NUL.作品.png", wantBase: "_NUL.作品.png"},
		{name: "reserved com superscript", suggested: "com¹.jpg", wantBase: "_com¹.png"},
		{name: "reserved CONIN$", suggested: "CONIN$", wantBase: "_CONIN$.png"},
		{name: "unicode CJK", suggested: "虚构漫画 第02话 页3", wantBase: "虚构漫画 第02话 页3.png"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			subDest := filepath.Join(dest, strings.ReplaceAll(tc.name, " ", "_"))
			out, err := s.Export(key, subDest, tc.suggested)
			if err != nil {
				t.Fatalf("Export(%q): %v", tc.suggested, err)
			}
			if filepath.Dir(out) != subDest {
				t.Fatalf("exported outside dest dir: got %q, want dir %q", out, subDest)
			}
			if filepath.Base(out) != tc.wantBase {
				t.Fatalf("exported base = %q, want %q", filepath.Base(out), tc.wantBase)
			}
			got, err := os.ReadFile(out)
			if err != nil || !bytes.Equal(got, fakePNG) {
				t.Fatalf("exported content mismatch: err=%v", err)
			}
		})
	}

	// Long multi-byte emoji name must stay valid UTF-8 and <= 255 bytes.
	longEmoji := strings.Repeat("🎨", 120)
	longOut, err := s.Export(key, filepath.Join(dest, "long"), longEmoji)
	if err != nil {
		t.Fatalf("Export(long emoji): %v", err)
	}
	base := filepath.Base(longOut)
	if !utf8.ValidString(base) || len(base) > nameMaxBytes {
		t.Fatalf("long exported name invalid or too long: len=%d valid=%v", len(base), utf8.ValidString(base))
	}

	// Collisions must never overwrite existing files.
	colDir := filepath.Join(dest, "collisions")
	if err := os.MkdirAll(colDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unrelated := []byte("keep-this-unrelated-file")
	existing := filepath.Join(colDir, "scene.png")
	if err := os.WriteFile(existing, unrelated, 0o644); err != nil {
		t.Fatal(err)
	}
	out1, err := s.Export(key, colDir, "scene.png")
	if err != nil {
		t.Fatal(err)
	}
	out2, err := s.Export(key, colDir, "scene.png")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(out1) != "scene (1).png" || filepath.Base(out2) != "scene (2).png" {
		t.Fatalf("collision names = (%q, %q), want (scene (1).png, scene (2).png)", filepath.Base(out1), filepath.Base(out2))
	}
	if got, _ := os.ReadFile(existing); !bytes.Equal(got, unrelated) {
		t.Fatalf("existing unrelated file was modified")
	}
	// Ensure no hidden export temp files remain.
	entries, err := os.ReadDir(colDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("leftover export temp file: %s", e.Name())
		}
	}
}

func TestExportWithoutHardLinksPublishesOnlyCompleteFiles(t *testing.T) {
	s := openTestStore(t, t.TempDir(), "acct-a")
	key := Key{MangaID: 5, ChapterID: 9, Page: 2}
	if _, _, err := s.Save(key, Meta{Ext: ".png"}, fakePNG); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "exfat")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	unrelated := []byte("keep-this-unrelated-file")
	if err := os.WriteFile(filepath.Join(dest, "scene.png"), unrelated, 0o644); err != nil {
		t.Fatal(err)
	}

	// Model a filesystem without hard links, such as exFAT or FAT32.
	s.linkExportFn = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "link", Old: oldPath, New: newPath, Err: errors.ErrUnsupported}
	}
	var published []string
	interrupted := false
	s.publishExport = func(oldPath, newPath string) error {
		if interrupted {
			// The process dies before the final name is published.
			return errors.New("simulated interruption")
		}
		if got, err := os.ReadFile(oldPath); err != nil || !bytes.Equal(got, fakePNG) {
			t.Errorf("publishing incomplete temp file %q: err=%v", oldPath, err)
		}
		published = append(published, filepath.Base(newPath))
		return storage.RenameNoReplace(oldPath, newPath)
	}

	out1, err := s.Export(key, dest, "scene.png")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(out1) != "scene (1).png" {
		t.Fatalf("export name = %q, want scene (1).png", filepath.Base(out1))
	}
	if !slices.Equal(published, []string{"scene.png", "scene (1).png"}) {
		t.Fatalf("published names = %q, want the no-replace move to try scene.png then scene (1).png", published)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "scene.png")); !bytes.Equal(got, unrelated) {
		t.Fatalf("existing unrelated file was modified")
	}
	if got, err := os.ReadFile(out1); err != nil || !bytes.Equal(got, fakePNG) {
		t.Fatalf("exported content mismatch: err=%v", err)
	}

	interrupted = true
	if out, err := s.Export(key, dest, "scene.png"); err == nil {
		t.Fatalf("interrupted export returned %q, want error", out)
	}
	interrupted = false
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"scene (1).png", "scene.png"}) {
		t.Fatalf("after interrupted export dir = %q, want no partial or temp file", names)
	}

	out2, err := s.Export(key, dest, "scene.png")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(out2) != "scene (2).png" {
		t.Fatalf("export after interruption = %q, want scene (2).png", filepath.Base(out2))
	}
	if got, err := os.ReadFile(out2); err != nil || !bytes.Equal(got, fakePNG) {
		t.Fatalf("exported content mismatch after interruption: err=%v", err)
	}
}

func TestCorruptManifestQuarantineAndRebuild(t *testing.T) {
	root := t.TempDir()
	owner := "acct-recover"
	s := openTestStore(t, root, owner)
	t0 := time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC)
	s.now = fixedClock(t0)

	k1 := Key{MangaID: 1, ChapterID: 2, Page: 0}
	k2 := Key{MangaID: 1, ChapterID: 2, Page: 1}
	if _, _, err := s.Save(k1, Meta{WorkID: 10, SavedAt: t0}, fakeJPEG); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Save(k2, Meta{WorkID: 10, SavedAt: t0}, fakePNG); err != nil {
		t.Fatal(err)
	}

	// Add a corrupt/foreign file in files/ to verify Rebuild skips it without deleting.
	corruptRaw := filepath.Join(s.filesDir(), "m9-c9-p0-000000000000.png")
	if err := os.WriteFile(corruptRaw, []byte("mismatched-hash"), 0o600); err != nil {
		t.Fatal(err)
	}

	badPayload := []byte(`{"version":1,"entries":[broken`)
	if err := os.WriteFile(s.manifestPath(), badPayload, 0o600); err != nil {
		t.Fatal(err)
	}

	// Re-open must quarantine corrupt manifest and keep raw files untouched.
	recovered, err := Open(root, owner)
	if !errors.Is(err, ErrManifestCorrupt) {
		t.Fatalf("Open(corrupt) err = %v, want ErrManifestCorrupt", err)
	}
	if recovered == nil {
		t.Fatalf("expected non-nil store on quarantined corrupt manifest")
	}
	var me *ManifestError
	if !errors.As(err, &me) || !me.Quarantined {
		t.Fatalf("expected quarantined *ManifestError, got %+v", err)
	}
	if !strings.Contains(filepath.Base(me.Path), "manifest.json.corrupt-") {
		t.Fatalf("unexpected quarantine filename: %q", me.Path)
	}
	if got, rerr := os.ReadFile(me.Path); rerr != nil || !bytes.Equal(got, badPayload) {
		t.Fatalf("quarantined backup bytes mismatch: err=%v", rerr)
	}
	if recovered.ManifestError() == nil {
		t.Fatalf("ManifestError() should be non-nil until Rebuild")
	}
	// Mutating before Rebuild must fail cleanly instead of discarding unrecovered files.
	if _, _, err := recovered.Save(k1, Meta{}, fakeJPEG); !errors.Is(err, ErrManifestCorrupt) {
		t.Fatalf("Save before Rebuild err = %v, want ErrManifestCorrupt", err)
	}
	if _, err := recovered.Delete(k1); !errors.Is(err, ErrManifestCorrupt) {
		t.Fatalf("Delete before Rebuild err = %v, want ErrManifestCorrupt", err)
	}

	count, err := recovered.Rebuild()
	if err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	if count != 2 {
		t.Fatalf("Rebuild recovered %d entries, want 2", count)
	}
	if recovered.ManifestError() != nil {
		t.Fatalf("ManifestError() should be nil after Rebuild")
	}
	// Original quarantined backup and skipped corrupt file remain untouched.
	if _, err := os.Stat(me.Path); err != nil {
		t.Fatalf("quarantined backup disappeared after Rebuild: %v", err)
	}
	if _, err := os.Stat(corruptRaw); err != nil {
		t.Fatalf("unrecognized/corrupt raw file should not be deleted by Rebuild: %v", err)
	}
	if data, _, err := recovered.OpenImage(k1); err != nil || !bytes.Equal(data, fakeJPEG) {
		t.Fatalf("k1 after Rebuild failed: err=%v", err)
	}
	if data, _, err := recovered.OpenImage(k2); err != nil || !bytes.Equal(data, fakePNG) {
		t.Fatalf("k2 after Rebuild failed: err=%v", err)
	}

	// Re-open cleanly after Rebuild.
	reopened := openTestStore(t, root, owner)
	if len(reopened.List(Filter{})) != 2 {
		t.Fatalf("expected 2 entries after clean reopen")
	}
}

func TestQuarantinePendingAcrossReopen(t *testing.T) {
	root := t.TempDir()
	owner := "acct-reopen-quarantine"
	s := openTestStore(t, root, owner)
	k1 := Key{MangaID: 3, ChapterID: 4, Page: 0}
	k2 := Key{MangaID: 3, ChapterID: 4, Page: 1}
	if _, _, err := s.Save(k1, Meta{}, fakeJPEG); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.manifestPath(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root, owner); !errors.Is(err, ErrManifestCorrupt) {
		t.Fatalf("first Open err = %v, want ErrManifestCorrupt", err)
	}

	// Restart before Rebuild: the missing manifest must not look like a fresh store.
	reopened, err := Open(root, owner)
	var me *ManifestError
	if !errors.As(err, &me) || !me.Quarantined || reopened == nil {
		t.Fatalf("reopen before Rebuild err = %v, want quarantined *ManifestError", err)
	}
	if !strings.Contains(filepath.Base(me.Path), "manifest.json.corrupt-") {
		t.Fatalf("pending recovery should point at the quarantined backup, got %q", me.Path)
	}
	if _, _, err := reopened.Save(k2, Meta{}, fakePNG); !errors.Is(err, ErrManifestCorrupt) {
		t.Fatalf("Save after reopen err = %v, want ErrManifestCorrupt", err)
	}
	if _, err := os.Stat(reopened.manifestPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("blocked Save must not create a manifest: %v", err)
	}

	if n, err := reopened.Rebuild(); err != nil || n != 1 {
		t.Fatalf("Rebuild = (%d, %v), want (1, nil)", n, err)
	}
	clean := openTestStore(t, root, owner)
	if !clean.Has(k1) {
		t.Fatal("original saved before quarantine is missing after Rebuild")
	}
	if _, _, err := clean.Save(k2, Meta{}, fakePNG); err != nil {
		t.Fatalf("Save after Rebuild: %v", err)
	}
	if got := len(openTestStore(t, root, owner).List(Filter{})); got != 2 {
		t.Fatalf("entries after Rebuild and Save = %d, want 2", got)
	}
}

func TestUnsupportedVersionCheckedBeforeEntrySchema(t *testing.T) {
	root := t.TempDir()
	owner := "acct-future-schema"
	dir := Dir(root, owner)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A newer format may reshape entries; v1 decoding of it must not run first.
	future := []byte(`{"version":2,"entries":{"m1-c1-p0":{"file":"x"}}}`)
	mpath := filepath.Join(dir, manifestFile)
	if err := os.WriteFile(mpath, future, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(root, owner)
	var me *ManifestError
	if !errors.As(err, &me) || !me.UnsupportedVer || me.Quarantined || me.Version != 2 {
		t.Fatalf("Open err = %+v, want unsupported version 2 left in place", err)
	}
	if _, err := s.Rebuild(); !errors.Is(err, ErrManifestCorrupt) {
		t.Fatalf("Rebuild on unsupported version should refuse: %v", err)
	}
	if got, _ := os.ReadFile(mpath); !bytes.Equal(got, future) {
		t.Fatal("unsupported manifest was modified")
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, de := range des {
		if strings.Contains(de.Name(), ".corrupt-") {
			t.Fatalf("unsupported manifest was quarantined to %s", de.Name())
		}
	}
}

// cancelAfterFirstCheck reports no error on its first Err call and Canceled
// afterwards, modelling a cancel that lands while Save waits for the lock.
type cancelAfterFirstCheck struct {
	context.Context
	calls atomic.Int32
}

func (c *cancelAfterFirstCheck) Err() error {
	if c.calls.Add(1) == 1 {
		return nil
	}
	return context.Canceled
}

func TestSaveContextRechecksCancellationUnderLock(t *testing.T) {
	s := openTestStore(t, t.TempDir(), "acct-save-cancel")
	k := Key{MangaID: 8, ChapterID: 9, Page: 2}

	ctx := &cancelAfterFirstCheck{Context: context.Background()}
	if _, _, err := s.SaveContext(ctx, k, Meta{}, fakePNG); !errors.Is(err, context.Canceled) {
		t.Fatalf("SaveContext err = %v, want context.Canceled", err)
	}
	if s.Has(k) || len(s.List(Filter{})) != 0 {
		t.Fatal("canceled save committed an entry")
	}
	if des, _ := os.ReadDir(s.filesDir()); len(des) != 0 {
		t.Fatalf("canceled save left files behind: %v", des)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.SaveContext(canceled, k, Meta{}, fakePNG); !errors.Is(err, context.Canceled) {
		t.Fatalf("SaveContext(canceled) err = %v, want context.Canceled", err)
	}
	if _, created, err := s.SaveContext(context.Background(), k, Meta{}, fakePNG); err != nil || !created {
		t.Fatalf("SaveContext(live) = (%v, %v), want created", created, err)
	}
}

func TestTamperedAndUnsupportedManifest(t *testing.T) {
	// Unsupported newer version must NOT be quarantined or overwritten.
	root := t.TempDir()
	owner := "acct-future"
	dir := Dir(root, owner)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	futureJSON := []byte(`{"version":99,"entries":[]}`)
	mpath := filepath.Join(dir, manifestFile)
	if err := os.WriteFile(mpath, futureJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(root, owner)
	var me *ManifestError
	if !errors.As(err, &me) || !me.UnsupportedVer || me.Quarantined {
		t.Fatalf("expected unsupported non-quarantined ManifestError, got %+v", err)
	}
	if _, err := s.Rebuild(); !errors.Is(err, ErrManifestCorrupt) {
		t.Fatalf("Rebuild on unsupported version should refuse: %v", err)
	}
	if got, _ := os.ReadFile(mpath); !bytes.Equal(got, futureJSON) {
		t.Fatalf("unsupported manifest was modified")
	}

	// Tampered manifest with traversal filename must be quarantined.
	badRoot := t.TempDir()
	badOwner := "acct-tampered"
	badDir := Dir(badRoot, badOwner)
	if err := os.MkdirAll(badDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tampered, _ := json.Marshal(manifest{
		Version: manifestVersion,
		Entries: []record{{
			Entry: Entry{
				Key:    Key{MangaID: 1, ChapterID: 1, Page: 0},
				Bytes:  4,
				Ext:    ".png",
				SHA256: sha256Hex([]byte("test")),
			},
			File: "../secret.png",
		}},
	})
	if err := os.WriteFile(filepath.Join(badDir, manifestFile), tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(badRoot, badOwner); !errors.Is(err, ErrManifestCorrupt) {
		t.Fatalf("tampered manifest err = %v, want ErrManifestCorrupt", err)
	}

	// Two quarantines within the same second must create distinct backup files.
	sameClock := fixedClock(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC))
	dupRoot := t.TempDir()
	dupOwner := "acct-dup-quarantine"
	dupDir := Dir(dupRoot, dupOwner)
	if err := os.MkdirAll(dupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dupDir, manifestFile), []byte("bad-1"), 0o600); err != nil {
		t.Fatal(err)
	}
	s1 := &Store{dir: dupDir, entries: map[Key]record{}, now: sameClock}
	err1 := s1.load()
	if err := os.WriteFile(filepath.Join(dupDir, manifestFile), []byte("bad-2"), 0o600); err != nil {
		t.Fatal(err)
	}
	err2 := s1.load()
	var me1, me2 *ManifestError
	if !errors.As(err1, &me1) || !errors.As(err2, &me2) || me1.Path == me2.Path {
		t.Fatalf("expected distinct quarantine paths, got %q and %q", me1, me2)
	}
	if b1, _ := os.ReadFile(me1.Path); string(b1) != "bad-1" {
		t.Fatalf("first quarantine backup overwritten: %q", b1)
	}
	if b2, _ := os.ReadFile(me2.Path); string(b2) != "bad-2" {
		t.Fatalf("second quarantine backup mismatch: %q", b2)
	}

	// Non-canonical stored filename (valid basename/ext, but does not match key/hash/ext) must be quarantined.
	nonCanonRoot := t.TempDir()
	nonCanonOwner := "acct-noncanon"
	nonCanonDir := Dir(nonCanonRoot, nonCanonOwner)
	if err := os.MkdirAll(nonCanonDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sumPNG := sha256Hex(fakePNG)
	nonCanon, _ := json.Marshal(manifest{
		Version: manifestVersion,
		Entries: []record{{
			Entry: Entry{
				Key:    Key{MangaID: 1, ChapterID: 1, Page: 0},
				Bytes:  int64(len(fakePNG)),
				Ext:    ".png",
				SHA256: sumPNG,
			},
			File: entryFileName(Key{MangaID: 2, ChapterID: 2, Page: 2}, sumPNG, ".png"),
		}},
	})
	if err := os.WriteFile(filepath.Join(nonCanonDir, manifestFile), nonCanon, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(nonCanonRoot, nonCanonOwner); !errors.Is(err, ErrManifestCorrupt) {
		t.Fatalf("non-canonical filename manifest err = %v, want ErrManifestCorrupt", err)
	}

	// Duplicate rec.File across two distinct keys must be quarantined.
	dupFileRoot := t.TempDir()
	dupFileOwner := "acct-dupfile"
	dupFileDir := Dir(dupFileRoot, dupFileOwner)
	if err := os.MkdirAll(dupFileDir, 0o700); err != nil {
		t.Fatal(err)
	}
	kA := Key{MangaID: 1, ChapterID: 1, Page: 0}
	kB := Key{MangaID: 1, ChapterID: 1, Page: 1}
	sharedFile := entryFileName(kA, sumPNG, ".png")
	dupFile, _ := json.Marshal(manifest{
		Version: manifestVersion,
		Entries: []record{
			{
				Entry: Entry{Key: kA, Bytes: int64(len(fakePNG)), Ext: ".png", SHA256: sumPNG},
				File:  sharedFile,
			},
			{
				Entry: Entry{Key: kB, Bytes: int64(len(fakePNG)), Ext: ".png", SHA256: sumPNG},
				File:  sharedFile,
			},
		},
	})
	if err := os.WriteFile(filepath.Join(dupFileDir, manifestFile), dupFile, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dupFileRoot, dupFileOwner); !errors.Is(err, ErrManifestCorrupt) {
		t.Fatalf("duplicate rec.File manifest err = %v, want ErrManifestCorrupt", err)
	}

	// Non-ErrNotExist Lstat error during quarantine must return promptly with Quarantined=false.
	if os.Geteuid() != 0 {
		permRoot := t.TempDir()
		permDir := Dir(permRoot, "acct-perm")
		if err := os.MkdirAll(permDir, 0o700); err != nil {
			t.Fatal(err)
		}
		mpath := filepath.Join(permDir, manifestFile)
		if err := os.WriteFile(mpath, []byte("bad"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(permDir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(permDir, 0o700) })

		sp := &Store{dir: permDir, entries: map[Key]record{}, now: sameClock}
		me := sp.quarantineManifest(mpath, errors.New("decode boom"))
		if me == nil || me.Quarantined || me.Path != mpath {
			t.Fatalf("expected non-quarantined ManifestError on Lstat error, got %+v", me)
		}
		if !errors.Is(me, ErrManifestCorrupt) {
			t.Fatalf("expected ErrManifestCorrupt unwrap, got %v", me)
		}
	}
}

func TestSymlinkInsideFilesRejected(t *testing.T) {
	root := t.TempDir()
	owner := "acct-symlink"
	s := openTestStore(t, root, owner)
	key := Key{MangaID: 3, ChapterID: 4, Page: 0}
	if _, _, err := s.Save(key, Meta{WorkID: 12, Ext: ".png"}, fakePNG); err != nil {
		t.Fatal(err)
	}

	// Move real bytes outside files/ and replace entry with a symlink pointing to them.
	outside := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outside, fakePNG, 0o600); err != nil {
		t.Fatal(err)
	}
	storedPath := filepath.Join(s.filesDir(), s.entries[key].File)
	if err := os.Remove(storedPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, storedPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	if s.Has(key) {
		t.Fatalf("Has must reject symlink inside files/")
	}
	if _, _, err := s.OpenImage(key); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("OpenImage on symlink = %v, want ErrCorrupt", err)
	}
	if _, err := s.ImageConfig(key); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("ImageConfig on symlink = %v, want ErrCorrupt", err)
	}
	st := s.Stats()
	if st.Count != 1 || st.MissingFiles != 1 || st.TotalBytes != 0 {
		t.Fatalf("Stats on symlink = %+v, want Count=1 MissingFiles=1 TotalBytes=0", st)
	}
	if ws := st.ByWork[12]; ws.MissingFiles != 1 || ws.TotalBytes != 0 {
		t.Fatalf("ByWork[12] on symlink = %+v", ws)
	}

	// Rebuild must skip the symlink (never follow or delete it).
	count, err := s.Rebuild()
	if err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	if count != 0 {
		t.Fatalf("Rebuild recovered %d entries from symlink, want 0", count)
	}
	if fi, err := os.Lstat(storedPath); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink was unexpectedly removed or altered: fi=%v err=%v", fi, err)
	}
}

func TestSweepStagingOnOpenAndRebuild(t *testing.T) {
	root := t.TempDir()
	owner := "acct-sweep"
	dir := Dir(root, owner)
	staging := filepath.Join(dir, stagingDirName)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		t.Fatal(err)
	}

	stale := filepath.Join(staging, "manifest.json.tmp-100")
	live := filepath.Join(staging, "m1-c1-p0-aaaaaaaaaaaa.png.tmp-200")
	other := filepath.Join(staging, "keep-note")
	for _, p := range []string{stale, live, other} {
		if err := os.WriteFile(p, []byte("tmp"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	markTmp(live, true)
	t.Cleanup(func() { markTmp(live, false) })

	// Open sweeps stale .tmp-* while keeping live activeTmp and unrelated files.
	s := openTestStore(t, root, owner)
	if _, err := os.Lstat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale staging file not swept by Open: err=%v", err)
	}
	if _, err := os.Lstat(live); err != nil {
		t.Fatalf("live activeTmp file was swept by Open: err=%v", err)
	}
	if _, err := os.Lstat(other); err != nil {
		t.Fatalf("non-tmp staging file was swept by Open: err=%v", err)
	}

	// Rebuild also sweeps newly stale .tmp-* files while preserving live ones.
	stale2 := filepath.Join(staging, "orphan.tmp-300")
	if err := os.WriteFile(stale2, []byte("tmp2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rebuild(); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	if _, err := os.Lstat(stale2); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale staging file not swept by Rebuild: err=%v", err)
	}
	if _, err := os.Lstat(live); err != nil {
		t.Fatalf("live activeTmp file was swept by Rebuild: err=%v", err)
	}

	// Unsupported newer manifest version must not sweep .staging/.
	futureRoot := t.TempDir()
	futureOwner := "acct-future-sweep"
	futureDir := Dir(futureRoot, futureOwner)
	futureStaging := filepath.Join(futureDir, stagingDirName)
	if err := os.MkdirAll(futureStaging, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(futureDir, manifestFile), []byte(`{"version":99,"entries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	futureTmp := filepath.Join(futureStaging, "future.tmp-1")
	if err := os.WriteFile(futureTmp, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(futureRoot, futureOwner); !errors.Is(err, ErrManifestCorrupt) {
		t.Fatalf("expected ErrManifestCorrupt for unsupported version, got %v", err)
	}
	if _, err := os.Lstat(futureTmp); err != nil {
		t.Fatalf("Open swept staging on unsupported manifest version: err=%v", err)
	}
}

func TestAtomicWriteFailuresLeaveNoTempFiles(t *testing.T) {
	s := openTestStore(t, t.TempDir(), "acct-a")
	key := Key{MangaID: 7, ChapterID: 8, Page: 0}

	// 1. Fail rename during initial Save -> zero files in files/ or .staging/.
	boom := errors.New("injected failure")
	s.renameFileFn = func(oldPath, newPath string) error { return boom }
	if _, _, err := s.Save(key, Meta{}, fakeJPEG); !errors.Is(err, boom) {
		t.Fatalf("expected injected rename error, got %v", err)
	}
	s.renameFileFn = nil
	assertDirEmpty(t, s.stagingDir())
	assertDirEmpty(t, s.filesDir())
	if s.Has(key) {
		t.Fatalf("failed save must not expose entry")
	}

	// 2. Fail manifest write during initial Save -> newly staged final file removed.
	s.writeManifest = func(path string, data []byte) error { return boom }
	if _, _, err := s.Save(key, Meta{}, fakeJPEG); !errors.Is(err, boom) {
		t.Fatalf("expected injected manifest error, got %v", err)
	}
	s.writeManifest = nil
	assertDirEmpty(t, s.stagingDir())
	assertDirEmpty(t, s.filesDir())
	if s.Has(key) {
		t.Fatalf("manifest-failed save must not expose entry")
	}

	// 3. Succeed initial Save, then fail manifest write on overwrite -> old entry & file preserved.
	first, created, err := s.Save(key, Meta{Ext: ".jpg"}, fakeJPEG)
	if err != nil || !created {
		t.Fatalf("initial Save failed: %v", err)
	}
	oldFile := s.entries[key].File
	s.writeManifest = func(path string, data []byte) error { return boom }
	if _, _, err := s.Save(key, Meta{Ext: ".png"}, fakePNG); !errors.Is(err, boom) {
		t.Fatalf("expected injected manifest error on overwrite, got %v", err)
	}
	if _, err := s.Delete(key); !errors.Is(err, boom) {
		t.Fatalf("expected injected manifest error on delete, got %v", err)
	}
	s.writeManifest = nil

	assertDirEmpty(t, s.stagingDir())
	files, err := os.ReadDir(s.filesDir())
	if err != nil || len(files) != 1 || files[0].Name() != oldFile {
		t.Fatalf("expected only old file %q after failed overwrite/delete, got %v (err=%v)", oldFile, files, err)
	}
	gotData, gotEntry, err := s.OpenImage(key)
	if err != nil || gotEntry != first || !bytes.Equal(gotData, fakeJPEG) {
		t.Fatalf("old entry corrupted after failed overwrite/delete: err=%v", err)
	}
}

func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", dir, err)
	}
	if len(entries) != 0 {
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		t.Fatalf("expected empty dir %q, found %v", dir, names)
	}
}

func TestConcurrentAccess(t *testing.T) {
	s := openTestStore(t, t.TempDir(), "acct-concurrent")
	exportDir := filepath.Join(t.TempDir(), "exports")
	const workers = 12
	const opsPerWorker = 25

	start := make(chan struct{})
	errCh := make(chan error, workers)
	var wg sync.WaitGroup

	for w := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			for i := range opsPerWorker {
				key := Key{MangaID: (id % 3) + 1, ChapterID: 1, Page: i % 5}
				payload := append([]byte(nil), fakePNG...)
				payload = append(payload, []byte(fmt.Sprintf("-w%d-i%d", id, i))...)
				if _, _, err := s.Save(key, Meta{WorkID: int64((id % 2) + 1), Ext: ".png"}, payload); err != nil {
					errCh <- fmt.Errorf("worker %d Save: %w", id, err)
					return
				}
				_ = s.Has(key)
				_, _ = s.Lookup(key)
				if _, _, err := s.OpenImage(key); err != nil && !errors.Is(err, ErrNotFound) {
					errCh <- fmt.Errorf("worker %d OpenImage: %w", id, err)
					return
				}
				_ = s.List(Filter{WorkID: 1})
				_ = s.Stats()
				if i%7 == 0 {
					if _, err := s.Export(key, exportDir, "concurrent"); err != nil && !errors.Is(err, ErrNotFound) {
						errCh <- fmt.Errorf("worker %d Export: %w", id, err)
						return
					}
				}
				if i%9 == 0 {
					if _, err := s.Delete(key); err != nil {
						errCh <- fmt.Errorf("worker %d Delete: %w", id, err)
						return
					}
				}
			}
		}(w)
	}

	close(start)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}
	assertDirEmpty(t, s.stagingDir())
	// Re-open must parse the final manifest cleanly with zero corruption.
	reopened := openTestStore(t, filepath.Dir(filepath.Dir(s.Dir())), "acct-concurrent")
	st := reopened.Stats()
	if st.MissingFiles != 0 {
		t.Fatalf("expected 0 missing files after concurrent operations, got %+v", st)
	}
}

func TestReadMethodsNotBlockedDuringDiskSync(t *testing.T) {
	s := openTestStore(t, t.TempDir(), "acct-nonblocking-reads")
	existingKey := Key{MangaID: 1, ChapterID: 1, Page: 0}
	if _, _, err := s.Save(existingKey, Meta{WorkID: 10, Ext: ".png"}, fakePNG); err != nil {
		t.Fatalf("seed Save: %v", err)
	}

	inSync := make(chan struct{})
	releaseSync := make(chan struct{})
	var once sync.Once
	s.writeStageFn = func(path string, data []byte) error {
		once.Do(func() {
			close(inSync)
			<-releaseSync
		})
		return os.WriteFile(path, data, 0o600)
	}

	saveErrCh := make(chan error, 1)
	go func() {
		_, _, err := s.Save(Key{MangaID: 2, ChapterID: 1, Page: 0}, Meta{WorkID: 20, Ext: ".png"}, fakePNG)
		saveErrCh <- err
	}()

	<-inSync

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		if err := s.ManifestError(); err != nil {
			t.Errorf("ManifestError during disk sync: %v", err)
		}
		if _, ok := s.Lookup(existingKey); !ok {
			t.Errorf("Lookup(existingKey) = false during disk sync")
		}
		if !s.Has(existingKey) {
			t.Errorf("Has(existingKey) = false during disk sync")
		}
		if got := s.List(Filter{}); len(got) != 1 {
			t.Errorf("List() len = %d during disk sync, want 1", len(got))
		}
		if st := s.Stats(); st.Count != 1 || st.MissingFiles != 0 {
			t.Errorf("Stats() = %+v during disk sync, want Count=1 MissingFiles=0", st)
		}
	}()

	select {
	case <-readDone:
	case <-time.After(200 * time.Millisecond):
		close(releaseSync)
		<-saveErrCh
		t.Fatal("read methods blocked while SaveContext was performing disk sync")
	}

	close(releaseSync)
	if err := <-saveErrCh; err != nil {
		t.Fatalf("Save: %v", err)
	}
}

func TestReadMethodsNotBlockedDuringDeleteAndRebuild(t *testing.T) {
	s := openTestStore(t, t.TempDir(), "acct-nonblocking-del-rebuild")
	k1 := Key{MangaID: 1, ChapterID: 1, Page: 0}
	k2 := Key{MangaID: 1, ChapterID: 1, Page: 1}
	if _, _, err := s.Save(k1, Meta{WorkID: 10, Ext: ".png"}, fakePNG); err != nil {
		t.Fatalf("seed k1: %v", err)
	}
	if _, _, err := s.Save(k2, Meta{WorkID: 10, Ext: ".jpg"}, fakeJPEG); err != nil {
		t.Fatalf("seed k2: %v", err)
	}

	assertReadsUnblocked := func(phase string, op func() error) {
		t.Helper()
		inManifest := make(chan struct{})
		release := make(chan struct{})
		s.writeManifest = func(path string, data []byte) error {
			close(inManifest)
			<-release
			return os.WriteFile(path, data, 0o600)
		}
		defer func() { s.writeManifest = nil }()

		errCh := make(chan error, 1)
		go func() { errCh <- op() }()

		<-inManifest
		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			_ = s.ManifestError()
			_, _ = s.Lookup(k1)
			_ = s.Has(k1)
			_ = s.List(Filter{})
			_ = s.Stats()
		}()

		select {
		case <-readDone:
		case <-time.After(200 * time.Millisecond):
			close(release)
			<-errCh
			t.Fatalf("read methods blocked while %s was persisting manifest", phase)
		}

		close(release)
		if err := <-errCh; err != nil {
			t.Fatalf("%s failed: %v", phase, err)
		}
	}

	assertReadsUnblocked("Delete", func() error {
		_, err := s.Delete(k2)
		return err
	})
	assertReadsUnblocked("Rebuild", func() error {
		_, err := s.Rebuild()
		return err
	})
}

func TestSaveContextCancelAfterStagingRollsBackAndRespectsDelete(t *testing.T) {
	root := t.TempDir()
	owner := "acct-cancel-after-stage"
	s := openTestStore(t, root, owner)
	k1 := Key{MangaID: 10, ChapterID: 1, Page: 0}

	// 1. Cancel during staging write of a brand-new key: finalPath must be rolled back
	// before persistManifest and a concurrent Delete waiting on persistMu must win.
	ctx, cancel := context.WithCancel(context.Background())
	s.writeStageFn = func(path string, data []byte) error {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return err
		}
		cancel()
		return nil
	}
	if _, _, err := s.SaveContext(ctx, k1, Meta{Ext: ".png"}, fakePNG); !errors.Is(err, context.Canceled) {
		t.Fatalf("SaveContext err = %v, want context.Canceled", err)
	}
	s.writeStageFn = nil

	if s.Has(k1) {
		t.Fatal("canceled save exposed entry")
	}
	assertDirEmpty(t, s.filesDir())
	assertDirEmpty(t, s.stagingDir())

	// 2. Overwrite existing key, cancel during staging write: new file removed, old entry intact.
	firstEntry, created, err := s.Save(k1, Meta{Ext: ".jpg"}, fakeJPEG)
	if err != nil || !created {
		t.Fatalf("seed Save: created=%v err=%v", created, err)
	}
	oldFile := s.entries[k1].File

	ctx2, cancel2 := context.WithCancel(context.Background())
	inStage := make(chan struct{})
	proceedStage := make(chan struct{})
	var stageOnce sync.Once
	s.writeStageFn = func(path string, data []byte) error {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return err
		}
		stageOnce.Do(func() {
			close(inStage)
			<-proceedStage
		})
		return nil
	}

	saveErrCh := make(chan error, 1)
	go func() {
		_, _, err := s.SaveContext(ctx2, k1, Meta{Ext: ".png"}, fakePNG)
		saveErrCh <- err
	}()

	<-inStage
	// Cancel the in-flight overwrite and queue a Delete behind it on persistMu.
	cancel2()
	delDone := make(chan error, 1)
	go func() {
		_, err := s.Delete(k1)
		delDone <- err
	}()
	close(proceedStage)

	if err := <-saveErrCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled overwrite err = %v, want context.Canceled", err)
	}
	if err := <-delDone; err != nil {
		t.Fatalf("concurrent Delete err = %v", err)
	}
	s.writeStageFn = nil

	// Both the rolled-back new file and the deleted old file must be gone.
	_ = firstEntry
	_ = oldFile
	assertDirEmpty(t, s.filesDir())
	assertDirEmpty(t, s.stagingDir())
	reopened := openTestStore(t, root, owner)
	if st := reopened.Stats(); st.Count != 0 || st.MissingFiles != 0 {
		t.Fatalf("reopened Stats = %+v, want empty and 0 missing files", st)
	}
}

func TestDeleteContextCanceledBeforePersist(t *testing.T) {
	root := t.TempDir()
	owner := "acct-delete-ctx-cancel"
	s := openTestStore(t, root, owner)
	k1 := Key{MangaID: 1, ChapterID: 1, Page: 0}
	k2 := Key{MangaID: 1, ChapterID: 1, Page: 1}
	if _, _, err := s.Save(k1, Meta{Ext: ".png"}, fakePNG); err != nil {
		t.Fatalf("seed k1: %v", err)
	}

	// 1. Pre-canceled context returns context.Canceled without modifying manifest or disk.
	preCtx, preCancel := context.WithCancel(context.Background())
	preCancel()
	if n, err := s.DeleteContext(preCtx, k1); !errors.Is(err, context.Canceled) || n != 0 {
		t.Fatalf("pre-canceled DeleteContext = (%d, %v), want (0, context.Canceled)", n, err)
	}
	if !s.Has(k1) {
		t.Fatal("pre-canceled DeleteContext removed k1")
	}

	// 2. Context canceled while DeleteContext is waiting on persistMu must abort
	// without rewriting the manifest once persistMu is released.
	inStage := make(chan struct{})
	releaseStage := make(chan struct{})
	var once sync.Once
	s.writeStageFn = func(path string, data []byte) error {
		once.Do(func() {
			close(inStage)
			<-releaseStage
		})
		return os.WriteFile(path, data, 0o600)
	}

	saveErrCh := make(chan error, 1)
	go func() {
		_, _, err := s.Save(k2, Meta{Ext: ".jpg"}, fakeJPEG)
		saveErrCh <- err
	}()
	<-inStage

	delCtx, delCancel := context.WithCancel(context.Background())
	delErrCh := make(chan error, 1)
	go func() {
		_, err := s.DeleteContext(delCtx, k1)
		delErrCh <- err
	}()
	// Give DeleteContext time to block on persistMu, then cancel and release Save.
	time.Sleep(15 * time.Millisecond)
	delCancel()
	close(releaseStage)

	if err := <-saveErrCh; err != nil {
		t.Fatalf("Save k2: %v", err)
	}
	if err := <-delErrCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled DeleteContext err = %v, want context.Canceled", err)
	}
	s.writeStageFn = nil

	if !s.Has(k1) || !s.Has(k2) {
		t.Fatalf("expected both k1 and k2 intact after canceled DeleteContext: has(k1)=%v has(k2)=%v", s.Has(k1), s.Has(k2))
	}
	reopened := openTestStore(t, root, owner)
	if st := reopened.Stats(); st.Count != 2 || st.MissingFiles != 0 {
		t.Fatalf("reopened Stats = %+v, want Count=2 MissingFiles=0", st)
	}
}

func benchmarkPercentile(samples []time.Duration, p float64) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	cp := slices.Clone(samples)
	slices.Sort(cp)
	idx := int(float64(len(cp)-1) * p)
	return cp[idx]
}

func BenchmarkReadUnderConcurrentWrites(b *testing.B) {
	const (
		seedEntries = 1000
		payloadSize = 1 << 20 // 1 MiB synthetic PNG-prefixed payload
		writers     = 3
	)
	basePayload := make([]byte, payloadSize)
	copy(basePayload, fakePNG)
	for i := len(fakePNG); i < len(basePayload); i++ {
		basePayload[i] = byte(i)
	}

	seedStore := func(b *testing.B, count int) (*Store, Key) {
		b.Helper()
		s, err := Open(b.TempDir(), "acct-bench")
		if err != nil {
			b.Fatalf("Open: %v", err)
		}
		// Seed entries quickly without per-entry fsync overhead during setup,
		// then persist one real manifest via Save.
		if count > 0 {
			if err := os.MkdirAll(s.filesDir(), 0o700); err != nil {
				b.Fatal(err)
			}
			now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			small := append([]byte(nil), fakePNG...)
			sum := sha256Hex(small)
			m := make(map[Key]record, count)
			for i := range count {
				k := Key{MangaID: (i / 100) + 1, ChapterID: (i%100)/10 + 1, Page: i % 10}
				rec := record{
					Entry: Entry{
						Key:     k,
						WorkID:  int64((i / 100) + 1),
						SavedAt: now.Add(time.Duration(i) * time.Second),
						Bytes:   int64(len(small)),
						Ext:     ".png",
						SHA256:  sum,
					},
					File: entryFileName(k, sum, ".png"),
				}
				if err := os.WriteFile(filepath.Join(s.filesDir(), rec.File), small, 0o600); err != nil {
					b.Fatal(err)
				}
				m[k] = rec
			}
			if err := s.persistManifest(m); err != nil {
				b.Fatal(err)
			}
			s.entries = m
		}
		return s, Key{MangaID: 1, ChapterID: 1, Page: 0}
	}

	startWriters := func(s *Store) (stop func()) {
		ctx, cancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		var seq atomic.Int64
		for w := range writers {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				buf := slices.Clone(basePayload)
				for ctx.Err() == nil {
					n := seq.Add(1)
					buf[len(buf)-1] = byte(n)
					buf[len(buf)-2] = byte(n >> 8)
					buf[len(buf)-3] = byte(id)
					k := Key{MangaID: 100 + id, ChapterID: 1, Page: int(n % 4)}
					_, _, _ = s.SaveContext(ctx, k, Meta{WorkID: int64(100 + id), Ext: ".png"}, buf)
				}
			}(w)
		}
		// Give writers a brief moment to enter the disk sync loop.
		time.Sleep(15 * time.Millisecond)
		return func() {
			cancel()
			wg.Wait()
		}
	}

	cases := []struct {
		name      string
		entries   int
		withWrite bool
		op        func(s *Store, k Key)
	}{
		{
			name:      "Lookup_Idle_1000",
			entries:   seedEntries,
			withWrite: false,
			op:        func(s *Store, k Key) { _, _ = s.Lookup(k) },
		},
		{
			name:      "Lookup_3Writers_1000",
			entries:   seedEntries,
			withWrite: true,
			op:        func(s *Store, k Key) { _, _ = s.Lookup(k) },
		},
		{
			name:      "ManifestError_3Writers_1000",
			entries:   seedEntries,
			withWrite: true,
			op:        func(s *Store, _ Key) { _ = s.ManifestError() },
		},
		{
			name:      "Has_3Writers_1000",
			entries:   seedEntries,
			withWrite: true,
			op:        func(s *Store, k Key) { _ = s.Has(k) },
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			s, targetKey := seedStore(b, tc.entries)
			var stop func()
			if tc.withWrite {
				stop = startWriters(s)
				defer stop()
			}
			samples := make([]time.Duration, 0, b.N)
			b.ResetTimer()
			for range b.N {
				t0 := time.Now()
				tc.op(s, targetKey)
				samples = append(samples, time.Since(t0))
			}
			b.StopTimer()
			b.ReportMetric(float64(benchmarkPercentile(samples, 0.50).Nanoseconds()), "p50-ns/op")
			b.ReportMetric(float64(benchmarkPercentile(samples, 0.99).Nanoseconds()), "p99-ns/op")
			b.ReportMetric(float64(benchmarkPercentile(samples, 1.00).Nanoseconds()), "max-ns/op")
		})
	}
}

func encodeTestImage(t *testing.T, format string, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.SetRGBA(0, 0, color.RGBA{R: 120, G: 180, B: 240, A: 255})
	var buf bytes.Buffer
	switch format {
	case "png":
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
	case "jpeg":
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 75}); err != nil {
			t.Fatal(err)
		}
	case "gif":
		if err := gif.Encode(&buf, img, nil); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unsupported format %q", format)
	}
	return buf.Bytes()
}

func TestImageConfig(t *testing.T) {
	s := openTestStore(t, t.TempDir(), "acct-imgcfg")

	bmpData, err := base64.StdEncoding.DecodeString("Qk06AAAAAAAAADYAAAAoAAAAAQAAAAEAAAABABgAAAAAAAQAAAATCwAAEwsAAAAAAAAAAAAA////AA==")
	if err != nil {
		t.Fatal(err)
	}
	webpData, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		key   Key
		ext   string
		data  []byte
		wantW int
		wantH int
	}{
		{name: "png landscape", key: Key{MangaID: 1, ChapterID: 1, Page: 0}, ext: ".png", data: encodeTestImage(t, "png", 120, 80), wantW: 120, wantH: 80},
		{name: "jpeg portrait", key: Key{MangaID: 1, ChapterID: 1, Page: 1}, ext: ".jpg", data: encodeTestImage(t, "jpeg", 80, 120), wantW: 80, wantH: 120},
		{name: "gif square", key: Key{MangaID: 1, ChapterID: 1, Page: 2}, ext: ".gif", data: encodeTestImage(t, "gif", 64, 64), wantW: 64, wantH: 64},
		{name: "bmp 1x1", key: Key{MangaID: 1, ChapterID: 1, Page: 3}, ext: ".bin", data: bmpData, wantW: 1, wantH: 1},
		{name: "webp 1x1", key: Key{MangaID: 1, ChapterID: 1, Page: 4}, ext: ".webp", data: webpData, wantW: 1, wantH: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := s.Save(tc.key, Meta{Ext: tc.ext}, tc.data); err != nil {
				t.Fatalf("Save: %v", err)
			}
			cfg, err := s.ImageConfig(tc.key)
			if err != nil {
				t.Fatalf("ImageConfig: %v", err)
			}
			if cfg.Width != tc.wantW || cfg.Height != tc.wantH {
				t.Fatalf("ImageConfig = %dx%d, want %dx%d", cfg.Width, cfg.Height, tc.wantW, tc.wantH)
			}
		})
	}

	t.Run("unknown key", func(t *testing.T) {
		if _, err := s.ImageConfig(Key{MangaID: 99, ChapterID: 99, Page: 0}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ImageConfig(unknown) = %v, want ErrNotFound", err)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		k := Key{MangaID: 2, ChapterID: 1, Page: 0}
		if _, _, err := s.Save(k, Meta{Ext: ".png"}, encodeTestImage(t, "png", 32, 16)); err != nil {
			t.Fatal(err)
		}
		storedPath := filepath.Join(s.filesDir(), s.entries[k].File)
		if err := os.Remove(storedPath); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ImageConfig(k); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ImageConfig(missing) = %v, want ErrNotFound", err)
		}
	})

	t.Run("truncated file", func(t *testing.T) {
		k := Key{MangaID: 2, ChapterID: 1, Page: 1}
		if _, _, err := s.Save(k, Meta{Ext: ".png"}, encodeTestImage(t, "png", 32, 16)); err != nil {
			t.Fatal(err)
		}
		storedPath := filepath.Join(s.filesDir(), s.entries[k].File)
		if err := os.Truncate(storedPath, 8); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ImageConfig(k); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("ImageConfig(truncated) = %v, want ErrCorrupt", err)
		}
	})

	t.Run("corrupt image header", func(t *testing.T) {
		k := Key{MangaID: 2, ChapterID: 1, Page: 2}
		if _, _, err := s.Save(k, Meta{Ext: ".bin"}, fakeRaw); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ImageConfig(k); err == nil {
			t.Fatalf("ImageConfig(corrupt header) = nil, want decode error")
		}
	})

	t.Run("directory replaces file", func(t *testing.T) {
		k := Key{MangaID: 2, ChapterID: 1, Page: 3}
		if _, _, err := s.Save(k, Meta{Ext: ".png"}, encodeTestImage(t, "png", 32, 16)); err != nil {
			t.Fatal(err)
		}
		storedPath := filepath.Join(s.filesDir(), s.entries[k].File)
		if err := os.Remove(storedPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(storedPath, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ImageConfig(k); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("ImageConfig(dir) = %v, want ErrCorrupt", err)
		}
	})

	t.Run("unsafe stored filename", func(t *testing.T) {
		k := Key{MangaID: 2, ChapterID: 1, Page: 4}
		s.mu.Lock()
		s.entries[k] = record{
			Entry: Entry{Key: k, Bytes: 10, Ext: ".png"},
			File:  "../escape.png",
		}
		s.mu.Unlock()
		if _, err := s.ImageConfig(k); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("ImageConfig(unsafe path) = %v, want ErrCorrupt", err)
		}
	})

	t.Run("concurrent read and write", func(t *testing.T) {
		k := Key{MangaID: 3, ChapterID: 1, Page: 0}
		imgData := encodeTestImage(t, "png", 64, 32)
		if _, _, err := s.Save(k, Meta{Ext: ".png"}, imgData); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errCh := make(chan error, 8)
		for i := range 4 {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for range 20 {
					cfg, err := s.ImageConfig(k)
					if err != nil && !errors.Is(err, ErrNotFound) {
						errCh <- fmt.Errorf("reader %d: %w", id, err)
						return
					}
					if err == nil && (cfg.Width != 64 || cfg.Height != 32) {
						errCh <- fmt.Errorf("reader %d: got %dx%d", id, cfg.Width, cfg.Height)
						return
					}
				}
			}(i)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 10 {
				other := Key{MangaID: 3, ChapterID: 2, Page: i}
				if _, _, err := s.Save(other, Meta{Ext: ".png"}, imgData); err != nil {
					errCh <- err
					return
				}
			}
		}()
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatal(err)
		}
	})
}
