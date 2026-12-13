import AppKit

/// 自带一套栏的可聚焦视图，用来看响应链上的合并规则。
private final class BarView: NSView {
    let bar: NSTouchBar
    init(_ title: String, proxy: Bool) {
        let button = NSButton(title: title, target: nil, action: nil)
        button.bezelColor = .systemGreen
        let item = custom(title, button)
        bar = makeBar([item], ids: proxy ? [item.identifier, .otherItemsProxy] : [item.identifier])
        super.init(frame: NSRect(x: 0, y: 0, width: 200, height: 24))
        widthAnchor.constraint(equalToConstant: 200).isActive = true
        heightAnchor.constraint(equalToConstant: 24).isActive = true
        wantsLayer = true
        layer?.backgroundColor = NSColor.systemGreen.withAlphaComponent(0.3).cgColor
    }
    required init?(coder: NSCoder) { fatalError() }
    override var acceptsFirstResponder: Bool { true }
    override func makeTouchBar() -> NSTouchBar? { bar }
}

private func tag(_ id: String, _ color: NSColor) -> NSCustomTouchBarItem {
    let b = NSButton(title: id, target: nil, action: nil)
    b.bezelColor = color
    return custom(id, b)
}

let dynamicScenarios: [Scenario] = [
    Scenario(id: "D1-items", title: "运行中改项目列表与显隐") { _ in
        let items = [tag("A", .systemBlue), tag("B", .systemRed), tag("C", .systemGray), tag("D", .systemPurple)]
        let bar = makeBar(items, ids: [ident("A"), ident("B")])
        return Stage(bar: bar, steps: [
            Step(name: "insert") { bar.defaultItemIdentifiers = [ident("A"), ident("C"), ident("B")] },
            Step(name: "replace") { bar.defaultItemIdentifiers = [ident("D")] },
            Step(name: "view-swap") {
                (bar.item(forIdentifier: ident("D")) as? NSCustomTouchBarItem)?.view = NSTextField(labelWithString: "同一项换了视图")
            },
            Step(name: "hidden") { bar.item(forIdentifier: ident("D"))?.view?.isHidden = true },
        ])
    },
    Scenario(id: "D2-resize", title: "自定义视图宽度动画与相邻项让位") { _ in
        let grow = CanvasView(width: 80) { r in
            NSColor.systemIndigo.setFill()
            NSBezierPath(roundedRect: r, xRadius: 8, yRadius: 8).fill()
            drawText("\(Int(r.width))", at: NSPoint(x: 8, y: 8))
        }
        let next = tag("邻居", .systemOrange)
        let bar = makeBar([custom("grow", grow), next])
        func animate(_ w: CGFloat, _ duration: TimeInterval) {
            NSAnimationContext.runAnimationGroup { c in
                c.duration = duration
                c.timingFunction = CAMediaTimingFunction(name: .easeInEaseOut)
                grow.setWidth(w, animated: true)
            }
        }
        return Stage(bar: bar, steps: [
            Step(name: "mid", wait: 1.0) { animate(420, 2) },
            Step(name: "end", wait: 1.5) {},
            Step(name: "back", wait: 1.0) { animate(80, 0.3) },
        ], measure: { ["grow": placement(grow), "neighbor": placement(next.view)] })
    },
    Scenario(id: "D3-replace", title: "整栏替换 200 次的主线程耗时") { lab in
        var ms = 0.0
        func build(_ i: Int) -> NSTouchBar { makeBar([tag("第\(i)版", .systemTeal), tag("固定", .systemGray)]) }
        return Stage(bar: build(0), steps: [
            Step(name: "after", wait: 1.0) {
                let start = CACurrentMediaTime()
                for i in 1...200 {
                    lab.window.touchBar = build(i)
                    CATransaction.flush()
                }
                ms = (CACurrentMediaTime() - start) * 1000
            },
        ], measure: { ["totalMs": ms, "perReplaceMs": ms / 200] })
    },
    Scenario(id: "D4-responder", title: "响应链合并：第一响应者、文本框与 otherItemsProxy") { lab in
        let outer = [tag("窗口前", .systemBlue), tag("窗口后", .systemRed)]
        let bar = makeBar(outer, ids: [ident("窗口前"), .otherItemsProxy, ident("窗口后")])
        let merged = BarView("内层(含代理)", proxy: true)
        let alone = BarView("内层(无代理)", proxy: false)
        let field = NSTextField(string: "文本框的系统栏")
        field.widthAnchor.constraint(equalToConstant: 200).isActive = true
        [merged, alone, field].forEach(lab.host.addArrangedSubview)
        func focus(_ v: NSView?) { lab.window.makeFirstResponder(v) }
        focus(nil)
        return Stage(bar: bar, steps: [
            Step(name: "inner-proxy") { focus(merged) },
            Step(name: "inner-noproxy") { focus(alone) },
            Step(name: "textfield", wait: 1.5) { focus(field) },
            Step(name: "blur") { focus(nil) },
        ], measure: { ["firstResponder": lab.window.firstResponder?.className ?? "nil"] },
        cleanup: { focus(nil); lab.host.arrangedSubviews.forEach { $0.removeFromSuperview() } })
    },
]
