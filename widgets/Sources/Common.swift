import AppKit
import SwiftUI
import WidgetKit

// 小组件共用的取色、封面、进度条与时间文字，数值同设计稿。
// 着色外观（桌面上有窗口挡在前面时也是）下 widgetAccentable 分组染强调色、其余染白，所以这里照常给浅色、深色的值；
// 只把图标与进度条放进强调分组，封面另设全彩，整块放进去会把封面染成白块。

func rgb(_ v: UInt32, _ alpha: Double = 1) -> Color {
    Color(red: Double(v >> 16 & 0xff) / 255, green: Double(v >> 8 & 0xff) / 255, blue: Double(v & 0xff) / 255)
        .opacity(alpha)
}

func rgbParts(_ hex: String?) -> (r: Double, g: Double, b: Double)? {
    guard let hex, hex.count == 7, hex.hasPrefix("#"), let v = UInt32(hex.dropFirst(), radix: 16) else { return nil }
    return (Double(v >> 16 & 0xff) / 255, Double(v >> 8 & 0xff) / 255, Double(v & 0xff) / 255)
}

// 封面主色：深色外观下提亮一档（亮度 ×1.3、饱和度 ×0.75），和设计稿里挑的颜色一致。
func tintColor(_ hex: String?, dark: Bool) -> Color? {
    guard let c = rgbParts(hex) else { return nil }
    guard dark else { return Color(red: c.r, green: c.g, blue: c.b) }
    let top = max(c.r, c.g, c.b), bottom = min(c.r, c.g, c.b)
    guard top > 0 else { return Color(red: c.r, green: c.g, blue: c.b) }
    let span = top - bottom
    var hue = 0.0
    if span > 0 {
        switch top {
        case c.r: hue = (c.g - c.b) / span / 6
        case c.g: hue = (2 + (c.b - c.r) / span) / 6
        default: hue = (4 + (c.r - c.g) / span) / 6
        }
    }
    return Color(hue: hue < 0 ? hue + 1 : hue, saturation: span / top * 0.75, brightness: min(1, top * 1.3))
}

struct Ink {
    let fg, fg2, brand, link, track, line, ghost, ghost2, background: Color

    static let light = Ink(fg: rgb(0x1c1c1e), fg2: rgb(0x6e6e73), brand: rgb(0xe8613c), link: rgb(0xb93d12),
                           track: rgb(0x3c3c43, 0.10), line: rgb(0x3c3c43, 0.14),
                           ghost: rgb(0x3c3c43, 0.06), ghost2: rgb(0x3c3c43, 0.11), background: .white)
    static let dark = Ink(fg: rgb(0xf2f2f7), fg2: rgb(0xa1a1a6), brand: rgb(0xff8a5c), link: rgb(0xffa27f),
                          track: rgb(0xebebf5, 0.14), line: rgb(0xebebf5, 0.14),
                          ghost: rgb(0xebebf5, 0.07), ghost2: rgb(0xebebf5, 0.12), background: rgb(0x232325))

    static func of(_ scheme: ColorScheme) -> Ink { scheme == .dark ? .dark : .light }
}

// 封面：有图铺满裁圆角，没有用书名首字占位。
struct CoverArt: View {
    let image: NSImage?
    let initial: String
    let width: CGFloat
    let height: CGFloat
    let radius: CGFloat
    let ink: Ink
    let glow: Color?
    var sensitive = false

    var body: some View {
        ZStack {
            if let image {
                Image(nsImage: image).resizable().coverFullColor().scaledToFill()
            } else {
                ink.ghost2
                Text(initial).widgetFont(height * 0.34, weight: .semibold).foregroundStyle(ink.fg2)
            }
            if sensitive {
                Color.black.opacity(0.18)
                Image(systemName: "eye.slash").widgetFont(min(width, height) * 0.28, weight: .semibold)
                    .foregroundStyle(.white.opacity(0.9))
            }
        }
        .frame(width: width, height: height)
        .clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous))
        .shadow(color: glow ?? .clear, radius: glow == nil ? 0 : 8, x: 0, y: glow == nil ? 0 : 6)
        .accessibilityHidden(true)
    }
}

struct ProgressBar: View {
    let value: Double
    let height: CGFloat
    let track: Color
    let fill: Color
    let reduceMotion: Bool
    var label: String? = nil

    var body: some View {
        let clamped = min(max(value, 0), 1)
        let pct = Int((clamped * 100).rounded())
        GeometryReader { geo in
            ZStack(alignment: .leading) {
                Capsule().fill(track)
                Capsule().fill(fill).frame(width: clamped * geo.size.width)
            }
        }
        .frame(height: height)
        .animation(reduceMotion ? nil : .smooth(duration: 0.5), value: value)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(label ?? "")
        .accessibilityValue("\(pct)%")
    }
}

// 「3 小时前」按时间线条目的时间算，不按当下：组件不常驻，靠预排的整点条目换档。
func ageText(_ t: Strings, from: Date, to: Date) -> String {
    let secs = max(0, to.timeIntervalSince(from))
    if secs < 60 { return t("age.now") }
    if secs < 3600 { return t("age.minutes", Int(secs / 60)) }
    if secs < 86400 { return t("age.hours", Int(secs / 3600)) }
    let cal = Calendar.current
    let days = cal.dateComponents([.day], from: cal.startOfDay(for: from), to: cal.startOfDay(for: to)).day ?? 1
    return days <= 1 ? t("age.yesterday") : t("age.days", days)
}

// 快照更新时间用 Text(_:style:.relative)：它自己走字，不占刷新次数。格式里的 %@ 是那段时间。
func timeText(_ format: String, _ date: Date) -> Text {
    let parts = format.components(separatedBy: "%@")
    return Text(parts.first ?? "") + Text(date, style: .relative) + Text(parts.count > 1 ? parts[1] : "")
}

// 行与小封面各自一个链接。ImageRenderer 画不出 Link，截图工具（widgets/Preview）设上这个环境变量只画内容，
// 其余时候一律是真链接。
let widgetShot = ProcessInfo.processInfo.environment["SUKIMI_WIDGET_SHOT"] != nil

@ViewBuilder func widgetLink(_ url: URL, label: String? = nil, @ViewBuilder content: () -> some View) -> some View {
    if widgetShot {
        content()
    } else if let label {
        Link(destination: url, label: content)
            .accessibilityLabel(label)
    } else {
        Link(destination: url, label: content)
    }
}

// 统一按系统动态字体缩放，同时把放大倍数收在固定尺寸小组件能装下的上限内，避免字号放大后裁切。
struct WidgetFontModifier: ViewModifier {
    @ScaledMetric private var scaledSize: CGFloat
    private let baseSize: CGFloat
    private let weight: Font.Weight
    private let design: Font.Design
    private let monospacedDigit: Bool

    init(size: CGFloat, weight: Font.Weight, design: Font.Design, relativeTo textStyle: Font.TextStyle, monospacedDigit: Bool) {
        _scaledSize = ScaledMetric(wrappedValue: size, relativeTo: textStyle)
        baseSize = size
        self.weight = weight
        self.design = design
        self.monospacedDigit = monospacedDigit
    }

    static func defaultTextStyle(for size: CGFloat) -> Font.TextStyle {
        switch size {
        case ..<11: .caption2
        case ..<13: .caption
        case ..<15: .footnote
        case ..<17: .subheadline
        case ..<22: .headline
        default: .largeTitle
        }
    }

    func body(content: Content) -> some View {
        let size = min(scaledSize, baseSize * 1.35)
        let font = Font.system(size: size, weight: weight, design: design)
        content.font(monospacedDigit ? font.monospacedDigit() : font)
    }
}

extension Image {
    // 着色 / 透明外观下封面保留全彩（macOS 15 起有这个修饰符，14 上系统不做 accented 渲染）。
    @ViewBuilder func coverFullColor() -> some View {
        if #available(macOS 15.0, *) {
            widgetAccentedRenderingMode(.fullColor)
        } else {
            self
        }
    }
}

extension View {
    func widgetFont(_ size: CGFloat, weight: Font.Weight = .regular, design: Font.Design = .default,
                    relativeTo textStyle: Font.TextStyle? = nil, monospacedDigit: Bool = false) -> some View
    {
        modifier(WidgetFontModifier(size: size, weight: weight, design: design,
                                    relativeTo: textStyle ?? WidgetFontModifier.defaultTextStyle(for: size),
                                    monospacedDigit: monospacedDigit))
    }

    // 换一份内容时的过渡：从下方推入，减少动态效果时只淡入淡出。
    func swap(_ id: some Hashable, seconds: Double, reduceMotion: Bool) -> some View {
        transition(reduceMotion
            ? .opacity.animation(.linear(duration: 0.2))
            : .push(from: .bottom).animation(.smooth(duration: seconds)))
            .id(id)
    }
}
