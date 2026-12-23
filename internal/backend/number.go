package backend

import (
	"math"
	"strconv"
)

// DecimalNumber undoes a single-precision round trip of a chapter number.
// Mihon backups and Suwayomi hold chapter numbers as float32, so servers can
// report 63.2 as 63.20000076293945, and may have stored that already. A value
// that is not exactly a float32 never went through one and is returned as is.
func DecimalNumber(v float64) float64 {
	if v == math.Trunc(v) || float64(float32(v)) != v {
		return v
	}
	d, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', -1, 32), 64)
	if err != nil {
		return v
	}
	return d
}
