import AppKit
import QuartzCore

/// 整条控制台：按 Scene 摆块、做进出场与过渡，自己收触摸并按 Scene 的点击区分派。
/// 只有手指在动或动画在跑时才有更新，静止时什么都不刷新。
final class ConsoleView: Flipped {
    var emit: (Intent) -> Void = { _ in }
    var onTray: () -> Void = {}

    private(set) var state: State?
    var ui = Transient() {
        didSet { if ui.panel != oldValue.panel { dropDial() } }
    }
    var env = Env() {
        didSet {
            guard env != oldValue else { return }
            widthLock.constant = env.width
            render(animated: false)
        }
    }
    // 宽度按排版方式定死：低优先级的「占满」约束在实机上会被压到 10pt，整条只剩黑底
    private var widthLock: NSLayoutConstraint!
    private(set) var scene: Scene?
    var material = Material.current

    private let stage: NSView
    private var blocks: [String: Block] = [:]
    private var exiting: [String: Block] = [:]
    private let press = CALayer()
    private var gesture: Gesture?
    private var holdTimer: Timer?
    private var inertia: Timer?
    private var pendingFilter: Intent?
    private var settle: DispatchWorkItem?
    private var observer: NSObjectProtocol?

    private enum Gesture {
        case track(anchorX: CGFloat, anchorK: Int, fingers: Int)
        case ruler(Dial, anchorX: CGFloat, anchorV: Double, fingers: Int, samples: [(t: TimeInterval, v: Double)], sent: Int)
        case button(Hit, held: Bool)
    }

    override init(frame: NSRect) {
        stage = Flipped(frame: frame)
        super.init(frame: frame)
        // Touch Bar 不一定继承深色外观；不定死的话文字与图标可能按浅色外观取色
        appearance = NSAppearance(named: .darkAqua)
        layer?.backgroundColor = CGColor.black
        allowedTouchTypes = [.direct]
        translatesAutoresizingMaskIntoConstraints = false
        widthLock = widthAnchor.constraint(equalToConstant: frame.width)
        widthLock.isActive = true
        heightAnchor.constraint(equalToConstant: 30).isActive = true
        stage.frame = bounds
        stage.autoresizingMask = [.width, .height]
        addSubview(stage)
        press.opacity = 0
        press.backgroundColor = RGBA.white(0.14).cg
        layer?.addSublayer(press)
        observer = NSWorkspace.shared.notificationCenter.addObserver(
            forName: NSWorkspace.accessibilityDisplayOptionsDidChangeNotification, object: nil, queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.material = .current
                self.render(animated: false, force: true)
            }
        }
    }

    required init?(coder: NSCoder) { fatalError() }

    deinit {
        if let observer { NSWorkspace.shared.notificationCenter.removeObserver(observer) }
    }

    private var host: NSView { stage }

    override func setFrameSize(_ newSize: NSSize) {
        let changed = newSize.width != frame.width
        super.setFrameSize(newSize)
        host.frame = stage.bounds
        if changed, newSize.width > 0 { env.width = newSize.width }
    }

    // MARK: 状态

    func update(state s: State, animated: Bool = true) {
        let old = state
        state = s
        if let old, ui.scrub != nil, old.total != s.total || old.chapter != s.chapter { cancelScrub() }
        // 面板依赖的条件没了就退回去
        switch ui.panel {
        case .bookmarks? where !s.canMark: ui.panel = nil
        case .dial(.stripWidth)? where !s.strip: ui.panel = .layout
        default: break
        }
        render(animated: animated)
    }

    /// 回到阅读组、收起拖动；离开阅读器或让出整条时调用。
    func reset() {
        holdTimer?.invalidate()
        inertia?.invalidate()
        settle?.cancel()
        if ui.scrub != nil { emit(Intent.of(.scrub, 0)) }
        gesture = nil
        ui = Transient()
        press.opacity = 0
        render(animated: false)
    }

    func render(animated: Bool, force: Bool = false) {
        guard let state else { return }
        let next = Scene.build(state, ui, env)
        if next == scene && !force { return }
        let old = scene
        scene = next
        apply(next, old: old, animated: animated && window != nil)
    }

    // MARK: 摆块

    private func apply(_ s: Scene, old: Scene?, animated: Bool) {
        let rm = material.reduceMotion
        let keys = Set(s.blocks.map(\.key))
        let reshaped = old?.width != s.width

        for spec in s.blocks {
            if let b = blocks[spec.key] {
                // 先定位置再更新内容：内容按新尺寸排
                move(b, to: spec, animated: animated && !reshaped, rm: rm)
                b.update(spec, material: material, animated: animated && !reshaped)
            } else {
                let b = exiting.removeValue(forKey: spec.key) ?? Block(spec)
                b.exiting = false
                if b.superview == nil { host.addSubview(b) }
                blocks[spec.key] = b
                b.update(spec, material: material, animated: false)
                enter(b, spec, animated: animated && !reshaped, rm: rm)
            }
        }
        for (k, b) in blocks where !keys.contains(k) {
            blocks[k] = nil
            exit(b, animated: animated && !reshaped, rm: rm)
        }
        // 镜片始终在最上
        if let lens = blocks["lens"], host.subviews.last !== lens {
            lens.removeFromSuperview()
            host.addSubview(lens)
        }
    }

    private func run(_ duration: TimeInterval, _ timing: CAMediaTimingFunction = Motion.ease, animated: Bool,
                     _ changes: () -> Void, done: (@MainActor @Sendable () -> Void)? = nil) {
        guard animated else {
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            changes()
            CATransaction.commit()
            done?()
            return
        }
        var completion: (@Sendable () -> Void)?
        if let done { completion = { MainActor.assumeIsolated { done() } } }
        NSAnimationContext.runAnimationGroup({ c in
            c.duration = duration
            c.timingFunction = timing
            c.allowsImplicitAnimation = true
            changes()
        }, completionHandler: completion)
    }

    private func move(_ b: Block, to spec: Spec, animated: Bool, rm: Bool) {
        if b.frame != spec.frame {
            // 镜片跟手：70ms 线性；其余块 260ms 缓出
            let lens = spec.key == "lens"
            run(lens ? 0.07 : 0.26, lens ? Motion.linear : Motion.ease, animated: animated && !rm) { b.frame = spec.frame }
        }
        if b.alphaValue != spec.alpha {
            run(rm ? 0.12 : 0.14, animated: animated) { b.alphaValue = spec.alpha }
        }
    }

    private func enter(_ b: Block, _ spec: Spec, animated: Bool, rm: Bool) {
        guard animated else {
            run(0, animated: false) {
                b.frame = spec.frame
                b.alphaValue = spec.alpha
            }
            return
        }
        var start = spec.frame
        if !rm {
            if spec.group == .lens {
                start = spec.frame.insetBy(dx: spec.frame.width * 0.07, dy: spec.frame.height * 0.07)
            } else {
                start.origin.x += spec.group.slide
            }
        }
        run(0, animated: false) {
            b.frame = start
            b.alphaValue = 0
        }
        let duration = rm ? 0.12 : spec.group == .lens ? 0.16 : 0.2
        run(duration, animated: true) {
            b.frame = spec.frame
            b.alphaValue = spec.alpha
        }
    }

    private func exit(_ b: Block, animated: Bool, rm: Bool) {
        b.exiting = true
        exiting[b.key] = b
        var end = b.frame
        if !rm {
            if b.spec.group == .lens {
                end = end.insetBy(dx: end.width * 0.07, dy: end.height * 0.07)
            } else {
                end.origin.x += b.spec.group.slide
            }
        }
        run(rm ? 0.12 : 0.12, animated: animated, {
            b.frame = end
            b.alphaValue = 0
        }, done: { [weak self, weak b] in
            guard let self, let b, b.exiting else { return }
            b.removeFromSuperview()
            if self.exiting[b.key] === b { self.exiting[b.key] = nil }
        })
    }

    /// 让出后再占回时整条交叉淡入。
    func fadeIn() {
        guard let layer else { return }
        let a = CABasicAnimation(keyPath: "opacity")
        a.fromValue = 0
        a.toValue = 1
        a.duration = material.reduceMotion ? 0.12 : 0.16
        layer.add(a, forKey: "fade")
    }

    /// 进入阅读器：各块从 0.96 放大淡入，从中间向两侧每 30ms 错开一块。
    func entrance() {
        guard !material.reduceMotion else { return fadeIn() }
        let mid = bounds.midX
        let order = blocks.values.sorted { abs($0.frame.midX - mid) < abs($1.frame.midX - mid) }
        let now = CACurrentMediaTime()
        for (i, b) in order.enumerated() {
            guard let l = b.layer else { continue }
            let w = b.bounds.width, h = b.bounds.height
            var t = CATransform3DMakeTranslation(w / 2, h / 2, 0)
            t = CATransform3DScale(t, 0.96, 0.96, 1)
            t = CATransform3DTranslate(t, -w / 2, -h / 2, 0)
            let scale = CASpringAnimation(keyPath: "transform")
            scale.fromValue = NSValue(caTransform3D: t)
            scale.toValue = NSValue(caTransform3D: CATransform3DIdentity)
            scale.stiffness = 300
            scale.damping = 24
            scale.duration = 0.26
            let fade = CABasicAnimation(keyPath: "opacity")
            fade.fromValue = 0
            fade.toValue = 1
            fade.duration = 0.2
            for a in [scale, fade] as [CAAnimation] {
                a.beginTime = now + 0.03 * Double(i)
                a.fillMode = .backwards
                l.add(a, forKey: a === fade ? "enterFade" : "enterScale")
            }
        }
    }

    // MARK: 触摸

    private func points(_ e: NSEvent) -> (x: CGFloat, count: Int)? {
        let live = e.touches(matching: .touching, in: self)
        guard !live.isEmpty else { return nil }
        let xs = live.map { $0.location(in: self).x }
        return (xs.reduce(0, +) / CGFloat(xs.count), xs.count)
    }

    override func touchesBegan(with e: NSEvent) {
        if gesture != nil { return touchesMoved(with: e) }
        guard let t = e.touches(matching: .began, in: self).first else { return }
        down(at: t.location(in: self), time: e.timestamp)
    }

    override func touchesMoved(with e: NSEvent) {
        guard let (x, count) = points(e) else { return }
        drag(x: x, fingers: count, time: e.timestamp)
    }

    override func touchesEnded(with e: NSEvent) {
        if let (x, count) = points(e) { return drag(x: x, fingers: count, time: e.timestamp) }
        up(x: e.touches(matching: .ended, in: self).first?.location(in: self).x)
    }

    override func touchesCancelled(with e: NSEvent) { cancel() }

    // 手势按坐标与指数处理，不碰 NSEvent，离屏也能驱动。

    func down(at p: CGPoint, time: TimeInterval) {
        guard gesture == nil, let state, let scene, let hit = scene.hit(at: p), let action = hit.action else { return }
        switch action {
        case .track:
            beginScrub(x: p.x, state)
        case .ruler(let d):
            inertia?.invalidate()
            settle?.cancel()
            blocks["dial.ruler"]?.rulerLayers?.stopMotion()
            let v = ui.dial ?? Double(d.value(state))
            gesture = .ruler(d, anchorX: p.x, anchorV: v, fingers: 1, samples: [(time, v)], sent: Int(v.rounded()))
            ui.dial = v
            render(animated: true)
        default:
            gesture = .button(hit, held: false)
            showPress(hit)
            if action == .markTool {
                holdTimer = Timer.scheduledTimer(withTimeInterval: 0.45, repeats: false) { [weak self] _ in
                    MainActor.assumeIsolated { self?.hold() }
                }
            }
        }
    }

    func drag(x: CGFloat, fingers count: Int, time: TimeInterval) {
        guard let state, let geo = scene?.geo, let g = gesture else { return }
        switch g {
        case .track(var ax, var ak, let fingers):
            let n = state.pageCount
            if count != fingers { ax = x; ak = ui.scrub?.preview ?? ak }
            var next: Scrub
            if count >= 2 {
                // 两指微调：每 12pt 一页，方向随阅读方向
                let dk = Int(((x - ax) / 12).rounded(.towardZero)) * (geo.rtl ? -1 : 1)
                next = Scrub(preview: max(1, min(n, ak + dk)), snapped: false)
            } else {
                next = geo.snap(geo.page(at: x, n), x: x, n: n, marks: state.markPages)
                ax = x
                ak = next.preview
            }
            gesture = .track(anchorX: ax, anchorK: ak, fingers: count)
            scrub(to: next)
        case .ruler(let d, var ax, var av, let fingers, var samples, var sent):
            let r = d.range
            if count != fingers { ax = x; av = ui.dial ?? av }
            let gain: Double = count >= 2 ? 0.25 : 1
            let v = min(Double(r.upperBound), max(Double(r.lowerBound), av - Double(x - ax) / Double(Scene.rulerUnit) * gain))
            samples.append((time, v))
            samples.removeAll { time - $0.t > 0.08 }
            if notch(v) != sent {
                sent = notch(v)
                preview(d, value: sent)
            }
            gesture = .ruler(d, anchorX: ax, anchorV: av, fingers: count, samples: samples, sent: sent)
            ui.dial = v
            render(animated: false)
        case .button(let hit, let held):
            press.opacity = !held && hit.rect.insetBy(dx: -6, dy: -100).contains(CGPoint(x: x, y: hit.rect.midY)) ? 1 : 0
        }
    }

    func up(x: CGFloat?) {
        guard let g = gesture else { return }
        gesture = nil
        holdTimer?.invalidate()
        hidePress()
        switch g {
        case .track:
            endScrub(commit: true)
        case .ruler(let d, _, _, _, let samples, let sent):
            release(d, samples: samples, sent: sent)
        case .button(let hit, let held):
            // 手指滑出按钮再松开不算点
            guard !held, let x, hit.rect.insetBy(dx: -6, dy: -100).contains(CGPoint(x: x, y: hit.rect.midY)) else { return }
            perform(hit.action)
        }
    }

    func cancel() {
        guard let g = gesture else { return }
        gesture = nil
        holdTimer?.invalidate()
        hidePress()
        switch g {
        case .track: endScrub(commit: false)
        case .ruler(let d, _, _, _, _, let sent): release(d, samples: [], sent: sent)
        case .button: break
        }
    }

    private func hold() {
        guard case .button(let hit, false) = gesture, hit.action == .markTool else { return }
        gesture = .button(hit, held: true)
        hidePress()
        ui.panel = .bookmarks
        render(animated: true)
    }

    private func perform(_ action: Action?) {
        guard let action, let state else { return }
        switch action {
        case .emit(let i): emit(i)
        case .show(let p):
            ui.panel = p
            render(animated: true)
        case .jumpMark(let page):
            ui.panel = nil
            render(animated: true)
            if !(state.firstPage...state.lastPage).contains(page) {
                emit(Intent.of(.jump, page))
            }
        case .reset(let d):
            // 先停掉还在滑的惯性，否则它随后吸附的值会盖掉重置
            pendingFilter = nil
            dropDial()
            render(animated: true)
            emit(Intent.set(d.setting, value: d.reset))
        case .markTool:
            if ui.panel == .bookmarks {
                ui.panel = nil
                render(animated: true)
            } else {
                emit(Intent.of(.toggleMark, 0))
            }
        case .tray:
            ui.panel = nil
            onTray()
        case .track, .ruler: break
        }
    }

    private func showPress(_ hit: Hit) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        press.frame = hit.rect
        press.cornerRadius = hit.radius
        press.opacity = 1
        CATransaction.commit()
    }

    private func hidePress() {
        CATransaction.begin()
        CATransaction.setAnimationDuration(0.12)
        press.opacity = 0
        CATransaction.commit()
    }

    // MARK: 页轨

    private func beginScrub(x: CGFloat, _ s: State) {
        guard let geo = scene?.geo else { return }
        let n = s.pageCount
        let first = geo.snap(geo.page(at: x, n), x: x, n: n, marks: s.markPages)
        gesture = .track(anchorX: x, anchorK: first.preview, fingers: 1)
        scrub(to: first)
    }

    private func scrub(to next: Scrub) {
        guard ui.scrub != next else { return }
        let changed = ui.scrub?.preview != next.preview
        ui.scrub = next
        if changed { emit(Intent.of(.scrub, next.preview)) }
        render(animated: true)
    }

    private func endScrub(commit: Bool) {
        guard let state, let sc = ui.scrub else { return }
        ui.scrub = nil
        emit(Intent.of(.scrub, 0))
        // 滑回这一屏松手不跳页
        if commit, !(state.firstPage...state.lastPage).contains(sc.preview) {
            emit(Intent.of(.jump, sc.preview))
        }
        render(animated: true)
    }

    private func cancelScrub() {
        gesture = nil
        guard ui.scrub != nil else { return }
        ui.scrub = nil
        emit(Intent.of(.scrub, 0))
    }

    // MARK: 刻度尺

    private func preview(_ d: Dial, value: Int) {
        if d != .stripWidth { pendingFilter = .set(d.setting, value: value) }
        emit(.preview(d.setting, value: value))
    }

    /// 离开刻度尺（换面板、返回）时停掉它的惯性和吸附，丢掉拖动中的临时值：否则换到另一把尺时先显示上一把的值。
    private func dropDial() {
        // 惯性滑行中切面板时不会再吸附，提交最后预览的一档。
        if let pendingFilter {
            self.pendingFilter = nil
            emit(pendingFilter)
        }
        inertia?.invalidate()
        inertia = nil
        settle?.cancel()
        settle = nil
        if case .ruler? = gesture { gesture = nil }
        ui.dial = nil
    }

    /// 松手后带惯性滑行，每帧速度衰减到 94%，停下后吸附到 5 的倍数。减弱动态效果时没有惯性。
    private func release(_ d: Dial, samples: [(t: TimeInterval, v: Double)], sent: Int) {
        var velocity = 0.0
        if let a = samples.first, let b = samples.last, b.t - a.t > 0.01 {
            velocity = (b.v - a.v) / (b.t - a.t) / 60
        }
        var sent = sent
        let r = d.range
        guard abs(velocity) > 0.15, !material.reduceMotion else { return snap(d) }
        inertia = Timer.scheduledTimer(withTimeInterval: 1.0 / 60, repeats: true) { [weak self] timer in
            MainActor.assumeIsolated {
                guard let self, var v = self.ui.dial else { return timer.invalidate() }
                velocity *= 0.94
                v = min(Double(r.upperBound), max(Double(r.lowerBound), v + velocity))
                self.ui.dial = v
                if notch(v) != sent {
                    sent = notch(v)
                    self.preview(d, value: sent)
                }
                self.render(animated: false)
                if abs(velocity) < 0.05 || v == Double(r.lowerBound) || v == Double(r.upperBound) {
                    timer.invalidate()
                    self.snap(d)
                }
            }
        }
    }

    private func snap(_ d: Dial) {
        guard let v = ui.dial else { return }
        let r = d.range
        let target = min(r.upperBound, max(r.lowerBound, Int((v / 5).rounded()) * 5))
        pendingFilter = nil
        emit(Intent.set(d.setting, value: target))
        ui.dial = Double(target)
        render(animated: false)
        if !material.reduceMotion, let b = blocks["dial.ruler"], case .ruler(let ruler)? = scene?.blocks.first(where: { $0.key == "dial.ruler" })?.content {
            b.snapRuler(from: v, ruler)
        }
        // 弹簧结束后改读 State；主程序这时已经推回了吸附后的值
        let work = DispatchWorkItem { [weak self] in
            MainActor.assumeIsolated {
                guard let self, self.gesture == nil else { return }
                self.ui.dial = nil
                self.render(animated: false)
            }
        }
        settle = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.25, execute: work)
    }

    // MARK: 读屏

    override func isAccessibilityElement() -> Bool { false }

    override func accessibilityChildren() -> [Any]? {
        guard let scene else { return [] }
        return scene.hits.filter { !$0.label.isEmpty }.map { h -> NSAccessibilityElement in
            let el = ActionElement()
            el.setAccessibilityParent(self)
            el.setAccessibilityLabel(h.label)
            el.setAccessibilityFrameInParentSpace(CGRect(x: h.rect.minX, y: bounds.height - h.rect.maxY, width: h.rect.width, height: h.rect.height))
            el.setAccessibilityEnabled(h.action != nil)
            switch h.role {
            case .button: el.setAccessibilityRole(.button)
            case .slider:
                el.setAccessibilityRole(.slider)
                if let state, case .ruler(let d)? = h.action {
                    let v = Int((ui.dial ?? Double(d.value(state))).rounded())
                    el.setAccessibilityValue(v)
                    // 读屏调值按 5 一档，同刻度尺吸附
                    el.adjust = { [weak self] dir in
                        let next = min(d.range.upperBound, max(d.range.lowerBound, notch(Double(v)) + 5 * dir))
                        self?.emit(Intent.set(d.setting, value: next))
                    }
                } else if let state {
                    el.setAccessibilityValue(state.firstPage)
                    el.adjust = { [weak self] dir in
                        let next = min(state.pageCount, max(1, (dir > 0 ? state.lastPage : state.firstPage) + dir))
                        if !(state.firstPage...state.lastPage).contains(next) { self?.emit(Intent.of(.jump, next)) }
                    }
                }
            case .radio(let on):
                el.setAccessibilityRole(.radioButton)
                el.setAccessibilityValue(on ? 1 : 0)
            case .toggle(let on):
                el.setAccessibilityRole(.checkBox)
                el.setAccessibilityValue(on ? 1 : 0)
            }
            if h.role != .slider, let action = h.action {
                el.press = { [weak self] in self?.perform(action) }
            }
            return el
        }
    }
}

extension Block {
    func snapRuler(from value: Double, _ r: Ruler) {
        rulerLayers?.snap(from: value, r, width: bounds.width)
    }
}

/// 刻度尺拖动中按 5 一档预览，同主窗口的滑条：主程序每收到一档都要重做窗口里的几页，逐个整数发太密。
private func notch(_ v: Double) -> Int { Int((v / 5).rounded()) * 5 }

/// 读屏能按下、能调值的元素：触摸之外的另一条路，动作与点按、拖动走同一套。
private final class ActionElement: NSAccessibilityElement {
    var press: (() -> Void)?
    var adjust: ((Int) -> Void)?

    override func accessibilityPerformPress() -> Bool {
        guard let press else { return false }
        press()
        return true
    }

    override func accessibilityPerformIncrement() -> Bool {
        guard let adjust else { return false }
        adjust(1)
        return true
    }

    override func accessibilityPerformDecrement() -> Bool {
        guard let adjust else { return false }
        adjust(-1)
        return true
    }
}
