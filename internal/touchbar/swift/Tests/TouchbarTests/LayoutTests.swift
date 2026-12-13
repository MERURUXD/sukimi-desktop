import Foundation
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

@MainActor @Test func filterDragTracksFingerAndCommitsOnce() {
    let labels = Labels(
        prevChapter: "", nextChapter: "", track: "", stayHere: "", pageRead: "", pageLoaded: "",
        pagePending: "", pageMarked: "", markAdd: "", markRemove: "", markThis: "", markedThis: "",
        layout: "", picture: "", bookmarks: "", settings: "", showControlStrip: "", backToConsole: "",
        back: "", done: "", reset: "", readingMode: "", paged: "", stripMode: "", direction: "",
        rtl: "", ltr: "", pages: "", single: "", double: "", fit: "", offset: "", stripWidth: "",
        gap: "", bright: "Brightness", warm: "Warmth", gray: "", invert: "", enhance: "", background: "")
    let state = State(placement: .shared, suspended: false, chapter: "A", first: 1, last: 1, total: 1,
                      canMark: false, canPrev: false, canNext: false, strip: false, rtl: false, twoUp: false,
                      offset: false, fit: "", gap: false, stripWidth: 50, bright: 80, warm: 30, gray: false,
                      invert: false, enhance: "", background: "", accent: 0, onAccent: 0, text: labels)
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
