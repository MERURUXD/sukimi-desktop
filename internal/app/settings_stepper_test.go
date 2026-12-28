package app

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// stepperHarness opens Shiki's server settings and records every value written to the concurrent download count.
// Writes wait while hold is set and fail without reaching the server while fail is set.
func stepperHarness(t *testing.T) (h *harness, hold, fail *atomic.Bool, writes func() []int) {
	t.Helper()
	srv := shikitest.Start(t)
	h = newHarness(t, "NONE", nil, "")
	hold, fail = &atomic.Bool{}, &atomic.Bool{}
	var mu sync.Mutex
	var sent []int
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.Path == "/api/v1/server/settings" {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var p api.ServerSettingsPatch
			_ = json.Unmarshal(body, &p)
			if p.DownloadsAtOnce != nil {
				mu.Lock()
				sent = append(sent, *p.DownloadsAtOnce)
				mu.Unlock()
			}
			for hold.Load() && r.Context().Err() == nil {
				time.Sleep(time.Millisecond)
			}
			if fail.Load() {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "虚构的写入失败"})
				return
			}
		}
		srv.Shiki.Handler().ServeHTTP(w, r)
	})))
	t.Cleanup(func() {
		hold.Store(false)
		srv.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, tabServer)
	h.until("server settings", func() bool {
		f := h.a.serverConf
		return f != nil && f.loaded && !f.loading && hasLabel(h, zh.SettingsStepUp(zh.SettingsServerDownloadsAtOnce()))
	})
	return h, hold, fail, func() []int {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sent)
	}
}

func TestSettingStepperAddsUpClicksIntoOneWrite(t *testing.T) {
	h, hold, _, writes := stepperHarness(t)
	name := zh.SettingsServerDownloadsAtOnce()
	more, less := zh.SettingsStepUp(name), zh.SettingsStepDown(name)
	scrollInto(h, more)
	hold.Store(true)
	for range 3 {
		h.click(more)
	}
	if !hasLabel(h, zh.SettingsPickerAria(name, "6")) || len(writes()) != 0 {
		t.Fatalf("Clicks should show at once and wait to be written: %v, %q", writes(), h.tt.Texts())
	}
	h.until("one write", func() bool { return h.a.serverConf.saving && len(writes()) == 1 })

	// The control keeps working during its own write, and the write that returns does not undo newer clicks.
	h.click(less)
	hold.Store(false)
	h.until("latest number written", func() bool { return !h.a.serverConf.saving && h.a.serverConf.settings.DownloadsAtOnce == 5 })
	h.until("draft settled", func() bool { return !h.a.settingSteps["server-downloads-at-once"].dirty })
	if got := writes(); !slices.Equal(got, []int{6, 5}) {
		t.Fatalf("Writes: %v, want [6 5]", got)
	}
	if !hasLabel(h, zh.SettingsPickerAria(name, "5")) {
		t.Fatalf("Saved number is not shown; visible text: %q", h.tt.Texts())
	}

	// Stepping there and back leaves nothing to write.
	h.click(more)
	h.click(less)
	h.until("draft dropped", func() bool { return !h.a.settingSteps["server-downloads-at-once"].dirty })
	if got := writes(); len(got) != 2 {
		t.Fatalf("An unchanged number was written: %v", got)
	}

	for range 12 {
		if r, ok := h.tt.AccessByRole(ui.RoleButton, more); ok && !r.Disabled {
			h.click(more)
		}
	}
	h.until("maximum written", func() bool { return h.a.serverConf.settings.DownloadsAtOnce == 10 && !h.a.serverConf.saving })
	if r, ok := h.tt.AccessByRole(ui.RoleButton, more); !ok || !r.Disabled {
		t.Fatal("The increase button should stop at the maximum")
	}
}

func TestSettingStepperFailureShowsServerValue(t *testing.T) {
	h, _, fail, writes := stepperHarness(t)
	name := zh.SettingsServerDownloadsAtOnce()
	scrollInto(h, zh.SettingsStepUp(name))
	fail.Store(true)
	h.click(zh.SettingsStepUp(name))
	f := h.a.serverConf
	h.until("write failed and reread", func() bool { return f.saveErr != nil && !f.saving && !f.loading })
	h.tt.Frame()
	if !hasLabel(h, zh.SettingsPickerAria(name, "3")) || !h.tt.HasText(f.saveErr(zh)) {
		t.Fatalf("After a failure the server value and the reason should show; visible text: %q", h.tt.Texts())
	}
	h.tt.Advance(5 * stepSaveDelay)
	h.settle()
	if got := writes(); !slices.Equal(got, []int{4}) {
		t.Fatalf("A failed write was repeated: %v", got)
	}
}

// Leaving the page keeps the pending number; ending the session drops it, so it cannot reach the next server.
func TestSettingStepperPendingWriteFollowsSession(t *testing.T) {
	h, _, _, writes := stepperHarness(t)
	more := zh.SettingsStepUp(zh.SettingsServerDownloadsAtOnce())
	scrollInto(h, more)
	h.click(more)
	openSettingsTab(h, tabGeneral)
	h.until("written after leaving the page", func() bool { return h.a.serverConf.settings.DownloadsAtOnce == 4 })

	openSettingsTab(h, tabServer)
	h.until("server settings", func() bool { return !h.a.serverConf.loading && hasLabel(h, more) })
	scrollInto(h, more)
	h.click(more)
	act(h.a.resetSession)()
	h.tt.Advance(5 * stepSaveDelay)
	h.settle()
	if got := writes(); !slices.Equal(got, []int{4}) || h.a.settingSteps != nil {
		t.Fatalf("A pending number outlived its session: %v", got)
	}
}

// Controls shorter than the row's minimum height must share its center with the label.
func TestSettingRowCentersShortControls(t *testing.T) {
	tt := newTester(func() {
		ui.Column().Style(s.Width(600)).Children(func() {
			settingRow("虚构开关", "", func() { ui.Box().Label("矮控件").Role(ui.RoleImage).Style(s.Width(44), s.Height(16)) })
		})
	})
	tt.Frame()
	name, ok1 := tt.Find("虚构开关")
	ctrl, ok2 := tt.Find("矮控件")
	if !ok1 || !ok2 {
		t.Fatal("Row is incomplete")
	}
	const center = settingsRowMinH / 2
	for what, r := range map[string]ui.Rect{"label": name, "control": ctrl} {
		if mid := r.Y + r.H/2; mid < center-1 || mid > center+1 {
			t.Errorf("%s center y=%v, want %v", what, mid, center)
		}
	}
}

func saveStepperShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_STEPPER_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create shot dir %s: %v", dir, err)
	}
	prefix := os.Getenv("SUKIMI_STEPPER_SHOT_PREFIX")
	f, err := os.Create(filepath.Join(dir, prefix+name+".png"))
	if err != nil {
		t.Fatalf("create shot %s: %v", prefix+name, err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode shot %s: %v", prefix+name, err)
	}
}

func rgbaAt(img *image.RGBA, x, y int) s.Color {
	b := img.Bounds()
	x = min(max(x, b.Min.X), b.Max.X-1)
	y = min(max(y, b.Min.Y), b.Max.Y-1)
	c := img.RGBAAt(x, y)
	return s.Color{R: c.R, G: c.G, B: c.B, A: c.A}
}

func stepperMaxContrast(img *image.RGBA, r ui.Rect, bg s.Color) float64 {
	best := 1.0
	x0, y0 := int(math.Floor(float64(r.X))), int(math.Floor(float64(r.Y)))
	x1, y1 := int(math.Ceil(float64(r.X+r.W))), int(math.Ceil(float64(r.Y+r.H)))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if cr := contrastRatio(rgbaAt(img, x, y), bg); cr > best {
				best = cr
			}
		}
	}
	return best
}

func TestStepperHighContrastBorder(t *testing.T) {
	for _, tc := range []struct {
		name string
		th   *ui.Theme
		hc   bool
	}{
		{"light", lightTheme, false},
		{"light-hc", lightTheme, true},
		{"dark", darkTheme, false},
		{"dark-hc", darkTheme, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var roll digitRoll
			val := 8
			groupLabel := "并发下载数量，当前值 8"
			tt := ui.NewTesterWith(func() {
				c := ui.Current()
				c.SetTheme(tc.th)
				tk := kitTokens()
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Background(tk.Canvas)).Children(func() {
					settingsSection("虚构设置组", "高对比度边界检查", func() {
						settingRow("并发下载数量", "同时进行的下载任务上限", func() {
							stepper(stepperOpts{
								key:   "hc-step",
								label: func() string { return groupLabel },
								dec:   func() string { return "减少并发下载数量" },
								inc:   func() string { return "增加并发下载数量" },
								value: func() int { return val },
								min:   1,
								max:   20,
								roll:  &roll,
								step:  func(int) {},
							})
						})
						settingRow("对照次要按钮", "与同类次要按钮边界一致", func() {
							kitButton("对照按钮", kitButtonOpts{Variant: btnSecondary, Size: sizeSM})
						})
					})
				})
			}, 560, 260, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1, HighContrast: tc.hc},
			})
			tt.SetLocale("zh-Hans")
			tt.Frame()
			if tc.hc {
				saveStepperShot(t, tt, "stepper-"+tc.name)
			}

			rect, ok := tt.Find(groupLabel)
			if !ok {
				t.Fatalf("stepper group %q not found", groupLabel)
			}
			img := tt.Image()
			cx := int(math.Round(float64(rect.X + rect.W/2)))
			topEdge := rgbaAt(img, cx, int(math.Round(float64(rect.Y))))
			inner := rgbaAt(img, cx, int(math.Round(float64(rect.Y+4))))
			topContrast := contrastRatio(topEdge, inner)

			if tc.hc {
				if topContrast < 1.5 {
					t.Errorf("%s: stepper top edge contrast vs fill = %.2f (top=%v, inner=%v), want >= 1.5 for 1px tk.Border", tc.name, topContrast, topEdge, inner)
				}
			} else {
				if topEdge != inner {
					t.Errorf("%s: normal mode stepper should have no border, got top=%v vs inner=%v", tc.name, topEdge, inner)
				}
			}
		})
	}
}

func TestSettingStepperDisabledDimsRowWithoutDoubleFade(t *testing.T) {
	a := &app{}
	var standaloneRoll digitRoll
	enabledVal, disabledVal := 8, 8
	swOn := true
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		c.SetTheme(lightTheme)
		tk := kitTokens()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(12), s.Background(tk.Canvas)).Children(func() {
			settingsSection("虚构服务设置", "禁用态行置灰与防双重淡出对比", func() {
				a.settingStepper("enabled-step", "启用步进器标题", "启用步进器说明文字", settingStepOpts{
					min:   1,
					max:   20,
					value: func() int { return enabledVal },
					off:   func() bool { return false },
					save:  func(int, func(bool)) bool { return true },
				})
				a.settingStepper("disabled-step", "禁用步进器标题", "禁用步进器说明文字", settingStepOpts{
					min:   1,
					max:   20,
					value: func() int { return disabledVal },
					off:   func() bool { return true },
					save:  func(int, func(bool)) bool { return true },
				})
				settingSwitchKey("disabled-sw", "禁用开关标题", "禁用开关说明文字", func() bool { return swOn }, func() bool { return true }, func(bool) {})
			})
			ui.Row().Style(s.Padding(12, 16), s.Radius(12), s.Background(tk.Surface), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text("独立禁用步进器对照").Style(s.FontSize(fontBody), s.FontWeight(500))
				stepper(stepperOpts{
					key:   "standalone-disabled",
					label: func() string { return "独立禁用步进器，当前值 8" },
					dec:   func() string { return "减少独立禁用步进器" },
					inc:   func() string { return "增加独立禁用步进器" },
					value: func() int { return 8 },
					min:   1,
					max:   20,
					off:   func() bool { return true },
					roll:  &standaloneRoll,
					step:  func(int) {},
				})
			})
		})
	}, 600, 380, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
	})
	tt.SetLocale("zh-Hans")
	tt.Frame()
	saveStepperShot(t, tt, "stepper-disabled-row")

	img := tt.Image()
	bg := kitTokensFor(lightTheme, false).Surface

	enTitleRect, ok1 := tt.Find("启用步进器标题")
	disTitleRect, ok2 := tt.Find("禁用步进器标题")
	swTitleRect, ok3 := tt.Find("禁用开关标题")
	enHintRect, ok4 := tt.Find("启用步进器说明文字")
	disHintRect, ok5 := tt.Find("禁用步进器说明文字")
	swHintRect, ok6 := tt.Find("禁用开关说明文字")
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
		t.Fatalf("missing row labels/hints: %v %v %v %v %v %v", ok1, ok2, ok3, ok4, ok5, ok6)
	}

	enTitleC := stepperMaxContrast(img, enTitleRect, bg)
	disTitleC := stepperMaxContrast(img, disTitleRect, bg)
	swTitleC := stepperMaxContrast(img, swTitleRect, bg)
	if disTitleC >= enTitleC-2.0 {
		t.Errorf("disabled settingStepper title contrast = %.2f (enabled=%.2f), expected dimmed by settingsOffAlpha", disTitleC, enTitleC)
	}
	if math.Abs(disTitleC-swTitleC) > 0.35 {
		t.Errorf("disabled settingStepper title contrast = %.2f, want match disabled settingSwitchKey %.2f", disTitleC, swTitleC)
	}

	enHintC := stepperMaxContrast(img, enHintRect, bg)
	disHintC := stepperMaxContrast(img, disHintRect, bg)
	swHintC := stepperMaxContrast(img, swHintRect, bg)
	if disHintC >= enHintC-0.8 {
		t.Errorf("disabled settingStepper hint contrast = %.2f (enabled=%.2f), expected dimmed by settingsOffAlpha", disHintC, enHintC)
	}
	if math.Abs(disHintC-swHintC) > 0.35 {
		t.Errorf("disabled settingStepper hint contrast = %.2f, want match disabled settingSwitchKey %.2f", disHintC, swHintC)
	}

	// Verify the stepper capsule itself is not double-faded (its disabled value contrast must match a standalone disabled stepper).
	disGroupRect, okA := tt.Find(zh.SettingsPickerAria("禁用步进器标题", "8"))
	standaloneGroupRect, okB := tt.Find("独立禁用步进器，当前值 8")
	if !okA || !okB {
		t.Fatalf("missing stepper group rects: %v %v", okA, okB)
	}
	fill := fillColor(lightTheme)
	disValBox := ui.Rect{X: disGroupRect.X + 30, Y: disGroupRect.Y + 4, W: disGroupRect.W - 60, H: disGroupRect.H - 8}
	standaloneValBox := ui.Rect{X: standaloneGroupRect.X + 30, Y: standaloneGroupRect.Y + 4, W: standaloneGroupRect.W - 60, H: standaloneGroupRect.H - 8}
	disValC := stepperMaxContrast(img, disValBox, fill)
	standaloneValC := stepperMaxContrast(img, standaloneValBox, fill)
	if math.Abs(disValC-standaloneValC) > 0.35 {
		t.Errorf("disabled settingStepper value contrast = %.2f vs standalone disabled stepper %.2f (possible double fade)", disValC, standaloneValC)
	}
}

func TestStepperLargeTextScaleNoOverflow(t *testing.T) {
	for _, tc := range []struct {
		name    string
		scale   float32
		val     int
		max     int
		wantPad bool
	}{
		{"scale-1.0-single", 1.0, 3, 20, false},
		{"scale-1.5-two-digit", 1.5, 20, 20, true},
		{"scale-2.0-two-digit", 2.0, 20, 20, true},
		{"scale-2.0-three-digit", 2.0, 100, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var roll, wideRoll digitRoll
			valStr := strconv.Itoa(tc.val)
			decLabel, incLabel := "减少预加载页数", "增加预加载页数"
			groupLabel := "预加载页数，当前值 " + valStr
			prefs := ui.Preferences{ReduceMotion: true, TextScale: tc.scale}
			tt := ui.NewTesterWith(func() {
				c := ui.Current()
				c.SetTheme(lightTheme.WithPreferences(prefs))
				tk := kitTokens()
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Background(tk.Canvas)).Children(func() {
					settingsSection("阅读设置", "大字缩放与多位数弹性数值槽位检查", func() {
						settingRow("预加载页数", "提前加载后续页数上限", func() {
							stepper(stepperOpts{
								key:   "scale-step",
								label: func() string { return groupLabel },
								dec:   func() string { return decLabel },
								inc:   func() string { return incLabel },
								value: func() int { return tc.val },
								min:   1,
								max:   tc.max,
								roll:  &roll,
								step:  func(int) {},
							})
						})
						if tc.name == "scale-2.0-two-digit" {
							settingRow("缓存上限页数", "三位数数值下弹性扩展无溢出对照", func() {
								stepper(stepperOpts{
									key:   "wide-step",
									label: func() string { return "缓存上限页数，当前值 100" },
									dec:   func() string { return "减少缓存上限页数" },
									inc:   func() string { return "增加缓存上限页数" },
									value: func() int { return 100 },
									min:   1,
									max:   200,
									roll:  &wideRoll,
									step:  func(int) {},
								})
							})
						}
					})
				})
			}, 640, 260, ui.TesterOptions{
				Preferences: prefs,
			})
			tt.SetLocale("zh-Hans")
			tt.Frame()
			if tc.name == "scale-2.0-two-digit" {
				saveStepperShot(t, tt, "stepper-textscale-2x")
			}

			valRect, okV := tt.Find(valStr)
			decRect, okD := tt.Find(decLabel)
			incRect, okI := tt.Find(incLabel)
			titleRect, okT := tt.Find("预加载页数")
			if !okV || !okD || !okI || !okT {
				t.Fatalf("missing stepper elements: val=%v dec=%v inc=%v title=%v", okV, okD, okI, okT)
			}

			// Verify stepper value stays visually consistent with row title (no unilateral 2x FontSize scaling).
			if math.Abs(float64(valRect.H-titleRect.H)) > 4.0 {
				t.Errorf("TextScale=%.1f val=%q: value height=%.2f diverges from row title height=%.2f", tc.scale, valStr, valRect.H, titleRect.H)
			}

			shapedW := shapeText(valStr, s.Of(s.FontSize(fontBody), s.FontWeight(700), s.FontFeatures("tnum")), 0).Width
			if valRect.W+0.01 < shapedW {
				t.Errorf("TextScale=%.1f val=%q: value box width=%.2f DIP < shaped text width=%.2f DIP (overflow=%.2f DIP)",
					tc.scale, valStr, valRect.W, shapedW, shapedW-valRect.W)
			}
			if tc.wantPad && valRect.W+0.5 < shapedW+8 {
				t.Errorf("TextScale=%.1f val=%q: value box width=%.2f DIP < shaped width + 8 DIP horizontal padding (%.2f DIP)",
					tc.scale, valStr, valRect.W, shapedW+8)
			}
			if decRect.X+decRect.W > valRect.X+0.5 {
				t.Errorf("TextScale=%.1f: dec button right=%.2f overlaps value left=%.2f", tc.scale, decRect.X+decRect.W, valRect.X)
			}
			if valRect.X+valRect.W > incRect.X+0.5 {
				t.Errorf("TextScale=%.1f: value right=%.2f overlaps inc button left=%.2f", tc.scale, valRect.X+valRect.W, incRect.X)
			}
			if tc.scale == 1.0 && tc.val < 10 && math.Abs(float64(valRect.W-24)) > 0.5 {
				t.Errorf("TextScale=1.0 single digit: value box width=%.2f, want compact 24 DIP", valRect.W)
			}
		})
	}
}
