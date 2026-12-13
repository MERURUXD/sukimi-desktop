import CoreGraphics
import Foundation

// 控制台的纯排版模型：State 加上栏上自己的临时状态，算出每一块的位置与内容。
// 几何照搬设计稿 Console 组件（1pt 设计稿 = 1pt 栏），视图只负责把它画出来、动起来。

struct RGBA: Equatable {
    var r, g, b, a: CGFloat

    static func white(_ a: CGFloat) -> RGBA { RGBA(r: 1, g: 1, b: 1, a: a) }
    static func hex(_ v: UInt32, _ a: CGFloat = 1) -> RGBA {
        RGBA(r: CGFloat((v >> 16) & 0xFF) / 255, g: CGFloat((v >> 8) & 0xFF) / 255, b: CGFloat(v & 0xFF) / 255, a: a)
    }
    static let clear = RGBA(r: 0, g: 0, b: 0, a: 0)
}

enum Dial: Equatable {
    case bright, warm, stripWidth

    var range: ClosedRange<Int> {
        switch self {
        case .bright: 30...100
        case .warm: 0...60
        case .stripWidth: 20...100
        }
    }

    // 长条默认 50 是 Sukimi 的设定，设计稿写的是 70。
    var reset: Int {
        switch self {
        case .bright: 100
        case .warm: 0
        case .stripWidth: 50
        }
    }

    var chipKey: String {
        switch self {
        case .bright: "picture.bright"
        case .warm: "picture.warm"
        case .stripWidth: "layout.width"
        }
    }

    var setting: Setting {
        switch self {
        case .bright: .setBright
        case .warm: .setWarm
        case .stripWidth: .setStripWidth
        }
    }

    func value(_ s: State) -> Int {
        switch self {
        case .bright: s.bright
        case .warm: s.warm
        case .stripWidth: s.stripWidth
        }
    }
}

/// 阅读组之外此刻换上的面板；nil 是阅读组。
enum Panel: Equatable {
    case layout, picture, bookmarks, dial(Dial)

    var isDial: Bool {
        if case .dial = self { return true }
        return false
    }
}

struct Scrub: Equatable {
    var preview: Int
    var snapped: Bool
    var lensOnLeft = false
}

/// 只属于栏的临时状态，不经主程序。
struct Transient: Equatable {
    var browsePage: Int?
    var browsePosition: Int?
    var panel: Panel?
    var scrub: Scrub?
    /// 刻度尺拖动与吸附期间的读数；其余时候读 State。
    var dial: Double?
}

/// 栏此刻的摆法，由占用方式决定。
struct Env: Equatable {
    var width: CGFloat = 1004
    /// 并存版（685pt 一档）或临时显示了系统控制条。
    var compact = false
    var esc = false
    /// 系统控制条入口可用时才放「临时显示系统控制条」。
    var tray = false
}

enum Weight: Equatable { case regular, medium, semibold, bold }

enum Icon: Equatable {
    case chevronLeft, chevronRight, check, sun, warm, width, markSmall, markTool, layout, picture, sys, more, console
}

enum Piece: Equatable {
    case icon(Icon, CGFloat)
    case text(String, CGFloat, Weight, RGBA?, mono: Bool)
    /// 开关前的小方点。
    case dot(CGFloat, RGBA)
}

struct Label: Equatable {
    var pieces: [Piece]
    var gap: CGFloat = 5
    var ink: RGBA = .white(1)
    var disabled = false
}

struct Swatch: Equatable {
    var color: RGBA
    var alt: RGBA?
}

struct Tool: Equatable {
    var rect: CGRect
    var radius: CGFloat
    var icon: Icon
    var selection: RGBA?
    var fill: RGBA?
}

/// 页轨上的一条（页段、书签点、指针），坐标相对页轨块。
struct Stroke: Equatable {
    var key: String
    var rect: CGRect
    var color: RGBA
    var outline: RGBA?
    var radius: CGFloat
}

struct Track: Equatable {
    var counter: String
    var chapter: String
    var counterFrame: CGRect
    var alignRight: Bool
    var bars: [Stroke]
    var dots: [Stroke]
    var needle: Stroke?
    var browse = false
}

struct Lens: Equatable {
    var stay: String?
    var num: String
    var total: String
    var dot: RGBA
    var status: String
    var ring: RGBA?
}

struct Ruler: Equatable {
    var range: ClosedRange<Int>
    var value: Double
    var wash: [RGBA]
    var needle: RGBA
    var dragging: Bool
}

enum Content: Equatable {
    case label(Label)
    case segment([String], selected: Int)
    case swatches([Swatch], selected: Int, ring: RGBA)
    case tools([Tool])
    case track(Track)
    case lens(Lens)
    case ruler(Ruler)
}

enum Fill: Equatable {
    case key
    case solid(RGBA)
}

/// 块所属的组决定进出场：阅读组向左退，面板从右进，镜片原地弹出。
enum Group: Equatable {
    case esc, read, panel, tools, lens

    var slide: CGFloat {
        switch self {
        case .read: -14
        case .panel: 18
        default: 0
        }
    }
}

struct Spec: Equatable {
    var key: String
    var frame: CGRect
    var group: Group
    var fill: Fill = .key
    var alpha: CGFloat = 1
    var radius: CGFloat = 6
    var content: Content
}

enum Action: Equatable {
    case browsePage(Int)
    case browseTrack(Int)
    case emit(Intent)
    case show(Panel?)
    case jumpMark(Int)
    case reset(Dial)
    case markTool, track, tray
    case ruler(Dial)
}

enum Role: Equatable { case button, slider, radio(Bool), toggle(Bool) }

struct Hit: Equatable {
    var key: String
    var rect: CGRect
    var radius: CGFloat
    var action: Action?
    var label: String
    var role: Role = .button
}

struct Scene: Equatable {
    var geo: Geo
    var dial: Dial?
    var width: CGFloat { geo.W }
    var blocks: [Spec] = []
    var hits: [Hit] = []
    var categoryPage: Int?

    /// 点在哪一块上；落在缝里时取 4pt 内最近的一块，免得按钮边缘点不中。
    func hit(at p: CGPoint) -> Hit? {
        if let h = hits.last(where: { $0.rect.insetBy(dx: 0, dy: -4).contains(p) }) { return h }
        return hits.filter { $0.rect.insetBy(dx: -4, dy: -4).contains(p) }
            .min { abs($0.rect.midX - p.x) < abs($1.rect.midX - p.x) }
    }
}

struct Geo: Equatable {
    let W, X0, T, toolsX, Lend, chW, capX, capW, cntW, t0, t1: CGFloat
    let compact, rtl: Bool

    init(width: CGFloat, compact: Bool, esc: Bool, rtl: Bool, tools: Int) {
        self.compact = compact
        self.rtl = rtl
        W = width
        X0 = esc && !compact ? 72 : 0
        T = compact ? 40 : 2 + 40 * CGFloat(max(tools, 1))
        toolsX = W - T
        Lend = toolsX - (compact ? 8 : 10)
        chW = compact ? 36 : 70
        capX = X0 + chW + 6
        capW = Lend - X0 - 2 * (chW + 6)
        cntW = compact ? 70 : 86
        t0 = rtl ? capX + 12 : capX + cntW
        t1 = rtl ? capX + capW - cntW : capX + capW - 12
    }

    /// 第 k 页（从 1 起）的页段；超过 60 页时页段退化成 4pt 宽的刻线。
    func seg(_ k: Int, _ n: Int) -> (x: CGFloat, w: CGFloat, c: CGFloat) {
        let len = t1 - t0
        if n <= 60 {
            let gap: CGFloat = 2, sw = (len - gap * CGFloat(n - 1)) / CGFloat(n), i = CGFloat(k - 1)
            let x = rtl ? t1 - (i + 1) * sw - i * gap : t0 + i * (sw + gap)
            return (x, sw, x + sw / 2)
        }
        let f = (CGFloat(k) - 0.5) / CGFloat(n)
        let c = rtl ? t1 - f * len : t0 + f * len
        return (c - 2, 4, c)
    }

    func page(at x: CGFloat, _ n: Int) -> Int {
        var f = (x - t0) / (t1 - t0)
        f = max(0, min(0.9999, f))
        if rtl { f = 0.9999 - f }
        return max(1, min(n, Int(floor(f * CGFloat(n))) + 1))
    }

    static let lensWidth: CGFloat = 120

    func lensOnLeft(at x: CGFloat, previous: Bool?) -> Bool {
        let room = Self.lensWidth + 32
        if x - capX < room { return false }
        if capX + capW - x < room { return true }
        return previous ?? (x > (t0 + t1) / 2)
    }

    /// 手指在书签附近时吸到书签上。
    func snap(_ k: Int, x: CGFloat, n: Int, marks: [Int]) -> Scrub {
        let sw = (t1 - t0) / CGFloat(n)
        for m in marks where abs(seg(m, n).c - x) <= max(sw * 0.9, 5) {
            return Scrub(preview: m, snapped: true)
        }
        return Scrub(preview: k, snapped: false)
    }
}

extension State {
    var accentColor: RGBA { accent == 0 ? .hex(0xECECEE) : .hex(accent) }
    var onAccentColor: RGBA { accent == 0 && onAccent == 0 ? .hex(0x111111) : .hex(onAccent) }
    var pageCount: Int { max(total, 1) }
    var firstPage: Int { min(max(first, 1), pageCount) }
    var lastPage: Int { min(max(last, firstPage), pageCount) }
    var markPages: [Int] { canMark ? marks.map(\.page).filter { (1...pageCount).contains($0) } : [] }
    var firstMarked: Bool { markPages.contains(firstPage) }
    /// 长条固定左往右。
    var flowsRTL: Bool { !strip && rtl }
}

extension Intent {
    /// 不带设置项的意图；setting 占位，主程序只在 Set 时读它。
    static func of(_ k: Kind, _ v: Int = 0) -> Intent { Intent(kind: k, position: 0, setting: .setMode, value: v, text: "", on: false) }
    static func preview(_ s: Setting, value: Int) -> Intent {
        Intent(kind: .preview, position: 0, setting: s, value: value, text: "", on: false)
    }
    static func set(_ s: Setting, value: Int = 0, text: String = "", on: Bool = false) -> Intent {
        Intent(kind: .set, position: 0, setting: s, value: value, text: text, on: on)
    }
}

private func set(_ s: Setting, value: Int = 0, text: String = "", on: Bool = false) -> Action {
    .emit(.set(s, value: value, text: text, on: on))
}

private func text(_ s: String, _ size: CGFloat = 11.5, _ w: Weight = .medium, _ c: RGBA? = nil, mono: Bool = false) -> Piece {
    .text(s, size, w, c, mono: mono)
}

extension Scene {
    static let gap: CGFloat = 10

    static func build(_ s: State, _ ui: Transient, _ env: Env) -> Scene {
        var b = Builder(s: s, ui: ui, env: env)
        b.build()
        return b.scene
    }

    /// 刻度尺上每 5 一刻、每 10 一长刻；标数的长刻与设计稿一致。
    static func ticks(_ range: ClosedRange<Int>) -> [(value: Int, major: Bool, labeled: Bool)] {
        let phase = range.lowerBound % 20
        return stride(from: range.lowerBound, through: range.upperBound, by: 5).map { t in
            let major = t % 10 == 0
            return (t, major, (major && t % 20 == phase) || t == range.upperBound)
        }
    }

    static let rulerUnit: CGFloat = 5
}

struct Builder {
    let s: State
    let ui: Transient
    let env: Env
    let G: Geo
    let L: Labels
    let accent: RGBA
    let onAccent: RGBA
    var scene: Scene

    init(s: State, ui: Transient, env: Env) {
        self.s = s
        self.ui = ui
        self.env = env
        L = s.text
        accent = s.accentColor
        onAccent = s.onAccentColor
        let tools = env.compact ? 1 : (s.canMark ? 1 : 0) + 2 + (env.tray ? 1 : 0)
        G = Geo(width: env.width, compact: env.compact, esc: env.esc, rtl: s.flowsRTL, tools: tools)
        scene = Scene(geo: G)
    }

    mutating func add(_ spec: Spec, hit: Hit? = nil) {
        scene.blocks.append(spec)
        if let hit { scene.hits.append(hit) }
    }

    mutating func pill(_ key: String, _ x: CGFloat, _ w: CGFloat, group: Group = .panel, fill: Fill = .key,
                       _ content: Content, action: Action?, label: String, role: Role = .button, alpha: CGFloat = 1, radius: CGFloat = 6) {
        let f = CGRect(x: x, y: 0, width: w, height: 30)
        // 进度刷新也会更换 browseID。绘制层沿用原块，读屏动作必须随版本失效。
        let prefix = scene.dial?.chipKey ?? s.browseID
        let hitKey = prefix.isEmpty ? key : "\(prefix).\(key)"
        add(Spec(key: key, frame: f, group: group, fill: fill, alpha: alpha, radius: radius, content: content),
            hit: Hit(key: hitKey, rect: f, radius: radius, action: action, label: label, role: role))
    }

    mutating func build() {
        if env.esc && !env.compact {
            let f = CGRect(x: 0, y: 0, width: 64, height: 30)
            add(Spec(key: "esc", frame: f, group: .esc, fill: .solid(.hex(0x3A3A3C)),
                     content: .label(Label(pieces: [text("esc", 13, .regular)]))),
                hit: Hit(key: s.browseID.isEmpty ? "esc" : "\(s.browseID).esc", rect: f, radius: 6, action: .emit(s.intent(.escape)), label: "esc"))
        }
        if !s.browseID.isEmpty { return browse() }
        if let p = ui.panel { panel(p) } else { reading() }
        tools()
    }

    // MARK: 阅读组

    mutating func reading() {
        let n = s.pageCount, first = s.firstPage, last = s.lastPage
        let scrub = ui.scrub
        let dim: CGFloat = scrub == nil ? 1 : 0.22
        let atEnd = last >= s.total && s.canNext

        func chapter(_ isNext: Bool) -> (Content, Fill) {
            let hot = isNext && atEnd
            let enabled = isNext ? s.canNext : s.canPrev
            let name = isNext ? L.nextChapter : L.prevChapter
            let left = G.rtl ? isNext : !isNext
            var pieces: [Piece] = []
            if left { pieces.append(.icon(.chevronLeft, 14)) }
            if !G.compact { pieces.append(text(name, 12, .semibold)) }
            if !left { pieces.append(.icon(.chevronRight, 14)) }
            let label = Label(pieces: pieces, gap: 2, ink: hot ? onAccent : .white(1), disabled: !enabled)
            return (.label(label), hot ? .solid(accent) : .key)
        }
        let prevX = G.rtl ? G.Lend - G.chW : G.X0
        let nextX = G.rtl ? G.X0 : G.Lend - G.chW
        let prev = chapter(false), next = chapter(true)
        pill("prev", prevX, G.chW, group: .read, fill: prev.1, prev.0,
             action: s.canPrev ? .emit(.of(.chapter, -1)) : nil, label: L.prevChapter, alpha: dim)
        pill("next", nextX, G.chW, group: .read, fill: next.1, next.0,
             action: s.canNext ? .emit(.of(.chapter, 1)) : nil, label: L.nextChapter, alpha: dim)

        // 页轨
        let spread = first...last
        let capX = G.capX
        let rel = { (x: CGFloat) in x - capX }
        var bars: [Stroke] = []
        if s.total > 0 && n <= 60 {
            for k in 1...n {
                let sg = G.seg(k, n)
                let cur = spread.contains(k)
                var h: CGFloat = cur ? 14 : 6
                var col: RGBA = cur ? accent : k < first ? .white(0.55) : loaded(k) ? .white(0.30) : .white(0.16)
                var outline: RGBA?
                if let sc = scrub {
                    if sc.preview == k && !cur { h = 18; col = .white(1) }
                    if cur { col = .clear; outline = accent }
                    if sc.preview == k && cur { h = 18; col = accent; outline = nil }
                }
                bars.append(Stroke(key: "s\(k)", rect: CGRect(x: rel(sg.x), y: 15 - h / 2, width: sg.w, height: h),
                                color: col, outline: outline, radius: min(1.5, sg.w / 2)))
            }
        } else if s.total > 0 {
            let len = G.t1 - G.t0
            let fx = { (k: Int) in CGFloat(k) / CGFloat(n) * len }
            func bar(_ key: String, _ a: CGFloat, _ b: CGFloat, _ col: RGBA) {
                guard b > a else { return }
                let left = G.rtl ? G.t1 - b : G.t0 + a
                bars.append(Stroke(key: key, rect: CGRect(x: rel(left), y: 12, width: b - a, height: 6), color: col, outline: nil, radius: 1.5))
            }
            bar("bg", 0, len, .white(0.16))
            var k = 1, run = 0
            while k <= n {
                if loaded(k) {
                    var j = k
                    while j < n && loaded(j + 1) { j += 1 }
                    bar("l\(run)", fx(k - 1), fx(j), .white(0.30))
                    run += 1
                    k = j + 1
                } else { k += 1 }
            }
            bar("read", 0, fx(first - 1), .white(0.55))
            let c = G.seg(first, n).c
            bars.append(Stroke(key: "cur", rect: CGRect(x: rel(c - 2), y: 8, width: 4, height: 14), color: accent, outline: nil, radius: 1.5))
            if let sc = scrub {
                let p = G.seg(sc.preview, n).c
                bars.append(Stroke(key: "pv", rect: CGRect(x: rel(p - 2), y: 6, width: 4, height: 18), color: .white(1), outline: nil, radius: 1.5))
            }
        }
        let dots = s.markPages.map { m -> Stroke in
            let hot = scrub?.snapped == true && scrub?.preview == m
            let d: CGFloat = hot ? 5 : 3
            return Stroke(key: "m\(m)", rect: CGRect(x: rel(G.seg(m, n).c - d / 2), y: hot ? 2.5 : 3.5, width: d, height: d),
                       color: accent, outline: nil, radius: d / 2)
        }
        var needle: Stroke?
        if let sc = scrub {
            needle = Stroke(key: "needle", rect: CGRect(x: rel(G.seg(sc.preview, n).c) - 0.5, y: 0, width: 1, height: 30),
                         color: accent.with(0.9), outline: nil, radius: 0)
        }
        let cw = G.cntW - 12
        let counter = s.twoUp && !s.strip && last > first ? "\(first)-\(last) / \(s.total)" : "\(first) / \(s.total)"
        let track = Track(counter: counter, chapter: s.chapter,
                          counterFrame: CGRect(x: G.rtl ? G.capW - 8 - cw : 10, y: 3, width: cw, height: 24),
                          alignRight: G.rtl, bars: bars, dots: dots, needle: needle)
        pill("cap", G.capX, G.capW, group: .read, .track(track), action: ui.panel == nil && s.total > 0 ? .track : nil,
             label: L.track, role: .slider)

        // 读数镜片：放在手指的另一侧，免得被挡住
        if let sc = scrub {
            let pv = G.seg(sc.preview, n).c
            let lensW = Geo.lensWidth
            var lx = sc.lensOnLeft ? pv - 30 - lensW : pv + 30
            lx = max(G.X0 + 2, min(G.W - lensW - 2, lx))
            let status: (String, RGBA) = sc.snapped ? (L.pageMarked, accent)
                : sc.preview < first ? (L.pageRead, .white(0.55))
                : loaded(sc.preview) ? (L.pageLoaded, .white(0.85)) : (L.pagePending, .white(0.25))
            let lens = Lens(stay: spread.contains(sc.preview) ? L.stayHere : nil, num: "\(sc.preview)", total: "/ \(s.total)",
                            dot: status.1, status: status.0, ring: sc.snapped ? accent : nil)
            add(Spec(key: "lens", frame: CGRect(x: lx, y: 0, width: lensW, height: 30), group: .lens, content: .lens(lens)))
        }
    }

    func loaded(_ k: Int) -> Bool { k >= 1 && k <= s.loaded.count && s.loaded[k - 1] }

    // MARK: 面板

    mutating func panel(_ p: Panel) {
        let C = G.compact
        let k: CGFloat = C ? 0.86 : 1
        var x = G.X0
        let prefix: String = switch p {
        case .layout: "layout"
        case .picture: "picture"
        case .bookmarks: "marks"
        case .dial: "dial"
        }

        func w(_ v: CGFloat) -> CGFloat { (v * k).rounded() }
        // 放不下的项直接不放，免得压到工具簇上
        func fits(_ width: CGFloat) -> Bool { x + width <= G.Lend + 0.5 }

        // 刻度尺的「完成」回到它所在的面板，其余「返回」回阅读组
        if case .dial(let d) = p {
            pill("panel.back", x, 40, .label(Label(pieces: [.icon(.check, 15)])),
                 action: .show(d == .stripWidth ? .layout : .picture), label: L.done)
        } else {
            pill("panel.back", x, 40, .label(Label(pieces: [.icon(.chevronLeft, 15)])), action: .show(nil), label: L.back)
        }
        x += 40 + Scene.gap

        if C, !p.isDial {
            var cats: [(Panel, String)] = [(.layout, L.layout), (.picture, L.picture)]
            if s.canMark { cats.append((.bookmarks, L.bookmarks)) }
            let width = 50 * CGFloat(cats.count)
            segment("panel.cat", &x, width, cats.map(\.1), cats.firstIndex { $0.0 == p } ?? 0, label: L.settings) { .show(cats[$0].0) }
        }

        switch p {
        case .layout:
            segment("\(prefix).mode", &x, w(104), [L.paged, L.stripMode], s.strip ? 1 : 0, label: L.readingMode) {
                set(.setMode, text: $0 == 1 ? "strip" : "paged")
            }
            if s.strip {
                chip(Dial.stripWidth.chipKey, &x, w(112), icon: .width, text: L.stripWidth, value: "\(s.stripWidth)%",
                     action: .show(.dial(.stripWidth)), label: L.stripWidth)
                toggle("\(prefix).gap", &x, w(76), L.gap, s.gap, action: set(.setGap, on: !s.gap))
            } else {
                segment("\(prefix).dir", &x, w(120), [L.rtl, L.ltr], s.rtl ? 0 : 1, label: L.direction) {
                    set(.setDirection, text: $0 == 0 ? "rtl" : "ltr")
                }
                segment("\(prefix).pages", &x, w(104), [L.single, L.double], s.twoUp ? 1 : 0, label: L.pages) {
                    set(.setTwoUp, on: $0 == 1)
                }
                if !C {
                    if s.fits.count > 1 {
                        let fits = s.fits
                        segment("\(prefix).fit", &x, 52 * CGFloat(fits.count), fits.map(\.label),
                                fits.firstIndex { $0.value == s.fit } ?? 0, label: L.fit) { set(.setFit, text: fits[$0].value) }
                    }
                    if s.twoUp {
                        toggle("\(prefix).offset", &x, 92, L.offset, s.offset, action: set(.setOffset, on: !s.offset))
                    }
                }
            }
        case .picture:
            chip(Dial.bright.chipKey, &x, w(104), icon: .sun, text: C ? "" : L.bright, value: "\(s.bright)%",
                 action: .show(.dial(.bright)), label: L.bright)
            chip(Dial.warm.chipKey, &x, w(104), icon: .warm, text: C ? "" : L.warm, value: "\(s.warm)%",
                 action: .show(.dial(.warm)), label: L.warm)
            toggle("\(prefix).gray", &x, w(60), L.gray, s.gray, action: set(.setGray, on: !s.gray))
            toggle("\(prefix).invert", &x, w(60), L.invert, s.invert, action: set(.setInvert, on: !s.invert))
            if !C {
                let enh = s.enhances
                if enh.count > 1 {
                    segment("\(prefix).enhance", &x, 52 * CGFloat(enh.count), enh.map(\.label),
                            enh.firstIndex { $0.value == s.enhance } ?? 0, label: L.enhance) { set(.setEnhance, text: enh[$0].value) }
                }
                let bgs = s.backgrounds
                let bw = 28 * CGFloat(bgs.count)
                if !bgs.isEmpty, fits(bw) {
                    let sel = bgs.firstIndex { $0.value == s.background } ?? -1
                    let sw = bgs.map { Swatch(color: .hex($0.swatch), alt: $0.split ? .hex($0.swatchAlt) : nil) }
                    add(Spec(key: "\(prefix).bg", frame: CGRect(x: x, y: 0, width: bw, height: 30), group: .panel,
                             content: .swatches(sw, selected: sel, ring: accent)))
                    for (i, r) in Paint.swatchSlots(count: bgs.count, width: bw).enumerated() {
                        scene.hits.append(Hit(key: "bg.\(bgs[i].value)", rect: r.offsetBy(dx: x, dy: 0), radius: 3, action: set(.setBackground, text: bgs[i].value),
                                              label: bgs[i].label, role: .radio(i == sel)))
                    }
                    x += bw + Scene.gap
                }
            }
        case .bookmarks:
            let has = s.firstMarked
            toggle("\(prefix).this", &x, C ? 96 : 124, has ? L.markedThis : L.markThis, has, action: .emit(.of(.toggleMark)))
            for m in s.marks.filter({ s.markPages.contains($0.page) }).prefix(C ? 3 : 7) {
                chip("\(prefix).m\(m.page)", &x, 76, icon: .markSmall, iconSize: 12, text: m.label, value: "",
                     action: .jumpMark(m.page), label: m.label)
            }
        case .dial(let d):
            scene.dial = d
            let v = ui.dial ?? Double(d.value(s))
            let (icon, name): (Icon, String) = switch d {
            case .bright: (.sun, L.bright)
            case .warm: (.warm, L.warm)
            case .stripWidth: (.width, L.stripWidth)
            }
            chip(d.chipKey, &x, 128, icon: icon, text: name, value: "\(Int(v.rounded()))%", action: nil, label: name)
            let resetW: CGFloat = 52
            let rulerW = G.Lend - resetW - Scene.gap - x
            let wash: [RGBA] = switch d {
            case .bright: [.hex(0x101012, 0.85), .white(0.06), .white(0.36)]
            case .warm: [.white(0.08), .hex(0xFFD8A6, 0.20), .hex(0xFF9038, 0.48)]
            case .stripWidth: [.white(0.05), .white(0.18)]
            }
            let ruler = Ruler(range: d.range, value: v, wash: wash, needle: accent, dragging: ui.dial != nil)
            pill("dial.ruler", x, rulerW, .ruler(ruler), action: .ruler(d), label: name, role: .slider)
            pill("dial.reset", G.Lend - resetW, resetW, .label(Label(pieces: [text(L.reset)])), action: .reset(d), label: L.reset)
        }
    }

    mutating func segment(_ key: String, _ x: inout CGFloat, _ width: CGFloat, _ options: [String], _ sel: Int,
                          label: String, pick: (Int) -> Action) {
        guard x + width <= G.Lend + 0.5 else { return }
        add(Spec(key: key, frame: CGRect(x: x, y: 0, width: width, height: 30), group: .panel, content: .segment(options, selected: sel)))
        let iw = (width - 4) / CGFloat(options.count)
        for i in options.indices {
            scene.hits.append(Hit(key: "\(key).\(i)", rect: CGRect(x: x + 2 + CGFloat(i) * iw, y: 0, width: iw, height: 30), radius: 4,
                                  action: pick(i), label: options[i], role: .radio(i == sel)))
        }
        x += width + Scene.gap
    }

    mutating func chip(_ key: String, _ x: inout CGFloat, _ width: CGFloat, icon: Icon, iconSize: CGFloat = 13,
                       text t: String, value: String, action: Action?, label: String) {
        guard x + width <= G.Lend + 0.5 else { return }
        var pieces: [Piece] = [.icon(icon, iconSize)]
        if !t.isEmpty { pieces.append(text(t)) }
        if !value.isEmpty { pieces.append(text(value, 11.5, .medium, .white(0.6), mono: true)) }
        pill(key, x, width, .label(Label(pieces: pieces)), action: action, label: label)
        x += width + Scene.gap
    }

    mutating func toggle(_ key: String, _ x: inout CGFloat, _ width: CGFloat, _ t: String, _ on: Bool, action: Action) {
        guard x + width <= G.Lend + 0.5 else { return }
        let ink: RGBA = on ? onAccent : .white(1)
        let label = Label(pieces: [.dot(6, on ? onAccent : .white(0.35)), text(t)], ink: ink)
        pill(key, x, width, fill: on ? .solid(accent) : .key, .label(label), action: action, label: t, role: .toggle(on))
        x += width + Scene.gap
    }

    // MARK: 工具簇

    mutating func tools() {
        let dim: CGFloat = ui.scrub == nil ? 1 : 0.22
        let p = ui.panel
        if G.compact {
            let f = CGRect(x: G.toolsX, y: 0, width: G.T, height: 30)
            let tool = Tool(rect: CGRect(x: 0, y: 0, width: G.T, height: 30), radius: 6, icon: .more, selection: p != nil ? accent.with(0.28) : nil, fill: nil)
            add(Spec(key: "tools", frame: f, group: .tools, alpha: dim, content: .tools([tool])),
                hit: Hit(key: "more", rect: f, radius: 6, action: .show(p == nil ? .layout : nil), label: L.settings))
            return
        }
        var list: [(Icon, Bool, Action, String, RGBA?)] = []
        if s.canMark {
            let marked = s.firstMarked
            list.append((.markTool, p == .bookmarks, .markTool, marked ? L.markRemove : L.markAdd, marked ? accent : nil))
        }
        let onLayout = p == .layout || p == .dial(.stripWidth)
        let onPicture = p == .picture || p == .dial(.bright) || p == .dial(.warm)
        list.append((.layout, onLayout, .show(onLayout ? nil : .layout), L.layout, nil))
        list.append((.picture, onPicture, .show(onPicture ? nil : .picture), L.picture, nil))
        if env.tray { list.append((.sys, false, .tray, L.showControlStrip, nil)) }
        var tools: [Tool] = []
        for (i, t) in list.enumerated() {
            let r = CGRect(x: 2 + CGFloat(i) * 40, y: 2, width: 38, height: 26)
            tools.append(Tool(rect: r, radius: 4, icon: t.0, selection: t.1 ? accent.with(0.28) : nil, fill: t.4))
            scene.hits.append(Hit(key: "tool.\(t.0)", rect: r.offsetBy(dx: G.toolsX, dy: 0), radius: 4, action: t.2, label: t.3,
                                  role: t.0 == .sys || t.0 == .markTool ? .button : .toggle(t.1)))
        }
        add(Spec(key: "tools", frame: CGRect(x: G.toolsX, y: 0, width: G.T, height: 30), group: .tools, alpha: dim, content: .tools(tools)))
    }
}

extension RGBA {
    func with(_ alpha: CGFloat) -> RGBA { RGBA(r: r, g: g, b: b, a: alpha) }
}
