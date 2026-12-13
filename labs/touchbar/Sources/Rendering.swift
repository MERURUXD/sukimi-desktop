import AppKit
import SpriteKit
import SwiftUI

/// CALayer 树：渐变、阴影、蒙版、混合与滤镜。
private func layerShowcase() -> NSView {
    let view = CanvasView(width: 660) { _ in }
    view.wantsLayer = true
    view.layerUsesCoreImageFilters = true
    let root = view.layer!

    let gradient = CAGradientLayer()
    gradient.frame = CGRect(x: 0, y: 0, width: 150, height: 30)
    gradient.colors = [NSColor.systemIndigo.cgColor, NSColor.systemPink.cgColor, NSColor.systemYellow.cgColor]
    gradient.startPoint = CGPoint(x: 0, y: 0.5)
    gradient.endPoint = CGPoint(x: 1, y: 0.5)
    gradient.cornerRadius = 8
    gradient.cornerCurve = .continuous
    root.addSublayer(gradient)

    let glow = CALayer()
    glow.frame = CGRect(x: 170, y: 7, width: 60, height: 16)
    glow.backgroundColor = NSColor.white.cgColor
    glow.cornerRadius = 8
    glow.shadowColor = NSColor.systemTeal.cgColor
    glow.shadowRadius = 8
    glow.shadowOpacity = 1
    glow.shadowOffset = .zero
    root.addSublayer(glow)

    let masked = CAGradientLayer()
    masked.frame = CGRect(x: 250, y: 0, width: 160, height: 30)
    masked.colors = [NSColor.systemGreen.cgColor, NSColor.systemBlue.cgColor]
    let text = CATextLayer()
    text.string = "渐变蒙版 Masked"
    text.fontSize = 18
    text.contentsScale = 2
    text.frame = CGRect(x: 0, y: 3, width: 160, height: 24)
    masked.mask = text
    root.addSublayer(masked)

    for (i, filter) in ["", "CIGaussianBlur", "CIPixellate"].enumerated() {
        let l = CAGradientLayer()
        l.frame = CGRect(x: 430 + CGFloat(i) * 76, y: 0, width: 70, height: 30)
        l.colors = [NSColor.red.cgColor, NSColor.blue.cgColor]
        l.locations = [0.45, 0.55]
        l.startPoint = CGPoint(x: 0, y: 0)
        l.endPoint = CGPoint(x: 1, y: 1)
        if let f = CIFilter(name: filter) {
            f.setDefaults()
            f.setValue(4, forKey: filter == "CIPixellate" ? "inputScale" : "inputRadius")
            l.filters = [f]
        }
        root.addSublayer(l)
    }
    return view
}

final class SparkScene: SKScene {
    var meter = FrameMeter()

    override func didMove(to view: SKView) {
        backgroundColor = .black
        removeAllChildren()
        for i in 0..<60 {
            let n = SKShapeNode(circleOfRadius: CGFloat(3 + i % 4))
            n.fillColor = NSColor(hue: CGFloat(i) / 60, saturation: 0.8, brightness: 1, alpha: 1)
            n.strokeColor = .clear
            n.glowWidth = 2
            n.blendMode = .add
            n.position = CGPoint(x: CGFloat(i) * 11, y: CGFloat(4 + (i * 7) % 22))
            let d = 0.6 + Double(i % 5) * 0.2
            n.run(.repeatForever(.sequence([.moveBy(x: 80, y: 0, duration: d), .moveBy(x: -80, y: 0, duration: d)])))
            addChild(n)
        }
    }

    override func update(_ currentTime: TimeInterval) { meter.tick(currentTime) }
}

struct SwiftUISample: View {
    var animated: Bool

    var body: some View {
        HStack(spacing: 10) {
            TimelineView(.animation(paused: !animated)) { line in
                Canvas { ctx, size in
                    let t = line.date.timeIntervalSinceReferenceDate
                    var path = Path()
                    path.move(to: CGPoint(x: 0, y: size.height / 2))
                    for x in stride(from: 0, through: size.width, by: 2) {
                        path.addLine(to: CGPoint(x: x, y: size.height / 2 + sin(x / 14 + t * 5) * 11))
                    }
                    ctx.stroke(path, with: .linearGradient(Gradient(colors: [.cyan, .purple, .orange]),
                        startPoint: .zero, endPoint: CGPoint(x: size.width, y: 0)), lineWidth: 2)
                }
            }
            .frame(width: 280, height: 30)
            Image(systemName: "wifi")
                .symbolEffect(.variableColor.iterative, isActive: animated)
            Text("rounded").font(.system(size: 14, weight: .semibold, design: .rounded))
            Text("serif 衬线").font(.system(size: 14, design: .serif))
            Text("0123").font(.system(size: 14, design: .monospaced))
            Capsule().fill(.angularGradient(colors: [.red, .blue, .red], center: .center, startAngle: .zero, endAngle: .degrees(360)))
                .frame(width: 60, height: 22)
        }
        .frame(height: 30)
    }
}

let renderingScenarios: [Scenario] = [
    Scenario(id: "R1-coregraphics", title: "drawRect：灰阶、广色域、细线与字号") { _ in
        let view = CanvasView(width: 685) { r in
            for i in 0..<10 {
                NSColor(white: CGFloat(i) * 0.035, alpha: 1).setFill()
                NSRect(x: CGFloat(i) * 14, y: 0, width: 14, height: 30).fill()
            }
            // 同名色的 sRGB 与 Display P3 上下对照
            for (i, rgb) in [(1.0, 0.0, 0.0), (0.0, 1.0, 0.0), (0.0, 0.0, 1.0)].enumerated() {
                NSColor(srgbRed: rgb.0, green: rgb.1, blue: rgb.2, alpha: 1).setFill()
                NSRect(x: 150 + CGFloat(i) * 24, y: 15, width: 22, height: 15).fill()
                NSColor(displayP3Red: rgb.0, green: rgb.1, blue: rgb.2, alpha: 1).setFill()
                NSRect(x: 150 + CGFloat(i) * 24, y: 0, width: 22, height: 15).fill()
            }
            NSColor.white.setFill()
            for i in 0..<12 { NSRect(x: 230 + CGFloat(i) * 3, y: 2, width: 0.5, height: 26).fill() }
            var x: CGFloat = 272
            for size in [7, 9, 11, 13, 15, 18] {
                drawText("\(size)字Ag", at: NSPoint(x: x, y: 3), size: CGFloat(size))
                x += CGFloat(size) * 3.7
            }
            for (i, radius) in [0, 4, 8, 15].enumerated() {
                NSColor.systemMint.setFill()
                NSBezierPath(roundedRect: NSRect(x: 590 + CGFloat(i) * 23, y: 0, width: 20, height: 30), xRadius: CGFloat(radius), yRadius: CGFloat(radius)).fill()
            }
        }
        return Stage(bar: makeBar([custom("cg", view)]), measure: {
            ["view": placement(view), "colorSpace": view.window?.colorSpace?.localizedName ?? "?"]
        })
    },
    Scenario(id: "R2-layers", title: "CALayer：渐变、发光、蒙版与 CIFilter") { _ in
        Stage(bar: makeBar([custom("layers", layerShowcase())]))
    },
    Scenario(id: "R3-metal", title: "Metal 全幅着色器") { _ in
        let view = MetalView()
        return Stage(bar: makeBar([custom("metal", view)]), settle: 2,
                     measure: { ["link": view.meter.stats, "presented": view.presented.stats] },
                     cleanup: { view.stop() })
    },
    Scenario(id: "R4-swiftui", title: "SwiftUI 托管视图：Canvas、SF Symbols、字体设计") { _ in
        let host = NSHostingView(rootView: SwiftUISample(animated: true))
        return Stage(bar: makeBar([custom("swiftui", host)]), settle: 2, measure: { ["view": placement(host)] })
    },
    Scenario(id: "R5-spritekit", title: "SpriteKit 场景") { _ in
        let view = SKView(frame: NSRect(x: 0, y: 0, width: 660, height: 30))
        view.widthAnchor.constraint(equalToConstant: 660).isActive = true
        let scene = SparkScene(size: CGSize(width: 660, height: 30))
        view.presentScene(scene)
        return Stage(bar: makeBar([custom("sprite", view)]), settle: 2,
                     measure: { ["scene": scene.meter.stats, "view": placement(view)] },
                     cleanup: { view.presentScene(nil) })
    },
]
