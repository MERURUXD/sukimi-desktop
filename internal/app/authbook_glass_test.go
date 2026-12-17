package app

import (
	"testing"
)

func TestBookSDFSigns(t *testing.T) {
	img, near := bakeBookSDF(64)
	// 画板左上角在三页之外，第一页中部在第一页之内
	if v := img.Pix[0]; v < 200 {
		t.Fatalf("corner R = %d, want outside", v)
	}
	x, y := 140*64/400, 180*64/400
	if v := img.Pix[(y*64+x)*4]; v >= 128 {
		t.Fatalf("front page middle R = %d, want inside", v)
	}
	if v := near.Pix[0]; v != 255 {
		t.Fatalf("near field corner R = %d, want clamped outside", v)
	}
}
