import AppKit

@MainActor func makeBar() -> any Bar { TouchBarBridge() }

private func uptimeMs() -> Double { ProcessInfo.processInfo.systemUptime * 1000 }

/// 页轨：拖动发 preview，抬手发 commit；页码由 Go 侧推回，这里不自作主张改状态。
private final class Strip: NSView {
    var send: ((String, Int) -> Void)?
    var page = 1 { didSet { needsDisplay = true } }
    var pages = 40
    private var preview: Int?

    override init(frame: NSRect) {
        super.init(frame: frame)
        allowedTouchTypes = [.direct]
        widthAnchor.constraint(equalToConstant: 420).isActive = true
    }
    required init?(coder: NSCoder) { fatalError() }

    override func draw(_ dirtyRect: NSRect) {
        NSColor(white: 0.18, alpha: 1).setFill()
        bounds.fill()
        let shown = preview ?? page
        (preview == nil ? NSColor.white : NSColor.systemOrange).setFill()
        let x = 60 + (bounds.width - 70) * CGFloat(shown - 1) / CGFloat(pages - 1)
        NSRect(x: x - 3, y: 2, width: 6, height: 26).fill()
        ("\(shown) / \(pages)" as NSString).draw(at: NSPoint(x: 6, y: 8), withAttributes: [
            .font: NSFont.monospacedDigitSystemFont(ofSize: 12, weight: .semibold), .foregroundColor: NSColor.white])
    }

    private func pageAt(_ event: NSEvent) -> Int? {
        guard let t = event.touches(for: self).first else { return nil }
        let f = min(max((t.location(in: self).x - 60) / (bounds.width - 70), 0), 1)
        return 1 + Int((f * CGFloat(pages - 1)).rounded())
    }

    private func drag(_ event: NSEvent) {
        guard let p = pageAt(event), p != preview else { return }
        preview = p
        needsDisplay = true
        send?("preview", p)
    }

    override func touchesBegan(with e: NSEvent) { drag(e) }
    override func touchesMoved(with e: NSEvent) { drag(e) }
    override func touchesEnded(with e: NSEvent) {
        if let p = preview { send?("commit", p) }
        preview = nil
        needsDisplay = true
    }
    override func touchesCancelled(with e: NSEvent) {
        preview = nil
        needsDisplay = true
        send?("cancel", page)
    }
}

@MainActor final class TouchBarBridge: NSObject, Bar {
    private var bar: NSTouchBar?
    private weak var window: NSWindow?
    private var onEvent: (@Sendable (Event) -> Void)?
    private let strip = Strip(frame: NSRect(x: 0, y: 0, width: 420, height: 30))
    private let pixels = NSView(frame: NSRect(x: 0, y: 0, width: 685, height: 30))
    private let pixelWidth: NSLayoutConstraint
    private static let buttonID = NSTouchBarItem.Identifier("bridge.button")
    private static let stripID = NSTouchBarItem.Identifier("bridge.strip")
    private static let pixelID = NSTouchBarItem.Identifier("bridge.pixels")

    override init() {
        pixels.wantsLayer = true
        pixelWidth = pixels.widthAnchor.constraint(equalToConstant: 685)
        pixelWidth.isActive = true
        super.init()
        strip.send = { [weak self] kind, page in self?.emit(kind, page) }
    }

    private func emit(_ kind: String, _ page: Int) {
        onEvent?(Event(kind: kind, page: page, at: uptimeMs()))
    }

    @objc private func pressed() { emit("button", strip.page) }

    func attach(win: NSWindow, onEvent: @escaping @Sendable (Event) -> Void) -> any Closer {
        self.onEvent = onEvent
        window = win
        let button = NSCustomTouchBarItem(identifier: Self.buttonID)
        button.view = NSButton(title: "Swift 按钮", target: self, action: #selector(pressed))
        let stripItem = NSCustomTouchBarItem(identifier: Self.stripID)
        stripItem.view = strip
        let pixelItem = NSCustomTouchBarItem(identifier: Self.pixelID)
        pixelItem.view = pixels
        let bar = NSTouchBar()
        bar.templateItems = [button, stripItem, pixelItem]
        bar.defaultItemIdentifiers = [Self.buttonID, Self.stripID]
        self.bar = bar
        win.touchBar = bar
        return NativeCloser { [weak self, weak win] in
            DispatchQueue.main.async {
                // 只撤自己挂的那一套
                if let win, win.touchBar === bar { win.touchBar = nil }
                self?.onEvent = nil
                self?.bar = nil
            }
        }
    }

    func setPage(page: Int) { strip.page = page }

    func setPixels(pixels data: Data, width: Int, height: Int) {
        guard width > 0, height > 0, data.count == width * height * 4,
              let provider = CGDataProvider(data: Data(data) as CFData),
              let image = CGImage(width: width, height: height, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: width * 4,
                                  space: CGColorSpace(name: CGColorSpace.sRGB)!,
                                  bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.premultipliedLast.rawValue),
                                  provider: provider, decode: nil, shouldInterpolate: false, intent: .defaultIntent)
        else {
            bar?.defaultItemIdentifiers = [Self.buttonID, Self.stripID]
            return
        }
        if bar?.defaultItemIdentifiers != [Self.pixelID] { bar?.defaultItemIdentifiers = [Self.pixelID] }
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        pixels.layer?.contents = image
        CATransaction.commit()
    }

    func simulate(n: Int) {
        for i in 0..<n { emit("simulated", i) }
    }

    func uptime() -> Double { uptimeMs() }

    func state(win: NSWindow) -> State {
        State(attached: bar != nil && win.touchBar === bar,
              visible: bar?.isVisible ?? false,
              hostWidth: Double(strip.window?.frame.width ?? pixels.window?.frame.width ?? 0),
              firstResponder: win.firstResponder?.className ?? "nil",
              responderBar: (win.firstResponder as? NSView)?.touchBar != nil)
    }
}
