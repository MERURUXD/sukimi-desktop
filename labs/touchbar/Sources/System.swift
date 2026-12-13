import AppKit

private func plain(_ lab: Lab, _ title: String) -> (NSTouchBar, NSButton) {
    let b = NSButton(title: title, target: nil, action: nil)
    b.bezelColor = .systemPink
    return (makeBar([custom("state", b), custom("ruler", ruler(width: 420))]), b)
}

private func appState(_ lab: Lab) -> [String: Any] {
    ["active": NSApp.isActive, "key": lab.window.isKeyWindow, "occluded": !lab.window.occlusionState.contains(.visible),
     "fullScreen": lab.window.styleMask.contains(.fullScreen)]
}

let systemScenarios: [Scenario] = [
    Scenario(id: "S1-appearance", title: "语义色与外观") { _ in
        var appearance = ""
        let view = CanvasView(width: 660) { r in
            appearance = NSAppearance.currentDrawing().name.rawValue
            let colors: [(String, NSColor)] = [("label", .labelColor), ("2nd", .secondaryLabelColor), ("3rd", .tertiaryLabelColor),
                ("4th", .quaternaryLabelColor), ("control", .controlColor), ("accent", .controlAccentColor),
                ("window", .windowBackgroundColor), ("sep", .separatorColor), ("selected", .selectedControlColor)]
            for (i, c) in colors.enumerated() {
                let x = CGFloat(i) * 72
                c.1.setFill()
                NSRect(x: x, y: 0, width: 68, height: 12).fill()
                drawText(c.0, at: NSPoint(x: x + 2, y: 15), color: c.1)
            }
        }
        return Stage(bar: makeBar([custom("colors", view)]), steps: [
            Step(name: "light-app") { NSApp.appearance = NSAppearance(named: .aqua) },
        ], measure: { ["appearance": appearance, "accessibilityLabel": view.accessibilityLabel() ?? ""] },
        cleanup: { NSApp.appearance = nil })
    },
    Scenario(id: "S2-sheet", title: "模态对话框接管 Touch Bar") { lab in
        let (bar, _) = plain(lab, "实验栏")
        var alert: NSAlert?
        func close() {
            if let a = alert { lab.window.endSheet(a.window) }
            alert = nil
        }
        return Stage(bar: bar, steps: [
            Step(name: "open", wait: 1.5) {
                let a = NSAlert()
                a.messageText = "Touch Bar Lab 对话框"
                a.addButton(withTitle: "确定")
                a.addButton(withTitle: "取消")
                alert = a
                a.beginSheetModal(for: lab.window) { _ in }
            },
            Step(name: "closed", wait: 1.5) { close() },
        ], measure: { appState(lab) }, cleanup: close)
    },
    Scenario(id: "S3-fullscreen", title: "全屏与退出全屏") { lab in
        let (bar, _) = plain(lab, "全屏")
        return Stage(bar: bar, steps: [
            Step(name: "entered", wait: 2.5) { lab.window.toggleFullScreen(nil) },
            Step(name: "exited", wait: 2.5) { lab.window.toggleFullScreen(nil) },
        ], measure: { appState(lab) })
    },
    Scenario(id: "S4-miniaturize", title: "最小化与还原") { lab in
        let (bar, _) = plain(lab, "最小化")
        return Stage(bar: bar, steps: [
            Step(name: "miniaturized", wait: 2) { lab.window.miniaturize(nil) },
            Step(name: "restored", wait: 2) { lab.window.deminiaturize(nil); NSApp.activate(ignoringOtherApps: true) },
        ], measure: { appState(lab) })
    },
    Scenario(id: "S5-inactive", title: "应用隐藏后 Touch Bar 归还给别人") { lab in
        let (bar, _) = plain(lab, "前台")
        return Stage(bar: bar, steps: [
            Step(name: "hidden", wait: 2) { NSApp.hide(nil) },
            Step(name: "unhidden", wait: 2) { NSApp.unhide(nil); NSApp.activate(ignoringOtherApps: true) },
        ], measure: { appState(lab) })
    },
]
