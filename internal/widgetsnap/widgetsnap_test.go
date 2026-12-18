package widgetsnap

import (
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func cover(c color.Color) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 200, 300))
	for y := range 300 {
		for x := range 200 {
			if (x/10+y/10)%2 == 0 {
				img.Set(x, y, c)
			}
		}
	}
	return img
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}

func TestWriteThenSweepCovers(t *testing.T) {
	data := t.TempDir()
	s := Open(data)
	dir := filepath.Join(data, DirName)
	red := cover(color.RGBA{255, 0, 0, 255})
	if ok, err := s.Write(Continue, s.Stamp(Continue), Head{Account: "a", UpdatedAt: 100, Lang: "zh-Hans"}, map[string]int{"n": 1},
		[]Picture{{Name: "1.jpg", Image: red}, {Name: "2.jpg", Image: red, Blur: true}}); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got := files(t, dir); !slices.Equal(got, []string{"continue.json", "covers/continue/1.jpg", "covers/continue/2.jpg"}) {
		t.Fatalf("unexpected written files: %q", got)
	}
	var got struct {
		Head
		Data map[string]int `json:"data"`
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "continue.json"))
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != Version || got.Account != "a" || got.UpdatedAt != 100 || got.Status != OK || got.Lang != "zh-Hans" || got.Data["n"] != 1 {
		t.Errorf("unexpected read-back result: %+v", got)
	}
	f, _ := os.Open(filepath.Join(dir, "covers/continue/1.jpg"))
	img, err := jpeg.Decode(f)
	f.Close()
	if err != nil || img.Bounds().Dy() != 300 || img.Bounds().Dx() != 200 {
		t.Errorf("unexpected thumbnail dimensions: %v %v (images shorter than Thumb height should not be enlarged)", err, img.Bounds())
	}

	// The next snapshot no longer references 2.jpg, so remove it without touching other widgets' covers.
	os.MkdirAll(filepath.Join(dir, "covers", "other"), 0o755)
	os.WriteFile(filepath.Join(dir, "covers", "other", "2.jpg"), []byte("x"), 0o644)
	if _, err := s.Write(Continue, s.Stamp(Continue), Head{Account: "a"}, nil, []Picture{{Name: "1.jpg", Image: red}}); err != nil {
		t.Fatal(err)
	}
	if got := files(t, dir); !slices.Equal(got, []string{"continue.json", "covers/continue/1.jpg", "covers/other/2.jpg"}) {
		t.Errorf("unexpected files after sweep: %q", got)
	}
}

func TestBlurredCoverHidesDetail(t *testing.T) {
	sharp := thumbnail(cover(color.White), false)
	blurred := thumbnail(cover(color.White), true)
	contrast := func(img image.Image) uint32 {
		lo, hi := uint32(1<<16), uint32(0)
		b := img.Bounds()
		for y := b.Min.Y + 20; y < b.Max.Y-20; y++ {
			for x := b.Min.X + 20; x < b.Max.X-20; x++ {
				r, _, _, _ := img.At(x, y).RGBA()
				lo, hi = min(lo, r), max(hi, r)
			}
		}
		return hi - lo
	}
	if c := contrast(sharp); c < 0xf000 {
		t.Fatalf("original checkerboard contrast %x is too low to test blur", c)
	}
	if c := contrast(blurred); c > 0x3000 {
		t.Errorf("checkerboard is still visible after blurring: contrast %x", c)
	}
}

func read(t *testing.T, data string) (got struct {
	Head
	Data map[string]int `json:"data"`
}) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(data, DirName, "continue.json"))
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(raw, &got)
	return got
}

func TestSetStatusKeepsContent(t *testing.T) {
	data := t.TempDir()
	s := Open(data)
	s.Write(Continue, s.Stamp(Continue), Head{Account: "a"}, map[string]int{"n": 2}, nil)
	if changed, err := s.SetStatus(Offline); !changed || err != nil {
		t.Fatal(changed, err)
	}
	if got := read(t, data); got.Status != Offline || got.Account != "a" || got.Data["n"] != 2 {
		t.Errorf("unexpected snapshot after changing status: %+v", got)
	}
	if changed, _ := s.SetStatus(Offline); changed {
		t.Error("unchanged status was reported as changed")
	}
	// Later snapshots use the current state.
	s.Write(Continue, s.Stamp(Continue), Head{Account: "a"}, map[string]int{"n": 3}, nil)
	if got := read(t, data); got.Status != Offline || got.Data["n"] != 3 {
		t.Errorf("unexpected snapshot written while offline: %+v", got)
	}
	s.Clear()
	if _, err := os.Stat(filepath.Join(data, DirName)); !os.IsNotExist(err) {
		t.Errorf("directory remains after Clear: %v", err)
	}
	if _, err := s.SetStatus(OK); err != nil {
		t.Errorf("unexpected result with no snapshot: %v", err)
	}
}

func TestLateWriteDoesNotOverwrite(t *testing.T) {
	data := t.TempDir()
	s := Open(data)
	old, fresh := s.Stamp(Continue), s.Stamp(Continue)
	other := s.Stamp("other")
	if ok, _ := s.Write(Continue, fresh, Head{Account: "a"}, map[string]int{"n": 2}, nil); !ok {
		t.Fatal("new snapshot was not written")
	}
	if ok, _ := s.Write(Continue, old, Head{Account: "a"}, map[string]int{"n": 1}, nil); ok {
		t.Error("late old snapshot overwrote the newer one")
	}
	if ok, _ := s.Write("other", other, Head{}, nil, nil); !ok {
		t.Error("ticket for a different widget kind was invalidated")
	}
	if got := read(t, data); got.Data["n"] != 2 {
		t.Errorf("unexpected read-back result: %+v", got)
	}

	// Do not write a snapshot started before sign-out but prepared after it.
	pending := s.Stamp(Continue)
	s.Clear()
	if ok, _ := s.Write(Continue, pending, Head{Account: "a"}, map[string]int{"n": 3}, nil); ok {
		t.Error("old account snapshot was written back after clearing")
	}
	if _, err := os.Stat(filepath.Join(data, DirName)); !os.IsNotExist(err) {
		t.Errorf("directory reappeared after clearing: %v", err)
	}
}

func TestBadCoverNameRefused(t *testing.T) {
	s := Open(t.TempDir())
	for _, name := range []string{"", "..", "a/b", `a\b`} {
		if _, err := s.Write(Continue, s.Stamp(Continue), Head{}, nil, []Picture{{Name: name, Image: cover(color.White)}}); err == nil {
			t.Errorf("%q should be rejected", name)
		}
	}
}
