import AppKit

/// 一次挂载：何时占用 Touch Bar、用哪种方式，全由这里按窗口与应用的状态决定。
/// 每次通知和每次 Show 都重新求一遍「该是什么」，再从现状走过去，所以重复调用会收敛。
@MainActor final class Session: NSObject {
    enum Hold: Equatable {
        /// 整条还给系统。
        case none
        /// 私有接口盖住整条。
        case full
        /// window.touchBar，按系统设置决定是否留出控制条。
        case shared
    }

    private(set) var hold = Hold.none
    private weak var win: NSWindow?
    private let bar = NSTouchBar()
    let console = ConsoleView(frame: NSRect(x: 0, y: 0, width: 1004, height: 30))
    private var state: State?
    /// 整条模式下点了「临时显示系统控制条」：改用并存版，控制条上放一个回来的按钮。
    private var tray = false
    private var trayItem: NSCustomTouchBarItem?
    private var closed = false
    private var entered = false
    private var mode = SystemMode.withStrip
    private var observers: [(NotificationCenter, NSObjectProtocol)] = []

    private static let itemID = NSTouchBarItem.Identifier("app.sukimi.reader.console")
    private static let trayID = NSTouchBarItem.Identifier("app.sukimi.reader.back")

    init(win: NSWindow, onIntent: @escaping @Sendable (Intent) -> Void) {
        self.win = win
        super.init()
        console.emit = onIntent
        console.onTray = { [weak self] in
            self?.tray = true
            self?.evaluate()
        }
        let item = NSCustomTouchBarItem(identifier: Self.itemID)
        item.view = console
        bar.templateItems = [item]
        bar.defaultItemIdentifiers = [Self.itemID]

        let app = NotificationCenter.default
        for name in [NSApplication.didBecomeActiveNotification, NSApplication.didResignActiveNotification,
                     NSApplication.didHideNotification, NSApplication.didUnhideNotification] {
            observe(app, name, NSApp)
        }
        observe(app, NSApplication.willTerminateNotification, NSApp) { $0.close() }
        for name in [NSWindow.didBecomeKeyNotification, NSWindow.didResignKeyNotification,
                     NSWindow.didMiniaturizeNotification, NSWindow.didDeminiaturizeNotification,
                     NSWindow.didChangeOcclusionStateNotification] {
            observe(app, name, win)
        }
        observe(app, NSWindow.willCloseNotification, win) { $0.close() }
    }

    private func observe(_ center: NotificationCenter, _ name: Notification.Name, _ object: Any?,
                         _ run: @escaping @MainActor (Session) -> Void = { $0.evaluate() }) {
        let token = center.addObserver(forName: name, object: object, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                if let self { run(self) }
            }
        }
        observers.append((center, token))
    }

    func show(_ s: State) {
        guard !closed else { return }
        state = s
        console.update(state: s, animated: hold != .none)
        evaluate()
    }

    /// 撤下：之后这次挂载再也不会占用。
    func close() {
        guard !closed else { return }
        closed = true
        evaluate()
        for (c, t) in observers { c.removeObserver(t) }
        observers = []
        console.emit = { _ in }
        console.onTray = {}
    }

    private var wanted: Hold {
        // 别的窗口成了主窗口（含系统的存储面板）也算离开，让对话框用上 Touch Bar
        guard !closed, let win, let state, !state.suspended, NSApp.isActive, !NSApp.isHidden,
              win.isVisible, win.isKeyWindow, !win.isMiniaturized else { return .none }
        if hold == .none { mode = .current }
        return fullWanted(state) && !tray ? .full : .shared
    }

    /// 并存版在系统不显示 App 控制时看不到，那就也盖住整条（控制条按钮照样可临时让出）。
    private func fullWanted(_ s: State) -> Bool {
        SystemModal.available && (s.placement == .full || mode == .system)
    }

    func evaluate() {
        let want = wanted
        if want == .none { tray = false }
        if want != hold {
            let was = hold
            leave()
            configure(for: want)
            hold = enter(want)
            if hold != want { configure(for: hold) }
            if hold == .none {
                console.reset()
            } else if was == .none && !entered {
                entered = true
                console.entrance()
            } else {
                console.fadeIn()
            }
        } else if hold == .shared, let win, win.touchBar !== bar {
            win.touchBar = bar
        }
        syncTray()
    }

    private func configure(for h: Hold) {
        guard h != .none, let state else { return }
        console.env = Self.layout(for: h, mode: mode, screenWidth: SystemModal.screenWidth,
                                  tray: fullWanted(state) && SystemTray.available)
    }

    static func layout(for hold: Hold, mode: SystemMode, screenWidth: CGFloat, tray: Bool) -> Env {
        // 带虚拟 Esc 的机型在公开接口下由系统保留左端，只有接管整条时才自己画 Esc。
        let compact = hold == .shared && mode != .appOnly
        let width = hold == .full ? max(screenWidth, 1004) : (compact ? 685 : 1004)
        return Env(width: width, compact: compact, esc: hold == .full && screenWidth > 1004,
                   tray: tray && mode != .appOnly)
    }

    private func enter(_ h: Hold) -> Hold {
        switch h {
        case .none:
            return .none
        case .full:
            SystemModal.showsCloseBox(false)
            if SystemModal.present(bar) { return .full }
            return enter(.shared)
        case .shared:
            guard let win else { return .none }
            win.touchBar = bar
            return .shared
        }
    }

    private func leave() {
        switch hold {
        case .none: break
        case .full: SystemModal.dismiss(bar)
        case .shared:
            // 只撤自己挂的那一套
            if let win, win.touchBar === bar { win.touchBar = nil }
        }
        hold = .none
    }

    private func syncTray() {
        let want = tray && hold == .shared && SystemTray.available
        if want, trayItem == nil, let state {
            let item = NSCustomTouchBarItem(identifier: Self.trayID)
            item.view = trayButton(state)
            SystemTray.add(item)
            trayItem = item
        } else if !want, let item = trayItem {
            SystemTray.remove(item)
            trayItem = nil
        }
    }

    private func trayButton(_ s: State) -> NSButton {
        let ink = s.onAccentColor
        let icon = NSImage(size: NSSize(width: 14, height: 14), flipped: true) { r in
            if let ctx = NSGraphicsContext.current?.cgContext { Paint.icon(.console, in: r, ink: ink, ctx: ctx) }
            return true
        }
        let b = NSButton(title: "Sukimi", image: icon, target: self, action: #selector(backToConsole))
        b.attributedTitle = Paint.string("Sukimi", 12, .semibold, ink)
        b.imagePosition = .imageLeading
        b.bezelColor = s.accentColor.ns
        b.setAccessibilityLabel(s.text.backToConsole)
        return b
    }

    @objc private func backToConsole() {
        tray = false
        evaluate()
    }
}
