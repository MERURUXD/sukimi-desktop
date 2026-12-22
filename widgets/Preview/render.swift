import AppKit
import SwiftUI
import WidgetKit

// 截图工具：把三种尺寸 × 浅深外观 × 各个降级状态渲染成 PNG 拼版，和设计稿对照。
// 虚构数据，不碰真实书库，也不碰主程序的数据目录。在仓库根：
//
//	mkdir -p <输出目录> && cp -R widgets/Resources/*.lproj <输出目录>/
//	xcrun swiftc -parse-as-library -target arm64-apple-macos14.0 -o <输出目录>/shoot \
//	    widgets/Sources/{Snapshot,Common,Continue,Updates,Stats,Random}.swift widgets/Preview/render.swift
//	SUKIMI_WIDGET_SHOT=1 <输出目录>/shoot
//
// 本地化按可执行文件旁边的 .lproj 取，所以先拷过去。PNG 与样例快照写在可执行文件所在目录。

let root = Bundle.main.bundleURL
let fake = root.appendingPathComponent("snap", isDirectory: true)
let now = Date.now // Text(_:style:.relative) 按真实当下走字，基准也用它

struct Work {
    let manga: Int, chapter: Int, title: String, chapterName: String
    let next: Bool, page: Int, pages: Int, unread: Int, hoursAgo: Double
    let tint: String?
    let cover: String?
}

let works = [
    Work(manga: 101, chapter: 5512, title: "星海列车", chapterName: "第 128 话", next: false, page: 12, pages: 38, unread: 4, hoursAgo: 3, tint: "#4f8a78", cover: "101.jpg"),
    Work(manga: 102, chapter: 6610, title: "雨后的白鸟", chapterName: "第 72 话", next: true, page: 0, pages: 0, unread: 2, hoursAgo: 26, tint: "#b5473a", cover: "102.jpg"),
    Work(manga: 103, chapter: 7021, title: "林间面包房", chapterName: "第 97 话", next: false, page: 20, pages: 0, unread: 1, hoursAgo: 74, tint: "#c8963e", cover: "103.jpg"),
    Work(manga: 104, chapter: 8130, title: "蓝墨水少年", chapterName: "第 160 话", next: false, page: 7, pages: 24, unread: 6, hoursAgo: 122, tint: "#3e6fb0", cover: "104.jpg"),
    Work(manga: 105, chapter: 9044, title: "怪兽清扫员", chapterName: "第 118 话", next: true, page: 0, pages: 0, unread: 3, hoursAgo: 218, tint: "#6b54a0", cover: "105.jpg"),
]

func itemJSON(_ w: Work) -> String {
    var fields = [
        "\"manga\": \(w.manga)", "\"chapter\": \(w.chapter)", "\"title\": \"\(w.title)\"",
        "\"chapterName\": \"\(w.chapterName)\"", "\"page\": \(w.page)", "\"pages\": \(w.pages)",
        "\"unread\": \(w.unread)", "\"readAt\": \(Int(now.timeIntervalSince1970 - w.hoursAgo * 3600))",
    ]
    if w.next { fields.append("\"next\": true") }
    if let c = w.cover { fields.append("\"cover\": \"\(c)\"") }
    if let t = w.tint { fields.append("\"tint\": \"\(t)\"") }
    fields.append("\"meta\": \"乙作者 · 竹林书屋 · 连载中\"")
    if w.manga == 103 || w.manga == 101 && sensitiveMain { fields.append("\"sensitive\": true") }
    return "{" + fields.joined(separator: ", ") + "}"
}

var lang = "zh-Hans"
var sensitiveMain = false

func snapJSON(_ items: [Work], empty: String?, status: String, updatedAt: Date) -> String {
    var data = "{\"items\": [" + items.map(itemJSON).joined(separator: ", ") + "]"
    if let empty { data += ", \"empty\": \"\(empty)\"" }
    data += "}"
    return "{\"v\": 1, \"acct\": \"demo\", \"updatedAt\": \(Int(updatedAt.timeIntervalSince1970)), \"status\": \"\(status)\", \"lang\": \"\(lang)\", \"data\": \(data)}"
}

// 假封面：和设计稿里的示例封面一个画法（主色 + 浅色圆 + 底部暗条 + 两道白线）。
func fakeCover(_ hex: String, _ size: NSSize) -> Data {
    let c = rgbParts(hex)!
    let image = NSImage(size: size)
    image.lockFocus()
    NSColor(srgbRed: c.r, green: c.g, blue: c.b, alpha: 1).setFill()
    NSRect(origin: .zero, size: size).fill()
    let pale = NSColor(srgbRed: min(1, c.r + 0.45), green: min(1, c.g + 0.4), blue: min(1, c.b + 0.4), alpha: 0.6)
    pale.setFill()
    let d = size.width * 0.74
    NSBezierPath(ovalIn: NSRect(x: size.width * 0.86 - d / 2, y: size.height * 0.88 - d, width: d, height: d)).fill()
    NSColor(white: 0, alpha: 0.2).setFill()
    NSRect(x: 0, y: 0, width: size.width, height: size.height * 0.34).fill()
    NSColor(white: 1, alpha: 0.88).setFill()
    NSRect(x: size.width * 0.11, y: size.height * 0.85, width: size.width * 0.48, height: size.height * 0.06).fill()
    NSColor(white: 1, alpha: 0.6).setFill()
    NSRect(x: size.width * 0.11, y: size.height * 0.78, width: size.width * 0.3, height: size.height * 0.04).fill()
    image.unlockFocus()
    let rep = NSBitmapImageRep(data: image.tiffRepresentation!)!
    return rep.representation(using: .jpeg, properties: [.compressionFactor: 0.9])!
}

struct Case {
    let name: String
    let view: (WidgetFamily) -> AnyView
}

func load(_ json: String) -> Snapshot<ContinueData>? {
    let file = fake.appendingPathComponent("continue.json")
    try? json.data(using: .utf8)!.write(to: file)
    return Snapshots.load("continue", as: ContinueData.self)
}

func cases() -> [Case] {
    let noCover = Work(manga: 101, chapter: 5512, title: "星海列车", chapterName: "第 128 话", next: false,
                       page: 12, pages: 38, unread: 4, hoursAgo: 3, tint: nil, cover: nil)
    let all: [(String, String?)] = [
        ("五部在读", snapJSON(works, empty: nil, status: "ok", updatedAt: now)),
        ("只剩一部", snapJSON([works[0]], empty: nil, status: "ok", updatedAt: now)),
        ("从没读过", snapJSON([], empty: "never", status: "ok", updatedAt: now)),
        ("都读完了", snapJSON([], empty: "done", status: "ok", updatedAt: now)),
        ("未登录", nil),
        ("未连接服务器", snapJSON(works, empty: nil, status: "offline", updatedAt: now)),
        ("快照过期", snapJSON(works, empty: nil, status: "ok", updatedAt: now.addingTimeInterval(-50 * 3600))),
        ("封面缺失", snapJSON([noCover] + Array(works.dropFirst()), empty: nil, status: "ok", updatedAt: now)),
    ]
    return all.map { name, json in
        let entry = ContinueEntry(date: now, snap: json.flatMap(load))
        return Case(name: name) { AnyView(ContinueBody(entry: entry, family: $0)) }
    }
}

// 「追更新」的样例：今天往前每天几话，本周 4 部有未读，其中 2 部特别关心。
struct UpWork {
    let manga: Int, title: String, latest: String, unread: Int, hoursAgo: Double, fav: Bool, tint: String
}

let upWorks = [
    UpWork(manga: 201, title: "星海列车", latest: "第 129 话", unread: 1, hoursAgo: 2, fav: true, tint: "#4f8a78"),
    UpWork(manga: 202, title: "雨后的白鸟", latest: "第 74 话", unread: 2, hoursAgo: 4, fav: false, tint: "#b5473a"),
    UpWork(manga: 203, title: "林间面包房", latest: "第 161 话", unread: 1, hoursAgo: 6, fav: false, tint: "#3e6fb0"),
    UpWork(manga: 204, title: "蓝墨水少年", latest: "第 113 话", unread: 1, hoursAgo: 30, fav: true, tint: "#c8963e"),
]

func upJSON(works: [UpWork], perDay: [Int], status: String = "ok", updatedAt: Date = now, noCover: Bool = false, last: Date? = nil, favName: String? = nil) -> String {
    let cal = Calendar.current
    let today = cal.startOfDay(for: updatedAt)
    let monthStart = cal.date(from: cal.dateComponents([.year, .month], from: today))!
    let back = (cal.component(.weekday, from: monthStart) + 5) % 7
    let from = min(cal.date(byAdding: .day, value: -back, to: monthStart)!, cal.date(byAdding: .day, value: -6, to: today)!)
    let n = cal.dateComponents([.day], from: from, to: today).day! + 1
    var days: [String] = []
    for i in 0 ..< n {
        let c = perDay[(n - 1 - i) % perDay.count]
        let fav = c > 2 ? 1 : 0
        days.append("{\"n\": \(c), \"fav\": \(fav), \"works\": \(min(c, 3)), \"favWorks\": \(fav), \"u\": \(works.isEmpty ? 0 : min(c, 2)), \"favU\": \(works.isEmpty ? 0 : fav)}")
    }
    let f = DateFormatter()
    f.dateFormat = "yyyy-MM-dd"
    let items = works.enumerated().map { i, w -> String in
        let at = Int(updatedAt.timeIntervalSince1970 - w.hoursAgo * 3600)
        let chapters = (0 ..< w.unread).map { k in "{\"c\": \(w.manga * 10 + k), \"at\": \(at - (w.unread - 1 - k) * 3600)}" }
        var s = "{\"manga\": \(w.manga), \"chapters\": [\(chapters.joined(separator: ", "))], \"title\": \"\(w.title)\", \"latest\": \"\(w.latest)\", \"at\": \(at)"
        if !(noCover && i == 0) { s += ", \"cover\": \"\(w.manga).jpg\"" }
        if w.fav { s += ", \"fav\": true" }
        return s + "}"
    }
    var data = "{\"from\": \"\(f.string(from: from))\", \"days\": [\(days.joined(separator: ", "))], \"works\": [\(items.joined(separator: ", "))], \"checked\": \(Int(updatedAt.timeIntervalSince1970 - 7200))"
    if let last { data += ", \"last\": \(Int(last.timeIntervalSince1970))" }
    if let favName { data += ", \"favName\": \"\(favName)\"" }
    data += "}"
    return "{\"v\": 1, \"acct\": \"demo\", \"updatedAt\": \(Int(updatedAt.timeIntervalSince1970)), \"status\": \"\(status)\", \"lang\": \"\(lang)\", \"data\": \(data)}"
}

func loadUpdates(_ json: String) -> Snapshot<UpdatesData>? {
    let file = fake.appendingPathComponent("updates.json")
    try? json.data(using: .utf8)!.write(to: file)
    return Snapshots.load("updates", as: UpdatesData.self)
}

// 阅读统计：140 天按固定花样填，最后一段是本周（周一到今天）。
func statsJSON(week: [Int], status: String = "ok", updatedAt: Date = now, top: Bool = true) -> String {
    var cal = Calendar.current
    cal.firstWeekday = 2
    let today = cal.startOfDay(for: updatedAt)
    let monday = cal.date(byAdding: .day, value: -((cal.component(.weekday, from: today) + 5) % 7), to: today)!
    let from = cal.date(byAdding: .day, value: -133, to: monday)!
    let n = cal.dateComponents([.day], from: from, to: today).day! + 1
    var heat = (0 ..< n).map { i in max(0, (i * 37 + (i / 7) * 13) % 9 - 2) }
    let mine = week.prefix(n - 133)
    for (k, v) in mine.enumerated() { heat[133 + k] = v }
    let f = DateFormatter()
    f.dateFormat = "yyyy-MM-dd"
    var data = "{\"from\": \"\(f.string(from: from))\", \"heat\": [\(heat.map(String.init).joined(separator: ","))], \"weekWorks\": \(week.allSatisfy { $0 == 0 } ? 2 : 6), \"streak\": \(week.allSatisfy { $0 == 0 } ? 0 : 3), \"longest\": 9"
    if top { data += ", \"top\": {\"manga\": 201, \"title\": \"星海列车\", \"n\": 12, \"cover\": \"201.jpg\"}" }
    data += "}"
    return "{\"v\": 1, \"acct\": \"demo\", \"updatedAt\": \(Int(updatedAt.timeIntervalSince1970)), \"status\": \"\(status)\", \"lang\": \"\(lang)\", \"data\": \(data)}"
}

func statsCases() -> [Case] {
    let week = [4, 0, 7, 5, 7, 3, 6]
    let all: [(String, String?, StatsRange)] = [
        ("正常", statsJSON(week: week), .week),
        ("月", statsJSON(week: week), .month),
        ("本周还没读完", statsJSON(week: [0, 0, 0, 0, 0, 0, 0], top: false), .week),
        ("未连接服务器", statsJSON(week: week, status: "offline"), .week),
        ("快照过期", statsJSON(week: week, updatedAt: now.addingTimeInterval(-50 * 3600)), .week),
        ("未登录", nil, .week),
    ]
    return all.map { name, json, range in
        let snap: Snapshot<StatsData>? = json.flatMap {
            try? $0.data(using: .utf8)!.write(to: fake.appendingPathComponent("stats.json"))
            return Snapshots.load("stats", as: StatsData.self)
        }
        let entry = StatsEntry(date: now, snap: snap, range: range)
        return Case(name: name) { AnyView(StatsBody(entry: entry, family: $0)) }
    }
}

func updateCases() -> [Case] {
    let week = [4, 3, 1, 3, 5, 0, 2]
    let yesterday = Calendar.current.date(byAdding: .hour, value: -14, to: now)!
    let all: [(String, String?, Bool)] = [
        ("正常", upJSON(works: upWorks, perDay: week), false),
        ("只看特别关心", upJSON(works: upWorks, perDay: week), true),
        ("别的书架", upJSON(works: upWorks, perDay: week, favName: "周末慢慢看"), false),
        ("只看别的书架", upJSON(works: upWorks, perDay: week, favName: "周末慢慢看"), true),
        ("今天还没有", upJSON(works: Array(upWorks.dropFirst(3)), perDay: [0, 3, 1, 3, 5, 0, 2], last: yesterday), false),
        ("都读完了", upJSON(works: [], perDay: week), false),
        ("这周没有", upJSON(works: [], perDay: [0, 0, 0, 0, 0, 0, 0, 0, 0, 2]), false),
        ("封面缺失", upJSON(works: upWorks, perDay: week, noCover: true), false),
        ("未连接服务器", upJSON(works: upWorks, perDay: week, status: "offline"), false),
        ("快照过期", upJSON(works: upWorks, perDay: week, updatedAt: now.addingTimeInterval(-50 * 3600)), false),
        ("未登录", nil, false),
    ]
    return all.map { name, json, fav in
        let entry = UpdatesEntry(date: now, snap: json.flatMap(loadUpdates), favOnly: fav)
        return Case(name: name) { AnyView(UpdatesBody(entry: entry, family: $0)) }
    }
}

// 随机推荐：作品、作者、分数、排名、人数都是虚构的。
struct Pick {
    let manga: Int, title: String, author: String, chapters: Int, status: String, genres: [String], tint: String
    let bgm: String? // 整段 bgm 的 JSON
}

func dist(_ c: [Int]) -> String { "[" + c.map(String.init).joined(separator: ",") + "]" }

let picks = [
    Pick(manga: 301, title: "林间面包房", author: "丙作者", chapters: 97, status: "已完结", genres: ["奇幻", "美食"], tint: "#7a8f3a",
         bgm: "{\"state\": \"sure\", \"score\": 8.4, \"word\": \"力荐\", \"rank\": 120, \"votes\": 3412, \"counts\": \(dist([6, 3, 5, 10, 30, 90, 420, 1260, 1150, 438]))}"),
    Pick(manga: 302, title: "蓝墨水少年", author: "甲作者", chapters: 64, status: "连载中", genres: ["科幻", "悬疑"], tint: "#3e6fb0",
         bgm: "{\"state\": \"guess\", \"score\": 7.9, \"word\": \"推荐\", \"rank\": 410, \"votes\": 1236, \"counts\": \(dist([4, 2, 6, 9, 40, 130, 420, 430, 140, 55]))}"),
    Pick(manga: 303, title: "雨后的白鸟", author: "乙作者", chapters: 82, status: "连载中", genres: ["音乐", "日常"], tint: "#d0557a",
         bgm: "{\"state\": \"sure\", \"counts\": \(dist([0, 0, 0, 0, 0, 0, 0, 0, 0, 0]))}"),
    Pick(manga: 304, title: "虚构短篇合集", author: "佚名", chapters: 12, status: "已完结", genres: ["短篇"], tint: "#8a6e4e",
         bgm: "{\"state\": \"missing\", \"counts\": \(dist([0, 0, 0, 0, 0, 0, 0, 0, 0, 0]))}"),
]

func pickJSON(_ p: Pick, cover: Bool) -> String {
    var f = ["\"manga\": \(p.manga)", "\"title\": \"\(p.title)\"", "\"author\": \"\(p.author)\"", "\"chapters\": \(p.chapters)",
             "\"source\": \"竹林书屋\"", "\"status\": \"\(p.status)\"", "\"genres\": [" + p.genres.map { "\"\($0)\"" }.joined(separator: ", ") + "]"]
    if cover { f.append("\"cover\": \"\(p.manga).jpg\"") }
    if let b = p.bgm { f.append("\"bgm\": \(b)") }
    return "{" + f.joined(separator: ", ") + "}"
}

func randomJSON(_ list: [Pick], status: String = "ok", day: Date = now, cover: Bool = true) -> String {
    let data = "{\"day\": \"\(dayString(day))\", \"items\": [" + list.map { pickJSON($0, cover: cover) }.joined(separator: ", ") + "]}"
    return "{\"v\": 1, \"acct\": \"demo\", \"updatedAt\": \(Int(day.timeIntervalSince1970)), \"status\": \"\(status)\", \"lang\": \"\(lang)\", \"data\": \(data)}"
}

func randomCases() -> [Case] {
    let ago = Calendar.current.date(byAdding: .day, value: -3, to: now)!
    let all: [(String, String?, Int)] = [
        ("正常", randomJSON(picks), 0),
        ("自动匹配", randomJSON(picks), 1),
        ("有条目无评分", randomJSON(picks), 2),
        ("没找到条目", randomJSON(picks), 3),
        ("封面缺失", randomJSON(picks, cover: false), 0),
        ("未连接服务器", randomJSON(picks, status: "offline"), 0),
        ("快照过期", randomJSON(picks, day: ago), 0),
        ("只剩一部", randomJSON([picks[0]]), 0),
        ("都开始读了", randomJSON([]), 0),
        ("未登录", nil, 0),
    ]
    return all.map { name, json, at in
        let snap: Snapshot<RandomData>? = json.flatMap {
            try? $0.data(using: .utf8)!.write(to: fake.appendingPathComponent("random.json"))
            return Snapshots.load("random", as: RandomData.self)
        }
        let cursor = snap.map { RandomCursor(manga: $0.data.items.isEmpty ? 0 : $0.data.items[at].manga, at: now) }
        let entry = RandomEntry(date: now, snap: snap, auto: .daily, ratedOnly: false, cursor: cursor)
        return Case(name: name) { AnyView(RandomBody(entry: entry, family: $0)) }
    }
}

// 实测（macOS 27 桌面）；尺寸随显示器变，大号另有 364×382 一档。
func size(_ family: WidgetFamily) -> CGSize {
    switch family {
    case .systemSmall: CGSize(width: 164, height: 164)
    case .systemLarge: CGSize(width: 344, height: 344)
    default: CGSize(width: 344, height: 164)
    }
}

struct Sheet: View {
    let family: WidgetFamily
    let dark: Bool
    let cases: [Case]

    var body: some View {
        let box = size(family)
        let columns = family == .systemSmall ? 4 : 3
        VStack(alignment: .leading, spacing: 20) {
            ForEach(Array(stride(from: 0, to: cases.count, by: columns)), id: \.self) { start in
                HStack(alignment: .top, spacing: 20) {
                    ForEach(cases[start ..< min(start + columns, cases.count)], id: \.name) { item in
                        VStack(alignment: .leading, spacing: 6) {
                            Text(item.name).font(.system(size: 12, weight: .semibold))
                                .foregroundStyle(dark ? .white : .black)
                            ZStack {
                                Ink.of(dark ? .dark : .light).background
                                item.view(family)
                            }
                            .frame(width: box.width, height: box.height)
                            .clipShape(RoundedRectangle(cornerRadius: 22, style: .continuous))
                            .shadow(color: .black.opacity(dark ? 0.4 : 0.12), radius: 10, y: 4)
                        }
                    }
                }
            }
        }
        .padding(28)
        .background(dark ? Color(white: 0.08) : Color(white: 0.96))
        .environment(\.colorScheme, dark ? .dark : .light)
    }
}

@main
struct Shoot {
    static func main() {
        _ = NSApplication.shared
        try? FileManager.default.createDirectory(at: fake.appendingPathComponent("covers/continue"), withIntermediateDirectories: true)
        try? FileManager.default.createDirectory(at: fake.appendingPathComponent("covers/updates"), withIntermediateDirectories: true)
        try? FileManager.default.createDirectory(at: fake.appendingPathComponent("covers/stats"), withIntermediateDirectories: true)
        for w in upWorks {
            try? fakeCover(w.tint, NSSize(width: 204, height: 272)).write(to: fake.appendingPathComponent("covers/updates/\(w.manga).jpg"))
        }
        try? fakeCover("#4f8a6e", NSSize(width: 204, height: 272)).write(to: fake.appendingPathComponent("covers/stats/201.jpg"))
        try? FileManager.default.createDirectory(at: fake.appendingPathComponent("covers/random"), withIntermediateDirectories: true)
        for p in picks {
            try? fakeCover(p.tint, NSSize(width: 234, height: 312)).write(to: fake.appendingPathComponent("covers/random/\(p.manga).jpg"))
        }
        Snapshots.dir = fake
        for w in works {
            if let cover = w.cover, let tint = w.tint {
                try? fakeCover(tint, NSSize(width: 204, height: 272))
                    .write(to: fake.appendingPathComponent("covers/continue/" + cover))
            }
        }
        for code in ["zh-Hans", "en"] {
        lang = code
        for (prefix, list) in [("", cases()), ("updates-", updateCases()), ("stats-", statsCases()), ("random-", randomCases())] {
        let probe = Strings(lang: "zh-Hans")("continue.title")
        print("Localization probe: \(probe)")
        for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
            for dark in (code == "en" ? [false] : [false, true]) {
                let name = prefix + "\(family == .systemSmall ? "small" : family == .systemLarge ? "large" : "medium")-\(dark ? "dark" : "light")\(code == "en" ? "-en" : "").png"
                let renderer = ImageRenderer(content: Sheet(family: family, dark: dark, cases: list))
                renderer.scale = 2
                guard let image = renderer.cgImage else { print("Could not render \(name)"); continue }
                let rep = NSBitmapImageRep(cgImage: image)
                try? rep.representation(using: .png, properties: [:])!
                    .write(to: root.appendingPathComponent(name))
                print("\(name) \(image.width)×\(image.height)")
            }
        }
        }
        }
    }
}
