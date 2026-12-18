package app

import (
	"github.com/egoist/mygo/ui"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func ticketHarness(t *testing.T, cardW float32, span home.Span) *harness {
	t.Helper()
	h := homeHarness(t)
	h.onlyShelves()
	h.a.cfg.Home.Style = map[string]string{"continue": "ticket"}
	h.a.cfg.Home.Size = map[string]home.Span{"continue": span}
	full := cardW
	if span == home.Half {
		full = 2*cardW + home.CardGap
	}
	h.tt.Resize(float32(int(full+pageLeft+shelfRight)), float32(1200))
	return h
}

func TestTicketTierFollowsCardWidth(t *testing.T) {
	for _, c := range []struct {
		w    float32
		want contTier
	}{{380, contCompact}, {639, contCompact}, {640, contTwo}, {1119, contTwo}, {1120, contThree}, {1636, contThree}} {
		if got := ticketTierFor(c.w); got != c.want {
			t.Errorf("Card width %v was laid out as %v, want %v", c.w, got, c.want)
		}
	}
}

func TestTicketBarsMatchPages(t *testing.T) {
	count := func(bars []ticketBar) (read, here, ahead int) {
		for _, b := range bars {
			switch b.state {
			case barRead:
				read++
			case barHere:
				here++
			default:
				ahead++
			}
		}
		return
	}
	bars := ticketBars(7, 40, 12, 1000)
	if read, here, ahead := count(bars); len(bars) != 40 || read != 11 || here != 1 || ahead != 28 || bars[11].state != barHere {
		t.Errorf("40 pages, on page 12: %d bars total, %d read, %d current, %d unread", len(bars), read, here, ahead)
	}
	if again := ticketBars(7, 40, 12, 1000); !equalBars(bars, again) {
		t.Error("the same title produced different barcodes on two layouts")
	}
	if read, here, _ := count(ticketBars(7, 24, 0, 1000)); read != 0 || here != 1 {
		t.Errorf("unstarted title: %d read bars, %d current bars", read, here)
	}
	if bars := ticketBars(7, 0, 5, 1000); bars != nil {
		t.Errorf("unknown page count should have no barcode; got %d bars", len(bars))
	}
	long := ticketBars(7, 400, 400, 300)
	if last := long[len(long)-1]; last.state != barHere || last.x+last.w > 300.01 {
		t.Errorf("when not all pages fit, the last read bar is at %v + %v, beyond 300", last.x, last.w)
	}
}

func equalBars(a, b []ticketBar) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTicketSerial(t *testing.T) {
	for n, want := range map[float64]string{34: "034", 5: "005", 1234: "1234", 12.5: "012.5", 0: "EX", -1: "EX",
		9.3e18: "9300000000000000000", 1e19 + 0.5: "10000000000000000000", math.Inf(1): "EX", math.NaN(): "EX"} {
		if got := ticketSerial(n); got != want {
			t.Errorf("chapter number %v formatted as %q; want %q", n, got, want)
		}
	}
}

func TestTicketPageUnknownHasNoBarcode(t *testing.T) {
	h := ticketHarness(t, 816, home.Full)
	h.fake.Chapters = 2
	h.fake.SetChapter(apitest.ChapterID(1, 2), apitest.Chapter{Order: 2, Name: "第 2 话", LastPage: 6,
		LastReadAt: time.Now().Add(-time.Hour).Unix()})
	h.connect()
	h.until("Home", h.homeLoaded)
	h.tt.Frame()
	if !h.tt.HasText("7 / ?") || !h.tt.HasText("No.002") {
		t.Errorf("unknown page count should display \"7 / ?\" with ticket No.002: %q", h.tt.Texts())
	}
	if _, ok := h.tt.Find(zh.HomeReadPageOf(7, 0)); ok {
		t.Error("a barcode was drawn without a known page count")
	}
	h.fake.SetChapter(apitest.ChapterID(1, 2), apitest.Chapter{Order: 2, Name: "第 2 话", PageCount: 40, LastPage: 11,
		LastReadAt: time.Now().Unix()})
	h.a.homePage.stale = true
	h.a.section = sectionLib
	h.tt.Frame()
	h.a.section = sectionHome
	h.until("barcode", func() bool { _, ok := h.tt.Find(zh.HomeReadPageOf(12, 40)); return ok })
}

// All three ticket sizes support resuming, opening Details, and switching the active read.
func TestTicketActionsInEveryTier(t *testing.T) {
	heavyTest(t)
	for _, tc := range []struct {
		name string
		w    float32
		span home.Span
	}{{"三栏", 1156, home.Full}, {"两栏", 816, home.Full}, {"紧凑", 398, home.Half}} {
		t.Run(tc.name, func(t *testing.T) {
			h := ticketHarness(t, tc.w, tc.span)
			h.fake.Mangas = 5
			h.connect()
			h.until("Home", h.homeLoaded)
			h.tt.Frame()
			if !h.tt.HasText("No.002") {
				t.Errorf("ticket number is missing: %q", h.tt.Texts())
			}
			second := h.a.homeManga(h.a.homePage.reads[1])
			h.click(zh.HomeSwitchManga(second.title))
			h.until("switch to manga 2", func() bool { return h.a.homePage.cur == 1 })
			h.click(zh.HomeMangaDetails(second.title))
			h.until("manga details", func() bool { return h.a.detail != nil && h.a.detail.m == second })
			act(func() {
				act(h.a.closeDetail)()
				h.a.section = sectionHome
			})()
			h.tt.Frame()
			h.click(zh.HomeContinueAction("", second.title, "第 1 话"))
			h.until("reader", func() bool { return h.a.reader != nil })
		})
	}
}

func TestTicketStampFliesToDetail(t *testing.T) {
	h := ticketHarness(t, 816, home.Full)
	h.connect()
	h.until("Home", h.homeLoaded)
	h.tt.Frame()
	card, _ := h.tt.Find(zh.HomeModuleContinue())
	h.tt.ClickAt(ui.Point{X: card.X + card.W - ticketStampRight + ticketStampW/2, Y: card.Y + ticketStampTop + ticketStampH/2})
	h.until("manga details", func() bool { return h.a.detail != nil && h.a.detail.m.id == 1 })
	if d := h.a.detail; d.slot != "continue:1" {
		t.Errorf("opening details from the stamp recorded the wrong slot: %q", d.slot)
	}
}

// Set SUKIMI_HOME_SHOTS and run go test ./internal/app -run TicketShots to export ticket cards only, at every size, with fake server data.
func TestTicketShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_HOME_SHOTS")
	if dir == "" {
		t.Skip("Only runs when exporting home page screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		for _, tc := range []struct {
			w    float32
			span home.Span
		}{{1156, home.Full}, {816, home.Full}, {700, home.Full}, {398, home.Half}, {380, home.Half}} {
			h := ticketHarness(t, tc.w, tc.span)
			h.fake.Mangas, h.fake.Chapters = 5, 3
			h.fake.SetChapter(apitest.ChapterID(1, 2), apitest.Chapter{Order: 2, Name: "潮汐的背面", PageCount: 40, LastPage: 11,
				LastReadAt: time.Now().Add(-2 * time.Hour).Unix()})
			h.fake.SetChapter(apitest.ChapterID(3, 2), apitest.Chapter{Order: 2, Name: "雨天投递", LastPage: 19,
				LastReadAt: time.Now().Add(-26 * time.Hour).Unix()})
			h.tt.SetDark(dark)
			h.connect()
			h.until("Home and covers", func() bool {
				r, ok := h.a.homePage.current()
				return h.homeLoaded() && ok && h.a.homeManga(r).image != nil
			})
			name := mode + "-" + strconv.Itoa(int(tc.w))
			saveCard(t, h, filepath.Join(dir, "ticket-"+name+".png"))
			if tc.w == 816 || tc.w == 1156 {
				for i, x := range h.a.homePage.reads {
					if x.Manga == 3 || x.Target.Next {
						h.a.homePage.cur = i
						saveCard(t, h, filepath.Join(dir, "ticket-"+name+"-"+strconv.Itoa(x.Manga)+".png"))
					}
				}
			}
		}
	}
}

func saveCard(t *testing.T, h *harness, path string) {
	t.Helper()
	h.tt.MoveTo(ui.Point{X: 1, Y: 1199})
	for range 3 {
		h.tt.Advance(time.Second)
		h.tt.Frame()
	}
	card, _ := h.tt.Find(zh.HomeModuleContinue())
	crop := image.Rect(int(card.X-20), int(card.Y-20), int(card.X+card.W+20), int(card.Y+card.H+20))
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, h.tt.Image().SubImage(crop)); err != nil {
		t.Fatal(err)
	}
}
