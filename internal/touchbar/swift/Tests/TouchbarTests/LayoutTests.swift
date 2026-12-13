import AppKit
import Testing
@testable import Touchbar

@MainActor @Test func sharedLayoutUsesAppArea() {
    for width in [1004.0, 1085.0] {
        let app = Session.layout(for: .shared, mode: .appOnly, screenWidth: width, tray: false)
        #expect(app.width == 1004 && !app.compact && !app.esc && !app.tray)
        let shared = Session.layout(for: .shared, mode: .withStrip, screenWidth: width, tray: false)
        #expect(shared.width == 685 && shared.compact)
        let full = Session.layout(for: .full, mode: .withStrip, screenWidth: width, tray: true)
        #expect(full.width == width && full.esc == (width > 1004) && full.tray)
    }
}

func sampleState() -> State {
    let labels = Labels(
        prevChapter: "", nextChapter: "", track: "Pages", stayHere: "", pageRead: "", pageLoaded: "",
        pagePending: "", pageMarked: "", markAdd: "", markRemove: "", markThis: "", markedThis: "",
        layout: "", picture: "", bookmarks: "", settings: "", showControlStrip: "", backToConsole: "",
        back: "", done: "", reset: "", readingMode: "", paged: "", stripMode: "", direction: "",
        rtl: "", ltr: "", pages: "", single: "", double: "", fit: "", offset: "", stripWidth: "",
        gap: "", bright: "Brightness", warm: "Warmth", gray: "Grayscale", invert: "", enhance: "", background: "")
    return State(placement: .shared, browseID: "", browseGroup: 0, suspended: false, chapter: "A", first: 1, last: 1, total: 1,
                      canMark: false, canPrev: false, canNext: false, strip: false, rtl: false, twoUp: false,
                      offset: false, fit: "", gap: false, stripWidth: 50, bright: 80, warm: 30, gray: false,
                      invert: false, enhance: "", background: "", accent: 0, onAccent: 0, text: labels)
}

@MainActor @Test func filterDragTracksFingerAndCommitsOnce() {
    let state = sampleState()
    for dial in [Dial.bright, .warm] {
        let view = ConsoleView(frame: CGRect(x: 0, y: 0, width: 1004, height: 30))
        view.material.reduceMotion = dial == .bright
        view.ui.panel = .dial(dial)
        view.update(state: state)
        var events: [Intent] = []
        view.emit = { events.append($0) }
        view.down(at: CGPoint(x: 500, y: 15), time: 0)
        view.drag(x: 527, fingers: 1, time: 0.02)
        view.update(state: state)
        let target = dial.value(state) - 5
        #expect(view.ui.dial == Double(target) - 0.4)
        #expect(events == [.preview(dial.setting, value: target)])
        view.up(x: 527)
        view.ui.panel = .picture
        #expect(events == [.preview(dial.setting, value: target), .set(dial.setting, value: target)])
    }
}

@MainActor @Test func lensKeepsItsSideUntilItRunsOutOfRoom() throws {
    for compact in [false, true] {
        for rtl in [false, true] {
            var state = sampleState()
            state.total = 100
            state.rtl = rtl
            let width: CGFloat = compact ? 685 : 1004
            let view = ConsoleView(frame: CGRect(x: 0, y: 0, width: width, height: 30))
            view.env = Env(width: width, compact: compact)
            view.update(state: state)
            let geo = try #require(view.scene?.geo)
            let mid = (geo.t0 + geo.t1) / 2
            view.down(at: CGPoint(x: mid - 20, y: 15), time: 0)
            for x in [mid + 20, mid - 5, geo.t1, mid, geo.t0] {
                view.drag(x: x, fingers: 1, time: 0.1)
                let lens = try #require(view.scene?.blocks.first { $0.group == .lens })
                #expect(lens.frame.minX >= 0 && lens.frame.maxX <= width)
                #expect((lens.frame.maxX < x) == (x == geo.t1 || x == mid))
                #expect(view.ui.scrub?.preview == geo.page(at: x, state.total))
            }
            view.up(x: geo.t0)
            #expect(view.ui.scrub == nil)
        }
    }
}

@MainActor @Test func pauseBeforeReleaseStopsMomentum() {
    let view = ConsoleView(frame: CGRect(x: 0, y: 0, width: 1004, height: 30))
    view.material.reduceMotion = false
    view.ui.panel = .dial(.bright)
    view.update(state: sampleState())
    var events: [Intent] = []
    view.emit = { events.append($0) }
    view.down(at: CGPoint(x: 500, y: 15), time: 0)
    view.drag(x: 550, fingers: 1, time: 0.03)
    view.up(x: 550, time: 0.3)
    #expect(events == [.preview(.setBright, value: 70), .set(.setBright, value: 70)])
}

@Test func dialKeepsSourceControlAndFitsBothWidths() throws {
    for compact in [false, true] {
        let env = Env(width: compact ? 685 : 1004, compact: compact)
        for dial in [Dial.bright, .warm, .stripWidth] {
            var state = sampleState()
            state.strip = dial == .stripWidth
            let source = Scene.build(state, Transient(panel: state.strip ? .layout : .picture), env)
            let opened = Scene.build(state, Transient(panel: .dial(dial)), env)
            #expect(source.blocks.contains { $0.key == dial.chipKey })
            #expect(opened.blocks.contains { $0.key == dial.chipKey })
            let ruler = try #require(opened.blocks.first { $0.key == "dial.ruler" })
            #expect(ruler.frame.width > 0 && ruler.frame.maxX < opened.geo.Lend)
            #expect(Set(opened.blocks.map(\.key)).count == opened.blocks.count)
        }
    }
}

@MainActor @Test func retainedAccessibilityControlsFollowReader() throws {
    let view = ConsoleView(frame: CGRect(x: 0, y: 0, width: 1004, height: 30))
    var state = sampleState()
    state.total = 10
    var events: [Intent] = []
    view.emit = { events.append($0) }
    func element(_ label: String) throws -> NSAccessibilityElement {
        let children = view.accessibilityChildren() as? [NSAccessibilityElement] ?? []
        return try #require(children.first { $0.accessibilityLabel() == label })
    }
    view.update(state: state)
    let pages = try element("Pages")
    _ = pages.accessibilityPerformIncrement()
    state.first = 2
    state.last = 2
    view.update(state: state)
    _ = pages.accessibilityPerformIncrement()
    #expect(pages.accessibilityValue() as? Int == 2)
    #expect(events == [.of(.jump, 2), .of(.jump, 3)])

    events.removeAll()
    view.ui.panel = .dial(.bright)
    view.update(state: state)
    let slider = try elementWithSliderRole(view)
    _ = slider.accessibilityPerformIncrement()
    state.bright = 85
    view.update(state: state)
    _ = slider.accessibilityPerformIncrement()
    #expect(slider.accessibilityValue() as? Int == 85)
    #expect(events == [.set(.setBright, value: 85), .set(.setBright, value: 90)])

    events.removeAll()
    view.ui.panel = .picture
    view.update(state: state)
    _ = slider.accessibilityPerformIncrement()
    let gray = try element("Grayscale")
    _ = gray.accessibilityPerformPress()
    state.gray = true
    view.update(state: state)
    _ = gray.accessibilityPerformPress()
    #expect(events == [.set(.setGray, on: true), .set(.setGray, on: false)])
}

@MainActor private func elementWithSliderRole(_ view: ConsoleView) throws -> NSAccessibilityElement {
    let children = view.accessibilityChildren() as? [NSAccessibilityElement] ?? []
    return try #require(children.first { $0.accessibilityRole() == .slider })
}
