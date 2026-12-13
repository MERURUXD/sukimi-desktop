import AppKit

/// 一个实验：build 每次现建一套独立的 NSTouchBar，换实验即丢弃，实验之间不共享状态。
struct Scenario {
    let id: String
    let title: String
    /// 需要人手操作时的步骤；nil 表示截屏与读数即可判定。
    var manual: String? = nil
    let build: (Lab) -> Stage
}

struct Stage {
    var bar: NSTouchBar
    /// 自动模式下首张截屏之前的等待；性能实验取长一些让读数稳定。
    var settle: TimeInterval = 0.9
    var steps: [Step] = []
    var measure: () -> [String: Any] = { [:] }
    var cleanup: () -> Void = {}
}

struct Step {
    let name: String
    var wait: TimeInterval = 0.9
    let run: () -> Void
}

let labGroups: [[Scenario]] = [
    layoutScenarios, controlScenarios, renderingScenarios, materialScenarios,
    inputScenarios, dynamicScenarios, perfScenarios, systemScenarios, takeoverScenarios,
]

// MARK: - 构造辅助

func ident(_ s: String) -> NSTouchBarItem.Identifier { .init("lab.\(s)") }

func custom(_ id: String, _ view: NSView) -> NSCustomTouchBarItem {
    let item = NSCustomTouchBarItem(identifier: ident(id))
    item.view = view
    item.customizationLabel = id
    return item
}

/// 用 templateItems 供项，避免每个实验各写一个 delegate。
func makeBar(_ items: [NSTouchBarItem], ids: [NSTouchBarItem.Identifier]? = nil) -> NSTouchBar {
    let bar = NSTouchBar()
    bar.templateItems = Set(items)
    bar.defaultItemIdentifiers = ids ?? items.map(\.identifier)
    return bar
}

func rect(_ r: NSRect) -> [String: Double] {
    ["x": Double(r.minX), "y": Double(r.minY), "w": Double(r.width), "h": Double(r.height)]
}

/// 视图在 Touch Bar 宿主窗口里的位置；不在窗口里说明该项没有显示。
func placement(_ view: NSView) -> Any {
    guard let w = view.window else { return "offscreen" }
    return ["inWindow": rect(view.convert(view.bounds, to: nil)), "windowWidth": Double(w.frame.width),
            "windowClass": w.className, "scale": Double(w.backingScaleFactor)]
}

func cpuSeconds() -> Double {
    var u = rusage()
    getrusage(RUSAGE_SELF, &u)
    func s(_ t: timeval) -> Double { Double(t.tv_sec) + Double(t.tv_usec) / 1e6 }
    return s(u.ru_utime) + s(u.ru_stime)
}

// MARK: - 应用

final class Lab: NSObject, NSApplicationDelegate, NSTableViewDataSource, NSTableViewDelegate {
    let scenarios: [Scenario]
    let auto: Bool
    private(set) var window: NSWindow!
    /// 需要主界面视图（焦点、文本框）的实验往这里放，换实验前自行撤掉。
    let host = NSStackView()
    private var table: NSTableView!
    private var logView: NSTextView!
    private var manualLabel: NSTextField!
    private var stepButton: NSButton!
    private var nextStep = 0
    private var stage: Stage?
    private var logFile: FileHandle?
    private var cpuStart = (cpu: 0.0, wall: 0.0)

    init(auto: Bool, only: String?, logPath: String?) {
        self.auto = auto
        let all = labGroups.flatMap { $0 }
        scenarios = only.map { p in all.filter { s in p.split(separator: ",").contains { s.id.hasPrefix($0) } } } ?? all
        super.init()
        if let logPath {
            FileManager.default.createFile(atPath: logPath, contents: nil)
            logFile = FileHandle(forWritingAtPath: logPath)
        }
    }

    // MARK: 记录

    /// 每条记录是一行 JSON，落盘；界面只显示最近若干行。
    func log(_ event: String, _ fields: [String: Any] = [:]) {
        var record = fields
        record["event"] = event
        record["t"] = (ProcessInfo.processInfo.systemUptime * 1000).rounded() / 1000
        record["scenario"] = currentID
        guard let data = try? JSONSerialization.data(withJSONObject: record, options: [.sortedKeys]) else { return }
        logFile?.write(data + Data("\n".utf8))
        if auto { return }
        let line = fields.keys.sorted().map { "\($0)=\(fields[$0]!)" }.joined(separator: " ")
        let store = logView.textStorage!
        store.append(NSAttributedString(string: "\(event) \(line)\n", attributes: [
            .font: NSFont.monospacedSystemFont(ofSize: 11, weight: .regular), .foregroundColor: NSColor.labelColor]))
        if store.length > 40_000 { store.deleteCharacters(in: NSRange(location: 0, length: store.length - 30_000)) }
        logView.scrollToEndOfDocument(nil)
    }

    private(set) var currentID = ""

    // MARK: 生命周期

    func applicationDidFinishLaunching(_ n: Notification) {
        buildMenu()
        buildWindow()
        NSApp.activate(ignoringOtherApps: true)
        log("environment", environment())
        if auto {
            DispatchQueue.main.asyncAfter(deadline: .now() + 1) { self.drive(0) }
        } else {
            table.selectRowIndexes([0], byExtendingSelection: false)
        }
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ app: NSApplication) -> Bool { true }

    private func environment() -> [String: Any] {
        let ws = NSWorkspace.shared
        var model = [CChar](repeating: 0, count: 64)
        var size = model.count
        sysctlbyname("hw.model", &model, &size, nil, 0)
        return ["os": ProcessInfo.processInfo.operatingSystemVersionString, "model": String(cString: model),
                "reduceMotion": ws.accessibilityDisplayShouldReduceMotion,
                "reduceTransparency": ws.accessibilityDisplayShouldReduceTransparency,
                "increaseContrast": ws.accessibilityDisplayShouldIncreaseContrast,
                "presentationMode": CFPreferencesCopyAppValue("PresentationModeGlobal" as CFString, "com.apple.touchbar.agent" as CFString) as? String ?? "default",
                "perAppMode": (CFPreferencesCopyAppValue("PresentationModePerApp" as CFString, "com.apple.touchbar.agent" as CFString) as? [String: String])?[Bundle.main.bundleIdentifier ?? ""] ?? "none"]
    }

    private func buildMenu() {
        let main = NSMenu()
        let appItem = main.addItem(withTitle: "", action: nil, keyEquivalent: "")
        appItem.submenu = NSMenu()
        appItem.submenu!.addItem(withTitle: "Quit Touch Bar Lab", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        let view = main.addItem(withTitle: "", action: nil, keyEquivalent: "")
        view.submenu = NSMenu(title: "View")
        view.submenu!.addItem(withTitle: "Customize Touch Bar…", action: #selector(NSApplication.toggleTouchBarCustomizationPalette(_:)), keyEquivalent: "")
        NSApp.mainMenu = main
    }

    private func buildWindow() {
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 960, height: 620),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable], backing: .buffered, defer: false)
        window.title = "Touch Bar Lab"
        window.isReleasedWhenClosed = false
        window.collectionBehavior = .fullScreenPrimary

        table = QuietTableView()
        let column = NSTableColumn(identifier: .init("scenario"))
        column.width = 400
        table.addTableColumn(column)
        table.headerView = nil
        table.dataSource = self
        table.delegate = self
        let list = NSScrollView()
        list.documentView = table
        list.hasVerticalScroller = true

        manualLabel = NSTextField(wrappingLabelWithString: "")
        manualLabel.isSelectable = false

        // 交互模式下逐步执行 Stage.steps；不接第一响应者，免得换掉焦点实验的栏
        stepButton = NSButton(title: "", target: self, action: #selector(advance))
        stepButton.refusesFirstResponder = true
        stepButton.isHidden = true

        let scroll = NSTextView.scrollableTextView()
        logView = (scroll.documentView as! NSTextView)
        logView.isEditable = false
        logView.isSelectable = false

        let right = NSStackView(views: [manualLabel, stepButton, host, scroll])
        right.orientation = .vertical
        right.alignment = .leading
        right.edgeInsets = NSEdgeInsets(top: 12, left: 12, bottom: 12, right: 12)
        let root = NSStackView(views: [list, right])
        root.spacing = 0
        list.widthAnchor.constraint(equalToConstant: 420).isActive = true
        window.contentView = root
        for v in [manualLabel!, scroll] {
            v.widthAnchor.constraint(equalTo: right.widthAnchor, constant: -24).isActive = true
        }
        scroll.heightAnchor.constraint(greaterThanOrEqualToConstant: 360).isActive = true
        window.center()
        window.makeKeyAndOrderFront(nil)
    }

    func numberOfRows(in tableView: NSTableView) -> Int { scenarios.count }

    func tableView(_ t: NSTableView, viewFor c: NSTableColumn?, row: Int) -> NSView? {
        NSTextField(labelWithString: "\(scenarios[row].id)  \(scenarios[row].title)")
    }

    func tableViewSelectionDidChange(_ n: Notification) {
        guard !auto, table.selectedRow >= 0 else { return }
        install(scenarios[table.selectedRow])
    }

    // MARK: 实验切换

    @discardableResult
    func install(_ s: Scenario) -> Stage {
        stage?.cleanup()
        window.touchBar = nil
        currentID = s.id
        let next = s.build(self)
        stage = next
        window.touchBar = next.bar
        if !auto {
            manualLabel.stringValue = s.manual.map { "\(s.title)\n\n手动步骤：\($0)" } ?? s.title
            log("installed")
            nextStep = 0
            showNextStep()
        }
        cpuStart = (cpuSeconds(), ProcessInfo.processInfo.systemUptime)
        return next
    }

    private func showNextStep() {
        guard let stage, !stage.steps.isEmpty else { return stepButton.isHidden = true }
        stepButton.isHidden = false
        stepButton.title = nextStep < stage.steps.count ? "下一步：\(stage.steps[nextStep].name)" : "重新开始"
    }

    @objc private func advance() {
        guard let stage else { return }
        guard nextStep < stage.steps.count else {
            install(scenarios[table.selectedRow])
            return
        }
        let step = stage.steps[nextStep]
        nextStep += 1
        log("step", ["name": step.name])
        step.run()
        showNextStep()
    }

    private func sample(_ name: String) {
        guard let stage else { return }
        let wall = ProcessInfo.processInfo.systemUptime - cpuStart.wall
        var fields = stage.measure()
        fields["capture"] = name
        fields["cpuPercent"] = ((cpuSeconds() - cpuStart.cpu) / wall * 1000).rounded() / 10
        // 有的实验会整栏替换，读当前挂着的那一套
        let bar = window.touchBar ?? stage.bar
        fields["barVisible"] = bar.isVisible
        fields["items"] = Dictionary(uniqueKeysWithValues: bar.itemIdentifiers.map {
            ($0.rawValue, bar.item(forIdentifier: $0)?.isVisible ?? false) })
        log("measure", fields)
    }

    // MARK: 自动模式

    /// 与外部驱动的约定：打印 @capture <名字> 后等标准输入回一行，期间主运行循环照常走动画。
    private func capture(_ name: String, then: @escaping () -> Void) {
        sample(name)
        print("@capture \(name)")
        DispatchQueue.global().async {
            _ = readLine()
            DispatchQueue.main.async(execute: then)
        }
    }

    private func drive(_ index: Int) {
        guard index < scenarios.count else {
            window.touchBar = nil
            stage?.cleanup()
            print("@done")
            NSApp.terminate(nil)
            return
        }
        let s = scenarios[index]
        NSApp.activate(ignoringOtherApps: true)
        let stage = install(s)
        print("@begin \(s.id)")
        func run(_ steps: ArraySlice<Step>) {
            guard let step = steps.first else { return drive(index + 1) }
            step.run()
            DispatchQueue.main.asyncAfter(deadline: .now() + step.wait) {
                self.capture("\(s.id)-\(step.name)") { run(steps.dropFirst()) }
            }
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + stage.settle) {
            self.capture(s.id) { run(stage.steps[...]) }
        }
    }
}

/// 列表不抢第一响应者之外的 Touch Bar：它自身不提供 touchBar，窗口上的实验栏得以显示。
final class QuietTableView: NSTableView {
    override func makeTouchBar() -> NSTouchBar? { nil }
}
