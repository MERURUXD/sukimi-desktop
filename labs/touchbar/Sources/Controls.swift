import AppKit

/// NSScrubber 与各系统项需要数据源和代理；一个对象全包，由场景的闭包持有。
final class ControlSource: NSObject, NSScrubberDataSource, NSScrubberDelegate, NSScrubberFlowLayoutDelegate,
    NSSharingServicePickerTouchBarItemDelegate {
    weak var lab: Lab?
    var count = 200
    private(set) var visible = NSRange()

    init(_ lab: Lab) { self.lab = lab }

    func numberOfItems(for scrubber: NSScrubber) -> Int { count }

    func scrubber(_ scrubber: NSScrubber, viewForItemAt index: Int) -> NSScrubberItemView {
        let view = scrubber.makeItem(withIdentifier: .init("text"), owner: nil) as! NSScrubberTextItemView
        view.title = "\(index + 1)"
        return view
    }

    func scrubber(_ scrubber: NSScrubber, layout: NSScrubberFlowLayout, sizeForItemAt itemIndex: Int) -> NSSize {
        NSSize(width: 44, height: 30)
    }

    func scrubber(_ s: NSScrubber, didSelectItemAt index: Int) { lab?.log("scrubber.select", ["index": index]) }
    func scrubber(_ s: NSScrubber, didHighlightItemAt index: Int) { lab?.log("scrubber.highlight", ["index": index]) }
    func scrubber(_ s: NSScrubber, didChangeVisibleRange r: NSRange) {
        visible = r
        lab?.log("scrubber.visible", ["from": r.location, "count": r.length])
    }
    func didBeginInteracting(with s: NSScrubber) { lab?.log("scrubber.begin") }
    func didFinishInteracting(with s: NSScrubber) { lab?.log("scrubber.finish", ["selected": s.selectedIndex]) }
    func didCancelInteracting(with s: NSScrubber) { lab?.log("scrubber.cancel") }

    func items(for pickerTouchBarItem: NSSharingServicePickerTouchBarItem) -> [Any] { ["Touch Bar Lab"] }

    @objc func pressed(_ sender: Any?) { lab?.log("action", ["sender": String(describing: type(of: sender!))]) }

    func scrubber(width: CGFloat, mode: NSScrubber.Mode) -> NSScrubber {
        let s = NSScrubber()
        s.register(NSScrubberTextItemView.self, forItemIdentifier: .init("text"))
        s.scrubberLayout = NSScrubberFlowLayout()
        s.dataSource = self
        s.delegate = self
        s.mode = mode
        s.selectionBackgroundStyle = .roundedBackground
        s.selectionOverlayStyle = .outlineOverlay
        s.showsAdditionalContentIndicators = true
        s.widthAnchor.constraint(equalToConstant: width).isActive = true
        s.reloadData()
        return s
    }
}

private func symbol(_ name: String) -> NSImage { NSImage(systemSymbolName: name, accessibilityDescription: name)! }

let controlScenarios: [Scenario] = [
    Scenario(id: "C1-buttons", title: "按钮样式", manual: "逐个按一下，观察按下态；开关按钮应保持选中。") { lab in
        let src = ControlSource(lab)
        func make(_ title: String) -> NSButton { NSButton(title: title, target: src, action: #selector(ControlSource.pressed)) }
        let plain = make("默认")
        let tinted = make("bezelColor")
        tinted.bezelColor = .systemBlue
        let image = NSButton(image: symbol("star.fill"), target: src, action: #selector(ControlSource.pressed))
        let both = NSButton(title: "图文", image: symbol("book"), target: src, action: #selector(ControlSource.pressed))
        let disabled = make("停用")
        disabled.isEnabled = false
        let toggle = make("开关")
        toggle.setButtonType(.pushOnPushOff)
        toggle.state = .on
        let views: [NSView] = [plain, tinted, image, both, disabled, toggle]
        let items = views.enumerated().map { custom("b\($0.offset)", $0.element) }
        return Stage(bar: makeBar(items), cleanup: { _ = src })
    },
    Scenario(id: "C1b-glass-buttons", title: "bezelStyle = .glass 的按钮", manual: "按住看有无玻璃的按压反馈。") { lab in
        let src = ControlSource(lab)
        let items = [NSColor?.none, .systemPink, .systemBlue].enumerated().map { i, tint in
            let b = NSButton(title: tint == nil ? "glass" : "glass 染色", target: src, action: #selector(ControlSource.pressed))
            if #available(macOS 26.0, *) { b.bezelStyle = .glass }
            b.bezelColor = tint
            return custom("glass\(i)", b)
        }
        let system = NSButtonTouchBarItem(identifier: ident("system"), title: "系统按钮项", image: symbol("book"), target: src, action: #selector(ControlSource.pressed))
        return Stage(bar: makeBar(items + [system]), cleanup: { _ = src })
    },
    Scenario(id: "C2-segmented", title: "分段控件") { lab in
        let src = ControlSource(lab)
        let one = NSSegmentedControl(labels: ["单页", "双页", "条漫"], trackingMode: .selectOne, target: src, action: #selector(ControlSource.pressed))
        one.selectedSegment = 1
        one.selectedSegmentBezelColor = .systemTeal
        let any = NSSegmentedControl(images: [symbol("sun.max"), symbol("moon"), symbol("sparkles")], trackingMode: .selectAny, target: src, action: #selector(ControlSource.pressed))
        any.setSelected(true, forSegment: 0)
        any.setSelected(true, forSegment: 2)
        let moment = NSSegmentedControl(labels: ["−", "100%", "+"], trackingMode: .momentary, target: src, action: #selector(ControlSource.pressed))
        moment.segmentStyle = .separated
        return Stage(bar: makeBar([custom("one", one), custom("any", any), custom("moment", moment)]), cleanup: { _ = src })
    },
    Scenario(id: "C3-slider", title: "原生滑块项", manual: "拖动滑块并松手，日志里看 action 触发时机；两端图标点按一次。") { lab in
        let src = ControlSource(lab)
        let slider = NSSliderTouchBarItem(identifier: ident("slider"))
        slider.label = "亮度"
        slider.slider.minValue = 0
        slider.slider.maxValue = 100
        slider.doubleValue = 30
        slider.minimumValueAccessory = NSSliderAccessory(image: symbol("sun.min"))
        slider.maximumValueAccessory = NSSliderAccessory(image: symbol("sun.max"))
        slider.minimumSliderWidth = 200
        slider.maximumSliderWidth = 320
        slider.target = src
        slider.action = #selector(ControlSource.pressed)
        let filled = NSSlider(value: 60, minValue: 0, maxValue: 100, target: src, action: #selector(ControlSource.pressed))
        filled.trackFillColor = .systemOrange
        filled.widthAnchor.constraint(equalToConstant: 180).isActive = true
        let bar = makeBar([slider, custom("plain", filled)])
        return Stage(bar: bar, steps: [
            // 主界面改值同步到 Touch Bar 的方向
            Step(name: "set-85") { slider.doubleValue = 85; filled.doubleValue = 10 },
        ], measure: { ["slider": slider.doubleValue] }, cleanup: { _ = src })
    },
    Scenario(id: "C4-scrubber", title: "NSScrubber（200 项）", manual: "左右滑动和点选；看日志里的 begin / highlight / select / finish 顺序。") { lab in
        let src = ControlSource(lab)
        let s = src.scrubber(width: 560, mode: .free)
        return Stage(bar: makeBar([custom("scrubber", s)]), steps: [
            Step(name: "select-120") {
                s.selectedIndex = 119
                s.scrollItem(at: 119, to: .center)
            },
            Step(name: "arrows-fixed") {
                s.showsArrowButtons = true
                s.mode = .fixed
            },
        ], measure: { ["from": src.visible.location, "count": src.visible.length, "selected": s.selectedIndex] })
    },
    Scenario(id: "C5-popover", title: "弹出项（含按住展开）", manual: "点「弹出」打开再关闭；按住「按住」拖到某项上松手。") { lab in
        let src = ControlSource(lab)
        let inner = NSSliderTouchBarItem(identifier: ident("pslider"))
        inner.label = "缩放"
        let pop = NSPopoverTouchBarItem(identifier: ident("pop"))
        pop.collapsedRepresentationLabel = "弹出"
        pop.popoverTouchBar = makeBar([custom("pscrub", src.scrubber(width: 480, mode: .free))])
        let hold = NSPopoverTouchBarItem(identifier: ident("hold"))
        hold.collapsedRepresentationLabel = "按住"
        let holdBar = makeBar([inner])
        hold.popoverTouchBar = holdBar
        hold.pressAndHoldTouchBar = holdBar
        return Stage(bar: makeBar([pop, hold]), steps: [
            Step(name: "shown") { pop.showPopover(nil) },
            Step(name: "dismissed") { pop.dismissPopover(nil) },
        ], cleanup: { pop.dismissPopover(nil); _ = src })
    },
    Scenario(id: "C6-pickers", title: "取色、选项、步进与分享项", manual: "依次打开每一项，确认展开后的系统界面与关闭方式。") { lab in
        let src = ControlSource(lab)
        let color = NSColorPickerTouchBarItem.colorPicker(withIdentifier: ident("color"))
        let picker = NSPickerTouchBarItem(identifier: ident("picker"), labels: ["适应宽", "适应高", "原始"], selectionMode: .selectOne, target: src, action: #selector(ControlSource.pressed))
        picker.selectedIndex = 0
        picker.collapsedRepresentationLabel = "适应"
        let stepper = NSStepperTouchBarItem(identifier: ident("stepper"), formatter: NumberFormatter())
        stepper.minValue = 1
        stepper.maxValue = 10
        stepper.value = 3
        let share = NSSharingServicePickerTouchBarItem(identifier: ident("share"))
        share.delegate = src
        let candidates = NSCandidateListTouchBarItem<NSString>(identifier: ident("candidates"))
        candidates.setCandidates(["第一话", "第二话", "番外"], forSelectedRange: NSRange(location: 0, length: 0), in: "")
        return Stage(bar: makeBar([color, picker, stepper, share, candidates]), cleanup: { _ = src })
    },
    Scenario(id: "C7-status", title: "文字、进度与开关", manual: "拨动开关。") { lab in
        let src = ControlSource(lab)
        let label = NSTextField(labelWithString: "17 / 204")
        label.font = .monospacedDigitSystemFont(ofSize: 0, weight: .regular)
        let progress = NSProgressIndicator()
        progress.isIndeterminate = false
        progress.doubleValue = 40
        progress.widthAnchor.constraint(equalToConstant: 160).isActive = true
        let spinner = NSProgressIndicator()
        spinner.style = .spinning
        spinner.startAnimation(nil)
        let level = NSLevelIndicator()
        level.levelIndicatorStyle = .continuousCapacity
        level.maxValue = 10
        level.doubleValue = 7
        level.widthAnchor.constraint(equalToConstant: 100).isActive = true
        let toggle = NSSwitch()
        toggle.target = src
        toggle.action = #selector(ControlSource.pressed)
        toggle.state = .on
        let items = [custom("label", label), custom("progress", progress), custom("spinner", spinner),
                     custom("level", level), custom("switch", toggle)]
        return Stage(bar: makeBar(items), cleanup: { _ = src })
    },
]
