import AppKit
import Foundation
import SwiftUI

// 主程序写在数据目录 widgets/ 下的快照（internal/widgetsnap）。扩展在沙盒里，经只读例外读真实主目录下的路径，
// 不联网；文件不在、读不了或版本不认识都按未登录显示。
enum Snapshots {
    static let version = 1

    // 截图工具（widgets/Preview）改指到样例数据；主程序与扩展都不动它。
    static var dir: URL = {
        // 沙盒里 NSHomeDirectory 是容器目录，要真实主目录
        let home = getpwuid(getuid()).map { String(cString: $0.pointee.pw_dir) } ?? NSHomeDirectory()
        return URL(fileURLWithPath: home).appendingPathComponent("Library/Application Support/Sukimi/widgets", isDirectory: true)
    }()

    static func load<T: Decodable>(_ kind: String, as _: T.Type) -> Snapshot<T>? {
        guard let raw = try? Data(contentsOf: dir.appendingPathComponent(kind + ".json")),
              let snap = try? JSONDecoder().decode(Snapshot<T>.self, from: raw),
              snap.v == version
        else { return nil }
        return snap
    }

    static func cover(_ kind: String, _ name: String?) -> NSImage? {
        guard let name, !name.isEmpty else { return nil }
        return NSImage(contentsOf: dir.appendingPathComponent("covers/\(kind)/\(name)"))
    }
}

struct Snapshot<T: Decodable>: Decodable {
    let v: Int
    let acct: String
    let updatedAt: Double
    let status: String
    let lang: String
    let data: T

    var updated: Date { Date(timeIntervalSince1970: updatedAt) }
    var offline: Bool { status == "offline" }
}

// 小组件跟主程序的界面语言，不跟系统：按快照里的 lang 取对应的 .lproj。
struct Strings {
    let bundle: Bundle
    let locale: Locale

    init(lang: String?) {
        let lang = lang ?? Locale.preferredLanguages.first ?? "zh-Hans"
        let code = lang.hasPrefix("en") ? "en" : "zh-Hans"
        bundle = Bundle.main.path(forResource: code, ofType: "lproj").flatMap(Bundle.init(path:)) ?? .main
        locale = Locale(identifier: code)
    }

    func callAsFunction(_ key: String, _ args: CVarArg...) -> String {
        let format = bundle.localizedString(forKey: key, value: key, table: nil)
        return args.isEmpty ? format : String(format: format, locale: locale, arguments: args)
    }
}

// path 是 sukimi:// 后面的部分，如 "read"、"home/month"。
func link(_ path: String, _ query: [String: String] = [:]) -> URL {
    var c = URLComponents()
    c.scheme = "sukimi"
    let parts = path.split(separator: "/", maxSplits: 1)
    c.host = parts.first.map(String.init)
    if parts.count > 1 { c.path = "/" + parts[1] }
    if !query.isEmpty {
        c.queryItems = query.sorted { $0.key < $1.key }.map { URLQueryItem(name: $0.key, value: $0.value) }
    }
    return c.url!
}
