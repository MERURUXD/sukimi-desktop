package lineicon

import (
	"math"
	"strconv"
	"strings"
)

// pathToken 扫描 SVG path data 的命令与数字标记。
func tokenizePath(d string) []string {
	var out []string
	i := 0
	n := len(d)
	for i < n {
		ch := d[i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == ',' {
			i++
			continue
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
			out = append(out, d[i:i+1])
			i++
			continue
		}
		start := i
		if ch == '+' || ch == '-' {
			i++
		}
		hasDot := false
		for i < n && ((d[i] >= '0' && d[i] <= '9') || (d[i] == '.' && !hasDot)) {
			if d[i] == '.' {
				hasDot = true
			}
			i++
		}
		if i < n && (d[i] == 'e' || d[i] == 'E') {
			i++
			if i < n && (d[i] == '+' || d[i] == '-') {
				i++
			}
			for i < n && d[i] >= '0' && d[i] <= '9' {
				i++
			}
		}
		if i > start {
			out = append(out, d[start:i])
		} else {
			i++
		}
	}
	return out
}

func pathArgCount(cmd byte) int {
	switch cmd {
	case 'm', 'l', 't':
		return 2
	case 'h', 'v':
		return 1
	case 'c':
		return 6
	case 's', 'q':
		return 4
	case 'a':
		return 7
	case 'z':
		return 0
	default:
		return 0
	}
}

func isLetter(s string) bool {
	if len(s) != 1 {
		return false
	}
	c := s[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// ScalePath rescales path coordinates about the pivot (ox, oy), by kx horizontally and ky vertically.
// It changes endpoints, control points, and arc radii without scaling the layer, so geometry-only flips and turns do not change stroke width.
func ScalePath(d string, kx, ky, ox, oy float64) string {
	tok := tokenizePath(d)
	var b strings.Builder
	b.Grow(len(d) + 16)

	scaleX := func(v float64, rel bool) float64 {
		if rel {
			return round3(v * kx)
		}
		return round3(ox + (v-ox)*kx)
	}
	scaleY := func(v float64, rel bool) float64 {
		if rel {
			return round3(v * ky)
		}
		return round3(oy + (v-oy)*ky)
	}

	var cmd byte
	i := 0
	for i < len(tok) {
		if isLetter(tok[i]) {
			cmd = tok[i][0]
			b.WriteByte(cmd)
			i++
			if pathArgCount(toLower(cmd)) == 0 {
				continue
			}
		}
		lc := toLower(cmd)
		argc := pathArgCount(lc)
		if argc == 0 || i+argc > len(tok) {
			break
		}
		rel := cmd != toUpper(cmd)
		var a [7]float64
		for j := range argc {
			a[j], _ = strconv.ParseFloat(tok[i+j], 64)
		}
		i += argc

		if b.Len() > 0 {
			last := b.String()[b.Len()-1]
			if !((last >= 'a' && last <= 'z') || (last >= 'A' && last <= 'Z')) {
				b.WriteByte(' ')
			}
		}
		switch lc {
		case 'h':
			writeNum(&b, scaleX(a[0], rel))
		case 'v':
			writeNum(&b, scaleY(a[0], rel))
		case 'a':
			sweep := a[4]
			if kx*ky < 0 {
				sweep = 1 - sweep
			}
			writeNums(&b,
				round3(math.Abs(a[0]*kx)),
				round3(math.Abs(a[1]*ky)),
				a[2], a[3], sweep,
				scaleX(a[5], rel),
				scaleY(a[6], rel),
			)
		default:
			for j := range argc {
				if j > 0 {
					b.WriteByte(' ')
				}
				if j%2 == 1 {
					writeNum(&b, scaleY(a[j], rel))
				} else {
					writeNum(&b, scaleX(a[j], rel))
				}
			}
		}
	}
	return b.String()
}

// PathCenter finds the center of the bounding box of path endpoints and explicit control points, used as the badge's rotation pivot (oBadge).
func PathCenter(d string) (cx, cy float64, ok bool) {
	tok := tokenizePath(d)
	x0, y0 := math.Inf(1), math.Inf(1)
	x1, y1 := math.Inf(-1), math.Inf(-1)
	add := func(px, py float64) {
		if px < x0 {
			x0 = px
		}
		if px > x1 {
			x1 = px
		}
		if py < y0 {
			y0 = py
		}
		if py > y1 {
			y1 = py
		}
	}
	var cmd byte
	i := 0
	var x, y, sx, sy float64
	for i < len(tok) {
		if isLetter(tok[i]) {
			cmd = tok[i][0]
			i++
			if toLower(cmd) == 'z' {
				x, y = sx, sy
				continue
			}
		}
		lc := toLower(cmd)
		argc := pathArgCount(lc)
		if argc == 0 || i+argc > len(tok) {
			break
		}
		rel := cmd != toUpper(cmd)
		var a [7]float64
		for j := range argc {
			a[j], _ = strconv.ParseFloat(tok[i+j], 64)
		}
		i += argc
		switch lc {
		case 'h':
			if rel {
				x += a[0]
			} else {
				x = a[0]
			}
			add(x, y)
		case 'v':
			if rel {
				y += a[0]
			} else {
				y = a[0]
			}
			add(x, y)
		case 'a':
			if rel {
				x += a[5]
				y += a[6]
			} else {
				x = a[5]
				y = a[6]
			}
			add(x, y)
		default:
			for j := 0; j < argc; j += 2 {
				px, py := a[j], a[j+1]
				if rel {
					px += x
					py += y
				}
				add(px, py)
				if j == argc-2 {
					x, y = px, py
				}
			}
			if lc == 'm' {
				sx, sy = x, y
				if rel {
					cmd = 'l'
				} else {
					cmd = 'L'
				}
			}
		}
	}
	if x0 <= x1 && y0 <= y1 {
		return round3((x0 + x1) / 2), round3((y0 + y1) / 2), true
	}
	return 12, 12, false
}

// MeasurePathLength estimates total SVG path length and the longest subpath length in the icon grid (24 units per side) for the draw effect's stroke-dasharray.
func MeasurePathLength(d string) (total, maxSub float64) {
	tok := tokenizePath(d)
	var cmd byte
	i := 0
	var x, y, sx, sy, lastCX, lastCY float64
	var sub float64
	hasCtrl := false
	flushSub := func() {
		if sub > maxSub {
			maxSub = sub
		}
		sub = 0
	}
	for i < len(tok) {
		if isLetter(tok[i]) {
			cmd = tok[i][0]
			i++
			if toLower(cmd) == 'z' {
				seg := math.Hypot(sx-x, sy-y)
				total += seg
				sub += seg
				x, y = sx, sy
				hasCtrl = false
				continue
			}
		}
		lc := toLower(cmd)
		argc := pathArgCount(lc)
		if argc == 0 || i+argc > len(tok) {
			break
		}
		rel := cmd != toUpper(cmd)
		var a [7]float64
		for j := range argc {
			a[j], _ = strconv.ParseFloat(tok[i+j], 64)
		}
		i += argc
		switch lc {
		case 'm':
			flushSub()
			if rel {
				x += a[0]
				y += a[1]
			} else {
				x, y = a[0], a[1]
			}
			sx, sy = x, y
			hasCtrl = false
			if rel {
				cmd = 'l'
			} else {
				cmd = 'L'
			}
		case 'l':
			nx, ny := a[0], a[1]
			if rel {
				nx += x
				ny += y
			}
			seg := math.Hypot(nx-x, ny-y)
			total += seg
			sub += seg
			x, y = nx, ny
			hasCtrl = false
		case 'h':
			nx := a[0]
			if rel {
				nx += x
			}
			seg := math.Abs(nx - x)
			total += seg
			sub += seg
			x = nx
			hasCtrl = false
		case 'v':
			ny := a[0]
			if rel {
				ny += y
			}
			seg := math.Abs(ny - y)
			total += seg
			sub += seg
			y = ny
			hasCtrl = false
		case 'c':
			c1x, c1y, c2x, c2y, nx, ny := a[0], a[1], a[2], a[3], a[4], a[5]
			if rel {
				c1x += x
				c1y += y
				c2x += x
				c2y += y
				nx += x
				ny += y
			}
			seg := cubicLength(x, y, c1x, c1y, c2x, c2y, nx, ny)
			total += seg
			sub += seg
			lastCX, lastCY, hasCtrl = c2x, c2y, true
			x, y = nx, ny
		case 's':
			c1x, c1y := x, y
			if hasCtrl {
				c1x, c1y = 2*x-lastCX, 2*y-lastCY
			}
			c2x, c2y, nx, ny := a[0], a[1], a[2], a[3]
			if rel {
				c2x += x
				c2y += y
				nx += x
				ny += y
			}
			seg := cubicLength(x, y, c1x, c1y, c2x, c2y, nx, ny)
			total += seg
			sub += seg
			lastCX, lastCY, hasCtrl = c2x, c2y, true
			x, y = nx, ny
		case 'q':
			qx, qy, nx, ny := a[0], a[1], a[2], a[3]
			if rel {
				qx += x
				qy += y
				nx += x
				ny += y
			}
			c1x, c1y := x+2.0/3.0*(qx-x), y+2.0/3.0*(qy-y)
			c2x, c2y := nx+2.0/3.0*(qx-nx), ny+2.0/3.0*(qy-ny)
			seg := cubicLength(x, y, c1x, c1y, c2x, c2y, nx, ny)
			total += seg
			sub += seg
			lastCX, lastCY, hasCtrl = qx, qy, true
			x, y = nx, ny
		case 't':
			qx, qy := x, y
			if hasCtrl {
				qx, qy = 2*x-lastCX, 2*y-lastCY
			}
			nx, ny := a[0], a[1]
			if rel {
				nx += x
				ny += y
			}
			c1x, c1y := x+2.0/3.0*(qx-x), y+2.0/3.0*(qy-y)
			c2x, c2y := nx+2.0/3.0*(qx-nx), ny+2.0/3.0*(qy-ny)
			seg := cubicLength(x, y, c1x, c1y, c2x, c2y, nx, ny)
			total += seg
			sub += seg
			lastCX, lastCY, hasCtrl = qx, qy, true
			x, y = nx, ny
		case 'a':
			rx, ry := math.Abs(a[0]), math.Abs(a[1])
			largeArc := a[3] != 0
			nx, ny := a[5], a[6]
			if rel {
				nx += x
				ny += y
			}
			seg := arcLength(x, y, rx, ry, a[2], largeArc, a[4] != 0, nx, ny)
			total += seg
			sub += seg
			x, y = nx, ny
			hasCtrl = false
		}
	}
	flushSub()
	return total, maxSub
}

func cubicLength(x0, y0, x1, y1, x2, y2, x3, y3 float64) float64 {
	const steps = 16
	px, py := x0, y0
	length := 0.0
	for k := 1; k <= steps; k++ {
		t := float64(k) / steps
		u := 1 - t
		nx := u*u*u*x0 + 3*u*u*t*x1 + 3*u*t*t*x2 + t*t*t*x3
		ny := u*u*u*y0 + 3*u*u*t*y1 + 3*u*t*t*y2 + t*t*t*y3
		length += math.Hypot(nx-px, ny-py)
		px, py = nx, ny
	}
	return length
}

func arcLength(x1, y1, rx, ry, phiDeg float64, largeArc, sweep bool, x2, y2 float64) float64 {
	if rx <= 1e-6 || ry <= 1e-6 {
		return math.Hypot(x2-x1, y2-y1)
	}
	phi := phiDeg * math.Pi / 180
	c, s := math.Cos(phi), math.Sin(phi)
	dx, dy := (x1-x2)/2, (y1-y2)/2
	x1p := c*dx + s*dy
	y1p := -s*dx + c*dy
	lam := (x1p*x1p)/(rx*rx) + (y1p*y1p)/(ry*ry)
	if lam > 1 {
		rt := math.Sqrt(lam)
		rx *= rt
		ry *= rt
	}
	num := rx*rx*ry*ry - rx*rx*y1p*y1p - ry*ry*x1p*x1p
	den := rx*rx*y1p*y1p + ry*ry*x1p*x1p
	if num < 0 {
		num = 0
	}
	coef := 0.0
	if den > 1e-12 {
		coef = math.Sqrt(num / den)
	}
	if largeArc == sweep {
		coef = -coef
	}
	cxp := coef * (rx * y1p / ry)
	cyp := coef * (-ry * x1p / rx)
	ang := func(ux, uy, vx, vy float64) float64 {
		dot := ux*vx + uy*vy
		mag := math.Hypot(ux, uy) * math.Hypot(vx, vy)
		if mag < 1e-12 {
			return 0
		}
		v := math.Acos(clamp(dot/mag, -1, 1))
		if ux*vy-uy*vx < 0 {
			v = -v
		}
		return v
	}
	t1 := ang(1, 0, (x1p-cxp)/rx, (y1p-cyp)/ry)
	dt := ang((x1p-cxp)/rx, (y1p-cyp)/ry, (-x1p-cxp)/rx, (-y1p-cyp)/ry)
	if !sweep && dt > 0 {
		dt -= 2 * math.Pi
	} else if sweep && dt < 0 {
		dt += 2 * math.Pi
	}
	const steps = 20
	px, py := rx*math.Cos(t1), ry*math.Sin(t1)
	length := 0.0
	for k := 1; k <= steps; k++ {
		a := t1 + dt*float64(k)/steps
		nx, ny := rx*math.Cos(a), ry*math.Sin(a)
		length += math.Hypot(nx-px, ny-py)
		px, py = nx, ny
	}
	return length
}

func toLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func toUpper(b byte) byte {
	if b >= 'a' && b <= 'z' {
		return b - ('a' - 'A')
	}
	return b
}

func writeNum(b *strings.Builder, v float64) {
	v = round3(v)
	if v == 0 {
		v = 0 // Normalize -0 before formatting.
	}
	b.WriteString(strconv.FormatFloat(v, 'f', -1, 64))
}

func writeNums(b *strings.Builder, vals ...float64) {
	for i, v := range vals {
		if i > 0 {
			b.WriteByte(' ')
		}
		writeNum(b, v)
	}
}
