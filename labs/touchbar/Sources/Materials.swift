import AppKit
import SwiftUI

/// 彩色衬底上按给定帧摆放的一组视图；材质实验都在这上面做，折射与否一眼可见。
private func backdrop(_ children: [NSView], width: CGFloat = 670) -> CanvasView {
    let view = CanvasView(width: width) { paintBackdrop($0) }
    children.forEach(view.addSubview)
    return view
}

/// 玻璃会把 contentView 拉满自身，文字需要包一层再居中，否则贴着上沿。
func centeredLabel(_ s: String) -> NSView {
    let t = NSTextField(labelWithString: s)
    t.font = .systemFont(ofSize: 12, weight: .semibold)
    t.translatesAutoresizingMaskIntoConstraints = false
    let box = NSView()
    box.addSubview(t)
    NSLayoutConstraint.activate([
        t.centerXAnchor.constraint(equalTo: box.centerXAnchor),
        t.centerYAnchor.constraint(equalTo: box.centerYAnchor),
    ])
    return box
}

@available(macOS 26.0, *)
private func glass(_ frame: NSRect, _ content: NSView, style: NSGlassEffectView.Style = .regular,
                   radius: CGFloat = 15, tint: NSColor? = nil) -> NSGlassEffectView {
    let g = NSGlassEffectView(frame: frame)
    g.style = style
    g.cornerRadius = radius
    g.tintColor = tint
    g.contentView = content
    return g
}

private func single(_ view: NSView, steps: [Step] = [], measure: @escaping () -> [String: Any] = { [:] }) -> Stage {
    Stage(bar: makeBar([custom("material", view)]), settle: 1.5, steps: steps, measure: measure)
}

private func unsupported(_ what: String) -> Stage {
    single(CanvasView(width: 400) { _ in drawText("本机系统不支持 \(what)", at: NSPoint(x: 8, y: 8)) })
}

@available(macOS 26.0, *)
struct GlassSample: View {
    final class Model: ObservableObject { @Published var expanded = false }
    @ObservedObject var model: Model
    @Namespace private var ns

    var body: some View {
        ZStack {
            Canvas { ctx, size in
                let colors: [SwiftUI.Color] = [.red, .orange, .yellow, .green, .teal, .blue, .purple, .white]
                for i in 0..<Int(size.width / 14) + 1 {
                    ctx.fill(Path(CGRect(x: Double(i) * 14, y: 0, width: 14, height: size.height)), with: .color(colors[i % colors.count]))
                }
            }
            HStack(spacing: 10) {
                Text("regular").padding(.horizontal, 12).frame(height: 30).glassEffect(.regular, in: .capsule)
                Text("clear").padding(.horizontal, 12).frame(height: 30).glassEffect(.clear, in: .capsule)
                Text("tint").padding(.horizontal, 12).frame(height: 30).glassEffect(.regular.tint(.pink.opacity(0.7)), in: .rect(cornerRadius: 6))
                Text("interactive").padding(.horizontal, 12).frame(height: 30).glassEffect(.regular.interactive(), in: .capsule)
                Button("Button.glass") {}.buttonStyle(.glass)
                GlassEffectContainer(spacing: 14) {
                    HStack(spacing: 8) {
                        Image(systemName: "book").frame(width: 34, height: 30).glassEffect().glassEffectID("a", in: ns)
                        if model.expanded {
                            Image(systemName: "bookmark").frame(width: 34, height: 30).glassEffect().glassEffectID("b", in: ns)
                            Image(systemName: "gearshape").frame(width: 34, height: 30).glassEffect().glassEffectID("c", in: ns)
                        }
                    }
                }
            }
            .font(.system(size: 12, weight: .semibold))
        }
        .frame(width: 670, height: 30)
    }
}

let materialScenarios: [Scenario] = [
    Scenario(id: "M1-visualeffect", title: "NSVisualEffectView：withinWindow 与 behindWindow") { _ in
        let kinds: [(String, NSVisualEffectView.Material, NSVisualEffectView.BlendingMode)] = [
            ("hud", .hudWindow, .withinWindow), ("menu", .menu, .withinWindow), ("sidebar", .sidebar, .withinWindow),
            ("titlebar", .titlebar, .withinWindow), ("popover", .popover, .withinWindow), ("behind", .hudWindow, .behindWindow),
        ]
        let views = kinds.enumerated().map { i, k -> NSView in
            let v = NSVisualEffectView(frame: NSRect(x: 8 + CGFloat(i) * 110, y: 0, width: 100, height: 30))
            v.material = k.1
            v.blendingMode = k.2
            v.state = .active
            v.wantsLayer = true
            v.layer?.cornerRadius = 8
            v.layer?.masksToBounds = true
            let t = centeredLabel(k.0)
            t.frame = v.bounds
            v.addSubview(t)
            return v
        }
        return single(backdrop(views))
    },
    Scenario(id: "M1b-visualeffect-black", title: "NSVisualEffectView 放在黑底与纯白衬底上") { _ in
        // 有材质的话，黑底上应看得见灰色底板
        let view = CanvasView(width: 660) { r in
            NSColor.white.setFill()
            NSRect(x: 340, y: 0, width: r.width - 340, height: r.height).fill()
        }
        for (i, material) in [NSVisualEffectView.Material.hudWindow, .menu, .windowBackground, .hudWindow, .menu, .windowBackground].enumerated() {
            let v = NSVisualEffectView(frame: NSRect(x: 8 + CGFloat(i) * 110, y: 0, width: 96, height: 30))
            v.material = material
            v.blendingMode = .withinWindow
            v.state = .active
            view.addSubview(v)
        }
        return single(view)
    },
    Scenario(id: "M2-glass-appkit", title: "NSGlassEffectView：样式、染色、圆角", manual: "触摸玻璃块，观察有无任何响应。") { _ in
        guard #available(macOS 26.0, *) else { return unsupported("NSGlassEffectView") }
        let specs: [(String, NSGlassEffectView.Style, CGFloat, NSColor?)] = [
            ("regular", .regular, 15, nil), ("clear", .clear, 15, nil), ("蓝色染", .regular, 15, NSColor.systemBlue.withAlphaComponent(0.6)),
            ("黑色染", .clear, 8, NSColor.black.withAlphaComponent(0.4)), ("方角", .regular, 0, nil), ("小圆角", .clear, 4, nil),
        ]
        let views = specs.enumerated().map { i, s in
            glass(NSRect(x: 10 + CGFloat(i) * 108, y: 0, width: 96, height: 30), centeredLabel(s.0), style: s.1, radius: s.2, tint: s.3)
        }
        return single(backdrop(views))
    },
    Scenario(id: "M3-glass-on-black", title: "玻璃直接放在 Touch Bar 的黑底上") { _ in
        guard #available(macOS 26.0, *) else { return unsupported("NSGlassEffectView") }
        let view = CanvasView(width: 500) { _ in }
        view.addSubview(glass(NSRect(x: 0, y: 0, width: 140, height: 30), centeredLabel("regular")))
        view.addSubview(glass(NSRect(x: 150, y: 0, width: 140, height: 30), centeredLabel("clear"), style: .clear))
        view.addSubview(glass(NSRect(x: 300, y: 0, width: 140, height: 30), centeredLabel("染色"), tint: .systemPurple))
        return single(view)
    },
    Scenario(id: "M4-glass-container", title: "NSGlassEffectContainerView：靠近时融合") { _ in
        guard #available(macOS 26.0, *) else { return unsupported("NSGlassEffectContainerView") }
        let a = glass(NSRect(x: 160, y: 0, width: 110, height: 30), centeredLabel("左"))
        let b = glass(NSRect(x: 360, y: 0, width: 110, height: 30), centeredLabel("右"))
        let content = NSView(frame: NSRect(x: 0, y: 0, width: 670, height: 30))
        content.addSubview(a)
        content.addSubview(b)
        let container = NSGlassEffectContainerView(frame: content.frame)
        container.spacing = 24
        container.contentView = content
        func move(_ x: CGFloat) {
            NSAnimationContext.runAnimationGroup { c in
                c.duration = 1.2
                b.animator().frame.origin.x = x
            }
        }
        return single(backdrop([container]), steps: [
            Step(name: "near", wait: 1.6) { move(280) },
            Step(name: "overlap", wait: 1.6) { move(230) },
            Step(name: "moving", wait: 0.5) { move(360) },
        ])
    },
    Scenario(id: "M5-glass-swiftui", title: "SwiftUI glassEffect、GlassEffectContainer 与变形", manual: "按住 interactive 与 Button.glass，观察按压形变与高光。") { _ in
        guard #available(macOS 26.0, *) else { return unsupported("glassEffect") }
        let model = GlassSample.Model()
        let host = NSHostingView(rootView: GlassSample(model: model))
        return single(host, steps: [
            Step(name: "morph-mid", wait: 0.15) { withAnimation(.bouncy(duration: 0.6)) { model.expanded = true } },
            Step(name: "morph-done", wait: 1.0) {},
        ])
    },
    Scenario(id: "M6-glass-interactive", title: "effectIsInteractive（macOS 27）与玻璃里的原生控件", manual: "分别按住两块「可交互」玻璃和静态玻璃，对比按压反馈；拖动玻璃里的滑块。") { lab in
        guard #available(macOS 27.0, *) else { return unsupported("effectIsInteractive") }
        let src = ControlSource(lab)
        let button = NSButton(title: "可交互·按钮", target: src, action: #selector(ControlSource.pressed))
        button.isBordered = false
        let a = glass(NSRect(x: 8, y: 0, width: 150, height: 30), button)
        a.effectIsInteractive = true
        let b = glass(NSRect(x: 170, y: 0, width: 150, height: 30), centeredLabel("可交互·clear"), style: .clear)
        b.effectIsInteractive = true
        let c = glass(NSRect(x: 332, y: 0, width: 110, height: 30), centeredLabel("静态"))
        let slider = NSSlider(value: 40, minValue: 0, maxValue: 100, target: src, action: #selector(ControlSource.pressed))
        let d = glass(NSRect(x: 454, y: 0, width: 210, height: 30), slider)
        d.effectIsInteractive = true
        return single(backdrop([a, b, c, d]), measure: { _ = src; return ["interactive": a.effectIsInteractive] })
    },
]
