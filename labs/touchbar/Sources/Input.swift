import AppKit
import QuartzCore

/// 原始触摸记录器：直接吃 NSTouch，不经控件与手势识别器。
class TouchSurface: CanvasView {
    weak var lab: Lab?
    let name: String
    private struct Track {
        var id: Int, began: TimeInterval, last: TimeInterval, start: NSPoint, point: NSPoint
        var samples = 1, latencySum = 0.0, latencyMax = 0.0
        var minX: CGFloat, maxX: CGFloat, minY: CGFloat, maxY: CGFloat
    }
    private var tracks: [Int: Track] = [:]
    private var nextID = 0
    private var trail: [(NSPoint, Int)] = []
    private var maxConcurrent = 0
    private(set) var summary: [[String: Any]] = []
    var onTouch: ((NSPoint?, NSTouch.Phase, Int) -> Void)?

    init(_ name: String, lab: Lab, width: CGFloat? = nil, painter: ((NSRect) -> Void)? = nil) {
        self.name = name
        self.lab = lab
        super.init(width: width) { _ in }
        allowedTouchTypes = [.direct]
        self.painter = painter ?? { [unowned self] in self.paint($0) }
    }

    required init?(coder: NSCoder) { fatalError() }

    private func paint(_ r: NSRect) {
        NSColor(white: 0.16, alpha: 1).setFill()
        r.fill()
        let colors: [NSColor] = [.systemGreen, .systemOrange, .systemBlue, .systemPink, .systemYellow]
        for (p, id) in trail {
            colors[id % colors.count].setFill()
            NSBezierPath(ovalIn: NSRect(x: p.x - 2, y: p.y - 2, width: 4, height: 4)).fill()
        }
        for t in tracks.values {
            colors[t.id % colors.count].setStroke()
            let ring = NSBezierPath(ovalIn: NSRect(x: t.point.x - 12, y: t.point.y - 12, width: 24, height: 24))
            ring.lineWidth = 2
            ring.stroke()
        }
        let text = tracks.isEmpty ? "\(name)：触摸此处（最多同时 \(maxConcurrent) 指）"
            : tracks.values.sorted { $0.id < $1.id }.map { "#\($0.id) x=\(Int($0.point.x)) y=\(Int($0.point.y))" }.joined(separator: "  ")
        drawText(text, at: NSPoint(x: 8, y: 9))
    }

    override func touchesBegan(with event: NSEvent) { take(event, .began) }
    override func touchesMoved(with event: NSEvent) { take(event, .moved) }
    override func touchesEnded(with event: NSEvent) { take(event, .ended) }
    override func touchesCancelled(with event: NSEvent) { take(event, .cancelled) }

    private func take(_ event: NSEvent, _ phase: NSTouch.Phase) {
        let now = ProcessInfo.processInfo.systemUptime
        let latency = (now - event.timestamp) * 1000
        for touch in event.touches(matching: phase, in: self) {
            let key = (touch.identity as! NSObject).hash
            let p = touch.location(in: self)
            if phase == .began {
                if tracks.isEmpty { trail = [] }
                nextID += 1
                tracks[key] = Track(id: nextID, began: event.timestamp, last: event.timestamp, start: p, point: p,
                                    minX: p.x, maxX: p.x, minY: p.y, maxY: p.y)
                maxConcurrent = max(maxConcurrent, tracks.count)
                lab?.log("touch.began", ["surface": name, "id": nextID, "x": Double(p.x), "y": Double(p.y), "latencyMs": latency])
            }
            guard var t = tracks[key] else { continue }
            if phase == .moved { t.samples += 1 }
            t.latencySum += latency
            t.latencyMax = max(t.latencyMax, latency)
            t.point = p
            t.last = event.timestamp
            t.minX = min(t.minX, p.x); t.maxX = max(t.maxX, p.x)
            t.minY = min(t.minY, p.y); t.maxY = max(t.maxY, p.y)
            tracks[key] = t
            trail.append((p, t.id))
            if trail.count > 400 { trail.removeFirst() }
            onTouch?(p, phase, t.id)
            if phase == .ended || phase == .cancelled {
                let duration = t.last - t.began
                let record: [String: Any] = [
                    "surface": name, "id": t.id, "phase": phase == .ended ? "ended" : "cancelled",
                    "samples": t.samples, "durationMs": duration * 1000,
                    "rateHz": duration > 0 ? Double(t.samples) / duration : 0,
                    "dx": Double(p.x - t.start.x), "minX": Double(t.minX), "maxX": Double(t.maxX),
                    "minY": Double(t.minY), "maxY": Double(t.maxY), "width": Double(bounds.width),
                    "latencyAvgMs": t.latencySum / Double(t.samples + 1), "latencyMaxMs": t.latencyMax,
                ]
                summary.append(record)
                lab?.log("touch.end", record)
                tracks[key] = nil
                onTouch?(nil, phase, t.id)
            }
        }
        needsDisplay = true
    }
}

/// 手势识别器汇总：单击、双击、长按，以及 1～4 指平移。
private final class GestureSink: NSObject {
    weak var lab: Lab?
    weak var view: CanvasView?
    var last = "做任意手势"

    @objc func fired(_ g: NSGestureRecognizer) {
        let names: [NSGestureRecognizer.State: String] = [.began: "began", .changed: "changed", .ended: "ended", .cancelled: "cancelled", .failed: "failed"]
        var fields: [String: Any] = ["kind": g.identifierName, "state": names[g.state] ?? "?", "x": Double(g.location(in: g.view).x), "y": Double(g.location(in: g.view).y)]
        if let pan = g as? NSPanGestureRecognizer {
            fields["dx"] = Double(pan.translation(in: g.view).x)
            fields["vx"] = Double(pan.velocity(in: g.view).x)
        }
        lab?.log("gesture", fields)
        last = fields.keys.sorted().map { "\($0)=\(fields[$0]!)" }.joined(separator: " ")
        view?.needsDisplay = true
    }
}

private final class NamedClick: NSClickGestureRecognizer { var label = "" }
private final class NamedPress: NSPressGestureRecognizer { var label = "" }
private final class NamedPan: NSPanGestureRecognizer { var label = "" }

private extension NSGestureRecognizer {
    var identifierName: String {
        (self as? NamedClick)?.label ?? (self as? NamedPress)?.label ?? (self as? NamedPan)?.label ?? className
    }
}

/// 可复用的自绘分页轨道：拖动只预览目标页，抬手才提交；支持右到左。
/// 是交互能力的验证件，不是产品外观。
final class PageTrack: TouchSurface {
    var pages = 40
    var page = 11 { didSet { needsDisplay = true } }
    var rightToLeft = false { didSet { needsDisplay = true } }
    private var preview: Int?

    init(lab: Lab, width: CGFloat) {
        super.init("track", lab: lab, width: width, painter: { _ in })
        painter = { [unowned self] in self.paintTrack($0) }
        var first: Int?
        onTouch = { [unowned self] p, phase, id in
            // 只跟第一根手指
            if phase == .began, first == nil { first = id }
            guard id == first else { return }
            if let p, phase == .began || phase == .moved {
                let target = self.pageAt(p.x)
                if target != self.preview {
                    self.preview = target
                    lab.log("track.preview", ["page": target + 1])
                }
            } else if p == nil {
                first = nil
                if phase == .ended, let target = self.preview {
                    self.page = target
                    NSHapticFeedbackManager.defaultPerformer.perform(.alignment, performanceTime: .now)
                    lab.log("track.commit", ["page": target + 1])
                } else {
                    lab.log("track.cancel", ["page": self.page + 1])
                }
                self.preview = nil
            }
        }
    }

    required init?(coder: NSCoder) { fatalError() }

    private let inset: CGFloat = 56

    private func pageAt(_ x: CGFloat) -> Int {
        var f = min(max((x - inset) / (bounds.width - inset * 2), 0), 1)
        if rightToLeft { f = 1 - f }
        return Int((f * CGFloat(pages - 1)).rounded())
    }

    private func x(of page: Int) -> CGFloat {
        var f = CGFloat(page) / CGFloat(pages - 1)
        if rightToLeft { f = 1 - f }
        return inset + f * (bounds.width - inset * 2)
    }

    private func paintTrack(_ r: NSRect) {
        NSColor(white: 0.3, alpha: 1).setFill()
        for i in 0..<pages { NSRect(x: x(of: i), y: 12, width: 1, height: 6).fill() }
        NSColor.white.setFill()
        NSBezierPath(roundedRect: NSRect(x: x(of: page) - 3, y: 3, width: 6, height: 24), xRadius: 3, yRadius: 3).fill()
        if let preview {
            NSColor.systemOrange.setFill()
            NSBezierPath(roundedRect: NSRect(x: x(of: preview) - 5, y: 0, width: 10, height: 30), xRadius: 5, yRadius: 5).fill()
        }
        drawText("\((preview ?? page) + 1) / \(pages)", at: NSPoint(x: 4, y: 8), size: 12,
                 color: preview == nil ? .white : .systemOrange, weight: .semibold)
    }
}

/// 原生滑块加探针：弄清直接触摸时哪些回调能表示「松手」。
private final class ProbeSliderCell: NSSliderCell {
    var log: ((String, [String: Any]) -> Void)?
    override func startTracking(at p: NSPoint, in v: NSView) -> Bool {
        log?("slider.cell.start", ["x": Double(p.x)])
        return super.startTracking(at: p, in: v)
    }
    override func stopTracking(last: NSPoint, current: NSPoint, in v: NSView, mouseIsUp: Bool) {
        log?("slider.cell.stop", ["x": Double(current.x), "up": mouseIsUp])
        super.stopTracking(last: last, current: current, in: v, mouseIsUp: mouseIsUp)
    }
}

private final class ProbeSlider: NSSlider {
    var log: ((String, [String: Any]) -> Void)?
    override func touchesBegan(with e: NSEvent) { log?("slider.touches.began", [:]); super.touchesBegan(with: e) }
    override func touchesCancelled(with e: NSEvent) { log?("slider.touches.cancelled", [:]); super.touchesCancelled(with: e) }

    override func touchesEnded(with e: NSEvent) {
        super.touchesEnded(with: e)
        log?("slider.touches.ended", ["value": doubleValue])
    }
}

private final class ProbeSliderTarget: NSObject {
    var log: ((String, [String: Any]) -> Void)?
    @objc func moved(_ item: NSSliderTouchBarItem) {
        log?("slider.action", ["value": item.doubleValue, "currentEvent": NSApp.currentEvent.map { Int($0.type.rawValue) } ?? -1])
    }
}

/// 着色器跟手：验证全自绘加触摸驱动的连续交互。
private final class TouchMetalView: MetalView {
    override init(width: CGFloat? = nil) {
        super.init(width: width)
        allowedTouchTypes = [.direct]
    }
    required init?(coder: NSCoder) { fatalError() }
    private func follow(_ e: NSEvent) {
        if let t = e.touches(matching: .touching, in: self).first { pointer = Float(t.location(in: self).x / bounds.width) }
    }
    override func touchesBegan(with e: NSEvent) { follow(e) }
    override func touchesMoved(with e: NSEvent) { follow(e) }
    override func touchesEnded(with e: NSEvent) { pointer = -1 }
    override func touchesCancelled(with e: NSEvent) { pointer = -1 }
}

let inputScenarios: [Scenario] = [
    Scenario(id: "I1-touch", title: "原始触摸：多指、采样率、延迟、坐标",
             manual: "① 单指慢划一次、快划一次；② 两指、三指、五指同时按住并移动；③ 手指从中间划出右端到控制条上再抬起；④ 竖直方向上下蹭几下。") { lab in
        let surface = TouchSurface("raw", lab: lab)
        return Stage(bar: makeBar([custom("touch", surface)]),
                     measure: { ["view": placement(surface), "touches": surface.summary.count] })
    },
    Scenario(id: "I2-gestures", title: "手势识别器：单击、双击、长按、1～4 指平移",
             manual: "依次做单击、双击、长按 0.5 秒、单指拖、两指拖、三指拖、四指拖；看每个手势实际触发了哪些识别器。") { lab in
        let sink = GestureSink()
        sink.lab = lab
        let view = CanvasView { [unowned sink] r in
            NSColor(white: 0.16, alpha: 1).setFill()
            r.fill()
            drawText(sink.last, at: NSPoint(x: 8, y: 9))
        }
        sink.view = view
        func add(_ g: NSGestureRecognizer) {
            g.target = sink
            g.action = #selector(GestureSink.fired)
            g.allowedTouchTypes = [.direct]
            view.addGestureRecognizer(g)
        }
        let click = NamedClick()
        click.label = "click"
        add(click)
        let double = NamedClick()
        double.label = "doubleClick"
        double.numberOfClicksRequired = 2
        add(double)
        let press = NamedPress()
        press.label = "press"
        press.minimumPressDuration = 0.5
        add(press)
        for n in 1...4 {
            let pan = NamedPan()
            pan.label = "pan\(n)"
            pan.numberOfTouchesRequired = n
            add(pan)
        }
        return Stage(bar: makeBar([custom("gestures", view)]), measure: { ["last": sink.last] })
    },
    Scenario(id: "I3-boundary", title: "跨项拖动：触摸是否跟随起始视图",
             manual: "从左半按下拖到右半再抬手；再从右往左；看哪个面板收到 moved / ended。") { lab in
        let left = TouchSurface("left", lab: lab, width: 300)
        let right = TouchSurface("right", lab: lab, width: 300)
        return Stage(bar: makeBar([custom("left", left), custom("right", right)]),
                     measure: { ["left": placement(left), "right": placement(right)] })
    },
    Scenario(id: "I4-track", title: "自绘分页轨道：拖动预览、抬手提交、右到左",
             manual: "① 拖动后抬手，应提交；② 快速点按某处；③ 右端按钮切换方向后再拖；④ 拖动中用另一根手指点方向按钮；⑤ 抬手时留意触控板有无震动。") { lab in
        let track = PageTrack(lab: lab, width: 540)
        final class Flip: NSObject {
            weak var track: PageTrack?
            @objc func flip() { track?.rightToLeft.toggle() }
        }
        let flip = Flip()
        flip.track = track
        let button = NSButton(title: "翻向", target: flip, action: #selector(Flip.flip))
        return Stage(bar: makeBar([custom("track", track), custom("flip", button)]), steps: [
            Step(name: "rtl") { track.rightToLeft = true },
        ], measure: { _ = flip; return ["page": track.page + 1, "view": placement(track)] })
    },
    Scenario(id: "I5-native-release", title: "原生滑块能否得知松手",
             manual: "拖动滑块后抬手；再轻点轨道某处。日志里比较 action、cell、touches 三类回调。") { lab in
        let item = NSSliderTouchBarItem(identifier: ident("slider"))
        let slider = ProbeSlider(value: 20, minValue: 0, maxValue: 100, target: nil, action: nil)
        let cell = ProbeSliderCell()
        let target = ProbeSliderTarget()
        cell.minValue = 0
        cell.maxValue = 100
        slider.cell = cell
        slider.doubleValue = 20
        slider.isContinuous = true
        let log: (String, [String: Any]) -> Void = { [weak lab] in lab?.log($0, $1) }
        slider.log = log
        cell.log = log
        target.log = log
        item.slider = slider
        // action 要设在项上：装进 NSSliderTouchBarItem 后，滑块自己的 target/action 不会触发
        item.target = target
        item.action = #selector(ProbeSliderTarget.moved)
        item.minimumSliderWidth = 500
        return Stage(bar: makeBar([item]), cleanup: { _ = target })
    },
    Scenario(id: "I6-metal-touch", title: "Metal 着色器跟手", manual: "按住并来回拖，看光点是否跟手、有无拖影。") { _ in
        let view = TouchMetalView()
        return Stage(bar: makeBar([custom("metal", view)]), settle: 1.5,
                     measure: { ["presented": view.presented.stats] }, cleanup: { view.stop() })
    },
]
