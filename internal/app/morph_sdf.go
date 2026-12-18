package app

import (
	"math"
	"sync"

	"github.com/egoist/mygo/ui"
)

// sdRoundRect returns the signed distance from p to rounded rectangle r (positive outside), matching the shader's sdBox term for term.
func sdRoundRect(p ui.Point, r ui.Rect, radius float32) float32 {
	hx, hy := max(r.W*0.5, float32(0)), max(r.H*0.5, float32(0))
	rd := max(float32(0), min(radius, hx, hy))
	dx := p.X - r.X - hx
	if dx < 0 {
		dx = -dx
	}
	dy := p.Y - r.Y - hy
	if dy < 0 {
		dy = -dy
	}
	qx := dx - (hx - rd)
	qy := dy - (hy - rd)
	mx, my := max(qx, float32(0)), max(qy, float32(0))
	var outside float32
	if mx > 0 && my > 0 {
		outside = float32(math.Sqrt(float64(mx)*float64(mx) + float64(my)*float64(my)))
	} else {
		outside = mx + my
	}
	return outside + min(max(qx, qy), float32(0)) - rd
}

// sminDist returns the signed distance for a polynomial smooth union and the blend weight h (1 for a, 0 for b).
// For k <= 0 it falls back to min(a, b) with a step for h.
func sminDist(a, b, k float32) (dist, h float32) {
	if k <= 0 {
		if a <= b {
			return a, 1
		}
		return b, 0
	}
	h = 0.5 + 0.5*(b-a)/k
	if h <= 0 {
		return b, 0
	}
	if h >= 1 {
		return a, 1
	}
	return b + (a-b)*h - k*h*(1-h), h
}

// morphContainMargin uses a Minkowski sum and convexity to find the exact containment margin of inner in outer.
// Take the minimum of (-sdRoundRect - rIn) over the four corner-circle centers of inner's inset rectangle.
// The margin is positive strictly inside, zero at tangency, and negative when any part protrudes.
func morphContainMargin(inner ui.Rect, rIn float32, outer ui.Rect, rOut float32) float32 {
	if inner.W <= 0 || inner.H <= 0 || outer.W <= 0 || outer.H <= 0 {
		return float32(math.Inf(-1))
	}
	hx, hy := inner.W*0.5, inner.H*0.5
	rIn = max(float32(0), min(rIn, hx, hy))
	dx := max(float32(0), hx-rIn)
	dy := max(float32(0), hy-rIn)
	icx := inner.X + hx
	icy := inner.Y + hy
	margin := float32(math.Inf(1))
	for _, sx := range [2]float32{-1, 1} {
		for _, sy := range [2]float32{-1, 1} {
			pt := ui.Point{X: icx + sx*dx, Y: icy + sy*dy}
			m := -sdRoundRect(pt, outer, rOut) - rIn
			if m < margin {
				margin = m
			}
		}
	}
	return margin
}

// morphUnionBounds encloses a and b. If both are nonempty and merge > 0, expand by the maximum smin bulge (merge/4), then add pad.
func morphUnionBounds(a, b ui.Rect, merge, pad float32) ui.Rect {
	hasA := a.W > 0 && a.H > 0
	hasB := b.W > 0 && b.H > 0
	if !hasA && !hasB {
		return ui.Rect{}
	}
	var x0, y0, x1, y1 float32
	switch {
	case hasA && hasB:
		x0, y0 = min(a.X, b.X), min(a.Y, b.Y)
		x1, y1 = max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
		if merge > 0 {
			pad += merge * 0.25
		}
	case hasA:
		x0, y0, x1, y1 = a.X, a.Y, a.X+a.W, a.Y+a.H
	default:
		x0, y0, x1, y1 = b.X, b.Y, b.X+b.W, b.Y+b.H
	}
	return ui.Rect{
		X: x0 - pad,
		Y: y0 - pad,
		W: max(float32(0), (x1-x0)+2*pad),
		H: max(float32(0), (y1-y0)+2*pad),
	}
}

func morphSmoothstep(edge0, edge1, x float32) float32 {
	if edge1 <= edge0 {
		if x >= edge1 {
			return 1
		}
		return 0
	}
	t := min(max((x-edge0)/(edge1-edge0), float32(0)), float32(1))
	return t * t * (3 - 2*t)
}

const (
	msMinGrid    = 24
	msMaxGrid    = 96
	msMaxNodes   = msMaxGrid + 1
	msTotalNodes = msMaxNodes * msMaxNodes
	msTotalEdges = msTotalNodes * 2
	msMaxCells   = msMaxGrid * msMaxGrid
)

type msScratch struct {
	field      [msTotalNodes]float32
	hEdgeX     [msTotalNodes]float32
	hEdgeY     [msTotalNodes]float32
	vEdgeX     [msTotalNodes]float32
	vEdgeY     [msTotalNodes]float32
	nextEdge   [msTotalEdges]int32
	activeEdge [msMaxCells * 2]int32
	visited    [msTotalEdges]uint8
}

// Pool Marching Squares grid buffers to keep allocations low without sharing working scratch across goroutines.
var msPool = sync.Pool{New: func() any { return new(msScratch) }}

func appendMorphRoundRectPath(p *ui.Path, r ui.Rect, rad float32) {
	if r.W <= 0.01 || r.H <= 0.01 {
		return
	}
	rad = max(float32(0), min(rad, r.W*0.5, r.H*0.5))
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.W, r.Y+r.H
	if rad <= 0.01 {
		p.MoveTo(x0, y0).LineTo(x1, y0).LineTo(x1, y1).LineTo(x0, y1).Close()
		return
	}
	const kappa = 0.5522847498
	c := rad * (1 - kappa)
	xl, xr := x0+rad, x1-rad
	yt, yb := y0+rad, y1-rad
	p.MoveTo(xl, y0)
	if xr > xl+1e-4 {
		p.LineTo(xr, y0)
	}
	p.CubeTo(x1-c, y0, x1, y0+c, x1, yt)
	if yb > yt+1e-4 {
		p.LineTo(x1, yb)
	}
	p.CubeTo(x1, y1-c, x1-c, y1, xr, y1)
	if xr > xl+1e-4 {
		p.LineTo(xl, y1)
	}
	p.CubeTo(x0+c, y1, x0, y1-c, x0, yb)
	if yb > yt+1e-4 {
		p.LineTo(x0, yt)
	}
	p.CubeTo(x0, y0+c, x0+c, y0, xl, y0)
	p.Close()
}

func evalSminPair(
	x, y float32,
	pCx, pCy, pIW, pIH, pR float32,
	dCx, dCy, dIW, dIH, dR float32,
	merge, inv2K float32,
) float32 {
	pqx := x - pCx
	if pqx < 0 {
		pqx = -pqx
	}
	pqx -= pIW
	pqy := y - pCy
	if pqy < 0 {
		pqy = -pqy
	}
	pqy -= pIH
	var pOut float32
	if pqx > 0 && pqy > 0 {
		pOut = float32(math.Sqrt(float64(pqx)*float64(pqx) + float64(pqy)*float64(pqy)))
	} else {
		pOut = max(pqx, float32(0)) + max(pqy, float32(0))
	}
	dA := pOut + min(max(pqx, pqy), float32(0)) - pR

	dqx := x - dCx
	if dqx < 0 {
		dqx = -dqx
	}
	dqx -= dIW
	dqy := y - dCy
	if dqy < 0 {
		dqy = -dqy
	}
	dqy -= dIH
	var dOut float32
	if dqx > 0 && dqy > 0 {
		dOut = float32(math.Sqrt(float64(dqx)*float64(dqx) + float64(dqy)*float64(dqy)))
	} else {
		dOut = max(dqx, float32(0)) + max(dqy, float32(0))
	}
	dB := dOut + min(max(dqx, dqy), float32(0)) - dR

	h := 0.5 + (dB-dA)*inv2K
	if h < 0 {
		h = 0
	} else if h > 1 {
		h = 1
	}
	val := dB + (dA-dB)*h - merge*h*(1-h)
	// Nudge grid points on the zero contour just inside, so crossings interpolate strictly within (0, 1) without dividing by zero.
	if val > -1e-6 && val < 1e-6 {
		return -1e-6
	}
	return val
}

func refineSminEdge(
	x0, y0, dx, dy, v0, v1 float32,
	pCx, pCy, pIW, pIH, pR float32,
	dCx, dCy, dIW, dIH, dR float32,
	merge, inv2K float32,
) float32 {
	lo, hi := float32(0), float32(1)
	vLo, vHi := v0, v1
	for range 3 {
		mid := 0.5 * (lo + hi)
		vm := evalSminPair(
			x0+mid*dx, y0+mid*dy,
			pCx, pCy, pIW, pIH, pR,
			dCx, dCy, dIW, dIH, dR,
			merge, inv2K,
		)
		if (vm < 0) == (vLo < 0) {
			lo, vLo = mid, vm
		} else {
			hi, vHi = mid, vm
		}
	}
	return lo + (hi-lo)*(vLo/(vLo-vHi))
}

func morphAddSegment(s *msScratch, edgeFrom, edgeTo, activeCount int) int {
	s.nextEdge[edgeFrom] = int32(edgeTo)
	s.activeEdge[activeCount] = int32(edgeFrom)
	return activeCount + 1
}

// morphContourPath extracts closed contours for platter and drop fused with smoothing radius merge.
// Use an exact rounded rectangle when there is no valid drop, merge <= 0.01, or either shape fully contains the other.
// While bridged, use Marching Squares (step longest/64, grid 24–96, three bisection refinements, and center-point disambiguation).
func morphContourPath(platter ui.Rect, platterR float32, drop ui.Rect, dropR, merge float32) ui.Path {
	var out ui.Path
	hasPlatter := platter.W > 0.01 && platter.H > 0.01
	hasDrop := drop.W > 0.01 && drop.H > 0.01

	if !hasPlatter && !hasDrop {
		return out
	}
	if !hasDrop {
		appendMorphRoundRectPath(&out, platter, platterR)
		return out
	}
	if !hasPlatter {
		appendMorphRoundRectPath(&out, drop, dropR)
		return out
	}

	if morphContainMargin(drop, dropR, platter, platterR) >= 0 {
		appendMorphRoundRectPath(&out, platter, platterR)
		return out
	}
	if morphContainMargin(platter, platterR, drop, dropR) >= 0 {
		appendMorphRoundRectPath(&out, drop, dropR)
		return out
	}
	if merge <= 0.01 {
		appendMorphRoundRectPath(&out, platter, platterR)
		appendMorphRoundRectPath(&out, drop, dropR)
		return out
	}

	bounds := morphUnionBounds(platter, drop, merge, 4)
	longest := max(bounds.W, bounds.H)
	if longest <= 0.01 {
		return out
	}

	targetStep := float64(longest) / 64.0
	cols := min(max(int(math.Ceil(float64(bounds.W)/targetStep)), msMinGrid), msMaxGrid)
	rows := min(max(int(math.Ceil(float64(bounds.H)/targetStep)), msMinGrid), msMaxGrid)
	dx := bounds.W / float32(cols)
	dy := bounds.H / float32(rows)
	stride := cols + 1

	pHW, pHH := platter.W*0.5, platter.H*0.5
	pCx, pCy := platter.X+pHW, platter.Y+pHH
	pR := max(float32(0), min(platterR, pHW, pHH))
	pIW, pIH := pHW-pR, pHH-pR

	dHW, dHH := drop.W*0.5, drop.H*0.5
	dCx, dCy := drop.X+dHW, drop.Y+dHH
	dR := max(float32(0), min(dropR, dHW, dHH))
	dIW, dIH := dHW-dR, dHH-dR

	inv2K := 0.5 / merge

	s := msPool.Get().(*msScratch)
	defer msPool.Put(s)

	// 1. Sample the (cols+1) × (rows+1) signed-distance field.
	for iy := 0; iy <= rows; iy++ {
		y := bounds.Y + float32(iy)*dy
		rowBase := iy * stride
		for ix := 0; ix <= cols; ix++ {
			x := bounds.X + float32(ix)*dx
			s.field[rowBase+ix] = evalSminPair(
				x, y,
				pCx, pCy, pIW, pIH, pR,
				dCx, dCy, dIW, dIH, dR,
				merge, inv2K,
			)
		}
	}

	// 2. Refine each horizontal and vertical zero crossing with three bisections, then interpolate linearly.
	for iy := 0; iy <= rows; iy++ {
		yWorld := bounds.Y + float32(iy)*dy
		rowBase := iy * stride
		edgeRowBase := iy * msMaxNodes
		for ix := 0; ix < cols; ix++ {
			v0 := s.field[rowBase+ix]
			v1 := s.field[rowBase+ix+1]
			if (v0 < 0) != (v1 < 0) {
				x0 := bounds.X + float32(ix)*dx
				t := refineSminEdge(
					x0, yWorld, dx, 0, v0, v1,
					pCx, pCy, pIW, pIH, pR,
					dCx, dCy, dIW, dIH, dR,
					merge, inv2K,
				)
				eID := edgeRowBase + ix
				s.hEdgeX[eID] = x0 + t*dx
				s.hEdgeY[eID] = yWorld
			}
		}
	}

	for iy := 0; iy < rows; iy++ {
		y0 := bounds.Y + float32(iy)*dy
		rowBase := iy * stride
		nextRowBase := (iy + 1) * stride
		edgeRowBase := iy * msMaxNodes
		for ix := 0; ix <= cols; ix++ {
			v0 := s.field[rowBase+ix]
			v1 := s.field[nextRowBase+ix]
			if (v0 < 0) != (v1 < 0) {
				xWorld := bounds.X + float32(ix)*dx
				t := refineSminEdge(
					xWorld, y0, 0, dy, v0, v1,
					pCx, pCy, pIW, pIH, pR,
					dCx, dCy, dIW, dIH, dR,
					merge, inv2K,
				)
				eID := edgeRowBase + ix
				s.vEdgeX[eID] = xWorld
				s.vEdgeY[eID] = y0 + t*dy
			}
		}
	}

	// 3. Build directed edges clockwise around the interior in Y-down coordinates.
	activeCount := 0
	for cy := 0; cy < rows; cy++ {
		r0 := cy * stride
		r1 := (cy + 1) * stride
		eRow := cy * msMaxNodes
		eNextRow := (cy + 1) * msMaxNodes

		for cx := 0; cx < cols; cx++ {
			vTL := s.field[r0+cx]
			vTR := s.field[r0+cx+1]
			vBR := s.field[r1+cx+1]
			vBL := s.field[r1+cx]

			mask := 0
			if vTL < 0 {
				mask |= 8
			}
			if vTR < 0 {
				mask |= 4
			}
			if vBR < 0 {
				mask |= 2
			}
			if vBL < 0 {
				mask |= 1
			}
			if mask == 0 || mask == 15 {
				continue
			}

			eT := eRow + cx
			eR := msTotalNodes + eRow + cx + 1
			eB := eNextRow + cx
			eL := msTotalNodes + eRow + cx

			switch mask {
			case 1:
				activeCount = morphAddSegment(s, eL, eB, activeCount)
			case 2:
				activeCount = morphAddSegment(s, eB, eR, activeCount)
			case 3:
				activeCount = morphAddSegment(s, eL, eR, activeCount)
			case 4:
				activeCount = morphAddSegment(s, eR, eT, activeCount)
			case 5:
				centerVal := evalSminPair(
					bounds.X+(float32(cx)+0.5)*dx, bounds.Y+(float32(cy)+0.5)*dy,
					pCx, pCy, pIW, pIH, pR,
					dCx, dCy, dIW, dIH, dR,
					merge, inv2K,
				)
				if centerVal < 0 {
					activeCount = morphAddSegment(s, eL, eT, activeCount)
					activeCount = morphAddSegment(s, eR, eB, activeCount)
				} else {
					activeCount = morphAddSegment(s, eR, eT, activeCount)
					activeCount = morphAddSegment(s, eL, eB, activeCount)
				}
			case 6:
				activeCount = morphAddSegment(s, eB, eT, activeCount)
			case 7:
				activeCount = morphAddSegment(s, eL, eT, activeCount)
			case 8:
				activeCount = morphAddSegment(s, eT, eL, activeCount)
			case 9:
				activeCount = morphAddSegment(s, eT, eB, activeCount)
			case 10:
				centerVal := evalSminPair(
					bounds.X+(float32(cx)+0.5)*dx, bounds.Y+(float32(cy)+0.5)*dy,
					pCx, pCy, pIW, pIH, pR,
					dCx, dCy, dIW, dIH, dR,
					merge, inv2K,
				)
				if centerVal < 0 {
					activeCount = morphAddSegment(s, eT, eR, activeCount)
					activeCount = morphAddSegment(s, eB, eL, activeCount)
				} else {
					activeCount = morphAddSegment(s, eT, eL, activeCount)
					activeCount = morphAddSegment(s, eB, eR, activeCount)
				}
			case 11:
				activeCount = morphAddSegment(s, eT, eR, activeCount)
			case 12:
				activeCount = morphAddSegment(s, eR, eL, activeCount)
			case 13:
				activeCount = morphAddSegment(s, eR, eB, activeCount)
			case 14:
				activeCount = morphAddSegment(s, eB, eL, activeCount)
			}
		}
	}

	if activeCount == 0 {
		appendMorphRoundRectPath(&out, platter, platterR)
		appendMorphRoundRectPath(&out, drop, dropR)
		return out
	}

	for i := 0; i < activeCount; i++ {
		s.visited[s.activeEdge[i]] = 0
	}

	// 4. Join closed loops as ui.Path subpaths.
	maxSteps := activeCount + 1
	emitted := false
	for i := 0; i < activeCount; i++ {
		startEdge := int(s.activeEdge[i])
		if s.visited[startEdge] != 0 {
			continue
		}

		cur := startEdge
		vertexCount := 0
		var lastX, lastY, firstX, firstY float32
		for step := 0; step < maxSteps; step++ {
			if s.visited[cur] != 0 {
				break
			}
			s.visited[cur] = 1

			var px, py float32
			if cur < msTotalNodes {
				px, py = s.hEdgeX[cur], s.hEdgeY[cur]
			} else {
				vIdx := cur - msTotalNodes
				px, py = s.vEdgeX[vIdx], s.vEdgeY[vIdx]
			}

			if vertexCount == 0 {
				out.MoveTo(px, py)
				firstX, firstY = px, py
				lastX, lastY = px, py
				vertexCount = 1
			} else if absDiff32(px, lastX) > 1e-5 || absDiff32(py, lastY) > 1e-5 {
				out.LineTo(px, py)
				lastX, lastY = px, py
				vertexCount++
			}

			cur = int(s.nextEdge[cur])
			if cur == startEdge || cur < 0 {
				break
			}
		}

		if vertexCount >= 3 && (absDiff32(lastX, firstX) > 1e-5 || absDiff32(lastY, firstY) > 1e-5 || vertexCount > 3) {
			out.Close()
			emitted = true
		}
	}

	if !emitted {
		out.Reset()
		appendMorphRoundRectPath(&out, platter, platterR)
		appendMorphRoundRectPath(&out, drop, dropR)
	}
	return out
}

func absDiff32(a, b float32) float32 {
	if a > b {
		return a - b
	}
	return b - a
}
