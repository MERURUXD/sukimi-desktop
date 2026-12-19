import AppIntents
import SwiftUI
import WidgetKit

// 「追更新」：快照 updates.json（internal/widgetsnap/updates.go）。本周 = 最近 7 天，同首页「这一周」。
struct UpdatesData: Decodable {
    let from: String // Days[0] 的本地日期 yyyy-MM-dd
    let days: [UpdatesDay]
    let works: [UpdatesWork]
    let last: Double?
    let checked: Double?
}

struct UpdatesDay: Decodable {
    let n: Int
    let fav: Int?
    let works: Int?
    let favWorks: Int?
    let u: Int? // 当天的新章节里还没读的
    let favU: Int?
}

struct UpdatesUnread: Decodable {
    let c: Int
    let at: Double
}

struct UpdatesWork: Decodable, Identifiable {
    let manga: Int
    var chapters: [UpdatesUnread] // 快照那周未读的新章节，早的在前
    let title: String
    let latest: String
    let at: Double
    let cover: String?
    let fav: Bool?
    let sensitive: Bool?

    var id: Int { manga }
    var chapter: Int { chapters.first?.c ?? 0 } // 点开去本周最早一话未读的
    var unread: Int { chapters.count }
    var date: Date { Date(timeIntervalSince1970: at) }
    var favorite: Bool { fav == true }
}

// 范围在「编辑小组件」里选，不用连服务器：只看特别关心时数字、柱子与月历只算特别关心的作品。
enum UpdatesScope: String, AppEnum {
    case all, favorite

    static var typeDisplayRepresentation = TypeDisplayRepresentation(name: "updates.scope")
    static var caseDisplayRepresentations: [UpdatesScope: DisplayRepresentation] = [
        .all: DisplayRepresentation(title: "updates.scope.all"),
        .favorite: DisplayRepresentation(title: "updates.scope.favorite"),
    ]
}

struct UpdatesConfig: WidgetConfigurationIntent {
    static var title: LocalizedStringResource = "updates.name"
    static var description = IntentDescription("updates.description")

    @Parameter(title: "updates.scope", default: .all) var scope: UpdatesScope
}

struct UpdatesEntry: TimelineEntry {
    let date: Date
    let snap: Snapshot<UpdatesData>?
    let favOnly: Bool
}

struct UpdatesProvider: AppIntentTimelineProvider {
    static let kind = "updates"

    func placeholder(in _: Context) -> UpdatesEntry { UpdatesEntry(date: .now, snap: nil, favOnly: false) }

    func snapshot(for config: UpdatesConfig, in _: Context) async -> UpdatesEntry {
        UpdatesEntry(date: .now, snap: Snapshots.load(Self.kind, as: UpdatesData.self), favOnly: config.scope == .favorite)
    }

    func timeline(for config: UpdatesConfig, in _: Context) async -> Timeline<UpdatesEntry> {
        let snap = Snapshots.load(Self.kind, as: UpdatesData.self)
        // 柱子、月历的「今天」与「今天 10:02 / 昨天」按条目日期算：往后两个零点各一条，快照满一天转为过期那刻一条；
        // 排完了系统再来要。主程序写了新快照会另请系统重取。
        let now = Date.now, cal = Calendar.current
        var dates: Set<Date> = [now]
        var midnight = cal.startOfDay(for: now)
        for _ in 0 ..< 2 {
            midnight = cal.date(byAdding: .day, value: 1, to: midnight) ?? midnight.addingTimeInterval(86400)
            dates.insert(midnight)
        }
        if let stale = snap.map({ $0.updated.addingTimeInterval(updatesStale + 1) }), stale > now, stale < midnight {
            dates.insert(stale)
        }
        let fav = config.scope == .favorite
        return Timeline(entries: dates.sorted().map { UpdatesEntry(date: $0, snap: snap, favOnly: fav) }, policy: .atEnd)
    }
}

struct UpdatesWidget: Widget {
    var body: some WidgetConfiguration {
        AppIntentConfiguration(kind: UpdatesProvider.kind, intent: UpdatesConfig.self, provider: UpdatesProvider()) { entry in
            UpdatesView(entry: entry)
        }
        .configurationDisplayName(Strings(lang: nil)("updates.name"))
        .description(Strings(lang: nil)("updates.description"))
        .supportedFamilies([.systemSmall, .systemMedium, .systemLarge])
        .contentMarginsDisabled()
    }
}

// 快照比这个还旧就标出更新时间，之后的日子画虚线不写数：主程序开着时每次取到本周更新都会重写。
let updatesStale: TimeInterval = 86400

// 一份快照按条目日期与范围读出来的样子。
struct UpdatesModel {
    let data: UpdatesData
    let acct: String
    let favOnly: Bool
    let today: Date
    let first: Date
    let stale: Bool
    let offline: Bool
    let updated: Date
    private let cal = Calendar.current

    init(_ snap: Snapshot<UpdatesData>, favOnly: Bool, at date: Date) {
        data = snap.data
        acct = snap.acct
        self.favOnly = favOnly
        today = cal.startOfDay(for: date)
        let parts = snap.data.from.split(separator: "-").compactMap { Int($0) }
        let from = parts.count == 3 ? cal.date(from: DateComponents(year: parts[0], month: parts[1], day: parts[2])) : nil
        first = cal.startOfDay(for: from ?? snap.updated)
        stale = date.timeIntervalSince(snap.updated) > updatesStale
        offline = snap.offline
        updated = snap.updated
    }

    // 快照里最后一天（写快照那天）。
    var asOf: Date { day(data.days.count - 1) }

    func day(_ i: Int) -> Date { cal.date(byAdding: .day, value: i, to: first) ?? first }

    // 某天的新章节话数、作品数与其中特别关心的话数。快照之后的日子：过期时不知道（nil），没过期按 0。
    func count(_ date: Date) -> (n: Int, works: Int, fav: Int)? {
        let i = cal.dateComponents([.day], from: first, to: cal.startOfDay(for: date)).day ?? 0
        if i >= data.days.count { return stale ? nil : (0, 0, 0) }
        guard i >= 0 else { return (0, 0, 0) }
        let d = data.days[i]
        return favOnly ? (d.fav ?? 0, d.favWorks ?? 0, d.fav ?? 0) : (d.n, d.works ?? 0, d.fav ?? 0)
    }

    // 最近 7 天，最早的在前，最后一格是今天。
    var week: [Date] { (0 ..< 7).reversed().map { cal.date(byAdding: .day, value: -$0, to: today) ?? today } }
    var weekChapters: Int { week.reduce(0) { $0 + (count($1)?.n ?? 0) } }
    // 主程序没开时过了零点，快照那周最早的一天移出本周：未读话数与作品跟着柱子一起按条目日期圈。
    var weekStart: Date { week[0] }
    var works: [UpdatesWork] {
        let start = weekStart.timeIntervalSince1970
        return data.works.compactMap { w -> UpdatesWork? in
            guard !favOnly || w.favorite else { return nil }
            var w = w
            w.chapters = w.chapters.filter { $0.at >= start }
            return w.chapters.isEmpty ? nil : w
        }
    }
    private func weekUnread(fav: Bool) -> Int {
        week.reduce(0) { n, d in
            let i = cal.dateComponents([.day], from: first, to: d).day ?? -1
            guard i >= 0, i < data.days.count else { return n }
            return n + (fav ? data.days[i].favU ?? 0 : data.days[i].u ?? 0)
        }
    }
    var unread: Int { weekUnread(fav: favOnly) }
    var othersUnread: Int { weekUnread(fav: false) - weekUnread(fav: true) }
    var last: Date? { data.last.map { Date(timeIntervalSince1970: $0) } }
    var checked: Date? { data.checked.flatMap { $0 > 0 ? Date(timeIntervalSince1970: $0) : nil } }

    // 本月月历：从 1 号所在那周的周一起，到月底所在那周的周日。
    var monthCells: [Date] {
        let start = cal.date(from: cal.dateComponents([.year, .month], from: today)) ?? today
        let back = (cal.component(.weekday, from: start) + 5) % 7 // 周一为 0
        let days = cal.range(of: .day, in: .month, for: start)?.count ?? 30
        let rows = (back + days + 6) / 7
        return (0 ..< rows * 7).map { cal.date(byAdding: .day, value: $0 - back, to: start) ?? start }
    }

    func inMonth(_ date: Date) -> Bool { cal.isDate(date, equalTo: today, toGranularity: .month) }
    func isToday(_ date: Date) -> Bool { cal.isDate(date, inSameDayAs: today) }
    func future(_ date: Date) -> Bool { cal.startOfDay(for: date) > today }

    var monthChapters: Int { monthCells.filter { inMonth($0) && !future($0) }.reduce(0) { $0 + (count($1)?.n ?? 0) } }
}

func updatesReadURL(_ w: UpdatesWork, _ acct: String) -> URL {
    // 章节 id 缺了（旧快照）就去详情页
    guard w.chapter > 0 else { return link("manga", ["id": String(w.manga), "acct": acct]) }
    return link("read", ["manga": String(w.manga), "chapter": String(w.chapter), "acct": acct, "back": "updates"])
}

func updatesDayURL(_ date: Date, _ acct: String) -> URL {
    let c = Calendar.current.dateComponents([.year, .month, .day], from: date)
    let day = String(format: "%04d-%02d-%02d", c.year ?? 0, c.month ?? 0, c.day ?? 0)
    return link("home/month", ["day": day, "acct": acct])
}

// 「10:02 / 昨天 / 周二」，long 时今天、昨天带上时刻。
func updatesWhen(_ t: Strings, _ date: Date, today: Date, long: Bool) -> String {
    let cal = Calendar.current
    let days = cal.dateComponents([.day], from: cal.startOfDay(for: date), to: today).day ?? 0
    let f = DateFormatter()
    f.locale = t.locale
    f.dateFormat = "HH:mm"
    let hm = f.string(from: date)
    if days <= 0 { return long ? t("time.today", hm) : hm }
    if days == 1 { return long ? t("time.yesterday", hm) : t("age.yesterday") }
    f.dateFormat = "EEE"
    return f.string(from: date)
}

struct UpdatesView: View {
    @Environment(\.widgetFamily) private var family
    let entry: UpdatesEntry

    var body: some View { UpdatesBody(entry: entry, family: family) }
}

struct UpdatesBody: View {
    let entry: UpdatesEntry
    let family: WidgetFamily

    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var small: Bool { family == .systemSmall }
    private var large: Bool { family == .systemLarge }
    private var ink: Ink { Ink.of(scheme) }
    private var dark: Bool { scheme == .dark }
    private var favInk: Color { dark ? rgb(0xe6b450) : rgb(0xc67b14) }
    private var barInk: Color { dark ? rgb(0xd8d8de) : rgb(0x3a3c42) }
    private var pill: Color { dark ? rgb(0xff8a5c, 0.22) : rgb(0xe8613c, 0.14) }
    private func heat(_ level: Int) -> Color {
        if level == 0 { return ink.ghost }
        let a = dark ? [0.18, 0.32, 0.50] : [0.14, 0.28, 0.46]
        return dark ? rgb(0xff8a5c, a[level - 1]) : rgb(0xe8613c, a[level - 1])
    }

    var body: some View {
        let t = Strings(lang: entry.snap?.lang)
        GeometryReader { geo in
            Group {
                if let snap = entry.snap {
                    let m = UpdatesModel(snap, favOnly: entry.favOnly, at: entry.date)
                    switch family {
                    case .systemSmall: smallBody(m, t)
                    case .systemLarge: largeBody(m, t)
                    default: mediumBody(m, t)
                    }
                } else {
                    signedOut(t, box: geo.size.height)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
        .padding(small ? 14 : 16)
        .environment(\.locale, t.locale)
        .containerBackground(for: .widget) { ink.background }
    }

    // MARK: 小号

    private func smallBody(_ m: UpdatesModel, _ t: Strings) -> some View {
        let today = m.count(m.today)
        let quiet = today?.n == 0 && !m.offline && !m.stale
        return VStack(alignment: .leading, spacing: 0) {
            scopeRow(m, t)
            if quiet {
                Text(t("updates.quiet")).font(.system(size: 14, weight: .semibold)).foregroundStyle(ink.fg)
                    .lineLimit(2).padding(.top, 10)
                if let last = m.last {
                    Text(t("updates.quiet.last", updatesWhen(t, last, today: m.today, long: true)))
                        .font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(1).padding(.top, 4)
                }
            } else {
                bigCount(today?.n, size: 40, unit: 13, t).frame(height: 44).padding(.top, 8)
                statusLine(m, t, today: today, short: false)
            }
            Spacer(minLength: 0)
            HStack(alignment: .bottom, spacing: 8) {
                fan(Array(m.works.prefix(3)))
                Spacer(minLength: 0)
                VStack(alignment: .trailing, spacing: 0) {
                    numbers(t("updates.week", m.weekChapters), size: 11, weight: .regular).foregroundStyle(ink.fg2)
                    numbers(t("updates.weekUnread", m.unread), size: 11, weight: .semibold).foregroundStyle(ink.fg)
                        .contentTransition(.numericText(countsDown: true))
                }
                .lineLimit(1).minimumScaleFactor(0.8)
            }
            .frame(height: 40)
        }
        .widgetURL(link("updates"))
    }

    private func fan(_ works: [UpdatesWork]) -> some View {
        ZStack(alignment: .topLeading) {
            ForEach(Array(works.enumerated()), id: \.element.id) { i, w in
                cover(w, 30, 40, 5)
                    .background(RoundedRectangle(cornerRadius: 7, style: .continuous).fill(ink.background).padding(-2))
                    .offset(x: CGFloat(i) * 18)
                    .zIndex(Double(works.count - i))
            }
        }
        .frame(width: works.isEmpty ? 0 : 30 + CGFloat(works.count - 1) * 18, height: 40, alignment: .topLeading)
        .animation(reduceMotion ? nil : .spring(duration: 0.45), value: works.map(\.id))
        .accessibilityHidden(true)
    }

    // MARK: 中号

    private func mediumBody(_ m: UpdatesModel, _ t: Strings) -> some View {
        let today = m.count(m.today)
        // 设计稿按 364 宽排，左栏 128；桌面上常见 344 宽，左栏收到 120（7 根柱子刚好排下）给作品行留出话名与时间
        return HStack(alignment: .top, spacing: 14) {
            widgetLink(link("updates")) {
                VStack(alignment: .leading, spacing: 0) {
                    scopeRow(m, t)
                    bigCount(today?.n, size: 34, unit: 12, t).frame(height: 40).padding(.top, 6)
                    statusLine(m, t, today: today, short: true)
                    Spacer(minLength: 0)
                    bars(m, t)
                }
                .frame(width: 120, alignment: .leading)
            }
            GeometryReader { geo in
                workList(m, t, height: geo.size.height, rowHeight: 38, spacing: 6, long: false)
            }
        }
    }

    private func bars(_ m: UpdatesModel, _ t: Strings) -> some View {
        let days = m.week
        let counts = days.map { m.count($0) }
        let top = max(5, counts.map { $0?.n ?? 0 }.max() ?? 0)
        return VStack(spacing: 4) {
            HStack(alignment: .bottom, spacing: 0) {
                ForEach(Array(days.enumerated()), id: \.offset) { i, _ in
                    if i > 0 { Spacer(minLength: 0) }
                    bar(counts[i], top: top, favOnly: m.favOnly)
                }
            }
            .frame(height: 30)
            .animation(reduceMotion ? nil : .smooth(duration: 0.5), value: counts.map { $0?.n ?? -1 })
            HStack(spacing: 0) {
                ForEach(Array(days.enumerated()), id: \.offset) { i, d in
                    if i > 0 { Spacer(minLength: 0) }
                    Text(i == days.count - 1 ? t("updates.todayShort") : weekdayShort(d, t))
                        .font(.system(size: 10, weight: i == days.count - 1 ? .bold : .regular))
                        .foregroundStyle(i == days.count - 1 ? ink.fg : ink.fg2)
                        .frame(width: 12)
                }
            }
            .frame(height: 12)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(t(m.weekChapters == 1 ? "a11y.updates.weekChartOne" : "a11y.updates.weekChart", m.weekChapters))
    }

    // 一天一根：特别关心的话数垫在下面（琥珀色），其余在上；没有新章节画一道浅底，不知道的画虚线。
    @ViewBuilder private func bar(_ c: (n: Int, works: Int, fav: Int)?, top: Int, favOnly: Bool) -> some View {
        if let c {
            let total = c.n == 0 ? 0 : max(4, (CGFloat(c.n) / CGFloat(top) * 30).rounded())
            let favH = c.n == 0 ? 0 : (favOnly ? total : (total * CGFloat(c.fav) / CGFloat(c.n)).rounded())
            VStack(spacing: 0) {
                Rectangle().fill(c.n == 0 ? ink.ghost2 : barInk).frame(height: c.n == 0 ? 3 : total - favH)
                Rectangle().fill(favInk).frame(height: favH).widgetAccentable()
            }
            .frame(width: 12)
            .clipShape(RoundedRectangle(cornerRadius: 3, style: .continuous))
        } else {
            RoundedRectangle(cornerRadius: 3, style: .continuous)
                .strokeBorder(ink.line, style: StrokeStyle(lineWidth: 1, dash: [2, 2]))
                .frame(width: 12, height: 12)
        }
    }

    // MARK: 大号

    private func largeBody(_ m: UpdatesModel, _ t: Strings) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            widgetLink(link("updates")) {
                HStack(spacing: 5) {
                    scopeIcon(m)
                    Text(scopeLabel(m, t)).font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.fg2)
                    Spacer(minLength: 8)
                    statusIcon(m)
                    headRight(m, t).font(.system(size: 11, weight: .medium, design: .rounded).monospacedDigit())
                        .foregroundStyle(ink.fg2).lineLimit(1)
                }
                .frame(height: 16)
            }
            HStack(spacing: 4) {
                Text(monthTitle(m, t)).font(.system(size: 12, weight: .bold)).foregroundStyle(ink.fg).lineLimit(1)
                Spacer(minLength: 8)
                if !m.favOnly {
                    Circle().fill(favInk).frame(width: 5, height: 5).widgetAccentable().accessibilityHidden(true)
                    Text(t("updates.fav")).font(.system(size: 10)).foregroundStyle(ink.fg2)
                }
            }
            .frame(height: 14).padding(.top, 10)
            calendar(m, t).padding(.top, 6)
            Rectangle().fill(ink.line).frame(height: 1).padding(.top, 10).padding(.bottom, 8)
            GeometryReader { geo in
                workList(m, t, height: geo.size.height, rowHeight: 38, spacing: 6, long: true)
            }
        }
    }

    private func calendar(_ m: UpdatesModel, _ t: Strings) -> some View {
        let cells = m.monthCells
        let symbols = weekdayHeaders(t)
        return VStack(spacing: 4) {
            HStack(spacing: 3) {
                ForEach(Array(symbols.enumerated()), id: \.offset) { _, s in
                    Text(s).font(.system(size: 10)).foregroundStyle(ink.fg2).frame(maxWidth: .infinity)
                }
            }
            .frame(height: 12)
            .accessibilityHidden(true)
            VStack(spacing: 3) {
                ForEach(0 ..< cells.count / 7, id: \.self) { row in
                    HStack(spacing: 3) {
                        ForEach(0 ..< 7, id: \.self) { col in
                            dayCell(cells[row * 7 + col], m, t)
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder private func dayCell(_ date: Date, _ m: UpdatesModel, _ t: Strings) -> some View {
        let day = Calendar.current.component(.day, from: date)
        if !m.inMonth(date) {
            numbers(String(day), size: 10, weight: .regular).foregroundStyle(ink.fg2).opacity(0.4)
                .padding(.horizontal, 5).frame(maxWidth: .infinity, minHeight: 22, maxHeight: 22, alignment: .leading)
                .accessibilityHidden(true)
        } else {
            let future = m.future(date), today = m.isToday(date)
            let c = future ? nil : m.count(date)
            let unknown = !future && c == nil
            let n = c?.n ?? 0
            let level = n == 0 ? 0 : n <= 2 ? 1 : n <= 4 ? 2 : 3
            let shape = RoundedRectangle(cornerRadius: 6, style: .continuous)
            let dateLabel = dayAccessibilityDate(date, t)
            let cell = ZStack(alignment: .topTrailing) {
                HStack(spacing: 0) {
                    numbers(String(day), size: 10, weight: .regular).foregroundStyle(level >= 2 || today ? ink.fg : ink.fg2)
                    Spacer(minLength: 0)
                    if n > 0 { numbers(String(n), size: 11, weight: .bold).foregroundStyle(ink.fg) }
                }
                .padding(.horizontal, 5)
                .frame(maxHeight: .infinity)
                if !m.favOnly, let c, c.fav > 0 {
                    Circle().fill(favInk).frame(width: 4, height: 4).padding(3).widgetAccentable()
                        .accessibilityHidden(true)
                }
            }
            .frame(maxWidth: .infinity, minHeight: 22, maxHeight: 22)
            .background(shape.fill(future || unknown ? Color.clear : heat(level)))
            .overlay {
                if today {
                    shape.strokeBorder(ink.fg, lineWidth: 1.5)
                } else if unknown {
                    shape.strokeBorder(ink.line, style: StrokeStyle(lineWidth: 1, dash: [3, 2]))
                } else if future {
                    shape.strokeBorder(ink.ghost2, lineWidth: 1)
                }
            }
            .opacity(future ? 0.55 : 1)
            .animation(reduceMotion ? nil : .smooth(duration: 0.5), value: level)
            if future {
                cell
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(t("a11y.updates.dayFuture", dateLabel))
            } else {
                let a11yLabel = unknown ? t("a11y.updates.dayUnknown", dateLabel)
                    : t(n == 1 ? "a11y.updates.dayOne" : "a11y.updates.day", dateLabel, n)
                widgetLink(updatesDayURL(date, m.acct), label: a11yLabel) { cell }
            }
        }
    }

    private func dayAccessibilityDate(_ date: Date, _ t: Strings) -> String {
        let f = DateFormatter()
        f.locale = t.locale
        f.setLocalizedDateFormatFromTemplate("MMMd")
        return f.string(from: date)
    }

    // MARK: 作品列表（中号、大号）

    private func workList(_ m: UpdatesModel, _ t: Strings, height: CGFloat, rowHeight: CGFloat, spacing: CGFloat, long: Bool) -> some View {
        let fit = max(0, Int((height + spacing) / (rowHeight + spacing)))
        let others = m.favOnly && m.othersUnread > 0
        let shown = Array(m.works.prefix(max(0, others ? fit - 1 : fit)))
        return VStack(alignment: .leading, spacing: spacing) {
            if m.works.isEmpty {
                emptyBox(m, t)
            } else {
                ForEach(shown) { w in
                    workRow(w, m, t, height: rowHeight, long: long)
                        .transition(reduceMotion ? .opacity : .push(from: .top))
                }
                if others && shown.count < fit {
                    widgetLink(link("updates")) {
                        HStack(spacing: 4) {
                            Text(t("updates.others", m.othersUnread)).lineLimit(1)
                            Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).accessibilityHidden(true)
                        }
                        .font(.system(size: 11)).foregroundStyle(ink.fg2)
                        .frame(height: rowHeight)
                    }
                }
                Spacer(minLength: 0)
            }
        }
        .animation(reduceMotion ? nil : .spring(duration: 0.45), value: shown.map(\.id))
    }

    private func workRow(_ w: UpdatesWork, _ m: UpdatesModel, _ t: Strings, height: CGFloat, long: Bool) -> some View {
        let when = updatesWhen(t, w.date, today: m.today, long: long)
        let chapter = long && w.unread > 1 ? t("updates.more", w.latest, w.unread) : w.latest
        return widgetLink(updatesReadURL(w, m.acct)) {
            HStack(spacing: 10) {
                cover(w, 27, 36, 4)
                VStack(alignment: .leading, spacing: 0) {
                    HStack(spacing: 3) {
                        if w.favorite {
                            Image(systemName: "star.fill").font(.system(size: 9)).foregroundStyle(favInk).widgetAccentable()
                                .accessibilityLabel(t("updates.fav"))
                        }
                        Text(w.title).font(.system(size: 13, weight: .semibold)).foregroundStyle(ink.fg).lineLimit(1)
                    }
                    .frame(height: 17)
                    // 放不下时间就只留话名（中号在 344 宽时常这样）
                    ViewThatFits(in: .horizontal) {
                        numbers("\(chapter) · \(when)", size: 11, weight: .regular).fixedSize()
                        numbers(chapter, size: 11, weight: .regular).lineLimit(1)
                    }
                    .foregroundStyle(ink.fg2)
                }
                Spacer(minLength: 6)
                if long {
                    numbers(t("updates.rowUnread", w.unread), size: 11, weight: .semibold).foregroundStyle(ink.fg)
                        .contentTransition(.numericText(countsDown: true))
                } else {
                    numbers(t("updates.pill", w.unread), size: 11, weight: .semibold).foregroundStyle(ink.fg)
                        .contentTransition(.numericText(countsDown: true))
                        .padding(.horizontal, 6).frame(height: 18)
                        .background(Capsule().fill(pill))
                }
            }
            .frame(height: height)
        }
    }

    // 这周都读完了 / 这周没有新章节。
    private func emptyBox(_ m: UpdatesModel, _ t: Strings) -> some View {
        let none = m.weekChapters == 0
        let shape = RoundedRectangle(cornerRadius: 12, style: .continuous)
        return widgetLink(link("updates")) {
            VStack(spacing: none ? 4 : 6) {
                if none {
                    Text(t("updates.none")).font(.system(size: 13, weight: .semibold)).foregroundStyle(ink.fg)
                    if let checked = m.checked {
                        Text(t("updates.none.checked", ageText(t, from: checked, to: entry.date)))
                            .font(.system(size: 11)).foregroundStyle(ink.fg2)
                    }
                    HStack(spacing: 3) {
                        Text(t("updates.none.cta")).font(.system(size: 12, weight: .semibold))
                        Image(systemName: "chevron.right").font(.system(size: 9, weight: .bold)).accessibilityHidden(true)
                    }
                    .foregroundStyle(ink.link).padding(.top, 2)
                } else {
                    Image(systemName: "checkmark").font(.system(size: 16, weight: .semibold)).foregroundStyle(ink.fg2)
                        .accessibilityHidden(true)
                    Text(t("updates.allRead", m.weekChapters)).font(.system(size: 13, weight: .semibold)).foregroundStyle(ink.fg)
                }
            }
            .multilineTextAlignment(.center).lineLimit(2).padding(.horizontal, 16)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background {
                if none {
                    shape.strokeBorder(ink.line, style: StrokeStyle(lineWidth: 1.5, dash: [4, 3]))
                } else {
                    shape.fill(ink.ghost)
                }
            }
        }
    }

    // MARK: 未登录

    private func signedOut(_ t: Strings, box: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .top, spacing: 16) {
                VStack(alignment: .leading, spacing: 0) {
                    HStack(spacing: 5) {
                        Image(systemName: "bell").font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.brand).widgetAccentable()
                            .accessibilityHidden(true)
                        Text(t("updates.title")).font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.fg2)
                    }
                    .frame(height: 14)
                    Spacer(minLength: 0)
                    VStack(alignment: .leading, spacing: 4) {
                        Text(t("signedOut")).font(.system(size: small ? 14 : 17, weight: .bold)).foregroundStyle(ink.fg).lineLimit(2)
                        Text(t(small ? "updates.signedOut.hintShort" : "updates.signedOut.hint"))
                            .font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(2)
                        HStack(spacing: 3) {
                            Text(t("signedOut.cta")).font(.system(size: 12, weight: .semibold))
                            Image(systemName: "chevron.right").font(.system(size: 9, weight: .bold)).accessibilityHidden(true)
                        }
                        .foregroundStyle(ink.link).padding(.top, 4)
                    }
                }
                .frame(width: small ? nil : large ? 300 : 186, alignment: .leading)
                if family == .systemMedium {
                    HStack(alignment: .bottom, spacing: 0) {
                        ForEach(Array([18, 10, 30, 22, 12, 20, 26].enumerated()), id: \.offset) { i, h in
                            if i > 0 { Spacer(minLength: 0) }
                            RoundedRectangle(cornerRadius: 4, style: .continuous).fill(ink.ghost2).frame(width: 12, height: CGFloat(h))
                        }
                    }
                    .frame(maxHeight: .infinity, alignment: .bottom).padding(.bottom, 6)
                    .accessibilityHidden(true)
                }
            }
            .frame(height: large ? 124 : box)
            if large {
                VStack(spacing: 3) {
                    ForEach(0 ..< 5, id: \.self) { row in
                        HStack(spacing: 3) {
                            ForEach(0 ..< 7, id: \.self) { col in
                                let i = row * 7 + col
                                RoundedRectangle(cornerRadius: 6, style: .continuous)
                                    .fill(i % 5 == 1 || i % 7 == 3 ? ink.ghost2 : ink.ghost).frame(height: 22)
                            }
                        }
                    }
                }
                .padding(.top, 16)
                .accessibilityHidden(true)
                Spacer(minLength: 0)
            }
        }
        .widgetURL(link("connect"))
    }

    // MARK: 零件

    private func scopeLabel(_ m: UpdatesModel, _ t: Strings) -> String { t(m.favOnly ? "updates.fav" : "updates.title") }

    private func scopeIcon(_ m: UpdatesModel) -> some View {
        Image(systemName: m.favOnly ? "star.fill" : "bell")
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(m.favOnly ? favInk : ink.brand)
            .widgetAccentable()
            .accessibilityHidden(true)
    }

    private func scopeRow(_ m: UpdatesModel, _ t: Strings) -> some View {
        HStack(spacing: 5) {
            scopeIcon(m)
            Text(scopeLabel(m, t)).font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.fg2).lineLimit(1)
        }
        .frame(height: 14)
    }

    @ViewBuilder private func statusIcon(_ m: UpdatesModel) -> some View {
        if m.offline {
            Image(systemName: "wifi.slash").font(.system(size: 10, weight: .semibold)).foregroundStyle(ink.fg2)
                .accessibilityHidden(true)
        } else if m.stale {
            Image(systemName: "clock").font(.system(size: 10, weight: .semibold)).foregroundStyle(ink.fg2)
                .accessibilityHidden(true)
        }
    }

    // 大数字下面那行：未连接、过期，或今天几部作品。
    private func statusLine(_ m: UpdatesModel, _ t: Strings, today: (n: Int, works: Int, fav: Int)?, short: Bool) -> some View {
        HStack(spacing: 3) {
            statusIcon(m)
            Group {
                if m.offline {
                    Text(t("status.offline"))
                } else if m.stale {
                    Text(t("status.stale", ageText(t, from: m.updated, to: entry.date)))
                } else {
                    Text(t(short ? "updates.todayWorksShort" : "updates.todayWorks", today?.works ?? 0))
                }
            }
            .font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(1)
        }
        .frame(height: 14)
        .swap(m.offline ? "offline" : m.stale ? "stale" : "ok", seconds: 0.3, reduceMotion: reduceMotion)
    }

    private func headRight(_ m: UpdatesModel, _ t: Strings) -> Text {
        if m.offline { return Text(t("status.offline")) }
        if m.stale { return Text(t("status.stale", ageText(t, from: m.updated, to: entry.date))) }
        if m.weekChapters == 0 { return Text(t("updates.headNone")) }
        return Text(t("updates.headRight", m.count(m.today)?.n ?? 0, m.unread))
    }

    private func monthTitle(_ m: UpdatesModel, _ t: Strings) -> String {
        let f = DateFormatter()
        f.locale = t.locale
        f.dateFormat = t("month.format")
        let name = f.string(from: m.today)
        if m.stale, m.inMonth(m.asOf) {
            return t("updates.monthUntil", name, Calendar.current.component(.day, from: m.asOf), m.monthChapters)
        }
        return t(m.favOnly ? "updates.monthFav" : "updates.month", name, m.monthChapters)
    }

    private func weekdayShort(_ date: Date, _ t: Strings) -> String {
        var cal = Calendar.current
        cal.locale = t.locale
        return cal.veryShortStandaloneWeekdaySymbols[cal.component(.weekday, from: date) - 1]
    }

    // 周一在前。
    private func weekdayHeaders(_ t: Strings) -> [String] {
        var cal = Calendar.current
        cal.locale = t.locale
        let s = cal.veryShortStandaloneWeekdaySymbols
        return Array(s[1...]) + [s[0]]
    }

    private func bigCount(_ n: Int?, size: CGFloat, unit: CGFloat, _ t: Strings) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 3) {
            Text(n.map(String.init) ?? "–") // 快照过期、今天还不知道
                .font(.system(size: size, weight: .bold, design: .rounded).monospacedDigit())
                .foregroundStyle(n == nil ? ink.fg2 : ink.fg)
                .contentTransition(.numericText())
            Text(t("updates.unit")).font(.system(size: unit, weight: .semibold)).foregroundStyle(ink.fg)
        }
    }

    private func numbers(_ s: String, size: CGFloat, weight: Font.Weight) -> Text {
        Text(s).font(.system(size: size, weight: weight, design: .rounded).monospacedDigit())
    }

    private func cover(_ w: UpdatesWork, _ width: CGFloat, _ height: CGFloat, _ r: CGFloat) -> some View {
        CoverArt(image: Snapshots.cover(UpdatesProvider.kind, w.cover), initial: String(w.title.prefix(1)),
                 width: width, height: height, radius: r, ink: ink, glow: nil, sensitive: w.sensitive == true)
    }
}
