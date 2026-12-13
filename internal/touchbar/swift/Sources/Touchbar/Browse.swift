import AppKit

extension State {
    func intent(_ kind: Kind, index: Int = 0, position: Int = 0) -> Intent {
        Intent(kind: kind, position: position, setting: .setMode, value: index, text: browseID, on: false)
    }
}

extension Control {
    var isRail: Bool { kind == "track" || kind == "progress" }

    func caption(at position: Int) -> String {
        if kind == "track", labels.indices.contains(position), !labels[position].isEmpty { return labels[position] }
        return label
    }

    func width(compact: Bool) -> CGFloat {
        if isRail { return compact ? 220 : 312 }
        if kind == "categories" { return compact ? 120 : 200 }
        if kind == "back" || kind == "nav" { return 44 }
        let units = label.prefix(20).reduce(0) { $0 + ($1.isASCII ? 7 : 13) }
        return min(compact ? 108 : 156, max(48, CGFloat(units + (kind == "panel" ? 35 : 20))))
    }
}

struct BrowseRail {
    let rect: CGRect
    static let inset: CGFloat = 10

    func position(at x: CGFloat, total: Int) -> Int {
        let f = (x - rect.minX - Self.inset) / (rect.width - 2 * Self.inset)
        return Int((min(1, max(0, f)) * CGFloat(total - 1)).rounded())
    }

    func track(_ c: Control, preview: Int?, accent: RGBA) -> Track {
        let slider = c.kind == "track"
        let last = max(0, c.total - (slider ? 1 : 0))
        let value = min(last, max(0, preview ?? c.current))
        let count = value + (slider && c.total > 0 ? 1 : 0)
        let width = rect.width - 2 * Self.inset
        let offset = width * CGFloat(value) / CGFloat(max(1, last))
        func stroke(_ key: String, _ x: CGFloat, _ w: CGFloat, _ h: CGFloat, _ color: RGBA) -> Stroke {
            Stroke(key: key, rect: CGRect(x: Self.inset + x, y: 23 - h / 2, width: w, height: h),
                   color: color, radius: min(w, h) / 2)
        }
        var bars = [stroke("base", 0, width, 4, .white(0.22)), stroke("value", 0, offset, 4, accent)]
        // 长篇合并同一像素内的章节，限制图层数。指针仍按原始话数定位。
        var dots: [Stroke] = []
        if !c.chapters.isEmpty {
            let n = min(c.chapters.count, max(1, Int(width / 2)))
            let step = width / CGFloat(n)
            bars = []
            for i in 0..<n {
                let range = (i * c.chapters.count / n)..<((i + 1) * c.chapters.count / n)
                let part = c.chapters[range]
                let x = CGFloat(i) * step
                let color: RGBA = part.contains(where: \.read) ? accent : .white(0.24)
                let height: CGFloat = part.contains(where: \.started) ? 8 : 4
                bars.append(stroke("chapter.\(i)", x, step - min(1, step / 4), height, color))
                let marked = part.contains(where: \.bookmarked)
                if marked || part.contains(where: \.downloaded) {
                    var dot = stroke("dot.\(i)", x + step / 2 - 1, 2, 2, marked ? accent : .white(0.6))
                    dot.rect.origin.y = marked ? 16 : 27
                    dots.append(dot)
                }
            }
        }
        let needle = slider && c.total > 0 ? stroke("needle", offset - 3, 6, 10, .white(1)) : nil
        return Track(counter: c.total > 0 ? "\(count)/\(c.total)" : "", chapter: c.caption(at: value),
                     counterFrame: CGRect(x: Self.inset, y: 0, width: width, height: 18),
                     alignRight: false, bars: bars, dots: dots, needle: needle, browse: true)
    }
}

extension Builder {
    // 分类区独立翻页，左右两端的导航和工具始终留在原位。
    mutating func categories(_ c: Control, index: Int, x: CGFloat, width: CGFloat) {
        let gap: CGFloat = 6
        let widths = c.labels.map { label in
            min(G.compact ? 124 : 172, max(50, ceil(Paint.string(label, 12, .medium, .white(1)).size().width) + 24))
        }
        let overflow = widths.reduce(0, +) + gap * CGFloat(widths.count - 1) > width
        let edge: CGFloat = overflow ? 36 : 0
        let room = width - 2 * edge
        var starts = [0]
        var used: CGFloat = 0
        for (i, w) in widths.enumerated() {
            let size = min(room, w)
            if used + size > room {
                starts.append(i)
                used = 0
            }
            used += size + gap
        }
        let selected = starts.lastIndex { $0 <= c.current } ?? 0
        let page = min(ui.browsePage ?? selected, starts.count - 1)
        scene.categoryPage = page
        if overflow {
            for dir in [-1, 1] {
                let target = page + dir
                let active = starts.indices.contains(target)
                let icon: Icon = dir < 0 ? .chevronLeft : .chevronRight
                pill("categories.arrow.\(dir)", dir < 0 ? x : x + width - 30, 30, group: .tools,
                     .label(Label(pieces: [.icon(icon, 13)])), action: active ? .browsePage(target) : nil,
                     label: "\(dir < 0 ? "‹" : "›") \(page + 1)/\(starts.count)", alpha: active ? 1 : 0.3, radius: 15)
            }
        }
        var left = x + edge
        let end = page + 1 < starts.count ? starts[page + 1] : widths.count
        for i in starts[page]..<end {
            let w = min(widths[i], room)
            let on = i == c.current
            let label = Label(pieces: [.text(c.labels[i], 12, .medium, nil, mono: false)], ink: on ? onAccent : .white(1))
            pill("category.\(i)", left, w, group: .read, fill: on ? .solid(accent) : .key, .label(label),
                 action: .emit(s.intent(.browse, index: index, position: i)), label: c.labels[i], role: .radio(on), radius: 15)
            left += w + gap
        }
    }

    mutating func browse() {
        let gap: CGFloat = 6
        let end = G.W - (env.tray ? 48 : 0)
        let room = end - G.X0
        let widths = s.controls.map { $0.width(compact: G.compact) }
        let paged = widths.reduce(0, +) + gap * CGFloat(widths.count - 1) > room
        let available = room - (paged ? 92 : 0)
        let pinned = s.controls.first.map { $0.kind == "back" || $0.kind == "nav" } == true
        var pages: [[Int]] = [pinned ? [0] : []]
        var used: CGFloat = pinned ? widths[0] + gap : 0
        for i in widths.indices.dropFirst(pinned ? 1 : 0) {
            if used + widths[i] > available {
                pages.append(pinned ? [0] : [])
                used = pinned ? widths[0] + gap : 0
            }
            pages[pages.count - 1].append(i)
            used += widths[i] + gap
        }
        let page = min(ui.browsePage ?? 0, pages.count - 1)
        let indices = pages[page]
        let extra = available - indices.reduce(0) { $0 + widths[$1] } - gap * CGFloat(indices.count - 1)
        let group: Group = s.controls.first?.kind == "back" || page > 0 ? .panel : .read
        var x = G.X0
        for i in indices {
            let c = s.controls[i]
            let width = widths[i] + (c.isRail ? extra : 0)
            if c.kind == "categories" {
                categories(c, index: i, x: x, width: width + extra)
                x += width + extra + gap
                continue
            }
            let key = "browse.\(group).\(i).\(c.kind)"
            let enabled = c.enabled && (c.kind != "track" || c.total > 0)
            let content: Content
            if c.isRail {
                let rail = BrowseRail(rect: CGRect(x: x, y: 0, width: width, height: 30))
                content = .track(rail.track(c, preview: ui.browsePosition, accent: accent))
            } else {
                var pieces: [Piece] = [.text(c.label, 12, .medium, nil, mono: false)]
                switch c.kind {
                case "back": pieces = [.icon(.chevronLeft, 16)]
                case "nav": pieces = [.icon(.console, 17)]
                case "button" where c.label == "‹": pieces = [.icon(.chevronLeft, 16)]
                case "button" where c.label == "›": pieces = [.icon(.chevronRight, 16)]
                case "panel": pieces.insert(.icon(.chevronRight, 11), at: 0)
                default: break
                }
                content = .label(Label(pieces: pieces, ink: c.selected ? onAccent : .white(1)))
            }
            let action: Action = c.kind == "track" ? .browseTrack(i) : .emit(s.intent(.browse, index: i))
            pill(key, x, width, group: group, fill: c.selected && !c.isRail ? .solid(accent) : .key,
                 content, action: enabled ? action : nil, label: c.label,
                 role: c.kind == "track" ? .slider : (c.selected ? .toggle(true) : .button),
                 alpha: enabled ? 1 : 0.42)
            x += width + gap
        }
        if paged {
            for dir in [-1, 1] {
                let target = page + dir
                let active = pages.indices.contains(target)
                let icon: Icon = dir < 0 ? .chevronLeft : .chevronRight
                pill("page.\(dir)", end - (dir < 0 ? 86 : 40), 40, group: .tools,
                     .label(Label(pieces: [.icon(icon, 15)])), action: active ? .browsePage(target) : nil,
                     label: "\(dir < 0 ? "‹" : "›") \(page + 1)/\(pages.count)", alpha: active ? 1 : 0.3)
            }
        }
        if env.tray {
            pill("browse.tray", end + gap, 42, group: .tools, .label(Label(pieces: [.icon(.sys, 18)])),
                 action: .tray, label: L.showControlStrip)
        }
    }
}
