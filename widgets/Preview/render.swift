import AppKit
import SwiftUI
import WidgetKit

// 截图工具：把三种尺寸 × 浅深外观 × 各个降级状态渲染成 PNG 拼版，和设计稿对照。
// 虚构数据，不碰真实书库，也不碰主程序的数据目录。在仓库根：
//
//	mkdir -p <输出目录> && cp -R widgets/Resources/*.lproj <输出目录>/
//	xcrun swiftc -parse-as-library -target arm64-apple-macos14.0 -o <输出目录>/shoot \
//	    widgets/Sources/{Snapshot,Common,Continue}.swift widgets/Preview/render.swift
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
    let entry: ContinueEntry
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
        Case(name: name, entry: ContinueEntry(date: now, snap: json.flatMap(load)))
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
                                ContinueBody(entry: item.entry, family: family)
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
        Snapshots.dir = fake
        for w in works {
            if let cover = w.cover, let tint = w.tint {
                try? fakeCover(tint, NSSize(width: 204, height: 272))
                    .write(to: fake.appendingPathComponent("covers/continue/" + cover))
            }
        }
        for code in ["zh-Hans", "en"] {
        lang = code
        let list = cases()
        let probe = Strings(lang: "zh-Hans")("continue.title")
        print("本地化取到：\(probe)")
        for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
            for dark in (code == "en" ? [false] : [false, true]) {
                let name = "\(family == .systemSmall ? "small" : family == .systemLarge ? "large" : "medium")-\(dark ? "dark" : "light")\(code == "en" ? "-en" : "").png"
                let renderer = ImageRenderer(content: Sheet(family: family, dark: dark, cases: list))
                renderer.scale = 2
                guard let image = renderer.cgImage else { print("渲染不出 \(name)"); continue }
                let rep = NSBitmapImageRep(cgImage: image)
                try? rep.representation(using: .png, properties: [:])!
                    .write(to: root.appendingPathComponent(name))
                print("\(name) \(image.width)×\(image.height)")
            }
        }
        }
    }
}
