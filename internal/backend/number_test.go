package backend

import (
	"math"
	"testing"
)

func TestDecimalNumber(t *testing.T) {
	for v, want := range map[float64]float64{
		float64(float32(63.1)):  63.1,
		float64(float32(63.2)):  63.2,
		float64(float32(63.3)):  63.3,
		float64(float32(10.05)): 10.05,
		0:                       0, -1: -1, 1.5: 1.5, 63.2: 63.2, 63.25: 63.25, 12.345678901: 12.345678901,
		16777217: 16777217, 20261218: 20261218, math.Inf(1): math.Inf(1), math.Inf(-1): math.Inf(-1),
	} {
		if got := DecimalNumber(v); got != want {
			t.Errorf("DecimalNumber(%v) = %v, want %v", v, got, want)
		}
	}
	if got := DecimalNumber(math.NaN()); !math.IsNaN(got) {
		t.Errorf("DecimalNumber(NaN) = %v", got)
	}
}
