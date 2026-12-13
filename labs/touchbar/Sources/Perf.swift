import AppKit
import QuartzCore
import SpriteKit
import SwiftUI

private func perf(_ view: NSView, measure: @escaping () -> [String: Any] = { [:] }, cleanup: @escaping () -> Void = {}) -> Stage {
    Stage(bar: makeBar([custom("perf", view)]), settle: 6, measure: measure, cleanup: cleanup)
}

/// drawRect 整幅重绘的耗时统计。
private final class DrawCost {
    private var samples: [Double] = []
    func time(_ body: () -> Void) {
        let start = CACurrentMediaTime()
        body()
        samples.append((CACurrentMediaTime() - start) * 1000)
        if samples.count > 600 { samples.removeFirst() }
    }
    var stats: [String: Any] {
        let s = samples.sorted()
        guard !s.isEmpty else { return [:] }
        return ["p50ms": s[s.count / 2], "p95ms": s[Int(Double(s.count - 1) * 0.95)]]
    }
}

/// 由 Core Animation 在渲染服务端推进的彩条，应用进程不逐帧参与。
private func animatedStripes(width: CGFloat) -> CanvasView {
    let view = CanvasView(width: width) { _ in }
    view.wantsLayer = true
    view.layer?.masksToBounds = true
    let strip = CALayer()
    strip.frame = CGRect(x: -112, y: 0, width: width + 224, height: 30)
    let colors: [NSColor] = [.systemRed, .systemOrange, .systemYellow, .systemGreen, .systemTeal, .systemBlue, .systemPurple, .white]
    for i in 0..<Int((width + 224) / 14) {
        let s = CALayer()
        s.frame = CGRect(x: CGFloat(i) * 14, y: 0, width: 14, height: 30)
        s.backgroundColor = colors[i % colors.count].cgColor
        strip.addSublayer(s)
    }
    let move = CABasicAnimation(keyPath: "transform.translation.x")
    move.fromValue = 0
    move.toValue = 112
    move.duration = 1
    move.repeatCount = .infinity
    strip.add(move, forKey: "move")
    view.layer?.addSublayer(strip)
    return view
}

let perfScenarios: [Scenario] = [
    Scenario(id: "P0-idle", title: "基线：静态视图") { _ in
        perf(CanvasView(width: 660) { paintBackdrop($0) })
    },
    Scenario(id: "P1-drawrect", title: "每帧 drawRect 整幅重绘") { _ in
        let cost = DrawCost()
        var offset: CGFloat = 0
        let view = TickingView(width: 660) { _ in }
        view.painter = { r in cost.time { paintBackdrop(r, offset: offset) } }
        view.onTick = { [unowned view] _ in
            offset += 2
            view.needsDisplay = true
        }
        return perf(view, measure: { ["link": view.meter.stats, "draw": cost.stats] }, cleanup: { view.stop() })
    },
    Scenario(id: "P2-coreanimation", title: "Core Animation 位移动画") { _ in
        perf(animatedStripes(width: 660))
    },
    Scenario(id: "P3-metal", title: "Metal 每帧一遍全幅着色器") { _ in
        let view = MetalView(width: 660)
        return perf(view, measure: { ["link": view.meter.stats, "presented": view.presented.stats, "presentCallbacks": view.presentCallbacks] }, cleanup: { view.stop() })
    },
    Scenario(id: "P4-swiftui", title: "SwiftUI TimelineView + Canvas") { _ in
        perf(NSHostingView(rootView: SwiftUISample(animated: true)))
    },
    Scenario(id: "P5-spritekit", title: "SpriteKit 60 个节点") { _ in
        let view = SKView(frame: NSRect(x: 0, y: 0, width: 660, height: 30))
        view.widthAnchor.constraint(equalToConstant: 660).isActive = true
        let scene = SparkScene(size: CGSize(width: 660, height: 30))
        view.presentScene(scene)
        return perf(view, measure: { ["scene": scene.meter.stats] }, cleanup: { view.presentScene(nil) })
    },
    Scenario(id: "P6-glass-moving", title: "三块静止玻璃下面是运动内容") { _ in
        let view = animatedStripes(width: 660)
        if #available(macOS 26.0, *) {
            for i in 0..<3 {
                let g = NSGlassEffectView(frame: NSRect(x: 40 + CGFloat(i) * 210, y: 0, width: 160, height: 30))
                g.cornerRadius = 15
                g.contentView = centeredLabel("glass \(i + 1)")
                view.addSubview(g)
            }
        }
        return perf(view)
    },
    Scenario(id: "P7-bitmap", title: "每帧换一张整幅位图（外部渲染器的上限）") { _ in
        let size = CGSize(width: 1370, height: 60)
        let space = CGColorSpace(name: CGColorSpace.sRGB)!
        var pixels = [UInt8](repeating: 0, count: Int(size.width * size.height) * 4)
        let cost = DrawCost()
        var frame = 0
        let view = TickingView(width: 685) { _ in }
        view.wantsLayer = true
        view.onTick = { [unowned view] _ in
            frame += 1
            cost.time {
                pixels.withUnsafeMutableBytes { buf in
                    memset(buf.baseAddress, Int32(frame % 255), buf.count)
                    let data = Data(bytes: buf.baseAddress!, count: buf.count)
                    view.layer?.contents = CGImage(
                        width: Int(size.width), height: Int(size.height), bitsPerComponent: 8, bitsPerPixel: 32,
                        bytesPerRow: Int(size.width) * 4, space: space,
                        bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.premultipliedLast.rawValue),
                        provider: CGDataProvider(data: data as CFData)!, decode: nil, shouldInterpolate: false, intent: .defaultIntent)
                }
            }
        }
        return perf(view, measure: { ["link": view.meter.stats, "upload": cost.stats] }, cleanup: { view.stop() })
    },
]
