import AppKit

/// 私有 API：让一套 NSTouchBar 盖住整条 Touch Bar，不受系统显示方式与控制条限制。
/// MTMR、Pock、LyriMuse 用的是同一组入口。取不到时返回 false，调用方退回普通的 window.touchBar。
enum SystemModal {
    private static let dfr = dlopen("/System/Library/PrivateFrameworks/DFRFoundation.framework/DFRFoundation", RTLD_NOW)

    private static func classMethod(_ name: String) -> (Selector, IMP)? {
        let selector = NSSelectorFromString(name)
        guard let method = class_getClassMethod(NSTouchBar.self, selector) else { return nil }
        return (selector, method_getImplementation(method))
    }

    private static func symbol<T>(_ name: String, as: T.Type) -> T? {
        dlsym(dfr, name).map { unsafeBitCast($0, to: T.self) }
    }

    /// placement 1 连控制条一起盖住，0 保留控制条。
    @discardableResult
    static func present(_ bar: NSTouchBar, placement: Int64) -> Bool {
        guard let (selector, imp) = classMethod("presentSystemModalTouchBar:placement:systemTrayItemIdentifier:") else { return false }
        typealias Fn = @convention(c) (AnyClass, Selector, NSTouchBar, Int64, NSString?) -> Void
        unsafeBitCast(imp, to: Fn.self)(NSTouchBar.self, selector, bar, placement, nil)
        return true
    }

    @discardableResult
    private static func send(_ name: String, _ bar: NSTouchBar) -> Bool {
        guard let (selector, imp) = classMethod(name) else { return false }
        typealias Fn = @convention(c) (AnyClass, Selector, NSTouchBar) -> Void
        unsafeBitCast(imp, to: Fn.self)(NSTouchBar.self, selector, bar)
        return true
    }

    @discardableResult static func dismiss(_ bar: NSTouchBar) -> Bool { send("dismissSystemModalTouchBar:", bar) }
    @discardableResult static func minimize(_ bar: NSTouchBar) -> Bool { send("minimizeSystemModalTouchBar:", bar) }

    /// 最前应用接管时系统关闭按钮的进程级开关（MTMR 设为 false）。本机 placement 1 下开关前后都没有按钮。
    @discardableResult
    static func showsCloseBox(_ show: Bool) -> Bool {
        typealias Fn = @convention(c) (Bool) -> Void
        guard let fn = symbol("DFRSystemModalShowsCloseBoxWhenFrontMost", as: Fn.self) else { return false }
        fn(show)
        return true
    }

    /// 整条屏幕的尺寸（点）。
    static func screenSize() -> [String: Double] {
        typealias Main = @convention(c) () -> UnsafeMutableRawPointer?
        typealias Size = @convention(c) (UnsafeMutableRawPointer) -> CGSize
        guard let main = symbol("DFRTouchBarGetMain", as: Main.self), let display = main(),
              let size = symbol("DFRTouchBarGetScreenSize", as: Size.self)?(display) else { return [:] }
        return ["w": Double(size.width), "h": Double(size.height)]
    }
}

/// 一套用于接管的栏和挂在窗口上的普通栏：普通栏作对照，也是退出接管后该看到的东西。
private func takeover(_ modal: NSTouchBar, view: NSView, steps: [Step] = []) -> Stage {
    Stage(bar: makeBar([custom("normal", ruler())]), steps: steps,
          measure: { ["modalVisible": modal.isVisible, "view": placement(view), "screen": SystemModal.screenSize(),
                      "active": NSApp.isActive] },
          cleanup: {
              SystemModal.dismiss(modal)
              SystemModal.showsCloseBox(true)
          })
}

let takeoverScenarios: [Scenario] = [
    Scenario(id: "T1-takeover", title: "私有 API：接管整条的宽度与各种摆法") { _ in
        let view = ruler()
        let modal = makeBar([custom("modal", view)])
        func show(_ p: Int64) {
            SystemModal.dismiss(modal)
            SystemModal.present(modal, placement: p)
        }
        return takeover(modal, view: view, steps: [
            Step(name: "placement1", wait: 1.5) { show(1) },
            Step(name: "no-closebox", wait: 1.5) { SystemModal.showsCloseBox(false); show(1) },
            Step(name: "esc", wait: 1.5) {
                modal.templateItems.insert(NSButtonTouchBarItem(identifier: ident("esc"), title: "esc", target: nil, action: nil))
                modal.escapeKeyReplacementItemIdentifier = ident("esc")
                show(1)
            },
            Step(name: "placement0", wait: 1.5) { show(0) },
            Step(name: "minimized", wait: 1.5) { SystemModal.minimize(modal) },
            Step(name: "dismissed", wait: 1.5) { SystemModal.dismiss(modal) },
        ])
    },
    Scenario(id: "T2-deactivate", title: "接管后应用切走：系统是否自动归还") { _ in
        let view = ruler()
        let modal = makeBar([custom("modal", view)])
        return takeover(modal, view: view, steps: [
            Step(name: "presented", wait: 1.5) { SystemModal.showsCloseBox(false); SystemModal.present(modal, placement: 1) },
            Step(name: "app-hidden", wait: 2) { NSApp.hide(nil) },
            Step(name: "app-unhidden", wait: 2) { NSApp.unhide(nil); NSApp.activate(ignoringOtherApps: true) },
            Step(name: "dismissed", wait: 1.5) { SystemModal.dismiss(modal) },
        ])
    },
    Scenario(id: "T3-native", title: "接管下的原生控件与弹出",
             manual: "拖滑块并松手；点「设置」看面板能否展开、能否收回。") { lab in
        let slider = NSSliderTouchBarItem(identifier: ident("slider"))
        let probe = ProbeSliderTarget()
        probe.log = { [weak lab] in lab?.log($0, $1) }
        slider.target = probe
        slider.action = #selector(ProbeSliderTarget.moved)
        slider.label = "页"
        slider.slider.maxValue = 40
        slider.slider.doubleValue = 12
        let popover = NSPopoverTouchBarItem(identifier: ident("popover"))
        popover.collapsedRepresentationLabel = "设置"
        popover.popoverTouchBar = makeBar([custom("inside", ruler())])
        let segments = custom("segments", NSSegmentedControl(labels: ["单页", "双页", "长条"], trackingMode: .selectOne, target: nil, action: nil))
        let modal = makeBar([slider, segments, popover])
        SystemModal.showsCloseBox(false)
        SystemModal.present(modal, placement: 1)
        var stage = takeover(modal, view: slider.slider, steps: [
            Step(name: "popover", wait: 1.5) { popover.showPopover(nil) },
            Step(name: "popover-closed", wait: 1.5) { popover.dismissPopover(nil) },
        ])
        // target 是弱引用，跟着实验一起留住
        let cleanup = stage.cleanup
        stage.cleanup = { _ = probe; cleanup() }
        return stage
    },
    Scenario(id: "T4-touch", title: "接管下的原始触摸",
             manual: "从最左端划到最右端几次，再用两指、三指触摸；确认左端没有系统按钮挡住。然后 ⌘Tab 切到别的应用看看 Touch Bar，再切回来。") { lab in
        let view = TouchSurface("takeover", lab: lab)
        let modal = makeBar([custom("modal", view)])
        SystemModal.showsCloseBox(false)
        SystemModal.present(modal, placement: 1)
        return takeover(modal, view: view)
    },
]
