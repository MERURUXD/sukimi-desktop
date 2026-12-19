import AppIntents
import SwiftUI
import WidgetKit

// 「阅读统计」：快照 stats.json（internal/widgetsnap/stats.go），只算读完的话，口径同首页阅读统计。
// 本周是周一到周日的日历周（与首页阅读统计、热力图的列对齐），不是「追更新」的最近 7 天。
struct StatsData: Decodable {
    let from: String // heat[0] 的本地日期，周一
    let heat: [Int] // 逐日读完的话数，到写快照那天
    let weekWorks: Int
    let streak: Int
    let longest: Int
    let top: StatsTop?
}

struct StatsTop: Decodable {
    let manga: Int
    let title: String
    let n: Int
    let cover: String?
    let sensitive: Bool?
}

// 周 / 月按钮记在扩展自己的偏好里，所有「阅读统计」共用一份；点了系统会重排时间线。
enum StatsRange: String, AppEnum {
    case week, month

    static var typeDisplayRepresentation = TypeDisplayRepresentation(name: "stats.range")
    static var caseDisplayRepresentations: [StatsRange: DisplayRepresentation] = [
        .week: DisplayRepresentation(title: "stats.range.week"),
        .month: DisplayRepresentation(title: "stats.range.month"),
    ]

    static let key = "statsRange"
    static var saved: StatsRange { UserDefaults.standard.string(forKey: key).flatMap(StatsRange.init) ?? .week }
}

struct SetStatsRangeIntent: AppIntent {
    static var title: LocalizedStringResource = "stats.range"
    static var isDiscoverable = false

    @Parameter(title: "stats.range") var range: StatsRange

    init() {}
    init(_ range: StatsRange) { self.range = range }

    func perform() async throws -> some IntentResult {
        UserDefaults.standard.set(range.rawValue, forKey: StatsRange.key)
        return .result()
    }
}

struct StatsEntry: TimelineEntry {
    let date: Date
    let snap: Snapshot<StatsData>?
    let range: StatsRange
}

struct StatsProvider: TimelineProvider {
    static let kind = "stats"

    func placeholder(in _: Context) -> StatsEntry { StatsEntry(date: .now, snap: nil, range: .week) }

    func getSnapshot(in _: Context, completion: @escaping (StatsEntry) -> Void) {
        completion(StatsEntry(date: .now, snap: Snapshots.load(Self.kind, as: StatsData.self), range: StatsRange.saved))
    }

    // 往后两个零点各一条（跨天、跨周一、跨月由条目日期算），快照满一天转为过期那刻一条；主程序写了新快照会另请系统重取。
    func getTimeline(in _: Context, completion: @escaping (Timeline<StatsEntry>) -> Void) {
        let snap = Snapshots.load(Self.kind, as: StatsData.self), range = StatsRange.saved
        let now = Date.now, cal = Calendar.current
        var dates: Set<Date> = [now]
        var midnight = cal.startOfDay(for: now)
        for _ in 0 ..< 2 {
            midnight = cal.date(byAdding: .day, value: 1, to: midnight) ?? midnight.addingTimeInterval(86400)
            dates.insert(midnight)
        }
        if let stale = snap.map({ $0.updated.addingTimeInterval(statsStale + 1) }), stale > now, stale < midnight {
            dates.insert(stale)
        }
        completion(Timeline(entries: dates.sorted().map { StatsEntry(date: $0, snap: snap, range: range) }, policy: .atEnd))
    }
}

struct StatsWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: StatsProvider.kind, provider: StatsProvider()) { entry in
            StatsView(entry: entry)
        }
        .configurationDisplayName(Strings(lang: nil)("stats.name"))
        .description(Strings(lang: nil)("stats.description"))
        .supportedFamilies([.systemSmall, .systemMedium, .systemLarge])
        .contentMarginsDisabled()
    }
}

let statsStale: TimeInterval = 86400

// 一份快照按条目日期读出来的样子。快照之后的日子：过期时不知道（nil），没过期按 0。
struct StatsModel {
    let data: StatsData
    let today: Date
    let first: Date
    let stale: Bool
    let offline: Bool
    let updated: Date
    private let cal: Calendar = {
        var c = Calendar.current
        c.firstWeekday = 2
        return c
    }()

    init(_ snap: Snapshot<StatsData>, at date: Date) {
        data = snap.data
        today = Calendar.current.startOfDay(for: date)
        let parts = snap.data.from.split(separator: "-").compactMap { Int($0) }
        let from = parts.count == 3 ? Calendar.current.date(from: DateComponents(year: parts[0], month: parts[1], day: parts[2])) : nil
        first = Calendar.current.startOfDay(for: from ?? snap.updated)
        stale = date.timeIntervalSince(snap.updated) > statsStale
        offline = snap.offline
        updated = snap.updated
    }

    func add(_ days: Int, _ to: Date) -> Date { cal.date(byAdding: .day, value: days, to: to) ?? to }
    func future(_ d: Date) -> Bool { d > today }
    func isToday(_ d: Date) -> Bool { cal.isDate(d, inSameDayAs: today) }

    func done(_ d: Date) -> Int? {
        if future(d) { return nil }
        let i = cal.dateComponents([.day], from: first, to: cal.startOfDay(for: d)).day ?? 0
        if i < 0 { return 0 }
        if i >= data.heat.count { return stale ? nil : 0 }
        return data.heat[i]
    }

    func sum(from: Date, through: Date) -> Int {
        var n = 0, d = from
        while d <= through, d <= today {
            n += done(d) ?? 0
            d = add(1, d)
        }
        return n
    }

    func monday(of d: Date) -> Date { add(-((cal.component(.weekday, from: d) + 5) % 7), d) }
    var monday: Date { monday(of: today) }
    var snapDay: Date { add(data.heat.count - 1, first) }

    // 「本周读过」是快照那周的，条目过了周一就归零（快照之后没开 Sukimi，这周没读过）。
    var weekWorks: Int { monday(of: snapDay) == monday ? data.weekWorks : 0 }
    // 连续天数：最后读完那天的次日结束前都还连着，再往后就断了。
    var streak: Int {
        let last = (data.heat.last ?? 0) > 0 ? snapDay : add(-1, snapDay)
        return today <= add(1, last) ? data.streak : 0
    }
    var week: [Date] { (0 ..< 7).map { add($0, monday) } }
    var weekDone: Int { sum(from: monday, through: today) }
    var weekEmpty: Bool { weekDone == 0 && !stale }

    // 月范围：近 5 周每周读完的话数，最后一根是本周。
    var weeks: [Date] { (0 ..< 5).reversed().map { add(-7 * $0, monday) } }
    func weekDone(_ start: Date) -> Int { sum(from: start, through: add(6, start)) }

    var monthStart: Date { cal.date(from: cal.dateComponents([.year, .month], from: today)) ?? today }
    var monthDone: Int { sum(from: monthStart, through: today) }
    // 上月 1 日到同一日（上月没有这天则到月底），同首页。
    var prevSame: Int {
        let start = cal.date(byAdding: .month, value: -1, to: monthStart) ?? monthStart
        let day = cal.component(.day, from: today)
        let days = cal.range(of: .day, in: .month, for: start)?.count ?? 30
        return sum(from: start, through: add(min(day, days) - 1, start))
    }

    // 近 20 周热力图，按列（周一在上）。
    var heatCells: [Date] { (0 ..< 140).map { add($0 - 133, monday) } }

    static func level(_ n: Int) -> Int {
        switch n {
        case ...0: 0
        case 1: 1
        case 2 ... 3: 2
        case 4 ... 6: 3
        default: 4
        }
    }
}

struct StatsView: View {
    @Environment(\.widgetFamily) private var family
    let entry: StatsEntry

    var body: some View { StatsBody(entry: entry, family: family) }
}

struct StatsBody: View {
    let entry: StatsEntry
    let family: WidgetFamily

    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var small: Bool { family == .systemSmall }
    private var large: Bool { family == .systemLarge }
    private var ink: Ink { Ink.of(scheme) }
    private var month: Bool { entry.range == .month && !small }

    var body: some View {
        let t = Strings(lang: entry.snap?.lang)
        GeometryReader { geo in
            Group {
                if let snap = entry.snap {
                    let m = StatsModel(snap, at: entry.date)
                    switch family {
                    case .systemSmall: smallBody(m, t)
                    case .systemLarge: largeBody(m, t, height: geo.size.height)
                    default: top(m, t)
                    }
                } else {
                    signedOut(t)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
        .padding(small ? 14 : 16)
        .environment(\.locale, t.locale)
        .containerBackground(for: .widget) { ink.background }
        .widgetURL(link("home"))
    }

    // MARK: 小号

    private func smallBody(_ m: StatsModel, _ t: Strings) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            title(m, t)
            bigNumber(m.weekDone, empty: m.weekEmpty, t).padding(.top, 4)
            Spacer(minLength: 0)
            HStack(alignment: .bottom, spacing: 0) {
                ForEach(Array(m.week.enumerated()), id: \.element) { i, d in
                    if i > 0 { Spacer(minLength: 0) }
                    bar(m.done(d), top: barTop(m.week.map { m.done($0) ?? 0 }), today: m.isToday(d), future: m.future(d),
                        width: 14, height: 34, radius: 4)
                }
            }
            .frame(height: 34)
            .invalidatableContent()
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(t(m.weekDone == 1 ? "a11y.stats.weekChartOne" : "a11y.stats.weekChart", m.weekDone))
            HStack(spacing: 4) {
                if m.stale || m.offline { statusIcon(m) }
                Text(m.offline ? t("status.offline") : m.stale ? updatedText(m, t)
                    : m.weekEmpty ? t("stats.weekEmpty") : t("stats.streakShort", m.streak))
            }
            .font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(1).frame(height: 14).padding(.top, 8)
        }
    }

    // MARK: 中号（大号的上半）

    private func top(_ m: StatsModel, _ t: Strings) -> some View {
        HStack(alignment: .top, spacing: 16) {
            VStack(alignment: .leading, spacing: 0) {
                title(m, t)
                bigNumber(month ? m.monthDone : m.weekDone, empty: month ? m.monthDone == 0 && !m.stale : m.weekEmpty, t)
                    .padding(.top, 4)
                Spacer(minLength: 0)
                VStack(spacing: 4) {
                    figure(t("stats.streak"), t(m.streak == 1 ? "stats.day" : "stats.days", m.streak))
                    figure(t("stats.works"), t("stats.worksN", m.weekWorks))
                }
            }
            .frame(width: 124, alignment: .leading)
            VStack(spacing: 0) {
                HStack(spacing: 6) {
                    rangePicker(t)
                    Spacer(minLength: 4)
                    HStack(spacing: 4) {
                        if m.stale || m.offline { statusIcon(m) }
                        Text(caption(m, t)).lineLimit(1).minimumScaleFactor(0.7)
                    }
                    .font(.system(size: 11)).foregroundStyle(ink.fg2)
                    .swap(month ? "m" : "w", seconds: 0.35, reduceMotion: reduceMotion)
                }
                .frame(height: 18)
                GeometryReader { geo in wideBars(m, t, height: geo.size.height) }
                    .padding(.top, 8)
            }
        }
    }

    private func wideBars(_ m: StatsModel, _ t: Strings, height: CGFloat) -> some View {
        let keys = month ? m.weeks : m.week
        let values = keys.map { month ? m.weekDone($0) : m.done($0) }
        let top = barTop(values.map { $0 ?? 0 })
        return HStack(alignment: .bottom, spacing: 0) {
            ForEach(Array(keys.enumerated()), id: \.element) { i, d in
                if i > 0 { Spacer(minLength: 0) }
                let current = month ? i == keys.count - 1 : m.isToday(d)
                VStack(spacing: 6) {
                    bar(values[i], top: top, today: current, future: !month && m.future(d),
                        width: month ? 24 : 16, height: max(height - 18, 8), radius: 5)
                    Text(month ? weekLabel(d, t) : weekday(d, t))
                        .font(.system(size: 10, weight: current ? .bold : .medium))
                        .foregroundStyle(current ? ink.fg : ink.fg2).frame(height: 12).fixedSize()
                }
                .frame(minWidth: 20)
                .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.6)))
            }
        }
        .frame(maxHeight: .infinity, alignment: .bottom)
        .invalidatableContent()
        .animation(reduceMotion ? nil : .spring(duration: 0.5, bounce: 0.25), value: values.map { $0 ?? -1 })
        .animation(reduceMotion ? nil : .smooth(duration: 0.4), value: month)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(month
            ? t(m.monthDone == 1 ? "a11y.stats.monthChartOne" : "a11y.stats.monthChart", m.monthDone)
            : t(m.weekDone == 1 ? "a11y.stats.weekChartOne" : "a11y.stats.weekChart", m.weekDone))
    }

    // 选中块用半透明的前景色而不是实底：着色外观下文字与底都染白，实底白块会把字吃掉。
    private func rangePicker(_ t: Strings) -> some View {
        HStack(spacing: 0) {
            ForEach([StatsRange.week, .month], id: \.self) { r in
                let on = entry.range == r
                Button(intent: SetStatsRangeIntent(r)) {
                    Text(t(r == .week ? "stats.range.week" : "stats.range.month"))
                        .font(.system(size: 11, weight: .semibold)).foregroundStyle(on ? ink.fg : ink.fg2)
                        .padding(.horizontal, 8).frame(height: 18)
                        .background(RoundedRectangle(cornerRadius: 6, style: .continuous).fill(on ? ink.fg.opacity(0.14) : .clear))
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
        .padding(2)
        .background(RoundedRectangle(cornerRadius: 8, style: .continuous).fill(ink.ghost))
        .frame(height: 22).fixedSize()
    }

    // MARK: 大号

    private func largeBody(_ m: StatsModel, _ t: Strings, height: CGFloat) -> some View {
        // 设计稿按 382 高排；桌面上常见 344 高，热力图格子跟着收（13 → 约 11），其余不动
        let rest: CGFloat = 25 + 24 + 25 + 36
        let topH = min(124, height * 0.36)
        let cell = max(8, min(13, (height - topH - rest - 18) / 7))
        let delta = m.monthDone - m.prevSame
        return VStack(alignment: .leading, spacing: 0) {
            top(m, t).frame(height: topH)
            divider
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(t("stats.weeks20")).font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.fg2)
                Spacer(minLength: 0)
                HStack(alignment: .firstTextBaseline, spacing: 3) {
                    Text(monthName(m.today, t, short: true))
                    numbers("\(m.monthDone)", 13, .bold).foregroundStyle(ink.fg)
                    Text(t("stats.unitSmall"))
                    Text(t("stats.vsPrev", delta > 0 ? "+\(delta)" : delta < 0 ? "\(delta)" : "±0"))
                        .fontWeight(.semibold).foregroundStyle(ink.link).padding(.leading, 4)
                }
                HStack(alignment: .firstTextBaseline, spacing: 3) {
                    Text(t("stats.longest"))
                    numbers("\(m.data.longest)", 13, .bold).foregroundStyle(ink.fg)
                    Text(t(m.data.longest == 1 ? "stats.dayUnit" : "stats.daysUnit"))
                }
                .padding(.leading, 6)
            }
            .font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(1).frame(height: 16).padding(.bottom, 8)
            heatGrid(m, t, cell: cell)
            divider
            topWork(m, t)
        }
    }

    private var divider: some View { ink.line.frame(height: 1).padding(.vertical, 12) }

    private func heatGrid(_ m: StatsModel, _ t: Strings, cell: CGFloat) -> some View {
        let cells = m.heatCells
        return HStack(spacing: 3) {
            ForEach(0 ..< 20, id: \.self) { col in
                VStack(spacing: 3) {
                    ForEach(0 ..< 7, id: \.self) { row in
                        heatCell(m, cells[col * 7 + row])
                    }
                }
            }
        }
        .frame(height: cell * 7 + 18)
        .invalidatableContent()
        .animation(reduceMotion ? nil : .smooth(duration: 0.45), value: cells.map { m.done($0) ?? -1 })
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(t("a11y.stats.heatChart",
                              t(m.monthDone == 1 ? "a11y.chapters.one" : "a11y.chapters", m.monthDone),
                              t(m.data.longest == 1 ? "stats.day" : "stats.days", m.data.longest)))
    }

    @ViewBuilder private func heatCell(_ m: StatsModel, _ d: Date) -> some View {
        let shape = RoundedRectangle(cornerRadius: 3, style: .continuous)
        if m.future(d) {
            Color.clear
        } else if let n = m.done(d) {
            let lv = StatsModel.level(n)
            shape.fill(lv == 0 ? AnyShapeStyle(ink.track) : AnyShapeStyle(ink.brand.opacity([0.3, 0.5, 0.75, 1][lv - 1])))
                .widgetAccentable(lv > 0)
        } else {
            shape.strokeBorder(ink.track, style: StrokeStyle(lineWidth: 1, dash: [2, 2]))
        }
    }

    @ViewBuilder private func topWork(_ m: StatsModel, _ t: Strings) -> some View {
        if let w = m.data.top {
            widgetLink(link("manga", ["id": String(w.manga), "acct": entry.snap?.acct ?? ""])) {
                HStack(spacing: 10) {
                    CoverArt(image: Snapshots.cover(StatsProvider.kind, w.cover), initial: String(w.title.prefix(1)),
                             width: 27, height: 36, radius: 4, ink: ink, glow: nil, sensitive: w.sensitive == true)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(t("stats.top")).font(.system(size: 10)).foregroundStyle(ink.fg2)
                        Text(w.title).font(.system(size: 13, weight: .semibold)).foregroundStyle(ink.fg).lineLimit(1)
                    }
                    Spacer(minLength: 0)
                    numbers(t("stats.topN", w.n), 13, .semibold).foregroundStyle(ink.link)
                }
                .frame(height: 36)
            }
        } else {
            Text(t("stats.topNone")).font(.system(size: 11)).foregroundStyle(ink.fg2).frame(height: 36)
        }
    }

    // MARK: 共用

    private func title(_ m: StatsModel, _ t: Strings) -> some View {
        HStack(spacing: 5) {
            Image(systemName: "book").font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.brand).widgetAccentable()
                .accessibilityHidden(true)
            Text(month ? t("stats.monthDone", monthName(m.today, t)) : t("stats.weekDone"))
                .font(.system(size: 12, weight: .semibold)).foregroundStyle(ink.fg2).lineLimit(1)
                .swap(month ? "m" : "w", seconds: 0.35, reduceMotion: reduceMotion)
        }
        .frame(height: 16)
    }

    private func bigNumber(_ n: Int, empty: Bool, _ t: Strings) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 3) {
            Text("\(n)")
                .font(.system(size: 40, weight: .bold, design: .rounded).monospacedDigit())
                .foregroundStyle(empty ? ink.fg2 : ink.fg)
                .contentTransition(.numericText(value: Double(n)))
                .animation(reduceMotion ? nil : .smooth(duration: 0.6), value: n)
                .invalidatableContent()
            Text(t("stats.unit")).font(.system(size: 14, weight: .semibold)).foregroundStyle(ink.fg2)
        }
        .frame(height: 46)
    }

    private func figure(_ label: String, _ value: String) -> some View {
        HStack {
            Text(label).foregroundStyle(ink.fg2)
            Spacer(minLength: 4)
            numbers(value, 12, .semibold).foregroundStyle(ink.fg)
        }
        .font(.system(size: 12)).lineLimit(1)
    }

    private func barTop(_ values: [Int]) -> Int { max(8, values.max() ?? 0) }

    @ViewBuilder private func bar(_ n: Int?, top: Int, today: Bool, future: Bool, width: CGFloat, height: CGFloat, radius: CGFloat) -> some View {
        let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
        if let n, n > 0 {
            shape.fill(ink.brand.opacity(today ? 1 : 0.5)).widgetAccentable()
                .frame(width: width, height: max(6, height * CGFloat(n) / CGFloat(top)))
        } else if n == nil && !future {
            shape.strokeBorder(ink.track, style: StrokeStyle(lineWidth: 1, dash: [2, 2])).frame(width: width, height: 6)
        } else {
            shape.fill(ink.track.opacity(future ? 0.5 : 1)).frame(width: width, height: 4)
        }
    }

    @ViewBuilder private func statusIcon(_ m: StatsModel) -> some View {
        Image(systemName: m.offline ? "wifi.slash" : "clock").font(.system(size: 10, weight: .semibold)).foregroundStyle(ink.fg2)
            .accessibilityHidden(true)
    }

    // 时钟图标已经说明是更新时间，英文只写「2 days ago」好放进周 / 月按钮旁边
    private func updatedText(_ m: StatsModel, _ t: Strings) -> String { t("stats.stale", ageText(t, from: m.updated, to: entry.date)) }

    private func caption(_ m: StatsModel, _ t: Strings) -> String {
        if m.offline { return t("status.offline") }
        if m.stale { return updatedText(m, t) }
        if month { return t("stats.fiveWeeks") }
        let f = DateIntervalFormatter()
        f.locale = t.locale
        f.dateTemplate = "MMMd"
        return f.string(from: m.monday, to: m.add(6, m.monday))
    }

    private func monthName(_ d: Date, _ t: Strings, short: Bool = false) -> String {
        let f = DateFormatter()
        f.locale = t.locale
        if short { f.setLocalizedDateFormatFromTemplate("MMM") } else { f.dateFormat = t("month.format") }
        return f.string(from: d)
    }

    private func weekday(_ d: Date, _ t: Strings) -> String {
        var cal = Calendar.current
        cal.locale = t.locale
        return cal.veryShortStandaloneWeekdaySymbols[cal.component(.weekday, from: d) - 1]
    }

    private func weekLabel(_ d: Date, _ t: Strings) -> String {
        let f = DateFormatter()
        f.locale = t.locale
        f.setLocalizedDateFormatFromTemplate("Md")
        return f.string(from: d)
    }

    private func numbers(_ s: String, _ size: CGFloat, _ weight: Font.Weight) -> Text {
        Text(s).font(.system(size: size, weight: weight, design: .rounded).monospacedDigit())
    }

    private func signedOut(_ t: Strings) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 5) {
                Image(systemName: "book").font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.brand).widgetAccentable()
                    .accessibilityHidden(true)
                Text(t("stats.name")).font(.system(size: 12, weight: .semibold)).foregroundStyle(ink.fg2)
            }
            Spacer(minLength: 0)
            Text(t("signedOut")).font(.system(size: small ? 14 : 17, weight: .bold)).foregroundStyle(ink.fg).lineLimit(2)
            Text(t(small ? "stats.signedOut.hintShort" : "stats.signedOut.hint")).font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(2)
            HStack(spacing: 3) {
                Text(t("signedOut.cta")).font(.system(size: 12, weight: .semibold))
                Image(systemName: "chevron.right").font(.system(size: 9, weight: .bold)).accessibilityHidden(true)
            }
            .foregroundStyle(ink.link).padding(.top, 4)
        }
    }
}
