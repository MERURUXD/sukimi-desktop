import AppKit
import QuartzCore

/// 材质随系统辅助设置变化：降低透明度或系统低于 26 时用实色，增加对比度时加描边。
struct Material: Equatable {
    var glass: Bool
    var contrast: Bool
    var reduceMotion: Bool

    @MainActor static var current: Material {
        let ws = NSWorkspace.shared
        var glass = !ws.accessibilityDisplayShouldReduceTransparency
        if #unavailable(macOS 26.0) { glass = false }
        return Material(glass: glass, contrast: ws.accessibilityDisplayShouldIncreaseContrast,
                        reduceMotion: ws.accessibilityDisplayShouldReduceMotion)
    }
}

class Flipped: NSView {
    override var isFlipped: Bool { true }

    override init(frame: NSRect) {
        super.init(frame: frame)
        wantsLayer = true
    }

    required init?(coder: NSCoder) { fatalError() }
}

/// 只画文字与图标的一层，内容变了才重画；位移和淡入淡出交给 Core Animation，不触发重画。
final class Ink: Flipped {
    var content: Content? { didSet { if content != oldValue { needsDisplay = true } } }

    override init(frame: NSRect) {
        super.init(frame: frame)
        layerContentsRedrawPolicy = .onSetNeedsDisplay
        layerContentsPlacement = .center
    }

    required init?(coder: NSCoder) { fatalError() }

    override func setFrameSize(_ newSize: NSSize) {
        if newSize != frame.size { needsDisplay = true }
        super.setFrameSize(newSize)
    }

    override func draw(_ dirtyRect: NSRect) {
        guard let content, let ctx = NSGraphicsContext.current?.cgContext else { return }
        switch content {
        case .label(let l): Paint.label(l, in: bounds, ctx: ctx)
        case .segment(let o, let sel): Paint.segment(o, selected: sel, in: bounds)
        case .swatches(let list, let sel, let ring): Paint.swatches(list, selected: sel, ring: ring, in: bounds, ctx: ctx)
        case .tools(let t): Paint.tools(t, ctx: ctx)
        case .track(let t): Paint.counter(t)
        case .lens(let l): Paint.lens(l, in: bounds, ctx: ctx)
        case .ruler: break
        }
    }
}

/// 一块：底下是玻璃或实色，上面是 deco（要单独动的图层：分段指示条、页段、刻度）与 Ink。
/// 不把内容放进玻璃的 contentView：那里会被拉满，页轨的指针也要伸出块外。
final class Block: Flipped {
    let key: String
    private(set) var spec: Spec
    private var surface: NSView?
    private var surfaceKind: Fill?
    private var surfaceMaterial: Material?
    let deco = Flipped()
    let ink = Ink()
    private var indicator: CALayer?
    private var bars: [String: CALayer] = [:]
    private(set) var rulerLayers: RulerLayers?
    var exiting = false

    init(_ spec: Spec) {
        key = spec.key
        self.spec = spec
        super.init(frame: spec.frame)
        for v in [deco, ink] {
            v.frame = bounds
            v.autoresizingMask = [.width, .height]
            addSubview(v)
        }
    }

    required init?(coder: NSCoder) { fatalError() }

    /// 只更新外观；位置与透明度由 ConsoleView 统一动画。
    func update(_ spec: Spec, material: Material, animated: Bool) {
        let old = self.spec
        self.spec = spec
        if surfaceKind != spec.fill || surfaceMaterial != material || surface == nil { rebuildSurface(material) }
        ink.content = spec.content
        ink.layer?.cornerRadius = spec.radius
        ink.layer?.borderWidth = material.contrast ? 1 : 0
        ink.layer?.borderColor = RGBA.white(0.55).cg
        switch spec.content {
        case .segment(let options, let sel):
            updateIndicator(options.count, sel, animated: animated && old.content != spec.content && indicator != nil, material)
        case .track(let t):
            updateTrack(t, animated: animated, reshaped: old.content.trackShape != spec.content.trackShape)
        case .lens(let l):
            ink.layer?.borderWidth = l.ring != nil ? 1 : (material.contrast ? 1 : 0)
            ink.layer?.borderColor = (l.ring ?? .white(0.55)).cg
        case .ruler(let r):
            if rulerLayers == nil { rulerLayers = RulerLayers(host: deco.layer!) }
            rulerLayers?.update(r, bounds: bounds, animated: animated && !r.dragging, reduceMotion: material.reduceMotion)
        default: break
        }
    }

    private func rebuildSurface(_ material: Material) {
        surface?.removeFromSuperview()
        surfaceKind = spec.fill
        surfaceMaterial = material
        let v: NSView
        switch spec.fill {
        case .glass where material.glass:
            if #available(macOS 26.0, *) {
                let g = NSGlassEffectView(frame: bounds)
                g.cornerRadius = spec.radius
                v = g
            } else {
                v = solid(.hex(0x1C1C1E))
            }
        case .glass:
            v = solid(.hex(0x1C1C1E))
        case .solid(let c):
            v = solid(c)
        }
        v.frame = bounds
        v.autoresizingMask = [.width, .height]
        addSubview(v, positioned: .below, relativeTo: deco)
        surface = v
    }

    private func solid(_ c: RGBA) -> NSView {
        let v = Flipped(frame: bounds)
        v.layer?.backgroundColor = c.cg
        v.layer?.cornerRadius = spec.radius
        return v
    }

    private func updateIndicator(_ n: Int, _ sel: Int, animated: Bool, _ m: Material) {
        let iw = (bounds.width - 4) / CGFloat(n)
        let frame = CGRect(x: 2 + CGFloat(max(sel, 0)) * iw, y: 2, width: iw, height: 22)
        let layer = indicator ?? {
            let l = CALayer()
            l.backgroundColor = RGBA.white(0.26).cg
            l.cornerRadius = 4
            // 顶边一道细高光
            let hi = CALayer()
            hi.backgroundColor = RGBA.white(0.45).cg
            l.addSublayer(hi)
            deco.layer?.addSublayer(l)
            indicator = l
            return l
        }()
        let from = layer.position
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        layer.frame = frame
        layer.sublayers?.first?.frame = CGRect(x: 4, y: 0, width: max(iw - 8, 0), height: 0.5)
        CATransaction.commit()
        guard animated, !m.reduceMotion else { return }
        // 选中指示带一点回弹地滑过去
        let a = CASpringAnimation(keyPath: "position.x")
        a.fromValue = from.x
        a.toValue = layer.position.x
        a.mass = 1
        a.stiffness = 320
        a.damping = 22
        a.duration = a.settlingDuration
        layer.add(a, forKey: "slide")
    }

    private func updateTrack(_ t: Track, animated: Bool, reshaped: Bool) {
        var all = t.bars + t.dots
        if let n = t.needle { all.append(n) }
        let keys = Set(all.map(\.key))
        for (k, l) in bars where !keys.contains(k) {
            l.removeFromSuperlayer()
            bars[k] = nil
        }
        CATransaction.begin()
        // 换话时页数变了，整轨直接换，不让页段飞来飞去
        CATransaction.setDisableActions(!animated || reshaped)
        CATransaction.setAnimationDuration(0.16)
        CATransaction.setAnimationTimingFunction(Motion.ease)
        for b in all {
            let l = bars[b.key] ?? {
                let l = CALayer()
                l.actions = b.key == "needle" ? ["position": NSNull(), "bounds": NSNull()] : nil
                deco.layer?.addSublayer(l)
                bars[b.key] = l
                return l
            }()
            l.frame = b.rect
            l.cornerRadius = b.radius
            l.backgroundColor = b.color.cg
            l.borderWidth = b.outline == nil ? 0 : 1
            l.borderColor = (b.outline ?? .clear).cg
        }
        CATransaction.commit()
    }
}

private extension Content {
    /// 页轨的「形状」：页数与书签数没变时才逐段过渡。
    var trackShape: Int? {
        guard case .track(let t) = self else { return nil }
        return t.bars.count
    }
}

/// 刻度尺：刻度画在一条整尺上，读数变化只平移这一条，不重画。
@MainActor final class RulerLayers {
    private let clip = CALayer()
    private let wash = CAGradientLayer()
    private let strip = CALayer()
    private let needle = CALayer()
    private let mask = CAGradientLayer()
    private var range: ClosedRange<Int>?

    init(host: CALayer) {
        clip.masksToBounds = true
        clip.cornerRadius = 6
        wash.startPoint = CGPoint(x: 0, y: 0.5)
        wash.endPoint = CGPoint(x: 1, y: 0.5)
        wash.opacity = 0.9
        mask.startPoint = CGPoint(x: 0, y: 0.5)
        mask.endPoint = CGPoint(x: 1, y: 0.5)
        mask.colors = [CGColor.clear, CGColor.black, CGColor.black, CGColor.clear]
        mask.locations = [0, 0.14, 0.86, 1]
        needle.cornerRadius = 1
        clip.mask = mask
        [wash, strip, needle].forEach(clip.addSublayer)
        host.addSublayer(clip)
    }

    func offset(_ r: Ruler, width: CGFloat) -> CGFloat {
        width / 2 - CGFloat(r.value - Double(r.range.lowerBound)) * Scene.rulerUnit
    }

    func update(_ r: Ruler, bounds: CGRect, animated: Bool, reduceMotion: Bool) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        for l in [clip, wash, mask] as [CALayer] { l.frame = l === clip ? bounds : CGRect(origin: .zero, size: bounds.size) }
        wash.colors = r.wash.map(\.cg)
        needle.backgroundColor = r.needle.cg
        needle.frame = CGRect(x: bounds.width / 2 - 1, y: 1, width: 2, height: 24)
        if range != r.range { rebuildTicks(r.range) }
        let from = strip.position.x
        strip.frame.origin.x = offset(r, width: bounds.width)
        CATransaction.commit()
        guard animated, !reduceMotion, abs(from - strip.position.x) > 0.5 else { return }
        let a = CABasicAnimation(keyPath: "position.x")
        a.fromValue = from
        a.duration = 0.22
        a.timingFunction = Motion.ease
        strip.add(a, forKey: "move")
    }

    /// 松手吸附：200ms 的弹簧弹到最近的 5。
    func snap(from value: Double, _ r: Ruler, width: CGFloat) {
        var start = r
        start.value = value
        let a = CASpringAnimation(keyPath: "position.x")
        a.fromValue = offset(start, width: width) + strip.bounds.width / 2
        a.mass = 1
        a.stiffness = 600
        a.damping = 49
        a.duration = 0.2
        strip.add(a, forKey: "move")
    }

    private func rebuildTicks(_ range: ClosedRange<Int>) {
        self.range = range
        strip.sublayers?.forEach { $0.removeFromSuperlayer() }
        let span = CGFloat(range.upperBound - range.lowerBound) * Scene.rulerUnit
        strip.frame = CGRect(x: 0, y: 0, width: span + 1, height: 26)
        for t in Scene.ticks(range) {
            let x = CGFloat(t.value - range.lowerBound) * Scene.rulerUnit
            let tick = CALayer()
            tick.frame = CGRect(x: x - 0.5, y: t.major ? 4 : 7, width: 1, height: t.major ? 9 : 5)
            tick.backgroundColor = RGBA.white(t.major ? 0.75 : 0.4).cg
            strip.addSublayer(tick)
            guard t.labeled else { continue }
            let text = CATextLayer()
            text.string = NSAttributedString(string: "\(t.value)", attributes: [
                .font: Paint.font(8, .regular, mono: true), .foregroundColor: RGBA.white(0.55).ns,
            ])
            text.alignmentMode = .center
            text.contentsScale = 2
            text.frame = CGRect(x: x - 12, y: 14, width: 24, height: 11)
            strip.addSublayer(text)
        }
    }
}

enum Motion {
    /// 应用里通用的缓出（0.22, 1, 0.36, 1）。
    static let ease = CAMediaTimingFunction(controlPoints: 0.22, 1, 0.36, 1)
    static let linear = CAMediaTimingFunction(name: .linear)
}
