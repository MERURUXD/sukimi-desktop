import AppKit

// 私有入口：接管整条（presentSystemModalTouchBar）与系统控制条上的按钮（addSystemTrayItem）。
// MTMR、Pock 用的是同一组；任何一个取不到都按「没有」处理，调用方自己退回公开接口。

private let dfr = dlopen("/System/Library/PrivateFrameworks/DFRFoundation.framework/DFRFoundation", RTLD_NOW)

private func symbol<T>(_ name: String, as: T.Type) -> T? {
    guard let dfr else { return nil }
    return dlsym(dfr, name).map { unsafeBitCast($0, to: T.self) }
}

private func classMethod(_ cls: AnyClass, _ name: String) -> (Selector, IMP)? {
    let selector = NSSelectorFromString(name)
    guard let method = class_getClassMethod(cls, selector) else { return nil }
    return (selector, method_getImplementation(method))
}

enum SystemModal {
    private static let presentName = "presentSystemModalTouchBar:placement:systemTrayItemIdentifier:"

    static var available: Bool { classMethod(NSTouchBar.self, presentName) != nil }

    /// 整条屏幕的宽度（点）；没有 Touch Bar 或取不到时为 0。
    static let screenWidth: CGFloat = {
        typealias Main = @convention(c) () -> UnsafeMutableRawPointer?
        typealias Size = @convention(c) (UnsafeMutableRawPointer) -> CGSize
        guard let main = symbol("DFRTouchBarGetMain", as: Main.self), let display = main(),
              let size = symbol("DFRTouchBarGetScreenSize", as: Size.self)?(display) else { return 0 }
        return size.width
    }()

    static var hasTouchBar: Bool { screenWidth > 0 }

    /// placement 1 连控制条一起盖住。
    static func present(_ bar: NSTouchBar) -> Bool {
        guard let (selector, imp) = classMethod(NSTouchBar.self, presentName) else { return false }
        typealias Fn = @convention(c) (AnyClass, Selector, NSTouchBar, Int64, NSString?) -> Void
        unsafeBitCast(imp, to: Fn.self)(NSTouchBar.self, selector, bar, 1, nil)
        return true
    }

    static func dismiss(_ bar: NSTouchBar) {
        guard let (selector, imp) = classMethod(NSTouchBar.self, "dismissSystemModalTouchBar:") else { return }
        typealias Fn = @convention(c) (AnyClass, Selector, NSTouchBar) -> Void
        unsafeBitCast(imp, to: Fn.self)(NSTouchBar.self, selector, bar)
    }

    /// 最前应用接管时系统关闭按钮的进程级开关。
    static func showsCloseBox(_ show: Bool) {
        typealias Fn = @convention(c) (Bool) -> Void
        symbol("DFRSystemModalShowsCloseBoxWhenFrontMost", as: Fn.self)?(show)
    }
}

/// 系统设置里 Touch Bar 显示什么。只有「App 控制」类时 window.touchBar 才会出现；
/// 设为「展开的控制条」等时它根本不显示，私有接口的 placement 0 也不显示，只有整条盖住还管用。
enum SystemMode {
    case appOnly, withStrip, system

    static var current: SystemMode {
        let app = "com.apple.touchbar.agent" as CFString
        CFPreferencesAppSynchronize(app)
        // 没设过时系统默认是「App 控制与控制条」
        let global = CFPreferencesCopyAppValue("PresentationModeGlobal" as CFString, app) as? String
        let overrides = CFPreferencesCopyAppValue("PresentationModePerApp" as CFString, app) as? [String: String]
        switch Bundle.main.bundleIdentifier.flatMap({ overrides?[$0] }) ?? global ?? "appWithControlStrip" {
        case "app": return .appOnly
        case "appWithControlStrip": return .withStrip
        default: return .system
        }
    }
}

enum SystemTray {
    private typealias Presence = @convention(c) (NSString, Bool) -> Void
    private static let presence = symbol("DFRElementSetControlStripPresenceForIdentifier", as: Presence.self)

    static var available: Bool {
        presence != nil && classMethod(NSTouchBarItem.self, "addSystemTrayItem:") != nil
            && classMethod(NSTouchBarItem.self, "removeSystemTrayItem:") != nil
    }

    private static func send(_ name: String, _ item: NSTouchBarItem) {
        guard let (selector, imp) = classMethod(NSTouchBarItem.self, name) else { return }
        typealias Fn = @convention(c) (AnyClass, Selector, NSTouchBarItem) -> Void
        unsafeBitCast(imp, to: Fn.self)(NSTouchBarItem.self, selector, item)
    }

    static func add(_ item: NSTouchBarItem) {
        send("addSystemTrayItem:", item)
        presence?(item.identifier.rawValue as NSString, true)
    }

    static func remove(_ item: NSTouchBarItem) {
        presence?(item.identifier.rawValue as NSString, false)
        send("removeSystemTrayItem:", item)
    }
}
