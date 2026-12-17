//go:build windows

package upscale

import (
	"math"
	"testing"
)

func TestFloat16RoundTrip(t *testing.T) {
	// 覆盖 0..1 区间 256 个像素值以及特殊/边界值（含 mantissa 进位边界）
	for v := 0; v <= 255; v++ {
		f := float32(v) / 255.0
		got := float16ToFloat32(float32ToFloat16(f))
		if diff := math.Abs(float64(got - f)); diff > 1e-3 {
			t.Fatalf("pixel %d/255: float16 round-trip error too large, got=%v want=%v", v, got, f)
		}
	}

	cases := []struct {
		in   float32
		want uint16
	}{
		{0, 0x0000},
		{1.0, 0x3c00},
		{-1.0, 0xbc00},
		{0.5, 0x3800},
		// 奇数指数且 mantissa 满溢进位：0.99999994 -> 1.0 (0x3c00)
		{math.Float32frombits(0x3f7fffff), 0x3c00},
		// 次正规最小值往返
		{float32(math.Ldexp(1, -24)), 0x0001},
		{float32(math.Inf(1)), 0x7c00},
		{float32(math.Inf(-1)), 0xfc00},
	}
	for _, tc := range cases {
		h := float32ToFloat16(tc.in)
		if h != tc.want {
			t.Fatalf("float32ToFloat16(%v) = 0x%04x, want 0x%04x", tc.in, h, tc.want)
		}
	}
	if !math.IsNaN(float64(float16ToFloat32(float32ToFloat16(float32(math.NaN()))))) {
		t.Fatal("NaN should remain NaN after a round trip")
	}
	if got := float16ToFloat32(0x0001); math.Abs(float64(got)-math.Ldexp(1, -24)) > 1e-10 {
		t.Fatalf("Incorrect decoding of the smallest subnormal value: got=%g", got)
	}
}
