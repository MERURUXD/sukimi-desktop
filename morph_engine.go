package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

type popPhase uint8

const (
	popClosed popPhase = iota
	popOpening
	popOpen
	popClosing
)

const (
	morphSeedRatio        = 0.41
	morphDropShareRatio   = 0.25
	morphDefaultBlendK    = 28.0
	morphMergeFadeDepth   = 8.0
	morphCornerLagSec     = 0.07
	morphCornerArcFactor  = 0.48
	morphReduceFadeSec    = 0.15
	morphMaxAnimSec       = 1.2
	morphOpenStiffness    = 400.0
	morphOpenDamping      = 0.754
	morphCloseStiffness   = 210.0
	morphCloseDamping     = 0.86
	morphCloseTailDamping = 1.12
	morphCornerOpenStiff  = 324.0
	morphCornerOpenDamp   = 0.75
	morphCornerCloseStiff = 240.0
	morphCornerCloseDamp  = 0.85
	morphTrackStiffness   = 1225.0
	morphTrackDamping     = 1.0
	morphDipOmega         = 33.333333333333336 // peak = 3 / omega = 0.090s
	morphTugOmega         = 31.57894736842105  // peak = 3 / omega = 0.095s
	morphNormPosEps       = 1e-3
	morphNormVelEps       = 1e-2
	morphPxPosEps         = 0.05
	morphPxVelEps         = 0.5
)

type morphConfig struct {
	Open            bool
	AnchorRect      ui.Rect
	AnchorRadius    float32
	CardRect        ui.Rect
	CardRadius      float32
	HasGlass        bool
	ExternalTrigger bool
	AnchorHovered   bool
	ReduceMotion    bool
	BlendK          float32
}

type morphFrame struct {
	Phase           popPhase
	Visible         bool
	Settled         bool
	ReduceMotion    bool
	ExternalTrigger bool

	Platter  ui.Rect
	PlatterR float32
	Drop     ui.Rect
	DropR    float32
	Merge    float32
	StyleMix float32

	ContentZoom   float32
	ContentDX     float32
	ContentDY     float32
	ContentReveal float32
	ContentBlur   float32

	GlyphCenter  ui.Point
	GlyphScaleX  float32
	GlyphScaleY  float32
	GlyphOpacity float32
	GlyphBlur    float32

	GlassAlpha    float32
	DropFillAlpha float32
	HoverAlpha    float32

	OpenP         float32
	CornerP       float32
	ContainMargin float32
	AnchorRect    ui.Rect
	CardRect      ui.Rect
	CardRadius    float32
}

type springChannel struct {
	val float64
	vel float64
}

// impulseChannel 表示二阶串联临界阻尼脉冲通道（(t/peak)^3 * exp(3*(1-t/peak)) 闭式响应）：
// 初速度为 0 因而起动平缓不跳帧；被打断时保留现有 (val, vel, drive, driveVel) 直接叠加新冲量。
type impulseChannel struct {
	val      float64
	vel      float64
	drive    float64
	driveVel float64
}

var morphPulseKickScale = 2.0 * math.Exp(3) / 9.0

func (ch *impulseChannel) impulseTo(wantAmp, omega0 float64) {
	if omega0 <= 0 || wantAmp == 0 {
		return
	}
	unitKick := morphPulseKickScale * omega0
	totalImpulse := (ch.driveVel + 2*omega0*ch.drive) + (ch.vel + 2*omega0*ch.val)
	proj := totalImpulse / unitKick
	delta := wantAmp - proj
	if wantAmp*delta > 0 {
		ch.driveVel += delta * unitKick
	}
}

func (ch *impulseChannel) step(dt, omega0 float64) {
	if dt <= 0 || math.IsNaN(dt) {
		return
	}
	if math.IsInf(dt, 1) || omega0 <= 0 {
		*ch = impulseChannel{}
		return
	}
	if ch.val == 0 && ch.vel == 0 && ch.drive == 0 && ch.driveVel == 0 {
		return
	}
	if omega0*dt > 100 {
		*ch = impulseChannel{}
		return
	}
	decay := math.Exp(-omega0 * dt)
	bd := ch.driveVel + omega0*ch.drive
	bx := ch.vel + omega0*ch.val
	w2 := omega0 * omega0
	t2 := dt * dt
	u := ch.val + bx*dt + 0.5*w2*ch.drive*t2 + (1.0/6.0)*w2*bd*t2*dt
	du := bx + w2*ch.drive*dt + 0.5*w2*bd*t2
	ch.drive = decay * (ch.drive + bd*dt)
	ch.driveVel = decay * (ch.driveVel - omega0*bd*dt)
	ch.val = decay * u
	ch.vel = decay * (du - omega0*u)
}

func (ch *impulseChannel) settled() bool {
	return math.Abs(ch.val) < morphPxPosEps && math.Abs(ch.vel) < morphPxVelEps &&
		math.Abs(ch.drive) < morphPxPosEps && math.Abs(ch.driveVel) < morphPxVelEps
}

func (ch *impulseChannel) settledNorm() bool {
	return math.Abs(ch.val) < morphNormPosEps && math.Abs(ch.vel) < morphNormVelEps &&
		math.Abs(ch.drive) < morphNormPosEps && math.Abs(ch.driveVel) < morphNormVelEps
}

// stepSpring 使用解析闭式解推进二阶阻尼弹簧（支持欠阻尼、临界阻尼与过阻尼），
// 大跨度 dt（如 1s）可一步精确收敛且无位置/速度跳变。
func stepSpring(val, vel, target, dt, stiffness, dampingRatio float64) (float64, float64) {
	if dt <= 0 || math.IsNaN(dt) {
		return val, vel
	}
	if math.IsInf(dt, 1) || stiffness <= 0 {
		return target, 0
	}
	y0 := val - target
	if y0 == 0 && vel == 0 {
		return target, 0
	}

	w0 := math.Sqrt(stiffness)
	zeta := max(0.0, dampingRatio)
	const zetaEps = 1e-6

	if math.Abs(zeta-1.0) <= zetaEps {
		if w0*dt > 100 {
			return target, 0
		}
		decay := math.Exp(-w0 * dt)
		b := vel + w0*y0
		y := decay * (y0 + b*dt)
		v := decay * (vel - w0*b*dt)
		return target + y, v
	}

	if zeta < 1.0 {
		if zeta*w0*dt > 100 {
			return target, 0
		}
		wd := w0 * math.Sqrt(1.0-zeta*zeta)
		decay := math.Exp(-zeta * w0 * dt)
		a := y0
		b := (vel + zeta*w0*y0) / wd
		sin, cos := math.Sincos(wd * dt)
		y := decay * (a*cos + b*sin)
		v := decay * ((-zeta*w0*a+wd*b)*cos + (-zeta*w0*b-wd*a)*sin)
		return target + y, v
	}

	gamma := w0 * math.Sqrt(zeta*zeta-1.0)
	r1 := -w0*zeta + gamma
	r2 := -w0*zeta - gamma
	c1 := (vel - r2*y0) / (2.0 * gamma)
	c2 := y0 - c1
	var e1, e2 float64
	if r1*dt > -100 {
		e1 = math.Exp(r1 * dt)
	}
	if r2*dt > -100 {
		e2 = math.Exp(r2 * dt)
	}
	y := c1*e1 + c2*e2
	v := c1*r1*e1 + c2*r2*e2
	return target + y, v
}

type popMotion struct {
	phase        popPhase
	targetOpen   bool
	reduceMotion bool
	pendingHover bool
	hasLastNow   bool
	lastNow      time.Time
	phaseElapsed float64

	hasLastCfg bool
	lastCfg    morphConfig
	lastFrame  morphFrame

	geomReady bool
	relCardCX springChannel
	relCardCY springChannel
	cardW     springChannel
	cardH     springChannel
	cardR     springChannel
	anchorW   springChannel
	anchorH   springChannel

	openP       springChannel
	cornerP     springChannel
	cornerDelay float64

	dipX    impulseChannel
	dipY    impulseChannel
	dropTug impulseChannel

	contentReveal springChannel
	contentBlur   springChannel
	glyphOpacity  springChannel
	glyphBlur     springChannel
	glassAlpha    springChannel
	hoverAlpha    springChannel

	reduceP float64
}

func (m *popMotion) closed() bool {
	return m.phase == popClosed
}

func (e *popMotion) reset() {
	*e = popMotion{}
}

func (e *popMotion) resetToClosed(cfg morphConfig) {
	e.phase = popClosed
	e.targetOpen = false
	e.phaseElapsed = 0
	e.geomReady = false
	e.pendingHover = false
	e.openP = springChannel{}
	e.cornerP = springChannel{}
	e.cornerDelay = 0
	e.dipX = impulseChannel{}
	e.dipY = impulseChannel{}
	e.dropTug = impulseChannel{}
	e.contentReveal = springChannel{}
	e.contentBlur = springChannel{}
	e.glyphOpacity = springChannel{val: 1}
	e.glyphBlur = springChannel{}
	e.reduceP = 0
	if cfg.HasGlass && !cfg.ReduceMotion {
		e.glassAlpha = springChannel{val: 1}
	} else {
		e.glassAlpha = springChannel{}
	}
	if cfg.HasGlass && cfg.AnchorHovered && !cfg.ReduceMotion {
		e.hoverAlpha = springChannel{val: 1}
	} else {
		e.hoverAlpha = springChannel{}
	}
}

func (e *popMotion) settleOpen(cfg morphConfig) {
	e.phase = popOpen
	e.targetOpen = true
	e.phaseElapsed = 0
	e.pendingHover = false
	e.openP = springChannel{val: 1}
	e.cornerP = springChannel{val: 1}
	e.cornerDelay = 0
	e.dipX = impulseChannel{}
	e.dipY = impulseChannel{}
	e.dropTug = impulseChannel{}
	e.contentReveal = springChannel{val: 1}
	e.contentBlur = springChannel{}
	if cfg.ExternalTrigger {
		e.glyphOpacity = springChannel{val: 1}
	} else {
		e.glyphOpacity = springChannel{}
	}
	e.glyphBlur = springChannel{}
	e.glassAlpha = springChannel{val: 1}
	e.hoverAlpha = springChannel{}
	e.reduceP = 1
	if cfg.CardRect.W > 0 && cfg.CardRect.H > 0 && cfg.AnchorRect.W > 0 && cfg.AnchorRect.H > 0 {
		e.snapTracking(cfg)
		e.geomReady = true
	}
}

func (e *popMotion) snapTracking(cfg morphConfig) {
	acx := float64(cfg.AnchorRect.X + cfg.AnchorRect.W*0.5)
	acy := float64(cfg.AnchorRect.Y + cfg.AnchorRect.H*0.5)
	ccx := float64(cfg.CardRect.X + cfg.CardRect.W*0.5)
	ccy := float64(cfg.CardRect.Y + cfg.CardRect.H*0.5)
	cr := clampCardRadius64(cfg.CardRadius, cfg.CardRect.W, cfg.CardRect.H)
	e.relCardCX = springChannel{val: ccx - acx}
	e.relCardCY = springChannel{val: ccy - acy}
	e.cardW = springChannel{val: float64(cfg.CardRect.W)}
	e.cardH = springChannel{val: float64(cfg.CardRect.H)}
	e.cardR = springChannel{val: cr}
	e.anchorW = springChannel{val: float64(cfg.AnchorRect.W)}
	e.anchorH = springChannel{val: float64(cfg.AnchorRect.H)}
}

func (e *popMotion) stepTracking(dt float64, cfg morphConfig) {
	acx := float64(cfg.AnchorRect.X + cfg.AnchorRect.W*0.5)
	acy := float64(cfg.AnchorRect.Y + cfg.AnchorRect.H*0.5)
	ccx := float64(cfg.CardRect.X + cfg.CardRect.W*0.5)
	ccy := float64(cfg.CardRect.Y + cfg.CardRect.H*0.5)
	cr := clampCardRadius64(cfg.CardRadius, cfg.CardRect.W, cfg.CardRect.H)
	e.relCardCX.val, e.relCardCX.vel = stepSpring(e.relCardCX.val, e.relCardCX.vel, ccx-acx, dt, morphTrackStiffness, morphTrackDamping)
	e.relCardCY.val, e.relCardCY.vel = stepSpring(e.relCardCY.val, e.relCardCY.vel, ccy-acy, dt, morphTrackStiffness, morphTrackDamping)
	e.cardW.val, e.cardW.vel = stepSpring(e.cardW.val, e.cardW.vel, float64(cfg.CardRect.W), dt, morphTrackStiffness, morphTrackDamping)
	e.cardH.val, e.cardH.vel = stepSpring(e.cardH.val, e.cardH.vel, float64(cfg.CardRect.H), dt, morphTrackStiffness, morphTrackDamping)
	e.cardR.val, e.cardR.vel = stepSpring(e.cardR.val, e.cardR.vel, cr, dt, morphTrackStiffness, morphTrackDamping)
	e.anchorW.val, e.anchorW.vel = stepSpring(e.anchorW.val, e.anchorW.vel, float64(cfg.AnchorRect.W), dt, morphTrackStiffness, morphTrackDamping)
	e.anchorH.val, e.anchorH.vel = stepSpring(e.anchorH.val, e.anchorH.vel, float64(cfg.AnchorRect.H), dt, morphTrackStiffness, morphTrackDamping)
}

func (e *popMotion) trackingConverged(cfg morphConfig) bool {
	acx := float64(cfg.AnchorRect.X + cfg.AnchorRect.W*0.5)
	acy := float64(cfg.AnchorRect.Y + cfg.AnchorRect.H*0.5)
	ccx := float64(cfg.CardRect.X + cfg.CardRect.W*0.5)
	ccy := float64(cfg.CardRect.Y + cfg.CardRect.H*0.5)
	cr := clampCardRadius64(cfg.CardRadius, cfg.CardRect.W, cfg.CardRect.H)
	return springNear(e.relCardCX, ccx-acx, morphPxPosEps, morphPxVelEps) &&
		springNear(e.relCardCY, ccy-acy, morphPxPosEps, morphPxVelEps) &&
		springNear(e.cardW, float64(cfg.CardRect.W), morphPxPosEps, morphPxVelEps) &&
		springNear(e.cardH, float64(cfg.CardRect.H), morphPxPosEps, morphPxVelEps) &&
		springNear(e.cardR, cr, morphPxPosEps, morphPxVelEps) &&
		springNear(e.anchorW, float64(cfg.AnchorRect.W), morphPxPosEps, morphPxVelEps) &&
		springNear(e.anchorH, float64(cfg.AnchorRect.H), morphPxPosEps, morphPxVelEps)
}

func (e *popMotion) kickOpenImpulses(cfg morphConfig) {
	dy := e.relCardCY.val
	absDY := math.Abs(dy)
	if absDY > 1e-3 {
		ampY := math.Copysign(min(1.0, absDY/30.0)*23.0+0.124*absDY, dy)
		e.dipY.impulseTo(ampY, morphDipOmega)
	}
	if cfg.ExternalTrigger {
		e.dropTug.impulseTo(1.0, morphTugOmega)
	}
}

func (e *popMotion) kickCloseImpulses(cfg morphConfig) {
	progress := morphClamp01_64(e.openP.val)
	curDX := e.relCardCX.val * progress
	curDY := e.relCardCY.val * progress
	dist := math.Hypot(curDX, curDY)
	if dist > 1e-3 {
		dipMag := min(0.21*dist, 22.0)
		e.dipX.impulseTo(dipMag*(curDX/dist), morphDipOmega)
		e.dipY.impulseTo(dipMag*(curDY/dist), morphDipOmega)
		if cfg.ExternalTrigger {
			e.dropTug.impulseTo(-0.75*progress, morphTugOmega)
		} else {
			e.dropTug.impulseTo(-1.0*progress, morphTugOmega)
		}
	}
}

// initOpeningChannels 在首开几何就绪（含 PopoverBase 延迟布局次帧）时初始化所有物理与光学通道。
func (e *popMotion) initOpeningChannels(cfg morphConfig) {
	e.snapTracking(cfg)
	e.geomReady = true
	e.phaseElapsed = 0
	e.openP = springChannel{}
	e.cornerP = springChannel{}
	e.dipX = impulseChannel{}
	e.dipY = impulseChannel{}
	e.dropTug = impulseChannel{}
	hovered := cfg.AnchorHovered || e.pendingHover
	e.pendingHover = false
	if cfg.ReduceMotion {
		e.reduceP = 0
		e.openP = springChannel{val: 1}
		e.cornerP = springChannel{val: 1}
		e.cornerDelay = 0
		e.contentReveal = springChannel{}
		e.contentBlur = springChannel{}
		e.glyphOpacity = springChannel{val: 1}
		e.glyphBlur = springChannel{}
		e.glassAlpha = springChannel{}
		e.hoverAlpha = springChannel{}
		return
	}
	e.cornerDelay = morphCornerLagSec
	e.contentReveal = springChannel{}
	e.contentBlur = springChannel{val: 4, vel: 20}
	e.glyphOpacity = springChannel{val: 1}
	e.glyphBlur = springChannel{}
	if cfg.HasGlass {
		e.glassAlpha = springChannel{val: 1}
	} else {
		e.glassAlpha = springChannel{}
	}
	if cfg.HasGlass && hovered {
		e.hoverAlpha = springChannel{val: 1}
	} else {
		e.hoverAlpha = springChannel{}
	}
	e.kickOpenImpulses(cfg)
}

func (e *popMotion) update(now time.Time, cfg morphConfig) morphFrame {
	sameInputs := e.hasLastCfg && morphConfigEqual(e.lastCfg, cfg)
	if e.hasLastNow && now.Equal(e.lastNow) && sameInputs {
		return e.lastFrame
	}

	dt := 0.0
	if e.hasLastNow && now.After(e.lastNow) {
		dt = now.Sub(e.lastNow).Seconds()
	}

	validAnchor := cfg.AnchorRect.W > 0 && cfg.AnchorRect.H > 0
	validCard := cfg.CardRect.W > 0 && cfg.CardRect.H > 0

	if e.phase == popClosed {
		if !cfg.Open {
			e.resetToClosed(cfg)
			e.reduceMotion = cfg.ReduceMotion
			e.lastNow, e.hasLastNow = now, true
			e.lastCfg, e.hasLastCfg = cfg, true
			e.lastFrame = e.evalFrame(cfg)
			return e.lastFrame
		}

		e.phase = popOpening
		e.targetOpen = true
		e.reduceMotion = cfg.ReduceMotion
		e.phaseElapsed = 0
		if !validCard || !validAnchor {
			e.geomReady = false
			e.pendingHover = cfg.AnchorHovered
			e.hasLastNow = false
			e.lastCfg, e.hasLastCfg = cfg, true
			e.lastFrame = morphFrame{Phase: popOpening, ReduceMotion: e.reduceMotion, ExternalTrigger: cfg.ExternalTrigger}
			return e.lastFrame
		}

		e.initOpeningChannels(cfg)
		e.lastNow, e.hasLastNow = now, true
		e.lastCfg, e.hasLastCfg = cfg, true
		e.lastFrame = e.evalFrame(cfg)
		return e.lastFrame
	}

	if !e.geomReady {
		if !cfg.Open {
			e.resetToClosed(cfg)
			e.reduceMotion = cfg.ReduceMotion
			e.lastNow, e.hasLastNow = now, true
			e.lastCfg, e.hasLastCfg = cfg, true
			e.lastFrame = e.evalFrame(cfg)
			return e.lastFrame
		}
		if validCard && validAnchor {
			e.reduceMotion = cfg.ReduceMotion
			e.initOpeningChannels(cfg)
			dt = 0
		} else {
			if cfg.AnchorHovered {
				e.pendingHover = true
			}
			e.lastCfg, e.hasLastCfg = cfg, true
			e.lastFrame = morphFrame{Phase: e.phase, ReduceMotion: e.reduceMotion, ExternalTrigger: cfg.ExternalTrigger}
			return e.lastFrame
		}
	}

	wasPhase := e.phase

	if cfg.ReduceMotion != e.reduceMotion {
		e.reduceMotion = cfg.ReduceMotion
		e.phaseElapsed = 0
		if e.reduceMotion {
			e.reduceP = morphClamp01_64(e.contentReveal.val)
			e.dipX = impulseChannel{}
			e.dipY = impulseChannel{}
			e.dropTug = impulseChannel{}
			e.contentBlur = springChannel{}
			e.glyphBlur = springChannel{}
			e.hoverAlpha = springChannel{}
			e.openP = springChannel{val: 1}
			e.cornerP = springChannel{val: 1}
			if validCard && validAnchor {
				e.snapTracking(cfg)
			}
		}
	}

	if cfg.Open != e.targetOpen {
		e.targetOpen = cfg.Open
		e.phaseElapsed = 0
		if e.targetOpen {
			e.phase = popOpening
			if !e.reduceMotion {
				if e.cornerP.val <= 0.001 && math.Abs(e.cornerP.vel) <= 0.01 {
					e.cornerDelay = morphCornerLagSec
				} else {
					e.cornerDelay = 0
				}
				e.kickOpenImpulses(cfg)
			}
		} else {
			if e.reduceMotion && e.reduceP <= 0.0 {
				e.resetToClosed(cfg)
			} else {
				e.phase = popClosing
				if !e.reduceMotion {
					e.cornerDelay = 0
					e.kickCloseImpulses(cfg)
				}
			}
		}
	}

	if e.phase == popOpen {
		if validCard && validAnchor {
			e.snapTracking(cfg)
		}
	} else if dt > 0 && !(wasPhase == popOpen && e.phase == popClosing) {
		// 从 Open 稳态首次触发收起时忽略稳态空闲间隔 dt，避免跳过整段收起动效。
		if e.reduceMotion {
			e.phaseElapsed += dt
			if e.targetOpen {
				e.reduceP = min(1.0, e.reduceP+dt/morphReduceFadeSec)
			} else {
				e.reduceP = max(0.0, e.reduceP-dt/morphReduceFadeSec)
			}
			alpha := morphSmoothstep64(0, 1, e.reduceP)
			e.contentReveal.val = alpha
			e.glassAlpha.val = alpha
			if cfg.ExternalTrigger {
				e.glyphOpacity.val = 1
			} else {
				e.glyphOpacity.val = 1 - alpha
			}
			if validCard && validAnchor {
				e.snapTracking(cfg)
			}
			if e.targetOpen && (e.reduceP >= 1.0 || e.phaseElapsed >= morphMaxAnimSec) {
				e.settleOpen(cfg)
			} else if !e.targetOpen && (e.reduceP <= 0.0 || e.phaseElapsed >= morphMaxAnimSec) {
				e.resetToClosed(cfg)
			}
		} else {
			// 大跨度 dt（如 1s）按 16ms 切片步进以维持状态门控与闭末尾无回弹特性一致，同时上限为 1.2s 安全封顶。
			remaining := min(dt, morphMaxAnimSec)
			for remaining > 0 {
				stepDt := min(remaining, 0.016)
				remaining -= stepDt
				e.phaseElapsed += stepDt
				if validCard && validAnchor {
					e.stepTracking(stepDt, cfg)
				}
				e.stepPhysicsAndOptics(stepDt, cfg)
				if e.checkConverged(cfg) || e.phaseElapsed >= morphMaxAnimSec {
					if e.targetOpen {
						e.settleOpen(cfg)
					} else {
						e.resetToClosed(cfg)
					}
					break
				}
			}
		}
	}

	e.lastNow, e.hasLastNow = now, true
	e.lastCfg, e.hasLastCfg = cfg, true
	e.lastFrame = e.evalFrame(cfg)
	return e.lastFrame
}

func (e *popMotion) stepPhysicsAndOptics(dt float64, cfg morphConfig) {
	if e.targetOpen {
		e.openP.val, e.openP.vel = stepSpring(e.openP.val, e.openP.vel, 1.0, dt, morphOpenStiffness, morphOpenDamping)
		if e.cornerDelay > 0 {
			use := min(dt, e.cornerDelay)
			e.cornerDelay -= use
			rem := dt - use
			if rem > 0 {
				e.cornerP.val, e.cornerP.vel = stepSpring(e.cornerP.val, e.cornerP.vel, 1.0, rem, morphCornerOpenStiff, morphCornerOpenDamp)
			}
		} else {
			e.cornerP.val, e.cornerP.vel = stepSpring(e.cornerP.val, e.cornerP.vel, 1.0, dt, morphCornerOpenStiff, morphCornerOpenDamp)
		}
	} else {
		e.cornerDelay = 0
		damping := morphCloseDamping
		if e.openP.val < 0.28 && e.openP.vel <= 0 {
			tail := morphSmoothstep64(0.28, 0.12, e.openP.val)
			damping = morphCloseDamping + (morphCloseTailDamping-morphCloseDamping)*tail
		}
		e.openP.val, e.openP.vel = stepSpring(e.openP.val, e.openP.vel, 0.0, dt, morphCloseStiffness, damping)
		if e.openP.val < 0 {
			e.openP.val = 0
			e.openP.vel = 0
		}
		e.cornerP.val, e.cornerP.vel = stepSpring(e.cornerP.val, e.cornerP.vel, 0.0, dt, morphCornerCloseStiff, morphCornerCloseDamp)
		if e.cornerP.val < 0 {
			e.cornerP.val = 0
			e.cornerP.vel = 0
		}
	}

	e.dipX.step(dt, morphDipOmega)
	e.dipY.step(dt, morphDipOmega)
	e.dropTug.step(dt, morphTugOmega)

	if e.targetOpen {
		e.contentReveal.val, e.contentReveal.vel = stepSpring(e.contentReveal.val, e.contentReveal.vel, 1.0, dt, 360.0, 0.95)
		e.contentBlur.val, e.contentBlur.vel = stepSpring(e.contentBlur.val, e.contentBlur.vel, 0.0, dt, 280.0, 1.0)
	} else {
		e.contentReveal.val, e.contentReveal.vel = stepSpring(e.contentReveal.val, e.contentReveal.vel, 0.0, dt, 1400.0, 1.0)
		blurTarget := 0.0
		if e.contentReveal.val > 0.02 {
			blurTarget = 8.0
		}
		e.contentBlur.val, e.contentBlur.vel = stepSpring(e.contentBlur.val, e.contentBlur.vel, blurTarget, dt, 1200.0, 1.0)
	}

	if cfg.ExternalTrigger {
		e.glyphOpacity.val, e.glyphOpacity.vel = stepSpring(e.glyphOpacity.val, e.glyphOpacity.vel, 1.0, dt, 600.0, 1.0)
		e.glyphBlur.val, e.glyphBlur.vel = stepSpring(e.glyphBlur.val, e.glyphBlur.vel, 0.0, dt, 600.0, 1.0)
	} else if e.targetOpen {
		e.glyphOpacity.val, e.glyphOpacity.vel = stepSpring(e.glyphOpacity.val, e.glyphOpacity.vel, 0.0, dt, 1600.0, 1.0)
		gBlurTarget := 0.0
		if e.glyphOpacity.val > 0.02 {
			gBlurTarget = 4.0
		}
		e.glyphBlur.val, e.glyphBlur.vel = stepSpring(e.glyphBlur.val, e.glyphBlur.vel, gBlurTarget, dt, 1200.0, 1.0)
	} else {
		e.glyphOpacity.val, e.glyphOpacity.vel = stepSpring(e.glyphOpacity.val, e.glyphOpacity.vel, 1.0, dt, 220.0, 0.95)
		e.glyphBlur.val, e.glyphBlur.vel = stepSpring(e.glyphBlur.val, e.glyphBlur.vel, 0.0, dt, 400.0, 1.0)
	}

	glassTarget := 1.0
	if !cfg.HasGlass && !e.targetOpen && e.openP.val <= 0.35 {
		glassTarget = 0.0
	}
	glassStiff := 1225.0
	if glassTarget == 0 {
		glassStiff = 600.0
	}
	e.glassAlpha.val, e.glassAlpha.vel = stepSpring(e.glassAlpha.val, e.glassAlpha.vel, glassTarget, dt, glassStiff, 1.0)

	hoverTarget := 0.0
	hoverStiff := 320.0
	if cfg.HasGlass && !e.targetOpen && cfg.AnchorHovered {
		hoverTarget = 1.0
		hoverStiff = 400.0
	}
	e.hoverAlpha.val, e.hoverAlpha.vel = stepSpring(e.hoverAlpha.val, e.hoverAlpha.vel, hoverTarget, dt, hoverStiff, 1.0)
}

func (e *popMotion) checkConverged(cfg morphConfig) bool {
	if e.cornerDelay > 0 {
		return false
	}
	targetP := 0.0
	glyphTarget := 1.0
	glassTarget := 0.0
	hoverTarget := 0.0
	if e.targetOpen {
		targetP = 1.0
		if !cfg.ExternalTrigger {
			glyphTarget = 0.0
		}
		glassTarget = 1.0
	} else {
		if cfg.HasGlass {
			glassTarget = 1.0
			if cfg.AnchorHovered {
				hoverTarget = 1.0
			}
		}
	}

	if !springNear(e.openP, targetP, morphNormPosEps, morphNormVelEps) ||
		!springNear(e.cornerP, targetP, morphNormPosEps, morphNormVelEps) ||
		!e.dipX.settled() || !e.dipY.settled() || !e.dropTug.settledNorm() ||
		!springNear(e.contentReveal, targetP, morphNormPosEps, morphNormVelEps) ||
		!springNear(e.contentBlur, 0.0, morphPxPosEps, morphPxVelEps) ||
		!springNear(e.glyphOpacity, glyphTarget, morphNormPosEps, morphNormVelEps) ||
		!springNear(e.glyphBlur, 0.0, morphPxPosEps, morphPxVelEps) ||
		!springNear(e.glassAlpha, glassTarget, morphNormPosEps, morphNormVelEps) ||
		!springNear(e.hoverAlpha, hoverTarget, morphNormPosEps, morphNormVelEps) {
		return false
	}

	if cfg.CardRect.W > 0 && cfg.CardRect.H > 0 && cfg.AnchorRect.W > 0 && cfg.AnchorRect.H > 0 {
		return e.trackingConverged(cfg)
	}
	return true
}

// evalFrame 为展开与收起共用的唯一参数化几何求值函数，确保任何时刻被打断时位置、尺寸、圆角与光学全连续。
func (e *popMotion) evalFrame(cfg morphConfig) morphFrame {
	anchorCX := cfg.AnchorRect.X + cfg.AnchorRect.W*0.5
	anchorCY := cfg.AnchorRect.Y + cfg.AnchorRect.H*0.5
	anchorW := max(float32(0), float32(e.anchorW.val))
	anchorH := max(float32(0), float32(e.anchorH.val))
	if !e.geomReady {
		anchorW = max(float32(0), cfg.AnchorRect.W)
		anchorH = max(float32(0), cfg.AnchorRect.H)
	}
	anchorRect := ui.Rect{X: anchorCX - anchorW*0.5, Y: anchorCY - anchorH*0.5, W: anchorW, H: anchorH}
	anchorR := resolveMorphAnchorRadius(cfg.AnchorRadius, anchorW, anchorH)

	cardW := max(float32(0), float32(e.cardW.val))
	cardH := max(float32(0), float32(e.cardH.val))
	cardCX := anchorCX + float32(e.relCardCX.val)
	cardCY := anchorCY + float32(e.relCardCY.val)
	cardR := float32(e.cardR.val)
	if !e.geomReady {
		cardW = max(float32(0), cfg.CardRect.W)
		cardH = max(float32(0), cfg.CardRect.H)
		cardCX = cfg.CardRect.X + cardW*0.5
		cardCY = cfg.CardRect.Y + cardH*0.5
		cardR = float32(clampCardRadius64(cfg.CardRadius, cardW, cardH))
	}
	cardR = morphClamp32(cardR, 0, min(cardW, cardH)*0.5)
	cardRect := ui.Rect{X: cardCX - cardW*0.5, Y: cardCY - cardH*0.5, W: cardW, H: cardH}

	if e.phase == popClosed {
		return morphFrame{
			Phase:           popClosed,
			Visible:         false,
			Settled:         false,
			ReduceMotion:    e.reduceMotion,
			ExternalTrigger: cfg.ExternalTrigger,
			Drop:            anchorRect,
			DropR:           anchorR,
			ContentZoom:     1,
			GlyphCenter:     ui.Point{X: anchorCX, Y: anchorCY},
			GlyphScaleX:     1,
			GlyphScaleY:     1,
			GlyphOpacity:    1,
			GlassAlpha:      morphClamp01(float32(e.glassAlpha.val)),
			DropFillAlpha:   1,
			HoverAlpha:      morphClamp01(float32(e.hoverAlpha.val)),
			AnchorRect:      anchorRect,
			CardRect:        cardRect,
			CardRadius:      cardR,
		}
	}

	if e.reduceMotion {
		alpha := morphClamp01(float32(e.contentReveal.val))
		glyphOp := morphClamp01(float32(e.glyphOpacity.val))
		return morphFrame{
			Phase:           e.phase,
			Visible:         true,
			Settled:         e.phase == popOpen,
			ReduceMotion:    true,
			ExternalTrigger: cfg.ExternalTrigger,
			Platter:         cardRect,
			PlatterR:        cardR,
			StyleMix:        1,
			ContentZoom:     1,
			ContentReveal:   alpha,
			GlyphCenter:     ui.Point{X: anchorCX, Y: anchorCY},
			GlyphScaleX:     1,
			GlyphScaleY:     1,
			GlyphOpacity:    glyphOp,
			GlassAlpha:      morphClamp01(float32(e.glassAlpha.val)),
			OpenP:           1,
			CornerP:         1,
			AnchorRect:      anchorRect,
			CardRect:        cardRect,
			CardRadius:      cardR,
		}
	}

	if cardW <= 0.01 || cardH <= 0.01 || anchorW <= 0.01 || anchorH <= 0.01 {
		return morphFrame{
			Phase:           e.phase,
			ReduceMotion:    e.reduceMotion,
			ExternalTrigger: cfg.ExternalTrigger,
			AnchorRect:      anchorRect,
			CardRect:        cardRect,
			CardRadius:      cardR,
		}
	}

	p := max(float32(0), float32(e.openP.val))
	u := morphClamp01(p)
	cP := max(float32(0), float32(e.cornerP.val))
	dipX := float32(e.dipX.val)
	dipY := float32(e.dipY.val)
	tug := float32(e.dropTug.val)

	anchorShortest := min(anchorW, anchorH)
	anchorLongest := max(anchorW, anchorH)
	beyondW := max(float32(0), anchorW-anchorH)
	beyondH := max(float32(0), anchorH-anchorW)

	// 兼容竖长与横宽面板：以短边作初始等比种子，沿 u 平滑展开到 (cardW, cardH)
	cardShortest := min(cardW, cardH)
	seedScale := float32(morphSeedRatio) * anchorShortest / cardShortest
	scale := seedScale + (1-seedScale)*p
	unscaledW := cardShortest + (cardW-cardShortest)*u
	unscaledH := cardShortest + (cardH-cardShortest)*u
	beyondWeight := 1 - u

	platterW := max(float32(0), unscaledW*scale+beyondW*beyondWeight)
	platterH := max(float32(0), unscaledH*scale+beyondH*beyondWeight)
	platterCX := anchorCX + (cardCX-anchorCX)*p + dipX
	platterCY := anchorCY + (cardCY-anchorCY)*p + dipY
	platter := ui.Rect{X: platterCX - platterW*0.5, Y: platterCY - platterH*0.5, W: platterW, H: platterH}

	cornerWeight := max(float32(0), 1-morphClamp01(cP))
	corners := cardR + max(cardShortest*0.5-cardR, cardShortest*morphCornerArcFactor)*cornerWeight
	unscaledMin := min(unscaledW, unscaledH)
	platterR := min(max(float32(0), min(unscaledMin*0.5, corners)*scale), platterW*0.5, platterH*0.5)

	baseBlendK := cfg.BlendK
	if baseBlendK <= 0 {
		baseBlendK = morphDefaultBlendK
	}

	dxAC, dyAC := cardCX-anchorCX, cardCY-anchorCY
	distAC := float32(math.Hypot(float64(dxAC), float64(dyAC)))
	var dirX, dirY float32
	if distAC > 1e-4 {
		dirX, dirY = dxAC/distAC, dyAC/distAC
	}

	var drop ui.Rect
	var dropR, merge float32
	if cfg.ExternalTrigger {
		posTug := max(tug, float32(0))
		negTug := min(tug, float32(0))
		disp := min(float32(22), distAC*0.22)*posTug + min(float32(19), distAC*0.25)*negTug
		stretchW := 1 + (0.1*morphAbs32(dirX)-0.05*morphAbs32(dirY))*posTug
		stretchH := 1 + (0.1*morphAbs32(dirY)-0.05*morphAbs32(dirX))*posTug
		dropW := max(float32(0), anchorW*stretchW)
		dropH := max(float32(0), anchorH*stretchH)
		dropCX := anchorCX + dirX*disp
		dropCY := anchorCY + dirY*disp

		if !cfg.HasGlass {
			absorb := morphSmoothstep(0.32, 0.70, u)
			if absorb >= 1 {
				dropW, dropH, dropR, merge = 0, 0, 0, 0
				drop = ui.Rect{}
			} else {
				scaleDrop := 1 - absorb
				dropW *= scaleDrop
				dropH *= scaleDrop
				// 外部裸触发器（如阅读器顶栏）在 [0.32, 0.70] 内缩收到 0 并吸入面板近端，不留 1.0x 玻璃残影。
				insetX := min(platter.W*0.5, max(platterR*0.5, float32(4)))
				insetY := min(platter.H*0.5, max(platterR*0.5, float32(4)))
				nearX := morphClamp32(anchorCX, platter.X+insetX, platter.X+platter.W-insetX)
				nearY := morphClamp32(anchorCY, platter.Y+insetY, platter.Y+platter.H-insetY)
				dropCX += (nearX - dropCX) * absorb
				dropCY += (nearY - dropCY) * absorb
				drop = ui.Rect{X: dropCX - dropW*0.5, Y: dropCY - dropH*0.5, W: dropW, H: dropH}
				dropR = min(anchorR*min(stretchW, stretchH)*scaleDrop, min(dropW, dropH)*0.5)

				platterInDrop := morphContainMargin(platter, platterR, drop, dropR)
				dropInPlatter := morphContainMargin(drop, dropR, platter, platterR)
				emerge := morphSmoothstep(0, 16, -platterInDrop)
				sink := 1 - morphSmoothstep(0, 16, dropInPlatter)
				pinch := 1 - absorb
				merge = baseBlendK * emerge * sink * pinch
			}
		} else {
			drop = ui.Rect{X: dropCX - dropW*0.5, Y: dropCY - dropH*0.5, W: dropW, H: dropH}
			dropR = min(anchorR*min(stretchW, stretchH), min(dropW, dropH)*0.5)

			platterInDrop := morphContainMargin(platter, platterR, drop, dropR)
			emerge := morphSmoothstep(0, 16, -platterInDrop)
			pinch := 1 - morphSmoothstep(0.38, 0.68, u)
			merge = baseBlendK * emerge * pinch
		}
	} else {
		overlapBlendK := baseBlendK
		if cfg.BlendK <= 0 {
			overlapBlendK = 56.0
		}
		room := anchorLongest*0.125 + morphDefaultBlendK + morphMergeFadeDepth
		sunkX := anchorCX + (cardCX-anchorCX)*morphDropShareRatio
		sunkY := anchorCY + (cardCY-anchorCY)*morphDropShareRatio
		targetDropX := cardCX
		if cardW > 2*room {
			targetDropX = morphClamp32(sunkX, cardRect.X+room, cardRect.X+cardW-room)
		}
		targetDropY := cardCY
		if cardH > 2*room {
			targetDropY = morphClamp32(sunkY, cardRect.Y+room, cardRect.Y+cardH-room)
		}

		dropScale := 1 + (morphDropShareRatio-1)*u
		dropW := max(float32(0), anchorW*dropScale)
		dropH := max(float32(0), anchorH*dropScale)
		overshoot := min(float32(19), distAC*0.25) * tug
		tether := morphSmoothstep(0.05, 0.45, u) * 0.40
		dropCX := anchorCX + (targetDropX-anchorCX)*u + dirX*overshoot + dipX*tether
		dropCY := anchorCY + (targetDropY-anchorCY)*u + dirY*overshoot + dipY*tether
		drop = ui.Rect{X: dropCX - dropW*0.5, Y: dropCY - dropH*0.5, W: dropW, H: dropH}
		endDropR := min(dropW, dropH) * 0.5
		dropR = min(anchorR+(endDropR-anchorR)*u, endDropR)

		platterInDrop := morphContainMargin(platter, platterR, drop, dropR)
		dropInPlatter := morphContainMargin(drop, dropR, platter, platterR)
		emerge := morphSmoothstep(0, 16, -platterInDrop)
		sink := 1 - morphSmoothstep(0, 16, dropInPlatter)
		tailFade := 1 - morphSmoothstep(0.92, 1.0, u)
		merge = overlapBlendK * emerge * sink * tailFade
	}

	var containMargin float32
	if drop.W > 0 && drop.H > 0 {
		containMargin = max(
			morphContainMargin(platter, platterR, drop, dropR),
			morphContainMargin(drop, dropR, platter, platterR),
		)
	}

	contentZoom := max(float32(0.01), max(platterW/cardW, platterH/cardH))
	contentDX := platterCX - cardCX
	contentDY := platterCY - cardCY

	gs := min(drop.W/anchorW, drop.H/anchorH)
	dropFillAlpha := 1 - u
	if cfg.ExternalTrigger {
		dropFillAlpha = 1
	}

	return morphFrame{
		Phase:           e.phase,
		Visible:         true,
		Settled:         e.phase == popOpen,
		ReduceMotion:    e.reduceMotion,
		ExternalTrigger: cfg.ExternalTrigger,
		Platter:         platter,
		PlatterR:        platterR,
		Drop:            drop,
		DropR:           dropR,
		Merge:           merge,
		StyleMix:        u,
		ContentZoom:     contentZoom,
		ContentDX:       contentDX,
		ContentDY:       contentDY,
		ContentReveal:   morphClamp01(float32(e.contentReveal.val)),
		ContentBlur:     max(float32(0), float32(e.contentBlur.val)),
		GlyphCenter:     ui.Point{X: drop.X + drop.W*0.5, Y: drop.Y + drop.H*0.5},
		GlyphScaleX:     gs,
		GlyphScaleY:     gs,
		GlyphOpacity:    morphClamp01(float32(e.glyphOpacity.val)),
		GlyphBlur:       max(float32(0), float32(e.glyphBlur.val)),
		GlassAlpha:      morphClamp01(float32(e.glassAlpha.val)),
		DropFillAlpha:   dropFillAlpha,
		HoverAlpha:      morphClamp01(float32(e.hoverAlpha.val)),
		OpenP:           float32(e.openP.val),
		CornerP:         float32(e.cornerP.val),
		ContainMargin:   containMargin,
		AnchorRect:      anchorRect,
		CardRect:        cardRect,
		CardRadius:      cardR,
	}
}

func morphConfigEqual(a, b morphConfig) bool {
	return a.Open == b.Open &&
		a.AnchorRect == b.AnchorRect &&
		a.AnchorRadius == b.AnchorRadius &&
		a.CardRect == b.CardRect &&
		a.CardRadius == b.CardRadius &&
		a.HasGlass == b.HasGlass &&
		a.ExternalTrigger == b.ExternalTrigger &&
		a.AnchorHovered == b.AnchorHovered &&
		a.ReduceMotion == b.ReduceMotion &&
		a.BlendK == b.BlendK
}

func springNear(ch springChannel, target, posEps, velEps float64) bool {
	return math.Abs(ch.val-target) < posEps && math.Abs(ch.vel) < velEps
}

func resolveMorphAnchorRadius(r, w, h float32) float32 {
	half := min(w, h) * 0.5
	if half <= 0 {
		return 0
	}
	if r <= 0 {
		return half
	}
	return min(r, half)
}

func clampCardRadius64(r, w, h float32) float64 {
	half := float64(min(w, h)) * 0.5
	if half <= 0 {
		return 0
	}
	return min(max(float64(r), 0.0), half)
}

func morphClamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func morphClamp32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func morphAbs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func morphClamp01_64(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func morphSmoothstep64(edge0, edge1, x float64) float64 {
	if edge1 <= edge0 {
		if x >= edge1 {
			return 1
		}
		return 0
	}
	t := morphClamp01_64((x - edge0) / (edge1 - edge0))
	return t * t * (3 - 2*t)
}
