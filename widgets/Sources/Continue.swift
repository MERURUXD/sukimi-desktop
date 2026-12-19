import SwiftUI
import WidgetKit

// 「继续阅读」：快照 continue.json（internal/widgetsnap/continue.go）。
struct ContinueData: Decodable {
    let items: [ContinueItem]
    let empty: String?
}

struct ContinueItem: Decodable, Identifiable {
    let manga: Int
    let chapter: Int
    let title: String
    let chapterName: String
    let next: Bool?
    let page: Int
    let pages: Int
    let unread: Int
    let readAt: Double
    let cover: String?
    let tint: String?
    let meta: String?      // 作者 · 图源 · 连载状态，主程序按界面语言拼好
    let sensitive: Bool?   // 封面已是模糊过的，再盖一层标记

    var id: Int { manga }
    var at: Date { Date(timeIntervalSince1970: readAt) }
    var progress: Double { pages > 0 ? min(1, Double(page) / Double(pages)) : 0 }
}

struct ContinueEntry: TimelineEntry {
    let date: Date
    let snap: Snapshot<ContinueData>?
}

struct ContinueProvider: TimelineProvider {
    static let kind = "continue"

    func placeholder(in _: Context) -> ContinueEntry { ContinueEntry(date: .now, snap: nil) }

    func getSnapshot(in _: Context, completion: @escaping (ContinueEntry) -> Void) {
        completion(ContinueEntry(date: .now, snap: Snapshots.load(Self.kind, as: ContinueData.self)))
    }

    func getTimeline(in _: Context, completion: @escaping (Timeline<ContinueEntry>) -> Void) {
        let snap = Snapshots.load(Self.kind, as: ContinueData.self)
        // 「几小时前读过」按条目的时间算：往后一天每个整点一条，快照满一天转为过期那刻一条；
        // 排完了系统再来要（.atEnd），「几天前」随之按天走。主程序写了新快照会另请系统重取。
        let now = Date.now
        var dates: Set<Date> = [now]
        if let hour = Calendar.current.nextDate(after: now, matching: DateComponents(minute: 0), matchingPolicy: .nextTime) {
            for h in 0 ..< 24 { dates.insert(hour.addingTimeInterval(Double(h) * 3600)) }
        }
        if let stale = snap.map({ $0.updated.addingTimeInterval(continueStale + 1) }), stale > now, stale < now.addingTimeInterval(86400) {
            dates.insert(stale)
        }
        let entries = dates.sorted().map { ContinueEntry(date: $0, snap: snap) }
        completion(Timeline(entries: entries, policy: .atEnd))
    }
}

struct ContinueWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: ContinueProvider.kind, provider: ContinueProvider()) { entry in
            ContinueView(entry: entry)
        }
        .configurationDisplayName(Strings(lang: nil)("continue.name"))
        .description(Strings(lang: nil)("continue.description"))
        .supportedFamilies([.systemSmall, .systemMedium, .systemLarge])
        .contentMarginsDisabled()
    }
}

// 降级状态（未连接、过期）只改状态行和封面，不改版式。
enum ContinueScreen {
    case reading(main: ContinueItem, others: [ContinueItem], acct: String, status: ContinueStatus)
    case blank(ContinueBlank)
}

enum ContinueStatus {
    case read(Date)  // 多久前读过
    case offline     // 连不上服务器，显示的是上次的进度
    case stale(Date) // 快照太旧，标出更新时间

    var key: String {
        switch self {
        case .read: "read"
        case .offline: "offline"
        case .stale: "stale"
        }
    }
}

// 没有可续读与未登录共用一套版式：说明一句、落脚的去处一处。
struct ContinueBlank {
    let title: String
    let hint: String?
    let shortHint: String?
    let cta: String
    let url: URL
}

// 快照比这个还旧就标出更新时间：主程序开着时每次首页刷新都会重写，隔了一天多说明 sukimi 很久没打开。
let continueStale: TimeInterval = 86400

func continueScreen(_ entry: ContinueEntry, _ t: Strings) -> ContinueScreen {
    guard let snap = entry.snap else {
        return .blank(ContinueBlank(title: t("signedOut"), hint: t("signedOut.hint"),
                                    shortHint: t("signedOut.hintShort"), cta: t("signedOut.cta"), url: link("connect")))
    }
    guard let main = snap.data.items.first else {
        let done = snap.data.empty == "done"
        let key = done ? "empty.done" : "empty.never"
        return .blank(ContinueBlank(title: t(key + ".title"), hint: nil, shortHint: nil,
                                    cta: t(key + ".cta"), url: link(done ? "home" : "library")))
    }
    let status: ContinueStatus
    if snap.offline {
        status = .offline
    } else if entry.date.timeIntervalSince(snap.updated) > continueStale {
        status = .stale(snap.updated)
    } else {
        status = .read(main.at)
    }
    return .reading(main: main, others: Array(snap.data.items.dropFirst().prefix(4)), acct: snap.acct, status: status)
}

func continueURL(_ it: ContinueItem, _ acct: String) -> URL {
    link("read", ["manga": String(it.manga), "chapter": String(it.chapter), "acct": acct])
}

// 读到哪儿：下一话、读到第几页、页数未知。
func continueWhere(_ it: ContinueItem, _ t: Strings, long: Bool) -> String {
    if it.next == true { return t(long ? "page.nextLong" : "page.next") }
    if it.page <= 0 { return t("page.start") }
    if it.pages > 0 { return t(long ? "page.ofLong" : "page.of", it.page, it.pages) }
    return t(long ? "page.onlyLong" : "page.only", it.page)
}

struct ContinueView: View {
    @Environment(\.widgetFamily) private var family
    let entry: ContinueEntry

    var body: some View { ContinueBody(entry: entry, family: family) }
}

// 三种尺寸的版式。family 作参数传进来，截图用的渲染器也能挑尺寸。
struct ContinueBody: View {
    let entry: ContinueEntry
    let family: WidgetFamily

    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.widgetRenderingMode) private var rendering

    private var small: Bool { family == .systemSmall }
    private var large: Bool { family == .systemLarge }
    private var ink: Ink { Ink.of(scheme) }

    var body: some View {
        let t = Strings(lang: entry.snap?.lang)
        // 尺寸随显示器变（实测小 / 中号高 164，也有 170 一档），版式按量到的内容高度排，不写死。
        GeometryReader { geo in
            Group {
                switch continueScreen(entry, t) {
                case let .reading(main, others, acct, status):
                    if small {
                        smallReading(main, acct, status, t)
                    } else {
                        wideReading(main, others, acct, status, t, box: geo.size.height)
                    }
                case let .blank(blank):
                    blankBody(blank, t, box: geo.size.height)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
        .padding(small ? 14 : 16)
        .environment(\.locale, t.locale) // Text(_:style:.relative) 跟小组件的语言走，不跟系统
        .containerBackground(for: .widget) { ink.background }
    }

    // 小：一部作品，封面、书名、第几话、页码进度。
    private func smallReading(_ it: ContinueItem, _ acct: String, _ status: ContinueStatus, _ t: Strings) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .top, spacing: 10) {
                cover(it, 48, 64, 6, glow: true)
                VStack(alignment: .leading, spacing: 0) {
                    brandRow(t, spacing: 4, key: "continue.titleShort")
                    statusRow(status, t, long: false).padding(.top, 3)
                    Spacer(minLength: 0)
                    unreadChip(it, t)
                }
            }
            .frame(height: 64)
            Text(it.title)
                .font(.system(size: 14, weight: .semibold)).foregroundStyle(ink.fg)
                .lineLimit(2).padding(.top, 10)
            Spacer(minLength: 0)
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                chapterText(it, size: 12)
                Spacer(minLength: 0)
                numbers(continueWhere(it, t, long: false), size: 11, weight: .regular).foregroundStyle(ink.fg2)
            }
            .frame(height: 16)
            progressBar(it, height: 4, t).padding(.top, 6)
        }
        .swap(it.manga, seconds: 0.4, reduceMotion: reduceMotion)
        .widgetURL(continueURL(it, acct))
    }

    // 中：一部主作品加 3 个小封面。大：一部主作品加 4 行也在读的。
    private func wideReading(_ main: ContinueItem, _ others: [ContinueItem], _ acct: String,
                             _ status: ContinueStatus, _ t: Strings, box: CGFloat) -> some View
    {
        let top = large ? topHeight : box
        return VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .top, spacing: 14) {
                cover(main, top * 3 / 4, top, 8, glow: true)
                    .swap(main.manga, seconds: 0.4, reduceMotion: reduceMotion)
                VStack(alignment: .leading, spacing: 0) {
                    VStack(alignment: .leading, spacing: 0) {
                        statusRow(status, t, long: true)
                        Text(main.title)
                            .font(.system(size: 17, weight: .bold)).foregroundStyle(ink.fg)
                            .lineLimit(large ? 2 : 1).padding(.top, 6)
                        if large, let meta = main.meta, !meta.isEmpty {
                            Text(meta).font(.system(size: 12)).foregroundStyle(ink.fg2).lineLimit(1).padding(.top, 3)
                        }
                        if !large {
                            numbers(t("unreadLong", main.unread), size: 12, weight: .regular)
                                .foregroundStyle(ink.fg2).lineLimit(1)
                                .contentTransition(.numericText(countsDown: true)).padding(.top, 3)
                        }
                        Spacer(minLength: 0)
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            chapterText(main, size: 13)
                            Spacer(minLength: 0)
                            numbers(large ? t("unreadLong", main.unread) : continueWhere(main, t, long: false),
                                    size: 11, weight: .medium).foregroundStyle(ink.fg2)
                        }
                        .frame(height: 17)
                        progressBar(main, height: 5, t).padding(.top, 6)
                        if large {
                            numbers(continueWhere(main, t, long: true), size: 11, weight: .regular)
                                .foregroundStyle(ink.fg2).frame(height: 14).padding(.top, 5)
                        }
                    }
                    .swap(main.manga, seconds: 0.4, reduceMotion: reduceMotion)
                    if !large && !others.isEmpty { minisRow(others, acct, t).padding(.top, 10) }
                }
            }
            .frame(height: top)
            if large {
                if others.isEmpty {
                    Spacer(minLength: 0)
                } else {
                    rowsSection(others, acct, t)
                }
            }
        }
        .widgetURL(continueURL(main, acct))
    }

    // 中号右下角的 3 个小封面，各自一个链接。
    private func minisRow(_ others: [ContinueItem], _ acct: String, _ t: Strings) -> some View {
        let minis = Array(others.prefix(3))
        return HStack(spacing: 6) {
            Text(t("also")).font(.system(size: 11)).foregroundStyle(ink.fg2)
            Spacer(minLength: 0)
            ForEach(minis) { it in
                widgetLink(continueURL(it, acct), label: t("a11y.continueItem", it.title, it.chapterName)) {
                    cover(it, 24, 32, 4, glow: false)
                }
            }
        }
        .frame(height: 32)
        .animation(reduceMotion ? nil : .spring(duration: 0.45), value: minis.map(\.id))
    }

    // 大号下半的也在读：每行一个链接，高度按组件实际尺寸，不按固定行数排。
    private func rowsSection(_ others: [ContinueItem], _ acct: String, _ t: Strings) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Rectangle().fill(ink.line).frame(height: 1).padding(.vertical, 12)
            Text(t("also")).font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.fg2)
                .frame(height: 16).padding(.bottom, 6)
            GeometryReader { geo in
                let fit = rowsThatFit(geo.size.height)
                rows(Array(others.prefix(fit)), acct, t)
            }
        }
    }

    private let topHeight: CGFloat = 136 // 大号上半块
    private let rowHeight: CGFloat = 36
    private func rowsThatFit(_ height: CGFloat) -> Int { max(0, Int((height + 6) / (rowHeight + 6))) }

    private func rows(_ shown: [ContinueItem], _ acct: String, _ t: Strings) -> some View {
        VStack(spacing: 6) {
            ForEach(shown) { row($0, acct, t) }
            Spacer(minLength: 0)
        }
        .animation(reduceMotion ? nil : .spring(duration: 0.45), value: shown.map(\.id))
    }

    private func row(_ it: ContinueItem, _ acct: String, _ t: Strings) -> some View {
        widgetLink(continueURL(it, acct)) {
            HStack(spacing: 10) {
                cover(it, 27, 36, 4, glow: false)
                VStack(alignment: .leading, spacing: 0) {
                    Text(it.title).font(.system(size: 13, weight: .semibold)).foregroundStyle(ink.fg).lineLimit(1)
                    numbers("\(it.chapterName) · \(continueWhere(it, t, long: false))", size: 11, weight: .regular)
                        .foregroundStyle(ink.fg2).lineLimit(1)
                }
                Spacer(minLength: 8)
                VStack(alignment: .trailing, spacing: 0) {
                    numbers(t("unread", it.unread), size: 11, weight: .semibold).foregroundStyle(ink.fg)
                        .contentTransition(.numericText(countsDown: true))
                    Text(ageText(t, from: it.at, to: entry.date)).font(.system(size: 11)).foregroundStyle(ink.fg2)
                }
            }
            .frame(height: rowHeight)
        }
    }

    // 没有可续读、未登录：虚封面做底，一句说明加一处去处。
    private func blankBody(_ blank: ContinueBlank, _ t: Strings, box: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            ZStack(alignment: .topTrailing) {
                VStack(alignment: .leading, spacing: 0) {
                    brandRow(t, spacing: 5)
                    Spacer(minLength: 0)
                    VStack(alignment: .leading, spacing: 4) {
                        Text(blank.title)
                            .font(.system(size: small ? 14 : 17, weight: .bold)).foregroundStyle(ink.fg).lineLimit(2)
                        if let hint = small ? blank.shortHint : blank.hint {
                            Text(hint).font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(2)
                        }
                        HStack(spacing: 3) {
                            Text(blank.cta).font(.system(size: 12, weight: .semibold))
                            Image(systemName: "chevron.right").font(.system(size: 9, weight: .bold)).accessibilityHidden(true)
                        }
                        .foregroundStyle(ink.link).padding(.top, 4)
                    }
                    .frame(width: small ? 142 : 186, alignment: .leading)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                ghostCovers.offset(x: small ? -16 : -30, y: small ? -2 : 18)
            }
            .frame(height: large ? topHeight : box)
            if large { ghostRows(t) }
            Spacer(minLength: 0)
        }
        .widgetURL(blank.url)
    }

    private var ghostCovers: some View {
        let w: CGFloat = small ? 33 : 66, h: CGFloat = small ? 44 : 88
        return ZStack {
            RoundedRectangle(cornerRadius: 6, style: .continuous).fill(ink.ghost)
                .rotationEffect(.degrees(-7)).offset(x: -w * 0.42)
            RoundedRectangle(cornerRadius: 6, style: .continuous).fill(ink.ghost)
                .rotationEffect(.degrees(7)).offset(x: w * 0.42)
            RoundedRectangle(cornerRadius: 6, style: .continuous).fill(ink.ghost2)
        }
        .frame(width: w, height: h)
        .accessibilityHidden(true)
    }

    private func ghostRows(_ t: Strings) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Rectangle().fill(ink.line).frame(height: 1).padding(.vertical, 12)
            Text(t("also")).font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.fg2)
                .frame(height: 16).padding(.bottom, 6)
            GeometryReader { box in
                ghostRowList(rowsThatFit(box.size.height))
            }
        }
        .accessibilityHidden(true)
    }

    private func ghostRowList(_ count: Int) -> some View {
        VStack(spacing: 6) {
            ForEach([(0.62, 0.38), (0.48, 0.30), (0.56, 0.34), (0.40, 0.26)].prefix(count), id: \.0) { bars in
                HStack(spacing: 10) {
                    RoundedRectangle(cornerRadius: 4, style: .continuous).fill(ink.ghost).frame(width: 27, height: rowHeight)
                    GeometryReader { geo in
                        VStack(alignment: .leading, spacing: 6) {
                            Capsule().fill(ink.ghost2).frame(width: geo.size.width * bars.0, height: 9)
                            Capsule().fill(ink.ghost).frame(width: geo.size.width * bars.1, height: 7)
                        }
                        .frame(height: geo.size.height, alignment: .center)
                    }
                }
                .frame(height: rowHeight)
            }
        }
    }

    // 小号右栏窄，用短一点的名字。
    private func brandRow(_ t: Strings, spacing: CGFloat, key: String = "continue.title") -> some View {
        HStack(spacing: spacing) {
            Image(systemName: "book").font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.brand)
                .widgetAccentable().accessibilityHidden(true)
            Text(t(key)).font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.fg2)
        }
        .frame(height: 14)
    }

    private func statusRow(_ status: ContinueStatus, _ t: Strings, long: Bool) -> some View {
        HStack(spacing: long ? 5 : 3) {
            switch status {
            case .read:
                if long {
                    Image(systemName: "book").font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.brand)
                        .widgetAccentable().accessibilityHidden(true)
                }
            case .offline:
                Image(systemName: "wifi.slash").font(.system(size: 10, weight: .semibold)).foregroundStyle(ink.fg2)
                    .accessibilityHidden(true)
            case .stale:
                Image(systemName: "clock").font(.system(size: 10, weight: .semibold)).foregroundStyle(ink.fg2)
                    .accessibilityHidden(true)
            }
            statusText(status, t, long: long)
                .font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.fg2).lineLimit(1)
        }
        .frame(height: 14)
        .swap(status.key, seconds: 0.35, reduceMotion: reduceMotion)
    }

    private func statusText(_ status: ContinueStatus, _ t: Strings, long: Bool) -> Text {
        switch status {
        case let .read(at):
            Text(t(long ? "status.readLong" : "status.read", ageText(t, from: at, to: entry.date)))
        case .offline:
            Text(t(long ? "status.offlineLong" : "status.offline"))
        case let .stale(updated):
            // 宽的两种尺寸放得下会走字的相对时间；小号放不下，和别处一样按条目时间算一次
            long ? timeText(t("status.staleLong"), updated) : Text(t("status.stale", ageText(t, from: updated, to: entry.date)))
        }
    }

    private func chapterText(_ it: ContinueItem, size: CGFloat) -> some View {
        Text(it.chapterName)
            .font(.system(size: size, weight: .medium)).foregroundStyle(ink.fg).lineLimit(1)
            .swap(it.chapter, seconds: 0.35, reduceMotion: reduceMotion)
    }

    private func unreadChip(_ it: ContinueItem, _ t: Strings) -> some View {
        numbers(t("unread", it.unread), size: 11, weight: .semibold)
            .foregroundStyle(ink.fg)
            .contentTransition(.numericText(countsDown: true))
            .padding(.horizontal, 7)
            .frame(height: 18)
            .background(Capsule().fill(tint(it)?.opacity(scheme == .dark ? 0.22 : 0.14) ?? ink.ghost2))
    }

    // 页码、还剩几话这类数字用圆体等宽数字。
    private func numbers(_ s: String, size: CGFloat, weight: Font.Weight) -> Text {
        Text(s).font(.system(size: size, weight: weight, design: .rounded).monospacedDigit())
    }

    private func progressBar(_ it: ContinueItem, height: CGFloat, _ t: Strings) -> some View {
        let pct = Int((min(max(it.progress, 0), 1) * 100).rounded())
        return ProgressBar(value: it.progress, height: height, track: ink.track,
                           fill: tint(it) ?? ink.fg, reduceMotion: reduceMotion,
                           label: t("a11y.progress"), valueText: t("a11y.progressValue", pct))
            .widgetAccentable()
    }

    private func tint(_ it: ContinueItem) -> Color? { tintColor(it.tint, dark: scheme == .dark) }

    private func cover(_ it: ContinueItem, _ w: CGFloat, _ h: CGFloat, _ r: CGFloat, glow: Bool) -> some View {
        var shadow: Color?
        if glow, rendering == .fullColor {
            shadow = scheme == .dark ? .black.opacity(0.45) : tint(it)?.opacity(0.32)
        }
        return CoverArt(image: Snapshots.cover(ContinueProvider.kind, it.cover),
                        initial: String(it.title.prefix(1)),
                        width: w, height: h, radius: r, ink: ink, glow: shadow, sensitive: it.sensitive == true)
    }
}
