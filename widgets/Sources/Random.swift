import AppIntents
import SwiftUI
import WidgetKit

// 「随机推荐」：快照 random.json（internal/widgetsnap/random.go），主程序每天挑一批书库里还没开始读的作品（至多 20 部），
// 带上 Bangumi 站内评分。换哪一部全在扩展里：每种尺寸一个游标记在扩展自己的偏好里（同尺寸的几个组件一起换），
// 「换一部」只动游标，不联网、不占刷新额度。
struct RandomData: Decodable {
    let day: String // 挑这批的本地日期
    let items: [RandomItem]
}

struct RandomItem: Decodable {
    let manga: Int
    let title: String
    let author: String?
    let chapters: Int
    let source: String?
    let status: String?
    let genres: [String]?
    let cover: String?
    let sensitive: Bool?
    let bgm: RandomBgm?
}

struct RandomBgm: Decodable {
    let state: String // sure / guess / missing
    let score: Double?
    let word: String?
    let rank: Int?
    let votes: Int?
    let counts: [Int]

    var missing: Bool { state == "missing" }
    var guess: Bool { state == "guess" }
    var rated: Bool { !missing && (score ?? 0) > 0 }
}

enum AutoShuffle: String, AppEnum {
    case never, every3h, daily

    static var typeDisplayRepresentation = TypeDisplayRepresentation(name: "random.auto")
    static var caseDisplayRepresentations: [AutoShuffle: DisplayRepresentation] = [
        .never: DisplayRepresentation(title: "random.auto.never"),
        .every3h: DisplayRepresentation(title: "random.auto.every3h"),
        .daily: DisplayRepresentation(title: "random.auto.daily"),
    ]
}

// 编辑小组件里的两项都是本机选项，不用连服务器。
struct RandomConfig: WidgetConfigurationIntent {
    static var title: LocalizedStringResource = "random.name"
    static var description = IntentDescription("random.description")

    @Parameter(title: "random.auto", default: .daily) var auto: AutoShuffle
    @Parameter(title: "random.ratedOnly", default: false) var ratedOnly: Bool

    init() {}
}

// 游标记的是作品而不是第几部：主程序换了一批，原来那部还在就接着指它，不在了回到第一部。
// at 是游标定下的时刻，自动换按它往后数。
struct RandomCursor {
    let manga: Int
    let at: Date

    static func key(_ family: String) -> String { "random.cursor." + family }

    static func load(_ family: String) -> RandomCursor? {
        guard let d = UserDefaults.standard.dictionary(forKey: key(family)),
              let manga = d["manga"] as? Int, let at = d["at"] as? Double
        else { return nil }
        return RandomCursor(manga: manga, at: Date(timeIntervalSince1970: at))
    }

    func save(_ family: String) {
        UserDefaults.standard.set(["manga": manga, "at": at.timeIntervalSince1970], forKey: Self.key(family))
    }
}

func familyKey(_ f: WidgetFamily) -> String {
    switch f {
    case .systemSmall: "small"
    case .systemLarge: "large"
    default: "medium"
    }
}

// 候选池按设置筛过：「只推荐有评分的」筛完一部不剩就照旧用整池。
func randomPool(_ data: RandomData, ratedOnly: Bool) -> [RandomItem] {
    let rated = data.items.filter { $0.bgm?.rated == true }
    return ratedOnly && !rated.isEmpty ? rated : data.items
}

struct ShuffleIntent: AppIntent {
    static var title: LocalizedStringResource = "random.shuffle"
    static var isDiscoverable = false

    @Parameter(title: "random.shuffle") var family: String
    @Parameter(title: "random.ratedOnly") var ratedOnly: Bool
    @Parameter(title: "random.shuffle") var current: Int

    init() {}
    init(family: WidgetFamily, ratedOnly: Bool, current: Int) {
        self.family = familyKey(family)
        self.ratedOnly = ratedOnly
        self.current = current
    }

    // 到最后一部后回到第一部，没有「上一部」。
    func perform() async throws -> some IntentResult {
        guard let snap = Snapshots.load(RandomProvider.kind, as: RandomData.self) else { return .result() }
        let pool = randomPool(snap.data, ratedOnly: ratedOnly)
        guard !pool.isEmpty else { return .result() }
        let i = pool.firstIndex { $0.manga == current } ?? -1
        RandomCursor(manga: pool[(i + 1) % pool.count].manga, at: .now).save(family)
        return .result()
    }
}

struct RandomEntry: TimelineEntry {
    let date: Date
    let snap: Snapshot<RandomData>?
    let auto: AutoShuffle
    let ratedOnly: Bool
    let cursor: RandomCursor?

    // 这一刻显示池里第几部：游标那部往后按自动换的间隔数过去。
    // 从哪一部、哪个时刻往后数：游标那部还在池里就从它和它定下的时刻，否则从第一部和快照写下的时刻。
    // 选取与排时间线都用它，自动换才落在该换的时刻。
    func anchor(_ pool: [RandomItem]) -> (base: Int, from: Date)? {
        guard !pool.isEmpty, let snap else { return nil }
        if let cursor, let i = pool.firstIndex(where: { $0.manga == cursor.manga }) {
            return (i, cursor.at)
        }
        return (0, snap.updated)
    }

    func pick(_ pool: [RandomItem]) -> Int {
        guard let (base, from) = anchor(pool) else { return 0 }
        let steps: Int
        switch auto {
        case .never: steps = 0
        case .every3h: steps = Int(max(0, date.timeIntervalSince(from)) / randomEvery)
        case .daily:
            let cal = Calendar.current
            steps = max(0, cal.dateComponents([.day], from: cal.startOfDay(for: from), to: cal.startOfDay(for: date)).day ?? 0)
        }
        return (base + steps) % pool.count
    }
}

let randomEvery: TimeInterval = 3 * 3600

struct RandomProvider: AppIntentTimelineProvider {
    static let kind = "random"

    func placeholder(in _: Context) -> RandomEntry {
        RandomEntry(date: .now, snap: nil, auto: .daily, ratedOnly: false, cursor: nil)
    }

    func snapshot(for config: RandomConfig, in context: Context) async -> RandomEntry {
        entry(.now, config, context)
    }

    // 自动换靠一次排好的条目（往后两个零点，每 3 小时时排满到第二个零点），不另占刷新额度；
    // 零点那条也让「某日的候选」按时出现。主程序写了新快照、点了「换一部」系统都会重取。
    func timeline(for config: RandomConfig, in context: Context) async -> Timeline<RandomEntry> {
        let now = Date.now, cal = Calendar.current
        var dates: Set<Date> = [now]
        var midnight = cal.startOfDay(for: now)
        for _ in 0 ..< 2 {
            midnight = cal.date(byAdding: .day, value: 1, to: midnight) ?? midnight.addingTimeInterval(86400)
            dates.insert(midnight)
        }
        if config.auto == .every3h {
            let first = entry(now, config, context)
            let pool = first.snap.map { randomPool($0.data, ratedOnly: config.ratedOnly) } ?? []
            let start = min(first.anchor(pool)?.from ?? now, now)
            var next = start.addingTimeInterval(randomEvery * (now.timeIntervalSince(start) / randomEvery).rounded(.down) + randomEvery)
            while next < midnight {
                dates.insert(next)
                next = next.addingTimeInterval(randomEvery)
            }
        }
        return Timeline(entries: dates.sorted().map { entry($0, config, context) }, policy: .atEnd)
    }

    private func entry(_ date: Date, _ config: RandomConfig, _ context: Context) -> RandomEntry {
        RandomEntry(date: date, snap: Snapshots.load(Self.kind, as: RandomData.self), auto: config.auto,
                    ratedOnly: config.ratedOnly, cursor: RandomCursor.load(familyKey(context.family)))
    }
}

struct RandomWidget: Widget {
    var body: some WidgetConfiguration {
        AppIntentConfiguration(kind: RandomProvider.kind, intent: RandomConfig.self, provider: RandomProvider()) { entry in
            RandomView(entry: entry)
        }
        .configurationDisplayName(Strings(lang: nil)("random.name"))
        .description(Strings(lang: nil)("random.description"))
        .supportedFamilies([.systemSmall, .systemMedium, .systemLarge])
        .contentMarginsDisabled()
    }
}

struct RandomView: View {
    @Environment(\.widgetFamily) private var family
    let entry: RandomEntry

    var body: some View { RandomBody(entry: entry, family: family) }
}

// Bangumi 粉只用在评分标签和分布里本作所在那档；深色提亮一档。
struct BgmInk {
    let pink, chip, badge, bar, starOff: Color

    static let light = BgmInk(pink: rgb(0xc2457a), chip: rgb(0xc2457a, 0.12), badge: rgb(0xa73f73),
                              bar: rgb(0x3c3c43, 0.18), starOff: rgb(0x3c3c43, 0.18))
    static let dark = BgmInk(pink: rgb(0xf28cb5), chip: rgb(0xf28cb5, 0.18), badge: rgb(0xa73f73),
                             bar: rgb(0xebebf5, 0.2), starOff: rgb(0xebebf5, 0.2))
}

struct RandomBody: View {
    let entry: RandomEntry
    let family: WidgetFamily

    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var small: Bool { family == .systemSmall }
    private var large: Bool { family == .systemLarge }
    private var ink: Ink { Ink.of(scheme) }
    private var bgmInk: BgmInk { scheme == .dark ? .dark : .light }

    var body: some View {
        let t = Strings(lang: entry.snap?.lang)
        let pool = entry.snap.map { randomPool($0.data, ratedOnly: entry.ratedOnly) } ?? []
        let item = pool.isEmpty ? nil : pool[entry.pick(pool)]
        GeometryReader { geo in
            Group {
                if let snap = entry.snap, let item {
                    switch family {
                    case .systemSmall: smallBody(snap, item, pool, t)
                    case .systemLarge: largeBody(snap, item, pool, t, height: geo.size.height)
                    default: mediumBody(snap, item, pool, t, height: geo.size.height)
                    }
                } else {
                    emptyBody(signedOut: entry.snap == nil, t, height: geo.size.height)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
        .padding(small ? 14 : 16)
        .environment(\.locale, t.locale)
        .containerBackground(for: .widget) { ink.background }
        .widgetURL(item.map { workLink($0, matchOnMiss: !large) } ?? link(entry.snap == nil ? "connect" : "library"))
    }

    // 小号、中号点哪都进详情；Bangumi 没找到时直接开手动匹配，同标签旁的「点开匹配」。
    private func workLink(_ item: RandomItem, matchOnMiss: Bool = false, sheet: String? = nil) -> URL {
        var q = ["id": String(item.manga), "acct": entry.snap?.acct ?? ""]
        if let sheet {
            q["sheet"] = sheet
        } else if matchOnMiss, item.bgm?.missing == true {
            q["sheet"] = "bangumi-match"
        }
        return link("manga", q)
    }

    // MARK: 标题行

    private func header(_ snap: Snapshot<RandomData>, _ item: RandomItem, _ pool: [RandomItem], _ t: Strings) -> some View {
        let h: CGFloat = large ? 26 : 22
        return HStack(spacing: 8) {
            status(snap, t)
            Spacer(minLength: 4)
            if pool.count > 1 {
                Button(intent: ShuffleIntent(family: family, ratedOnly: entry.ratedOnly, current: item.manga)) {
                    if small {
                        Image(systemName: "shuffle").font(.system(size: 11, weight: .bold)).foregroundStyle(ink.link)
                            .accessibilityHidden(true)
                            .frame(width: 22, height: 22)
                            .background(Circle().fill(ink.brand.opacity(scheme == .dark ? 0.22 : 0.14)))
                    } else {
                        HStack(spacing: 4) {
                            Image(systemName: "shuffle").font(.system(size: 10, weight: .bold)).accessibilityHidden(true)
                            Text(t("random.shuffle")).font(.system(size: large ? 12 : 11, weight: .semibold))
                        }
                        .foregroundStyle(ink.link).padding(.horizontal, 10).frame(height: h)
                        .background(Capsule().fill(ink.brand.opacity(scheme == .dark ? 0.22 : 0.14)))
                    }
                }
                .buttonStyle(.plain)
                .accessibilityLabel(t("random.shuffle"))
            } else if !small {
                Text(t("random.single")).font(.system(size: 11)).foregroundStyle(ink.fg2).fixedSize()
            }
        }
        .frame(height: h)
    }

    private func status(_ snap: Snapshot<RandomData>, _ t: Strings) -> some View {
        let stale = snap.data.day != dayString(entry.date)
        let label: String
        let icon: String
        if snap.offline {
            icon = "wifi.slash"
            label = t(small ? "random.offline" : large ? "random.offlineLong" : "random.offlineMedium")
        } else if stale {
            icon = "clock"
            label = small ? dayLabel(snap.data.day, t) : t("random.stale", dayLabel(snap.data.day, t))
        } else {
            icon = "die.face.3"
            label = t("random.name")
        }
        return HStack(spacing: 5) {
            Image(systemName: icon).font(.system(size: 11, weight: .semibold))
                .foregroundStyle(icon == "die.face.3" ? ink.brand : ink.fg2).widgetAccentable()
                .accessibilityHidden(true)
            Text(label).font(.system(size: large ? 12 : 11, weight: .semibold)).foregroundStyle(ink.fg2).lineLimit(1)
        }
        .id(icon)
        .transition(.opacity.animation(.linear(duration: 0.3)))
    }

    // MARK: 小号

    private func smallBody(_ snap: Snapshot<RandomData>, _ item: RandomItem, _ pool: [RandomItem], _ t: Strings) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            header(snap, item, pool, t)
            VStack(alignment: .leading, spacing: 0) {
                HStack(alignment: .top, spacing: 8) {
                    cover(item, width: 60, height: 80, radius: 6, glow: false)
                    VStack(alignment: .leading, spacing: 0) {
                        Text(item.title).font(.system(size: 13, weight: .semibold)).foregroundStyle(ink.fg).lineLimit(2)
                        chip(item.bgm, t).padding(.top, 5)
                        Text(ratingLine(item.bgm, t, size: .small)).font(.system(size: 11))
                            .foregroundStyle(item.bgm?.missing == true ? ink.link : ink.fg2).lineLimit(1).padding(.top, 3)
                    }
                }
                .frame(height: 80, alignment: .top)
                Spacer(minLength: 0)
                Text(joined(item.author, t("random.chapters", item.chapters))).font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(1)
            }
            .padding(.top, 8)
            .swapWork(item.manga, reduceMotion: reduceMotion)
            .invalidatableContent()
        }
    }

    // MARK: 中号

    private func mediumBody(_ snap: Snapshot<RandomData>, _ item: RandomItem, _ pool: [RandomItem], _ t: Strings, height: CGFloat) -> some View {
        HStack(alignment: .top, spacing: 14) {
            cover(item, width: (height * 0.75).rounded(), height: height, radius: 8, glow: true)
                .swapWork(item.manga, reduceMotion: reduceMotion)
            VStack(alignment: .leading, spacing: 0) {
                header(snap, item, pool, t)
                VStack(alignment: .leading, spacing: 0) {
                    Text(item.title).font(.system(size: 15, weight: .bold)).foregroundStyle(ink.fg).lineLimit(2)
                    HStack(spacing: 6) {
                        chip(item.bgm, t)
                        Text(ratingLine(item.bgm, t, size: .medium)).font(.system(size: 11))
                            .foregroundStyle(item.bgm?.missing == true ? ink.link : ink.fg2).lineLimit(1)
                    }
                    .padding(.top, 6)
                    Text(joined(item.author, t("random.chapters", item.chapters))).font(.system(size: 11)).foregroundStyle(ink.fg2)
                        .lineLimit(1).padding(.top, 6)
                    Spacer(minLength: 0)
                    Text(joined(item.source, item.status)).font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(1)
                }
                .padding(.top, 6)
                .swapWork(item.manga, reduceMotion: reduceMotion)
                .invalidatableContent()
            }
        }
    }

    // MARK: 大号

    // 设计稿按 382 高排；桌面上常见 344 高，分布柱与间距跟着收，作品区不动。
    private func largeBody(_ snap: Snapshot<RandomData>, _ item: RandomItem, _ pool: [RandomItem], _ t: Strings, height: CGFloat) -> some View {
        let bars = min(72, max(40, height - 257))
        let gap: CGFloat = height >= 340 ? 18 : 12
        return VStack(alignment: .leading, spacing: 0) {
            header(snap, item, pool, t)
            HStack(alignment: .top, spacing: 14) {
                cover(item, width: 117, height: 156, radius: 8, glow: true)
                VStack(alignment: .leading, spacing: 0) {
                    Text(item.title).font(.system(size: 17, weight: .bold)).foregroundStyle(ink.fg).lineLimit(2)
                    HStack(spacing: 6) {
                        chip(item.bgm, t)
                        Text(ratingLine(item.bgm, t, size: .large)).font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(1)
                    }
                    .padding(.top, 6)
                    if let author = item.author, !author.isEmpty {
                        Text(author).font(.system(size: 12)).foregroundStyle(ink.fg2).lineLimit(1).padding(.top, 6)
                    }
                    Text(joined(item.source, t("random.chapters", item.chapters), item.status)).font(.system(size: 11))
                        .foregroundStyle(ink.fg2).lineLimit(1).padding(.top, 2)
                    Spacer(minLength: 0)
                    HStack(spacing: 4) {
                        ForEach(item.genres ?? [], id: \.self) { g in
                            Text(g).font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(1)
                                .padding(.horizontal, 7).frame(height: 20)
                                .background(Capsule().fill(ink.ghost2))
                        }
                    }
                }
            }
            .frame(height: 156)
            .padding(.top, 12)
            .swapWork(item.manga, reduceMotion: reduceMotion)
            .invalidatableContent()
            Rectangle().fill(ink.line).frame(height: 1).padding(.top, gap)
            Group {
                if item.bgm?.missing == true {
                    widgetLink(workLink(item, sheet: "bangumi-match"), label: t("a11y.random.match", item.title)) {
                        missBox(t, height: bars + 38)
                    }
                } else {
                    // 链接叠在上面而不包住柱子，柱子的视图不随链接地址变
                    distribution(item.bgm, t, height: bars)
                        .overlay {
                            widgetLink(workLink(item, sheet: "bangumi"), label: t("a11y.random.bgm", item.title)) {
                                Color.white.opacity(0.001)
                            }
                        }
                }
            }
            .padding(.top, gap)
            .invalidatableContent()
        }
    }

    private func distribution(_ b: RandomBgm?, _ t: Strings, height: CGFloat) -> some View {
        let rated = b?.rated == true
        let counts = rated ? b!.counts : randomGhost
        let top = max(1, counts.max() ?? 1)
        let hi = rated ? Int((b!.score ?? 0).rounded()) : 0
        return VStack(spacing: 0) {
            HStack(spacing: 8) {
                Text(t("random.bgm.dist")).font(.system(size: 11, weight: .semibold)).fixedSize()
                Spacer(minLength: 0)
                Text(distMeta(b, t)).font(.system(size: 11)).lineLimit(1)
            }
            .foregroundStyle(ink.fg2)
            // 换一部时每根柱子从原来的高度长到新高度，本作那档的粉色跟着换。同一组柱子不换 id，靠按值的动画；
            // 桌面上单色着色外观里系统只做淡入淡出，全彩色下才看得到。
            HStack(alignment: .bottom, spacing: 4) {
                ForEach(1 ... 10, id: \.self) { i in
                    let c = i - 1 < counts.count ? counts[i - 1] : 0
                    RoundedRectangle(cornerRadius: 4, style: .continuous)
                        .fill(rated ? (i == hi ? bgmInk.pink : bgmInk.bar) : ink.ghost)
                        .frame(height: rated ? max(6, (CGFloat(c) / CGFloat(top) * height).rounded()) : CGFloat(c) / 72 * height)
                        .frame(maxWidth: .infinity)
                }
            }
            .frame(height: height, alignment: .bottom)
            .animation(reduceMotion ? nil : .smooth(duration: 0.5), value: counts)
            .animation(reduceMotion ? nil : .smooth(duration: 0.5), value: hi)
            .padding(.top, 8)
            .accessibilityHidden(true)
            HStack(spacing: 4) {
                ForEach(1 ... 10, id: \.self) { i in
                    Text("\(i)").font(.system(size: 10, design: .rounded).monospacedDigit()).foregroundStyle(ink.fg2)
                        .frame(maxWidth: .infinity)
                }
            }
            .frame(height: 12)
            .padding(.top, 4)
            .accessibilityHidden(true)
        }
    }

    private func missBox(_ t: Strings, height: CGFloat) -> some View {
        VStack(spacing: 4) {
            Text(t("random.bgm.missTitle")).font(.system(size: 12, weight: .semibold)).foregroundStyle(ink.fg)
            HStack(spacing: 3) {
                Text(t("random.bgm.missCta"))
                Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).accessibilityHidden(true)
            }
            .font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.link)
        }
        .padding(.horizontal, 12)
        .frame(maxWidth: .infinity)
        .frame(height: height)
        .background(RoundedRectangle(cornerRadius: 10, style: .continuous)
            .strokeBorder(ink.line, style: StrokeStyle(lineWidth: 1.5, dash: [4, 3])))
    }

    // MARK: 评分标签

    private func chip(_ b: RandomBgm?, _ t: Strings) -> some View {
        let rated = b?.rated == true
        let z = large ? (h: 20.0, pr: 7.0, b: 14.0, bf: 9.0, f: 13.0, s: 10.0) : (h: 18.0, pr: 6.0, b: 12.0, bf: 8.0, f: 12.0, s: 9.0)
        let fg = rated ? bgmInk.pink : ink.fg2
        let score = b?.missing == true ? "?" : rated ? String(format: "%.1f", b!.score ?? 0) : "—"
        let a11yLabel = rated ? t("a11y.random.score", score)
            : b?.missing == true ? t("random.bgm.missLarge") : t("random.bgm.noScore")
        return HStack(spacing: 3) {
            Text("B").font(.system(size: z.bf, weight: .heavy)).foregroundStyle(.white)
                .frame(width: z.b, height: z.b).background(Circle().fill(rated ? bgmInk.badge : bgmInk.starOff))
            Text(score).font(.system(size: z.f, weight: .bold, design: .rounded).monospacedDigit()).foregroundStyle(fg)
            if rated {
                Image(systemName: "star.fill").font(.system(size: z.s)).foregroundStyle(fg)
            }
        }
        .padding(.leading, 3).padding(.trailing, z.pr)
        .frame(height: z.h)
        .background(Capsule().fill(rated ? bgmInk.chip : ink.ghost2))
        .fixedSize()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(a11yLabel)
    }

    private enum LineSize { case small, medium, large }

    private func ratingLine(_ b: RandomBgm?, _ t: Strings, size: LineSize) -> String {
        guard let b else { return t("random.bgm.unknown") }
        if b.missing { return t(size == .small ? "random.bgm.missSmall" : size == .medium ? "random.bgm.missMedium" : "random.bgm.missLarge") }
        if !b.rated { return t(size == .medium ? "random.bgm.noScoreMedium" : "random.bgm.noScore") }
        if b.guess { return t(size == .small ? "random.bgm.guess" : size == .medium ? "random.bgm.guessMedium" : "random.bgm.guessLarge") }
        let word = b.word ?? ""
        guard size == .medium else { return word }
        return joined(word, b.rank.flatMap { $0 > 0 ? "#" + count($0, t) : nil }, b.votes.map { t("random.bgm.votes", count($0, t)) })
    }

    private func distMeta(_ b: RandomBgm?, _ t: Strings) -> String {
        guard let b else { return t("random.bgm.unknown") }
        if !b.rated { return t("random.bgm.noScoreMeta") }
        if b.guess { return t("random.bgm.guessMeta") }
        return joined(b.rank.flatMap { $0 > 0 ? "#" + count($0, t) : nil }, b.votes.map { t("random.bgm.votesLong", count($0, t)) })
    }

    // MARK: 空状态

    private func emptyBody(signedOut: Bool, _ t: Strings, height: CGFloat) -> some View {
        let title = t(signedOut ? "signedOut" : "random.empty")
        let cta = t(signedOut ? "signedOut.cta" : "random.empty.cta")
        let coverH: CGFloat = large ? 156 : min(110, height - 22 - 6)
        return VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 5) {
                Image(systemName: "die.face.3").font(.system(size: 11, weight: .semibold)).foregroundStyle(ink.brand).widgetAccentable()
                    .accessibilityHidden(true)
                Text(t("random.name")).font(.system(size: large ? 12 : 11, weight: .semibold)).foregroundStyle(ink.fg2)
            }
            .frame(height: large ? 26 : 22)
            HStack(alignment: .bottom, spacing: 14) {
                if !small {
                    RoundedRectangle(cornerRadius: 8, style: .continuous).fill(ink.ghost)
                        .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous)
                            .strokeBorder(ink.line, style: StrokeStyle(lineWidth: 1.5, dash: [4, 3])))
                        .frame(width: large ? 117 : 82, height: coverH)
                        .accessibilityHidden(true)
                }
                VStack(alignment: .leading, spacing: 4) {
                    Spacer(minLength: 0)
                    Text(title).font(.system(size: small ? 14 : 17, weight: .bold)).foregroundStyle(ink.fg).lineLimit(2)
                    if signedOut {
                        Text(t(small ? "random.signedOut.hintShort" : "random.signedOut.hint"))
                            .font(.system(size: 11)).foregroundStyle(ink.fg2).lineLimit(2)
                    }
                    HStack(spacing: 3) {
                        Text(cta).font(.system(size: 12, weight: .semibold))
                        Image(systemName: "chevron.right").font(.system(size: 9, weight: .bold)).accessibilityHidden(true)
                    }
                    .foregroundStyle(ink.link).padding(.top, 4)
                }
                .frame(height: small ? nil : coverH)
            }
            .padding(.top, small ? 8 : large ? 12 : 6)
            if large {
                Spacer(minLength: 0)
                HStack(alignment: .bottom, spacing: 4) {
                    ForEach(Array(randomGhost.enumerated()), id: \.offset) { _, g in
                        RoundedRectangle(cornerRadius: 4, style: .continuous).fill(ink.ghost2)
                            .frame(height: CGFloat(g)).frame(maxWidth: .infinity)
                    }
                }
                .frame(height: 72, alignment: .bottom)
                .accessibilityHidden(true)
            }
        }
    }

    // MARK: 零件

    private func cover(_ item: RandomItem, width: CGFloat, height: CGFloat, radius: CGFloat, glow: Bool) -> some View {
        CoverArt(image: Snapshots.cover(RandomProvider.kind, item.cover), initial: String(item.title.prefix(1)),
                 width: width, height: height, radius: radius, ink: ink,
                 glow: glow && scheme != .dark ? .black.opacity(0.12) : nil, sensitive: item.sensitive == true)
    }

    private func count(_ n: Int, _ t: Strings) -> String { n.formatted(.number.locale(t.locale)) }

    private func dayLabel(_ day: String, _ t: Strings) -> String {
        guard let d = dayDate(day) else { return day }
        let f = DateFormatter()
        f.locale = t.locale
        f.setLocalizedDateFormatFromTemplate("MMMd")
        return f.string(from: d)
    }
}

// 评分还没有时的分布占位，高度同设计稿（按 72 高）。
let randomGhost = [5, 5, 5, 11, 20, 35, 59, 72, 48, 20]

func joined(_ parts: String?...) -> String {
    parts.compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
}

func dayString(_ d: Date) -> String {
    let c = Calendar.current.dateComponents([.year, .month, .day], from: d)
    return String(format: "%04d-%02d-%02d", c.year ?? 0, c.month ?? 0, c.day ?? 0)
}

func dayDate(_ s: String) -> Date? {
    let p = s.split(separator: "-").compactMap { Int($0) }
    guard p.count == 3 else { return nil }
    return Calendar.current.date(from: DateComponents(year: p[0], month: p[1], day: p[2]))
}

extension View {
    // 换一部：新作品从右边推进来，减少动态效果时只淡入淡出。
    func swapWork(_ id: Int, reduceMotion: Bool) -> some View {
        transition(reduceMotion
            ? .opacity.animation(.linear(duration: 0.2))
            : .push(from: .trailing).animation(.smooth(duration: 0.4)))
            .id(id)
    }
}
