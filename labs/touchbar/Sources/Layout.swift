import AppKit

/// 标尺：量出应用区域实际给到的宽度（系统没有提供查询可用宽度的 API）。
func ruler(width: CGFloat? = nil) -> CanvasView {
    CanvasView(width: width) { r in
        NSColor(white: 0.18, alpha: 1).setFill()
        r.fill()
        NSColor.white.setFill()
        var x: CGFloat = 0
        while x <= r.width {
            let major = Int(x) % 100 == 0
            NSRect(x: x, y: 0, width: 1, height: major ? 12 : (Int(x) % 50 == 0 ? 8 : 4)).fill()
            if major { drawText("\(Int(x))", at: NSPoint(x: x + 2, y: 14), size: 9) }
            x += 10
        }
        drawText("\(Int(r.width))×\(Int(r.height))pt", at: NSPoint(x: r.width - 70, y: 14), size: 10, color: .systemYellow)
    }
}

private func button(_ id: String, _ title: String, priority: NSTouchBarItem.Priority = .normal) -> NSTouchBarItem {
    let item = custom(id, NSButton(title: title, target: nil, action: nil))
    item.visibilityPriority = priority
    return item
}

private func frames(_ bar: NSTouchBar) -> [String: Any] {
    var out: [String: Any] = [:]
    for id in bar.itemIdentifiers {
        if let v = bar.item(forIdentifier: id)?.view { out[id.rawValue] = placement(v) }
    }
    return ["frames": out]
}

private func framed(_ bar: NSTouchBar, steps: [Step] = [], cleanup: @escaping () -> Void = {}) -> Stage {
    Stage(bar: bar, steps: steps, measure: { frames(bar) }, cleanup: cleanup)
}

let layoutScenarios: [Scenario] = [
    Scenario(id: "L1-ruler", title: "可用宽度标尺") { _ in
        let view = ruler()
        let bar = makeBar([custom("ruler", view)])
        return framed(bar, steps: [
            Step(name: "escape-replaced") {
                let esc = NSButtonTouchBarItem(identifier: ident("esc"), title: "esc 位", target: nil, action: nil)
                bar.templateItems.insert(esc)
                bar.escapeKeyReplacementItemIdentifier = ident("esc")
            },
        ])
    },
    Scenario(id: "L2-spacing", title: "间距、弹性空白与 principal 居中") { _ in
        let ids: [NSTouchBarItem.Identifier] = [ident("a"), .fixedSpaceSmall, ident("b"), .fixedSpaceLarge, ident("c"), .flexibleSpace, ident("d")]
        let bar = makeBar([button("a", "A"), button("b", "B"), button("c", "C"), button("d", "D")], ids: ids)
        return framed(bar, steps: [
            Step(name: "principal-b") { bar.principalItemIdentifier = ident("b") },
        ])
    },
    Scenario(id: "L3-overflow", title: "超宽时按 visibilityPriority 隐藏") { _ in
        var items: [NSTouchBarItem] = []
        for i in 0..<12 {
            let p: NSTouchBarItem.Priority = i == 11 ? .high : (i == 0 ? .low : .normal)
            items.append(button("i\(i)", "项目\(i)\(p == .high ? "↑" : p == .low ? "↓" : "")", priority: p))
        }
        return framed(makeBar(items))
    },
    Scenario(id: "L4-group", title: "组：等宽、压缩、右到左") { _ in
        let inner = ["一", "二", "三"].enumerated().map { button("g\($0.offset)", $0.element) }
        let group = NSGroupTouchBarItem(identifier: ident("group"), items: inner)
        group.prefersEqualWidths = true
        let tail = button("tail", "组外")
        let bar = makeBar([group, tail], ids: [ident("group"), .flexibleSpace, ident("tail")])
        return framed(bar, steps: [
            Step(name: "rtl") { group.groupUserInterfaceLayoutDirection = .rightToLeft },
            // 同样的属性在上栏之前设好，对照运行中修改是否生效
            Step(name: "rtl-rebuilt") {
                let fresh = NSGroupTouchBarItem(identifier: ident("group2"), items: ["一", "二", "三"].enumerated().map { button("h\($0.offset)", $0.element) })
                fresh.groupUserInterfaceLayoutDirection = .rightToLeft
                fresh.prefersEqualWidths = true
                fresh.preferredItemWidth = 120
                bar.templateItems.insert(fresh)
                bar.defaultItemIdentifiers = [ident("group2"), .flexibleSpace, ident("tail")]
            },
        ])
    },
    Scenario(id: "L5-custom-full", title: "单个自定义视图能否铺满高度与宽度") { _ in
        let view = CanvasView { r in
            NSColor.systemPink.setFill()
            r.fill()
            NSColor.white.setStroke()
            let p = NSBezierPath(rect: r.insetBy(dx: 0.5, dy: 0.5))
            p.stroke()
            drawText("满幅 \(Int(r.width))×\(Int(r.height))", at: NSPoint(x: 8, y: 8))
        }
        return framed(makeBar([custom("full", view)]))
    },
    Scenario(id: "L6-customize", title: "系统的自定义触控栏面板", manual: "在面板里把「可选项」拖到 Touch Bar 上，确认能增删与重排，然后点完成。") { _ in
        let items = [button("fixed", "固定项"), button("removable", "可移除"), button("extra", "可选项")]
        let bar = makeBar(items, ids: [ident("fixed"), ident("removable")])
        bar.customizationIdentifier = "io.github.meruruxd.sukimi.touchbarlab.custom"
        bar.customizationRequiredItemIdentifiers = [ident("fixed")]
        bar.customizationAllowedItemIdentifiers = [ident("fixed"), ident("removable"), ident("extra"), .flexibleSpace]
        var open = false
        func toggle() {
            NSApp.toggleTouchBarCustomizationPalette(nil)
            open.toggle()
        }
        return framed(bar, steps: [
            Step(name: "palette", wait: 2.0) { toggle() },
            Step(name: "closed", wait: 4) { toggle() },
        ], cleanup: { if open { toggle() } })
    },
]
