package app

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// jpegWithOrientation produces a w×h JPEG with no EXIF segment when orientation is zero.
func jpegWithOrientation(t *testing.T, w, h int, orientation uint16) []byte {
	t.Helper()
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	if orientation == 0 {
		return plain.Bytes()
	}
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1}
	tiff = binary.BigEndian.AppendUint16(tiff, 0x0112)
	tiff = append(tiff, 0, 3, 0, 0, 0, 1)
	tiff = binary.BigEndian.AppendUint16(tiff, orientation)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	out := []byte{0xff, 0xd8, 0xff, 0xe1}
	out = binary.BigEndian.AppendUint16(out, uint16(len(seg)+2))
	out = append(out, seg...)
	return append(out, plain.Bytes()[2:]...)
}

func TestExifOrientation(t *testing.T) {
	for _, c := range []struct {
		tag  uint16
		want int
	}{{0, 1}, {1, 1}, {6, 6}, {8, 8}, {9, 1}} {
		if got := exifOrientation(jpegWithOrientation(t, 8, 8, c.tag)); got != c.want {
			t.Errorf("tag %d was read as %d, want %d", c.tag, got, c.want)
		}
	}
	if exifOrientation([]byte("不是图")) != 1 {
		t.Error("Malformed data was not treated as unrotated")
	}
}

func TestOrientNRGBA(t *testing.T) {
	const w, h = 3, 2
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			src.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), 0, 255})
		}
	}
	// Original pixel coordinates for the displayed top-left and top-right corners.
	corners := map[int][2]image.Point{
		1: {{0, 0}, {w - 1, 0}},
		2: {{w - 1, 0}, {0, 0}},
		3: {{w - 1, h - 1}, {0, h - 1}},
		4: {{0, h - 1}, {w - 1, h - 1}},
		5: {{0, 0}, {0, h - 1}},
		6: {{0, h - 1}, {0, 0}},
		7: {{w - 1, h - 1}, {w - 1, 0}},
		8: {{w - 1, 0}, {w - 1, h - 1}},
	}
	for o, want := range corners {
		out := orientNRGBA(src, o)
		dw, dh := out.Rect.Dx(), out.Rect.Dy()
		if (o >= 5) != (dw == h && dh == w) {
			t.Errorf("orientation %d produced a %d×%d image", o, dw, dh)
			continue
		}
		for i, at := range []image.Point{{0, 0}, {dw - 1, 0}} {
			c := out.NRGBAAt(at.X, at.Y)
			if got := (image.Point{int(c.R), int(c.G)}); got != want[i] {
				t.Errorf("orientation %d: pixel %v came from source pixel %v, want %v", o, at, got, want[i])
			}
		}
	}
}

// With a filter enabled, standard-library decoding must orient the image as MyGO does without a filter. Compute the aspect ratio after orientation.
func TestProcessPageHonorsExifOrientation(t *testing.T) {
	for o := uint16(1); o <= 8; o++ {
		data := jpegWithOrientation(t, 40, 20, o)
		plain, err := processPage(data, pageLook{bright: 100})
		if err != nil {
			t.Fatal(err)
		}
		shown, err := processPage(data, pageLook{bright: 90})
		if err != nil {
			t.Fatal(err)
		}
		if shown.w != plain.w || shown.h != plain.h || shown.orig != plain.orig {
			t.Errorf("orientation %d: filter path %d×%d, %v; MyGo path %d×%d, %v", o, shown.w, shown.h, shown.orig, plain.w, plain.h, plain.orig)
		}
	}
}
