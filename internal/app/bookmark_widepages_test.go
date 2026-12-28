package app

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
)

func encodeWidePagesTestImage(tb testing.TB, format string, w, h int, noisy bool) []byte {
	tb.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	if noisy {
		rng := rand.New(rand.NewPCG(42, uint64(w*1000+h)))
		for i := 0; i < len(img.Pix); i += 4 {
			v := rng.Uint32()
			img.Pix[i] = byte(v)
			img.Pix[i+1] = byte(v >> 8)
			img.Pix[i+2] = byte(v >> 16)
			img.Pix[i+3] = 255
		}
	} else {
		c := color.NRGBA{R: 64, G: 128, B: 192, A: 255}
		for y := range h {
			for x := range w {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	var buf bytes.Buffer
	switch format {
	case "png":
		if err := png.Encode(&buf, img); err != nil {
			tb.Fatal(err)
		}
	case "jpeg":
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
			tb.Fatal(err)
		}
	default:
		tb.Fatalf("unsupported format %q", format)
	}
	return buf.Bytes()
}

// widePagesOpenImageRef mirrors the previous OpenImage + DecodeConfig implementation
// for equivalence tests and baseline benchmarks.
func widePagesOpenImageRef(ctx context.Context, st *bookmarkmedia.Store, items []backend.PageBookmark, known map[bookmarkmedia.Key]bool) map[bookmarkmedia.Key]bool {
	if st == nil {
		return known
	}
	for _, it := range items {
		if ctx.Err() != nil {
			break
		}
		key := bookmarkKeyOf(it)
		if _, ok := known[key]; ok {
			continue
		}
		data, _, err := st.OpenImage(key)
		if err != nil {
			continue
		}
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			known[key] = cfg.Width > cfg.Height
		}
	}
	return known
}

func TestWidePagesEquivalenceAndEdgeCases(t *testing.T) {
	root := t.TempDir()
	st, err := bookmarkmedia.Open(root, "acct-widepages")
	if err != nil {
		t.Fatal(err)
	}

	kWidePNG := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 0}
	kTallPNG := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 1}
	kSquarePNG := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 2}
	kWideJPG := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 3}
	kTallJPG := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 4}
	kCached := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 5}
	kMissing := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 6}
	kTruncated := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 7}
	kCorruptHeader := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 8}
	kSymlink := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 9}
	kUnrecorded := bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 10}

	save := func(k bookmarkmedia.Key, ext string, data []byte) {
		t.Helper()
		if _, _, err := st.Save(k, bookmarkmedia.Meta{Ext: ext}, data); err != nil {
			t.Fatalf("Save(%+v): %v", k, err)
		}
	}
	findStoredFile := func(k bookmarkmedia.Key) string {
		t.Helper()
		pattern := filepath.Join(st.Dir(), "files", fmt.Sprintf("m%d-c%d-p%d-*", k.MangaID, k.ChapterID, k.Page))
		matches, err := filepath.Glob(pattern)
		if err != nil || len(matches) != 1 {
			t.Fatalf("glob %q = (%v, %v), want 1 match", pattern, matches, err)
		}
		return matches[0]
	}

	save(kWidePNG, ".png", encodeWidePagesTestImage(t, "png", 200, 100, false))
	save(kTallPNG, ".png", encodeWidePagesTestImage(t, "png", 100, 200, false))
	save(kSquarePNG, ".png", encodeWidePagesTestImage(t, "png", 120, 120, false))
	save(kWideJPG, ".jpg", encodeWidePagesTestImage(t, "jpeg", 160, 90, false))
	save(kTallJPG, ".jpg", encodeWidePagesTestImage(t, "jpeg", 90, 160, false))
	save(kCached, ".png", encodeWidePagesTestImage(t, "png", 100, 200, false))
	save(kMissing, ".png", encodeWidePagesTestImage(t, "png", 200, 100, false))
	save(kTruncated, ".png", encodeWidePagesTestImage(t, "png", 200, 100, false))
	save(kCorruptHeader, ".bin", []byte("not-a-valid-image-header-payload"))
	wideForSymlink := encodeWidePagesTestImage(t, "png", 200, 100, false)
	save(kSymlink, ".png", wideForSymlink)

	if err := os.Remove(findStoredFile(kMissing)); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(findStoredFile(kTruncated), 8); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outside, wideForSymlink, 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkPath := findStoredFile(kSymlink)
	if err := os.Remove(symlinkPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, symlinkPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	keys := []bookmarkmedia.Key{
		kWidePNG, kTallPNG, kSquarePNG, kWideJPG, kTallJPG,
		kCached, kMissing, kTruncated, kCorruptHeader, kSymlink, kUnrecorded,
	}
	items := make([]backend.PageBookmark, len(keys))
	for i, k := range keys {
		items[i] = backend.PageBookmark{MangaID: k.MangaID, ChapterID: k.ChapterID, Page: k.Page}
	}

	// Pre-populate kCached with true even though its backing file is portrait;
	// widePages must preserve cached entries without overwriting them.
	seed := map[bookmarkmedia.Key]bool{kCached: true}
	got := widePages(context.Background(), st, items, maps.Clone(seed))
	ref := widePagesOpenImageRef(context.Background(), st, items, maps.Clone(seed))

	want := map[bookmarkmedia.Key]bool{
		kWidePNG:   true,
		kTallPNG:   false,
		kSquarePNG: false,
		kWideJPG:   true,
		kTallJPG:   false,
		kCached:    true,
	}
	if !maps.Equal(got, want) {
		t.Fatalf("widePages = %v, want %v", got, want)
	}
	if !maps.Equal(got, ref) {
		t.Fatalf("widePages = %v differs from OpenImage reference %v", got, ref)
	}

	// nil store returns known unchanged.
	nilKnown := map[bookmarkmedia.Key]bool{kCached: false}
	if out := widePages(context.Background(), nil, items, nilKnown); !maps.Equal(out, nilKnown) {
		t.Fatalf("widePages(nil store) = %v, want %v", out, nilKnown)
	}

	// Canceled context stops immediately without probing items.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	empty := map[bookmarkmedia.Key]bool{}
	if out := widePages(canceledCtx, st, items, empty); len(out) != 0 {
		t.Fatalf("widePages(canceled ctx) populated %v, want empty", out)
	}
}

func TestWidePagesUsesImageConfigNotOpenImage(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "bookmark_gallery.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var foundFunc, callsImageConfig, callsOpenImage bool
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "widePages" {
			continue
		}
		foundFunc = true
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "ImageConfig":
				callsImageConfig = true
			case "OpenImage":
				callsOpenImage = true
			}
			return true
		})
	}
	if !foundFunc {
		t.Fatalf("widePages function not found in bookmark_gallery.go")
	}
	if !callsImageConfig {
		t.Fatalf("widePages must call st.ImageConfig")
	}
	if callsOpenImage {
		t.Fatalf("widePages must not call st.OpenImage")
	}
}

func BenchmarkWidePages(b *testing.B) {
	// Generate ~2 MiB synthetic PNG and JPEG originals (landscape and portrait).
	widePNG := encodeWidePagesTestImage(b, "png", 960, 720, true)
	tallPNG := encodeWidePagesTestImage(b, "png", 720, 960, true)
	wideJPG := encodeWidePagesTestImage(b, "jpeg", 1600, 1200, true)
	tallJPG := encodeWidePagesTestImage(b, "jpeg", 1200, 1600, true)
	samples := []struct {
		ext  string
		data []byte
	}{
		{ext: ".png", data: widePNG},
		{ext: ".png", data: tallPNG},
		{ext: ".jpg", data: wideJPG},
		{ext: ".jpg", data: tallJPG},
	}

	for _, n := range []int{0, 1, 40, 200} {
		st, err := bookmarkmedia.Open(b.TempDir(), fmt.Sprintf("bench-n%d", n))
		if err != nil {
			b.Fatal(err)
		}
		items := make([]backend.PageBookmark, n)
		for i := range n {
			k := bookmarkmedia.Key{MangaID: 1, ChapterID: 1, Page: i}
			s := samples[i%len(samples)]
			if _, _, err := st.Save(k, bookmarkmedia.Meta{Ext: s.ext}, s.data); err != nil {
				b.Fatal(err)
			}
			items[i] = backend.PageBookmark{MangaID: k.MangaID, ChapterID: k.ChapterID, Page: k.Page}
		}

		b.Run(fmt.Sprintf("ImageConfig/N=%d", n), func(b *testing.B) {
			ctx := context.Background()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				known := make(map[bookmarkmedia.Key]bool, n)
				_ = widePages(ctx, st, items, known)
			}
		})

		b.Run(fmt.Sprintf("OpenImageBaseline/N=%d", n), func(b *testing.B) {
			ctx := context.Background()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				known := make(map[bookmarkmedia.Key]bool, n)
				_ = widePagesOpenImageRef(ctx, st, items, known)
			}
		})
	}
}
