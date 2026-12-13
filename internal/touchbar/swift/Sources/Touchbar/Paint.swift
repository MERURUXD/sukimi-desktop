import AppKit

// 文字、图标与块内容的绘制。图标照设计稿的 16×16 SVG 路径手抄（系统控制条图标是 18×16）。

extension RGBA {
    var cg: CGColor { CGColor(srgbRed: r, green: g, blue: b, alpha: a) }
    var ns: NSColor { NSColor(srgbRed: r, green: g, blue: b, alpha: a) }
}

enum Paint {
    static func font(_ size: CGFloat, _ w: Weight, mono: Bool = false) -> NSFont {
        let weight: NSFont.Weight = switch w {
        case .regular: .regular
        case .medium: .medium
        case .semibold: .semibold
        case .bold: .bold
        }
        return mono ? .monospacedDigitSystemFont(ofSize: size, weight: weight) : .systemFont(ofSize: size, weight: weight)
    }

    static func string(_ s: String, _ size: CGFloat, _ w: Weight, _ c: RGBA, mono: Bool = false,
                       align: NSTextAlignment = .left) -> NSAttributedString {
        let p = NSMutableParagraphStyle()
        p.lineBreakMode = .byTruncatingTail
        p.alignment = align
        return NSAttributedString(string: s, attributes: [.font: font(size, w, mono: mono), .foregroundColor: c.ns, .paragraphStyle: p])
    }

    /// 背景色块在块内的位置：等距排开（space-evenly），20×16。
    static func swatchSlots(count: Int, width: CGFloat) -> [CGRect] {
        let gap = (width - CGFloat(count) * 20) / CGFloat(count + 1)
        return (0..<count).map { CGRect(x: gap * CGFloat($0 + 1) + 20 * CGFloat($0), y: 7, width: 20, height: 16) }
    }

    static func iconSize(_ icon: Icon, _ size: CGFloat) -> CGSize {
        icon == .sys ? CGSize(width: size, height: size * 16 / 18) : CGSize(width: size, height: size)
    }

    /// 在 rect 里画图标；坐标系须是上往下（翻转的视图）。
    static func icon(_ icon: Icon, in rect: CGRect, ink: RGBA, fill: RGBA? = nil, ctx: CGContext) {
        let box: CGFloat = icon == .sys ? 18 : 16
        ctx.saveGState()
        defer { ctx.restoreGState() }
        ctx.translateBy(x: rect.minX, y: rect.minY)
        ctx.scaleBy(x: rect.width / box, y: rect.width / box)
        ctx.setLineCap(.round)
        ctx.setLineJoin(.round)
        ctx.setStrokeColor(ink.cg)
        ctx.setFillColor(ink.cg)

        func poly(_ pts: [(CGFloat, CGFloat)], close: Bool = false) -> CGMutablePath {
            let p = CGMutablePath()
            p.move(to: CGPoint(x: pts[0].0, y: pts[0].1))
            for q in pts.dropFirst() { p.addLine(to: CGPoint(x: q.0, y: q.1)) }
            if close { p.closeSubpath() }
            return p
        }
        func stroke(_ p: CGPath, _ w: CGFloat) {
            ctx.setLineWidth(w)
            ctx.addPath(p)
            ctx.strokePath()
        }
        func circle(_ x: CGFloat, _ y: CGFloat, _ r: CGFloat) -> CGPath {
            CGPath(ellipseIn: CGRect(x: x - r, y: y - r, width: 2 * r, height: 2 * r), transform: nil)
        }
        func rr(_ x: CGFloat, _ y: CGFloat, _ w: CGFloat, _ h: CGFloat, _ r: CGFloat) -> CGPath {
            CGPath(roundedRect: CGRect(x: x, y: y, width: w, height: h), cornerWidth: r, cornerHeight: r, transform: nil)
        }

        switch icon {
        case .chevronLeft: stroke(poly([(10, 3), (5, 8), (10, 13)]), 1.8)
        case .chevronRight: stroke(poly([(6, 3), (11, 8), (6, 13)]), 1.8)
        case .check: stroke(poly([(3, 8.5), (6, 11.5), (13, 4.5)]), 1.9)
        case .sun:
            let p = CGMutablePath()
            p.addPath(circle(8, 8, 3))
            for (a, b) in [((8, 1.5), (8, 3.1)), ((8, 12.9), (8, 14.5)), ((1.5, 8), (3.1, 8)), ((12.9, 8), (14.5, 8)),
                           ((3.4, 3.4), (4.5, 4.5)), ((11.5, 11.5), (12.6, 12.6)), ((3.4, 12.6), (4.5, 11.5)), ((11.5, 4.5), (12.6, 3.4))] {
                p.move(to: CGPoint(x: a.0, y: a.1))
                p.addLine(to: CGPoint(x: b.0, y: b.1))
            }
            stroke(p, 1.6)
        case .warm:
            // 温度计：上端半圆、杆、下端大半个圆泡
            let p = CGMutablePath()
            p.addArc(center: CGPoint(x: 8, y: 3.8), radius: 1.6, startAngle: .pi, endAngle: 2 * .pi, clockwise: false)
            p.addLine(to: CGPoint(x: 9.6, y: 9.2))
            let cy = 9.2 + (9 - 1.6 * 1.6).squareRoot()
            let a = atan2(9.2 - cy, 1.6)
            p.addArc(center: CGPoint(x: 8, y: cy), radius: 3, startAngle: a, endAngle: .pi - a, clockwise: false)
            p.closeSubpath()
            p.move(to: CGPoint(x: 8, y: 7))
            p.addLine(to: CGPoint(x: 8, y: 11))
            stroke(p, 1.6)
        case .width:
            let p = poly([(2, 8), (14, 8)])
            p.addPath(poly([(4.5, 5.5), (2, 8), (4.5, 10.5)]))
            p.addPath(poly([(11.5, 5.5), (14, 8), (11.5, 10.5)]))
            stroke(p, 1.6)
        case .markSmall:
            ctx.addPath(poly([(4.5, 2), (11.5, 2), (11.5, 14), (8, 11.4), (4.5, 14)], close: true))
            ctx.fillPath()
        case .markTool:
            let p = poly([(4.5, 2.5), (11.5, 2.5), (11.5, 13.5), (8, 10.9), (4.5, 13.5)], close: true)
            if let fill {
                ctx.setFillColor(fill.cg)
                ctx.addPath(p)
                ctx.fillPath()
            }
            stroke(p, 1.6)
        case .layout:
            let p = CGMutablePath()
            p.addPath(rr(1.8, 3, 5.6, 10, 1.2))
            p.addPath(rr(8.6, 3, 5.6, 10, 1.2))
            stroke(p, 1.5)
        case .console:
            let p = CGMutablePath()
            p.addPath(rr(2, 2.5, 5.2, 11, 1.2))
            p.addPath(rr(8.8, 2.5, 5.2, 11, 1.2))
            stroke(p, 1.7)
        case .picture:
            let p = poly([(3, 4.5), (13, 4.5)])
            p.addPath(poly([(3, 8), (13, 8)]))
            p.addPath(poly([(3, 11.5), (13, 11.5)]))
            stroke(p, 1.5)
            for (x, y) in [(6.0, 4.5), (10.5, 8.0), (7.5, 11.5)] {
                ctx.setFillColor(CGColor(gray: 0, alpha: 1))
                ctx.addPath(circle(x, y, 1.4))
                ctx.fillPath()
                stroke(circle(x, y, 1.4), 1.5)
            }
        case .sys:
            let p = CGMutablePath()
            p.addPath(rr(1.5, 4, 15, 8, 2))
            p.addPath(poly([(11, 6.5), (11, 9.5)]))
            p.addPath(poly([(13.5, 6.5), (13.5, 9.5)]))
            p.addPath(poly([(6.5, 6.2), (4.8, 8), (6.5, 9.8)]))
            stroke(p, 1.5)
        case .more:
            for x in [3.5, 8.0, 12.5] {
                ctx.addPath(circle(x, 8, 1.4))
            }
            ctx.fillPath()
        }
    }

    private static func pieceSize(_ p: Piece, ink: RGBA) -> CGSize {
        switch p {
        case .icon(let i, let s): iconSize(i, s)
        case .text(let t, let size, let w, let c, let mono): string(t, size, w, c ?? ink, mono: mono).size()
        case .dot(let s, _): CGSize(width: s, height: s)
        }
    }

    /// 一行居中的图标与文字。
    static func label(_ l: Label, in bounds: CGRect, ctx: CGContext) {
        var sizes = l.pieces.map { pieceSize($0, ink: l.ink) }
        let total = sizes.reduce(0) { $0 + $1.width } + l.gap * CGFloat(max(sizes.count - 1, 0))
        // 窄按钮优先保留百分比，长语言只截断名称。
        if total > bounds.width - 10, l.pieces.count == 3,
           case .text(_, _, _, _, true) = l.pieces[2] {
            sizes[1].width = max(0, sizes[1].width - (total - bounds.width + 10))
        }
        var x = (bounds.width - min(total, bounds.width - 8)) / 2
        ctx.saveGState()
        if l.disabled { ctx.setAlpha(0.3) }
        for (p, sz) in zip(l.pieces, sizes) {
            let r = CGRect(x: x, y: (bounds.height - sz.height) / 2, width: sz.width, height: sz.height)
            switch p {
            case .icon(let i, _): icon(i, in: r, ink: l.ink, ctx: ctx)
            case .text(let t, let size, let w, let c, let mono):
                let room = bounds.width - 6 - x
                string(t, size, w, c ?? l.ink, mono: mono).draw(with: CGRect(x: r.minX, y: r.minY, width: min(r.width, room), height: r.height),
                                                                options: [.usesLineFragmentOrigin, .truncatesLastVisibleLine])
            case .dot(let s, let c):
                ctx.setFillColor(c.cg)
                ctx.addPath(CGPath(roundedRect: r, cornerWidth: s / 4, cornerHeight: s / 4, transform: nil))
                ctx.fillPath()
            }
            x += sz.width + l.gap
        }
        ctx.restoreGState()
    }

    static func segment(_ options: [String], selected: Int, in bounds: CGRect) {
        let iw = (bounds.width - 4) / CGFloat(options.count)
        for (i, o) in options.enumerated() {
            let on = i == selected
            let s = string(o, 11.5, on ? .semibold : .medium, on ? .white(1) : .white(0.62), align: .center)
            let h = s.size().height
            s.draw(with: CGRect(x: 2 + CGFloat(i) * iw + 2, y: (bounds.height - h) / 2, width: iw - 4, height: h),
                   options: [.usesLineFragmentOrigin, .truncatesLastVisibleLine])
        }
    }

    static func swatches(_ list: [Swatch], selected: Int, ring: RGBA, in bounds: CGRect, ctx: CGContext) {
        for (i, r) in swatchSlots(count: list.count, width: bounds.width).enumerated() {
            let on = i == selected
            let rw: CGFloat = on ? 2 : 0.5
            ctx.setFillColor((on ? ring : .white(0.35)).cg)
            ctx.addPath(CGPath(roundedRect: r.insetBy(dx: -rw, dy: -rw), cornerWidth: 3 + rw, cornerHeight: 3 + rw, transform: nil))
            ctx.fillPath()
            let shape = CGPath(roundedRect: r, cornerWidth: 3, cornerHeight: 3, transform: nil)
            ctx.saveGState()
            ctx.addPath(shape)
            ctx.clip()
            ctx.setFillColor(list[i].color.cg)
            ctx.fill(r)
            if let alt = list[i].alt {
                // 135° 斜分：左上是第一色，右下是第二色
                ctx.setFillColor(alt.cg)
                ctx.move(to: CGPoint(x: r.maxX, y: r.minY))
                ctx.addLine(to: CGPoint(x: r.maxX, y: r.maxY))
                ctx.addLine(to: CGPoint(x: r.minX, y: r.maxY))
                ctx.closePath()
                ctx.fillPath()
            }
            ctx.restoreGState()
        }
    }

    static func tools(_ list: [Tool], ctx: CGContext) {
        for t in list {
            if let selection = t.selection {
                ctx.setFillColor(selection.cg)
                ctx.addPath(CGPath(roundedRect: t.rect, cornerWidth: t.radius, cornerHeight: t.radius, transform: nil))
                ctx.fillPath()
            }
            let size: CGFloat = switch t.icon {
            case .markTool: 16
            case .sys: 18
            default: 17
            }
            let sz = iconSize(t.icon, size)
            let r = CGRect(x: t.rect.midX - sz.width / 2, y: t.rect.midY - sz.height / 2, width: sz.width, height: sz.height)
            icon(t.icon, in: r, ink: .white(1), fill: t.fill, ctx: ctx)
        }
    }

    static func counter(_ t: Track) {
        let f = t.counterFrame
        if t.browse {
            let count = string(t.counter, 11, .semibold, .white(0.8), mono: true, align: .right)
            let w = min(f.width * 0.48, ceil(count.size().width))
            let options: NSString.DrawingOptions = [.usesLineFragmentOrigin, .truncatesLastVisibleLine]
            count.draw(with: CGRect(x: f.maxX - w, y: 3, width: w, height: 15), options: options)
            string(t.chapter, 12, .medium, .white(1)).draw(
                with: CGRect(x: f.minX, y: 2, width: f.width - w - 6, height: 17), options: options)
            return
        }
        let align: NSTextAlignment = t.alignRight ? .right : .left
        let top = string(t.counter, 12, .semibold, .white(1), mono: true, align: align)
        let sub = string(t.chapter, 8.5, .regular, .white(0.55), align: align)
        top.draw(with: CGRect(x: f.minX, y: f.minY, width: f.width, height: 14), options: [.usesLineFragmentOrigin, .truncatesLastVisibleLine])
        sub.draw(with: CGRect(x: f.minX, y: f.minY + 14, width: f.width, height: 11), options: [.usesLineFragmentOrigin, .truncatesLastVisibleLine])
    }

    static func lens(_ l: Lens, in bounds: CGRect, ctx: CGContext) {
        if let stay = l.stay {
            label(Label(pieces: [.text(stay, 11, .regular, .white(0.7), mono: false)]), in: bounds, ctx: ctx)
            return
        }
        let num = string(l.num, 15, .bold, .white(1), mono: true)
        let total = string(l.total, 10, .regular, .white(0.55), mono: true)
        let status = string(l.status, 10, .regular, .white(0.7))
        let ns = num.size(), ts = total.size(), ss = status.size()
        // 页码、「/ 总数」、圆点、状态：间距 3，总数前多 2，圆点两侧 6 与 2
        let width = ns.width + 3 + 2 + ts.width + 3 + 6 + 5 + 2 + 3 + ss.width
        var x = max(4, (bounds.width - width) / 2)
        let mid = bounds.height / 2
        num.draw(at: CGPoint(x: x, y: mid - ns.height / 2))
        x += ns.width + 5
        total.draw(at: CGPoint(x: x, y: mid - ts.height / 2 + 1))
        x += ts.width + 3 + 6
        ctx.setFillColor(l.dot.cg)
        ctx.fillEllipse(in: CGRect(x: x, y: mid - 2.5, width: 5, height: 5))
        x += 5 + 2 + 3
        status.draw(with: CGRect(x: x, y: mid - ss.height / 2, width: max(bounds.width - 4 - x, 0), height: ss.height),
                    options: [.usesLineFragmentOrigin, .truncatesLastVisibleLine])
    }
}
