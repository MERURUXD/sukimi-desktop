package app

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Timed phases from the web implementation in D:\sukimi\src\components\glass\morph\motion.ts, reduced to scalar drivers.
// Use them to compare peak timing and amplitudes against channels of the desktop continuous-physics engine.
const (
	webOpenSec          = 0.45
	webCloseSec         = 0.5
	webCornerDelaySec   = 0.07
	webBareFadeInSec    = 0.1
	webGlyphEnd         = 0.25
	webGlyphBlurMax     = 4.0
	webContentBlurBase  = 4.0
	webCloseBlurMax     = 8.0
	webCloseGlyphStart  = 0.2
	webOpenDipPeak      = 0.098
	webOpenDipSharp     = 3.3
	webBumpPeak         = 0.069
	webBumpSharp        = 2.1
	webBumpAmp          = 1.9
	webCloseDipPeak     = 0.072
	webCloseDipSharp    = 2.4
	webOvershootPeak    = 0.176
	webOvershootSharp   = 4.9
	webRingStart        = 0.4
	webRingEnd          = 0.5
	webBlendRampSec     = 0.05
	webContentOutSec    = 0.1
	webGlyphBackSec     = 0.47
	webAbsorbStart      = 0.6
	webAbsorbEnd        = 0.9
	webOpenStiffness    = 400.0
	webOpenDamping      = 0.754
	webCornerStiffness  = 324.0
	webCornerDamping    = 0.75
	webDropletStiffness = 165.0
	webDropletDamping   = 0.8
)

func webRefSpring(t, k, zeta float64) float64 {
	v, _ := stepSpring(0, 0, 1, t, k, zeta)
	return v
}

func webRiseFall(t, peak, sharp float64) float64 {
	if t <= 0 {
		return 0
	}
	r := t / peak
	return math.Pow(r, sharp) * math.Exp(sharp*(1-r))
}

func webEaseOutCubic(t float64) float64 {
	u := 1 - morphClamp01_64(t)
	return 1 - u*u*u
}

func webEaseInOutCubic(t float64) float64 {
	u := morphClamp01_64(t)
	if u < 0.5 {
		return 4 * u * u * u
	}
	k := -2*u + 2
	return 1 - k*k*k/2
}

// webCSSEase is cubic-bezier(0.25, 0.1, 0.25, 1).
func webCSSEase(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	const x1, y1, x2, y2 = 0.25, 0.1, 0.25, 1.0
	cx := 3 * x1
	bx := 3*(x2-x1) - cx
	ax := 1 - cx - bx
	cy := 3 * y1
	by := 3*(y2-y1) - cy
	ay := 1 - cy - by
	lo, hi, s := 0.0, 1.0, t
	for range 30 {
		x := ((ax*s+bx)*s+cx)*s - t
		if math.Abs(x) < 1e-9 {
			break
		}
		if x < 0 {
			lo = s
		} else {
			hi = s
		}
		s = 0.5 * (lo + hi)
	}
	return ((ay*s+by)*s + cy) * s
}

func webExternalTug(p float64) float64 {
	u := morphClamp01_64(p)
	if u <= 0 || u >= 1 {
		return 0
	}
	return math.Pow(u/0.35, 1.4) * math.Pow((1-u)/0.65, 2.6)
}

type webOpenSample struct {
	progress, corner, dipEnv, contentOp, contentBlur, glyphOp, glyphBlur, bare, extTug float64
}

func webOpenAt(t float64) webOpenSample {
	p := webRefSpring(t, webOpenStiffness, webOpenDamping)
	corner := 0.0
	if t > webCornerDelaySec {
		corner = webRefSpring(t-webCornerDelaySec, webCornerStiffness, webCornerDamping)
	}
	settled := morphClamp01_64(p)
	glyphT := morphClamp01_64(settled / webGlyphEnd)
	bump := webBumpAmp * webRiseFall(t, webBumpPeak, webBumpSharp)
	return webOpenSample{
		progress:    p,
		corner:      corner,
		dipEnv:      webRiseFall(t, webOpenDipPeak, webOpenDipSharp),
		contentOp:   settled,
		contentBlur: math.Hypot(webContentBlurBase*(1-settled), bump),
		glyphOp:     1 - glyphT,
		glyphBlur:   webGlyphBlurMax * glyphT,
		bare:        morphClamp01_64(t / webBareFadeInSec),
		extTug:      webExternalTug(settled),
	}
}

type webCloseSample struct {
	openP, dipEnv, overshootEnv, blendRamp, absorbed, contentOp, contentBlur, glyphOp, catchBell float64
}

func webCloseAt(t float64) webCloseSample {
	ring := 1 - math.Pow(morphClamp01_64((t-webRingStart)/(webRingEnd-webRingStart)), 2)
	drop := webRefSpring(t, webDropletStiffness, webDropletDamping)
	progress := 1 + (drop-1)*ring
	absStart := webAbsorbStart * webCloseSec
	absSpan := (webAbsorbEnd - webAbsorbStart) * webCloseSec
	out := webEaseOutCubic(t / webContentOutSec)
	catchT := morphClamp01_64(morphClamp01_64(progress) / 0.65)
	s := math.Sin(math.Pi * catchT)
	return webCloseSample{
		openP:        1 - progress,
		dipEnv:       webRiseFall(t, webCloseDipPeak, webCloseDipSharp) * ring,
		overshootEnv: webRiseFall(t, webOvershootPeak, webOvershootSharp) * ring,
		blendRamp:    morphClamp01_64(t / webBlendRampSec),
		absorbed:     webEaseInOutCubic((t - absStart) / absSpan),
		contentOp:    1 - out,
		contentBlur:  webCloseBlurMax * out,
		glyphOp:      webCloseGlyphStart + (1-webCloseGlyphStart)*webCSSEase(t/webGlyphBackSec),
		catchBell:    s * s,
	}
}

type morphCompareCase struct {
	name string
	cfg  morphConfig
}

func morphCompareCases() []morphCompareCase {
	return []morphCompareCase{
		{"筛选（重叠玻璃触发）", morphConfig{
			AnchorRect: ui.Rect{X: 200, Y: 8, W: 36, H: 36}, AnchorRadius: 18,
			CardRect: ui.Rect{X: 0, Y: 0, W: 236, H: 320}, CardRadius: 24, HasGlass: true,
		}},
		{"排序（宽胶囊）", morphConfig{
			AnchorRect: ui.Rect{X: 120, Y: 8, W: 116, H: 36}, AnchorRadius: 18,
			CardRect: ui.Rect{X: 0, Y: 0, W: 236, H: 260}, CardRadius: 24, HasGlass: true,
		}},
		{"阅读设置（外部裸触发）", morphConfig{
			AnchorRect: ui.Rect{X: 284, Y: -48, W: 36, H: 36}, AnchorRadius: 18,
			CardRect: ui.Rect{X: 0, Y: 0, W: 320, H: 420}, CardRadius: 24, ExternalTrigger: true,
		}},
	}
}

// TestMorphCompareWeb prints desktop and web driver values every 16 ms when SUKIMI_MORPH_COMPARE is set.
func TestMorphCompareWeb(t *testing.T) {
	if os.Getenv("SUKIMI_MORPH_COMPARE") == "" {
		t.Skip("Only prints the comparison with the web app when SUKIMI_MORPH_COMPARE is set")
	}
	for _, c := range morphCompareCases() {
		var b strings.Builder
		fmt.Fprintf(&b, "\n== %s 展开 ==\n", c.name)
		fmt.Fprintf(&b, "%4s | %-11s | %-11s | %-13s | %-11s | %-11s | %-11s | %-11s\n",
			"ms", "openP d/w", "corner d/w", "dipY d/w", "content d/w", "cblur d/w", "glyph d/w", "tug d/w")
		t0 := time.Unix(1000, 0)
		var e popMotion
		cfg := c.cfg
		cfg.Open = true
		acy := float64(cfg.AnchorRect.Y + cfg.AnchorRect.H/2)
		ccy := float64(cfg.CardRect.Y + cfg.CardRect.H/2)
		dy := ccy - acy
		dipAmp := math.Copysign(math.Min(1, math.Abs(dy)/30)*23+0.124*math.Abs(dy), dy)
		e.update(t0, cfg)
		for ms := 0; ms <= 1200; ms += 16 {
			e.update(t0.Add(time.Duration(ms)*time.Millisecond), cfg)
			if e.phase == popOpen && ms > 0 {
				fmt.Fprintf(&b, "  桌面端 %dms 停稳\n", ms)
				break
			}
			if ms > 480 {
				continue
			}
			w := webOpenAt(float64(ms) / 1000)
			webTug := 0.0
			if cfg.ExternalTrigger {
				webTug = w.extTug
			}
			fmt.Fprintf(&b, "%4d | %5.2f %5.2f | %5.2f %5.2f | %6.1f %6.1f | %5.2f %5.2f | %5.2f %5.2f | %5.2f %5.2f | %5.2f %5.2f\n",
				ms, e.openP.val, w.progress, e.cornerP.val, w.corner, e.dipY.val, dipAmp*w.dipEnv,
				e.contentReveal.val, w.contentOp, e.contentBlur.val, w.contentBlur,
				e.glyphOpacity.val, w.glyphOp, e.dropTug.val+e.dropCatch.val+e.dropRecoil.val, webTug)
		}

		fmt.Fprintf(&b, "\n== %s 收起 ==\n", c.name)
		fmt.Fprintf(&b, "%4s | %-11s | %-13s | %-11s | %-11s | %-11s | %-11s | %-11s\n",
			"ms", "openP d/w", "dip d/w", "tug d/w", "content d/w", "cblur d/w", "glyph d/w", "glass d/w")
		tc := t0.Add(2 * time.Second)
		e.update(tc, cfg)
		cfg.Open = false
		dist := math.Hypot(float64(cfg.CardRect.X+cfg.CardRect.W/2-cfg.AnchorRect.X-cfg.AnchorRect.W/2), dy)
		dipMag := math.Min(0.21*dist, 22)
		for ms := 0; ms <= 1200; ms += 16 {
			f := e.update(tc.Add(time.Duration(ms)*time.Millisecond), cfg)
			if e.phase == popClosed {
				fmt.Fprintf(&b, "  桌面端 %dms 收完\n", ms)
				break
			}
			if ms > 640 {
				continue
			}
			w := webCloseAt(float64(ms) / 1000)
			dip := math.Hypot(e.dipX.val, e.dipY.val)
			webGlass := 1.0
			if !cfg.HasGlass {
				webGlass = 1 - w.absorbed
			}
			webTug := -w.overshootEnv
			if cfg.ExternalTrigger {
				webTug = w.catchBell*math.Min(18, dist*0.16)/math.Min(19, dist*0.25) - w.overshootEnv
			}
			fmt.Fprintf(&b, "%4d | %5.2f %5.2f | %6.1f %6.1f | %5.2f %5.2f | %5.2f %5.2f | %5.2f %5.2f | %5.2f %5.2f | %5.2f %5.2f\n",
				ms, e.openP.val, w.openP, dip, dipMag*w.dipEnv, e.dropTug.val+e.dropCatch.val+e.dropRecoil.val, webTug,
				e.contentReveal.val, w.contentOp, e.contentBlur.val, w.contentBlur,
				e.glyphOpacity.val, w.glyphOp, f.GlassAlpha, webGlass)
		}
		t.Log(b.String())
	}
}
