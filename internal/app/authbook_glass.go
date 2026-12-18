package app

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// The connection-page book stores a signed distance field for each of its three pages in the RGB channels of one texture.
// The shader extrudes each page into a rounded glass slab, then ray-marches front to back, refracting and tinting each layer.
// It computes colored shadows cast through the pages on the wall. Front pages transmit the color of pages behind them.

// bookSDFSize is the field texture size in pixels, covering the icon's 400-by-400 artboard.
const bookSDFSize = 256

// bookSDFRange caps the distance representable in artboard units; farther values clamp to the boundary.
// bookSDFNear sets the near-field range, about 0.05 unit per 8-bit step.
const (
	bookSDFRange = 48
	bookSDFNear  = 6
)

var bookGlassShader = shader.MustCompile(`package main

var Eye vec3
var Cam mat3
var Focal float
var RT [3]mat3
var Org [3]vec3
var Col [3]vec3
var Body [3]float
var Vis [3]float
var Desat [3]float
var Bg vec3
var Dark float
var Amb float

const Range = 48.0
const Near = 6.0
const Thick = 5.5
const Bevel = 4.0
const Wall = -46.0
const IOR = 1.33
const Bound = 430.0

func desat(c vec3, k float) vec3 {
	l := dot(c, vec3(0.2126, 0.7152, 0.0722))
	return mix(c, vec3(l), k) * (1.0 - 0.12*k)
}

// sd2 是第 i 页在画板坐标 q 处到轮廓的距离，画板外按到边的距离接着算。
func sd2(i int, q vec2) float {
	uv := q / 400.0
	c := clamp(uv, vec2(0.0), vec2(1.0))
	s := image0Sample(c * image0Size())
	n := image1Sample(c * image1Size())
	v, vn := s.b, n.b
	if i == 0 {
		v, vn = s.r, n.r
	} else if i == 1 {
		v, vn = s.g, n.g
	}
	d := (v - 0.5) * 2.0 * Range
	if abs(d) < Near-1.0 {
		// 贴着表面换用精度高八倍的近场，倒角的法线才不起波纹
		d = (vn - 0.5) * 2.0 * Near
	}
	return d + length((uv-c)*400.0)
}

func toLocal(i int, p vec3) vec3 {
	return RT[i] * (p - Org[i])
}

func pageD(i int, p vec3) float {
	l := toLocal(i, p)
	d2 := sd2(i, vec2(l.x+200.0, 200.0-l.y)) + Bevel
	dz := abs(l.z) - (Thick - Bevel)
	w := vec2(d2, dz)
	return length(max(w, vec2(0.0))) + min(max(w.x, w.y), 0.0) - Bevel
}

func scene(p vec3) (float, int) {
	d := 1e9
	id := -1
	for i := 0; i < 3; i++ {
		if Vis[i] >= 0.01 {
			di := pageD(i, p)
			if di < d {
				d = di
				id = i
			}
		}
	}
	return d, id
}

func nrm(i int, p vec3) vec3 {
	e := vec2(0.7, 0.0)
	return normalize(vec3(
		pageD(i, p+e.xyy)-pageD(i, p-e.xyy),
		pageD(i, p+e.yxy)-pageD(i, p-e.yxy),
		pageD(i, p+e.yyx)-pageD(i, p-e.yyx),
	))
}

func wallShade(ro vec3, rd vec3, ld vec3) vec3 {
	sh := vec3(1.0)
	if rd.z > -0.0001 {
		return sh
	}
	w := ro + rd*((Wall-ro.z)/rd.z)
	k := 0.72
	if Dark > 0.5 {
		k = 0.9
	}
	for i := 0; i < 3; i++ {
		if Vis[i] >= 0.01 {
			wl := toLocal(i, w)
			l := RT[i] * ld
			if abs(l.z) >= 0.001 {
				t := -wl.z / l.z
				if t >= 0.0 {
					q := wl.xy + l.xy*t
					bl := 3.0 + t*0.2
					occ := (1.0 - smoothstep(-bl, bl, sd2(i, vec2(q.x+200.0, 200.0-q.y)))) * Vis[i]
					filt := mix(vec3(1.0), desat(Col[i], Desat[i]), 0.85) * (1.0 - 0.5*Body[i])
					sh *= mix(vec3(1.0), filt, occ*k)
				}
			}
		}
	}
	return sh
}

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	uv := vec2(pos.x-0.5*sz.x, 0.5*sz.y-pos.y) / sz.y
	ld := normalize(vec3(-0.28, 0.5, 0.82))
	ro := Eye
	rd := normalize(Cam * vec3(uv, Focal))
	col := vec3(0.0)
	tr := vec3(1.0)
	b := dot(ro, rd)
	h := b*b - (dot(ro, ro) - Bound*Bound)
	if h > 0.0 {
		t := max(-b-sqrt(h), 0.0)
		t1 := -b + sqrt(h)
		for layer := 0; layer < 4; layer++ {
			id := -1
			for s := 0; s < 72; s++ {
				d, k := scene(ro + rd*t)
				if d < 0.2 {
					id = k
					break
				}
				t += max(d, 0.3)
				if t > t1 {
					break
				}
			}
			if id < 0 {
				break
			}
			p := ro + rd*t
			n := nrm(id, p)
			base := desat(Col[id], Desat[id])
			vis := Vis[id]
			a := Body[id] * vis
			ndl := max(dot(n, ld), 0.0)
			body := base * (Amb + 0.5*ndl)
			cosv := clamp(dot(n, -rd), 0.0, 1.0)
			fr := 0.04 + 0.96*pow(1.0-cosv, 5.0)
			hv := normalize(ld - rd)
			nh := max(dot(n, hv), 0.0)
			sp := pow(nh, 90.0)*1.4 + pow(nh, 10.0)*0.08
			env := vec3(0.95)
			if Dark > 0.5 {
				env = vec3(0.32)
			}
			col += tr * (a*body*(1.0-fr) + (vec3(sp)+fr*env)*vis)
			tr *= mix(vec3(1.0), (1.0-a)*(1.0-fr)*mix(vec3(1.0), base, 0.75), vis)
			rin := refract(rd, n, 1.0/IOR)
			if dot(rin, rin) < 0.5 {
				rin = rd
			}
			q := p + rin*0.6
			for s := 0; s < 24; s++ {
				d := pageD(id, q)
				if d > 0.05 {
					break
				}
				q += rin * max(-d, 0.5)
			}
			n2 := nrm(id, q)
			rout := refract(rin, -n2, IOR)
			if dot(rout, rout) < 0.5 {
				rout = rin
			}
			rd = normalize(rout)
			ro = q + rd*0.5
			if max(tr.r, max(tr.g, tr.b)) < 0.02 {
				break
			}
			b = dot(ro, rd)
			h = b*b - (dot(ro, ro) - Bound*Bound)
			if h <= 0.0 {
				break
			}
			t = 0.0
			t1 = -b + sqrt(h)
		}
	}
	shade := tr * wallShade(ro, rd, ld)
	f := pow(max(col+shade*Bg, vec3(0.0)), vec3(1.0/2.2))
	bgD := pow(Bg, vec3(1.0/2.2))
	alpha := clamp(1.0-dot(shade, vec3(0.2126, 0.7152, 0.0722)), 0.0, 1.0)
	pm := clamp(f-(1.0-alpha)*bgD, vec3(0.0), vec3(1.0))
	return vec4(min(pm, vec3(alpha)), alpha)
}
`)

var (
	uBookEye   = bookGlassShader.Uniform("Eye")
	uBookCam   = bookGlassShader.Uniform("Cam")
	uBookFocal = bookGlassShader.Uniform("Focal")
	uBookRT    = bookGlassShader.Uniform("RT")
	uBookOrg   = bookGlassShader.Uniform("Org")
	uBookCol   = bookGlassShader.Uniform("Col")
	uBookBody  = bookGlassShader.Uniform("Body")
	uBookVis   = bookGlassShader.Uniform("Vis")
	uBookDes   = bookGlassShader.Uniform("Desat")
	uBookBg    = bookGlassShader.Uniform("Bg")
	uBookDark  = bookGlassShader.Uniform("Dark")
	uBookAmb   = bookGlassShader.Uniform("Amb")
)

var (
	bookSDFOnce sync.Once
	bookSDFBmp  [2]*ui.Bitmap
)

// bookSDF returns near and far distance fields for the three pages, baking them on first use in roughly ten milliseconds.
func bookSDF() (far, near *ui.Bitmap) {
	bookSDFOnce.Do(func() {
		f, n := bakeBookSDF(bookSDFSize)
		bookSDFBmp = [2]*ui.Bitmap{ui.NewBitmap(f), ui.NewBitmap(n)}
	})
	return bookSDFBmp[0], bookSDFBmp[1]
}

// bakeBookSDF rasterizes each outline and uses two Euclidean distance transforms to approximate the distance to the edge.
// Near the edge, use exact distance to the polyline to prevent pixel-grid steps from rippling across the bevel. Positive values are outside.
func bakeBookSDF(n int) (far, near *image.RGBA) {
	far = image.NewRGBA(image.Rect(0, 0, n, n))
	near = image.NewRGBA(image.Rect(0, 0, n, n))
	unit := float64(bookArt) / float64(n)
	for i := 3; i < len(far.Pix); i += 4 {
		far.Pix[i], near.Pix[i] = 255, 255
	}
	enc := func(d, r float64) uint8 { return uint8(math.Round(math.Max(0, math.Min(1, 0.5+d/(2*r))) * 255)) }
	for page := range bookPages {
		cov := bookCoverage(page, n)
		segs := bookOutline(page)
		inside := make([]float64, n*n)
		outside := make([]float64, n*n)
		for i, a := range cov {
			if a >= 0.5 {
				outside[i] = edtInf
			} else {
				inside[i] = edtInf
			}
		}
		edt2D(inside, n)  // Distance from an outside pixel to the nearest inside pixel.
		edt2D(outside, n) // Distance from an inside pixel to the nearest outside pixel.
		for i, a := range cov {
			in := a >= 0.5
			d := math.Sqrt(inside[i]) - 0.5
			if in {
				d = 0.5 - math.Sqrt(outside[i])
			}
			d *= unit
			if math.Abs(d) < 2*bookSDFNear+2*unit {
				px, py := (float64(i%n)+0.5)*unit, (float64(i/n)+0.5)*unit
				d = segsDist(segs, px, py)
				if in {
					d = -d
				}
			}
			far.Pix[i*4+page] = enc(d, bookSDFRange)
			near.Pix[i*4+page] = enc(d, bookSDFNear)
		}
	}
	return far, near
}

// bookOutline flattens page's M, C, and Z commands to a polyline in artboard coordinates.
func bookOutline(page int) [][4]float64 {
	d := bookPages[page].d
	for _, c := range "MCZ" {
		d = strings.ReplaceAll(d, string(c), " "+string(c)+" ")
	}
	f := strings.Fields(d)
	num := func(i int) float64 { v, _ := strconv.ParseFloat(f[i], 64); return v }
	var segs [][4]float64
	var x, y, x0, y0 float64
	for i := 0; i < len(f); {
		switch f[i] {
		case "M":
			x, y = num(i+1), num(i+2)
			x0, y0 = x, y
			i += 3
		case "C":
			c1x, c1y, c2x, c2y, ex, ey := num(i+1), num(i+2), num(i+3), num(i+4), num(i+5), num(i+6)
			const steps = 32
			px, py := x, y
			for k := 1; k <= steps; k++ {
				t := float64(k) / steps
				u := 1 - t
				qx := u*u*u*x + 3*u*u*t*c1x + 3*u*t*t*c2x + t*t*t*ex
				qy := u*u*u*y + 3*u*u*t*c1y + 3*u*t*t*c2y + t*t*t*ey
				segs = append(segs, [4]float64{px, py, qx, qy})
				px, py = qx, qy
			}
			x, y = ex, ey
			i += 7
		case "Z":
			segs = append(segs, [4]float64{x, y, x0, y0})
			x, y = x0, y0
			i++
		default:
			panic("bookOutline: " + f[i])
		}
	}
	return segs
}

func segsDist(segs [][4]float64, px, py float64) float64 {
	best := math.Inf(1)
	for _, s := range segs {
		dx, dy := s[2]-s[0], s[3]-s[1]
		t := 0.0
		if l := dx*dx + dy*dy; l > 0 {
			t = math.Max(0, math.Min(1, ((px-s[0])*dx+(py-s[1])*dy)/l))
		}
		ex, ey := px-s[0]-t*dx, py-s[1]-t*dy
		best = math.Min(best, ex*ex+ey*ey)
	}
	return math.Sqrt(best)
}

// bookCoverage measures page coverage on an n-by-n grid.
func bookCoverage(page, n int) []float64 {
	img := bookPageSVG(page).Image(n, n, color.White)
	cov := make([]float64, n*n)
	for i := range cov {
		cov[i] = float64(img.Pix[i*4+3]) / 255
	}
	return cov
}

const edtInf = 1e20

// edt2D replaces f in place with squared distance to the nearest seed (Felzenszwalb); zero is a seed and edtInf is empty.
func edt2D(f []float64, n int) {
	col := make([]float64, n)
	d := make([]float64, n)
	v := make([]int, n)
	z := make([]float64, n+1)
	for x := range n {
		for y := range n {
			col[y] = f[y*n+x]
		}
		edt1D(col, d, v, z)
		for y := range n {
			f[y*n+x] = d[y]
		}
	}
	for y := range n {
		row := f[y*n : (y+1)*n]
		copy(col, row)
		edt1D(col, d, v, z)
		copy(row, d)
	}
}

func edt1D(f, d []float64, v []int, z []float64) {
	n := len(f)
	k := 0
	v[0] = 0
	z[0], z[1] = -edtInf, edtInf
	for q := 1; q < n; q++ {
		s := ((f[q] + float64(q*q)) - (f[v[k]] + float64(v[k]*v[k]))) / float64(2*q-2*v[k])
		for s <= z[k] {
			k--
			s = ((f[q] + float64(q*q)) - (f[v[k]] + float64(v[k]*v[k]))) / float64(2*q-2*v[k])
		}
		k++
		v[k] = q
		z[k], z[k+1] = s, edtInf
	}
	k = 0
	for q := range n {
		for z[k+1] < float64(q) {
			k++
		}
		dq := float64(q - v[k])
		d[q] = dq*dq + f[v[k]]
	}
}
