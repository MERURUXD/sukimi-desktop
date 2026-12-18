package app

import (
	"cmp"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
)

// Capture Home widgets at real window widths for design comparison. Requires SUKIMI_HOME_SHOTS.
// Use demo data if available (SUKIMI_DEMO_DATA can point outside the checkout, which has no demo-data); otherwise use the fake server's default three titles.
func TestHomeShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_HOME_SHOTS")
	if dir == "" {
		t.Skip("Only runs when exporting home page screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	h := homeHarness(t)
	demo := cmp.Or(os.Getenv("SUKIMI_DEMO_DATA"), demoDataDir)
	if _, err := os.Stat(demo); err == nil {
		if err := useDemoData(h.fake, demo); err != nil {
			t.Fatal(err)
		}
	}
	h.connect()
	h.until("Home", h.homeLoaded)
	save := func(name string) {
		t.Helper()
		h.until("cover", h.tilesCovered)
		for range 3 {
			h.tt.Advance(time.Second)
			h.tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	for _, w := range []int{860, 1100, 1440, 1920} {
		h.tt.Resize(float32(w), float32(1800))
		for _, dark := range []bool{false, true} {
			h.tt.SetDark(dark)
			name := "light"
			if dark {
				name = "dark"
			}
			save(name + "-" + strconv.Itoa(w))
		}
	}
	h.tt.SetDark(false)
	h.tt.Resize(float32(1100), float32(1800))
	h.a.homePage.toggleHomeEdit()
	save("edit-1100")

	h.tt.Resize(float32(1100), float32(900))
	h.a.homePage.openSheet("continue")
	save("sheet-1100")
	h.tt.SetDark(true)
	h.a.toggleHomeSpan("continue")
	save("sheet-half-dark-1100")
	h.tt.SetDark(false)
	h.tt.Resize(float32(860), float32(480))
	save("sheet-860x480")
	h.tt.Resize(float32(1100), float32(900))
	h.a.toggleHomeSpan("continue")
	h.a.setHomeLayout(home.SetStyle(h.a.cfg.Home, homeDefaults(), "continue", "ticket"))
	save("sheet-ticket-1100")
	h.tt.SetDark(true)
	h.a.toggleHomeSpan("continue")
	save("sheet-ticket-half-dark-1100")
}
