package suwayomi

import "testing"

func TestServerTooOld(t *testing.T) {
	cases := []struct {
		v          string
		old, known bool
	}{
		{"v2.4.2366", false, true},
		{"v2.4.2435", false, true},
		{"v2.4.2365", true, true},
		{"v2.3.9999", true, true},
		{"v1.1.1", true, true},
		{"v3.0.0", false, true},
		{"2.4.2400", false, true},
		{"v2.10.0", false, true}, // Compare version components numerically, not lexically.
		{"v2.4.2366-r5", false, true},
		{"", false, false},
		{"preview", false, false},
	}
	for _, c := range cases {
		if old, known := ServerTooOld(c.v); old != c.old || known != c.known {
			t.Errorf("%q: too old=%v, recognized=%v; want %v %v", c.v, old, known, c.old, c.known)
		}
	}
}
