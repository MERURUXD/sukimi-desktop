import AppKit
import Testing
@testable import Touchbar

private func browseSample() -> State {
    var state = sampleState()
    state.browseID = "detail"
    state.browseGroup = 1
    state.controls = [
        Control(kind: "back", label: "Back", selected: false, enabled: true, current: 0, total: 0),
        Control(kind: "track", label: "Chapters", selected: false, enabled: true, current: 0, total: 1001,
                labels: ["First", "Second"]),
        Control(kind: "button", label: "Read", selected: true, enabled: true, current: 0, total: 0),
    ]
    return state
}

@MainActor @Test func browsePreviewAndFineScrub() throws {
    let view = ConsoleView(frame: CGRect(x: 0, y: 0, width: 685, height: 30))
    view.env = Env(width: 685, compact: true)
    var state = browseSample()
    view.update(state: state)
    var events: [Intent] = []
    view.emit = { events.append($0) }
    let rect = try #require(view.scene?.hits.first { $0.role == .slider }?.rect)
    view.down(at: CGPoint(x: rect.midX, y: 15), time: 0)
    view.drag(x: 300, fingers: 2, time: 0.1)
    view.drag(x: 312, fingers: 2, time: 0.2)
    view.drag(x: 480, fingers: 1, time: 0.3)
    view.update(state: state)
    #expect(events.map(\.position) == [500, 501])
    view.up(x: 480)
    #expect(events.map(\.kind) == [.browsePreview, .browsePreview, .browsePreview, .browse])
    #expect(events.map(\.position) == [500, 501, -1, 501])
    #expect(events.allSatisfy { $0.text == "detail" && $0.value == 1 })

    for change in 0...3 {
        events = []
        view.update(state: browseSample())
        view.down(at: CGPoint(x: rect.maxX - 1, y: 15), time: 1)
        switch change {
        case 0: view.cancel()
        case 1: view.reset()
        case 2: state.browseID = "history"; view.update(state: state)
        default: view.update(state: sampleState())
        }
        view.up(x: rect.midX)
        #expect(events.map(\.position) == [1000, -1])
        #expect(events.allSatisfy { $0.kind == .browsePreview && $0.text == "detail" })
    }
}

@MainActor @Test func browsePagesKeepOriginalIndices() throws {
    for env in [Env(width: 685, compact: true), Env(width: 1085, esc: true, tray: true)] {
        let view = ConsoleView(frame: CGRect(x: 0, y: 0, width: env.width, height: 30))
        view.env = env
        var state = browseSample()
        state.controls[1].kind = "progress"
        for i in 0..<24 {
            state.controls.append(Control(kind: "panel", label: String(repeating: "Long label \(i)", count: 10),
                                          selected: false, enabled: true, current: 0, total: 0))
        }
        var events: [Intent] = []
        var tray = false
        view.emit = { events.append($0) }
        view.onTray = { tray = true }
        view.update(state: state)
        func tap(_ hit: Hit) {
            view.down(at: CGPoint(x: hit.rect.midX, y: 15), time: 0)
            view.up(x: hit.rect.midX)
        }
        for _ in state.controls.indices {
            let scene = try #require(view.scene)
            var end: CGFloat = 0
            for hit in scene.hits {
                #expect(hit.rect.minX >= end && hit.rect.maxX <= env.width)
                end = hit.rect.maxX
                if case .emit = hit.action { tap(hit) }
                if hit.action == .tray { tap(hit) }
            }
            guard let next = scene.hits.last, let forward = scene.hits.last(where: { $0.label.hasPrefix("›") }),
                  forward.action != nil else { break }
            #expect(next.rect.maxX == env.width)
            tap(forward)
        }
        #expect(tray == env.tray)
        #expect(events.allSatisfy { $0.text == "detail" })
        #expect(events.contains { $0.kind == .escape } == env.esc)
        #expect(Set(events.filter { $0.kind == .browse }.map(\.value)) == Set(state.controls.indices))
        let last = try #require(view.scene?.hits.first { $0.label == state.controls.last?.label })
        view.down(at: CGPoint(x: last.rect.midX, y: 15), time: 0)
        let before = events.count
        state.controls[state.controls.count - 1].selected = true
        state.browseID = "changed"
        view.update(state: state)
        view.up(x: last.rect.midX)
        #expect(events.count == before)
        #expect(view.scene?.hits.contains { $0.label == last.label && $0.role == .toggle(true) } == true)
        state.browseGroup = 2
        state.browseID = "new"
        view.update(state: state)
        #expect(view.scene?.hits.contains { $0.label == "Read" } == true)
    }
}

@MainActor @Test func browseRejectsObsoleteActions() throws {
    let view = ConsoleView(frame: CGRect(x: 0, y: 0, width: 1004, height: 30))
    var state = browseSample()
    var events: [Intent] = []
    view.emit = { events.append($0) }
    view.update(state: state)
    let children = try #require(view.accessibilityChildren() as? [NSAccessibilityElement])
    let slider = try #require(children.first { $0.accessibilityRole() == .slider })
    _ = slider.accessibilityPerformIncrement()
    #expect(events.map(\.position) == [1])
    events = []
    let x = try #require(view.scene?.hits.last?.rect.midX)
    view.down(at: CGPoint(x: x, y: 15), time: 0)
    state.browseID = "other"
    view.update(state: state)
    view.up(x: x)
    _ = slider.accessibilityPerformIncrement()
    view.down(at: CGPoint(x: x, y: 15), time: 1)
    state.controls[2].enabled = false
    view.update(state: state)
    view.up(x: x)
    #expect(events.isEmpty)
}

@Test func browseRailDisplaysPreviewAndProgress() throws {
    var state = browseSample()
    state.accent = 0x96B4FE
    func rail(_ ui: Transient) throws -> Track {
        let scene = Scene.build(state, ui, Env())
        let tracks = scene.blocks.compactMap { spec -> Track? in
            if case .track(let t) = spec.content { return t }
            return nil
        }
        return try #require(tracks.first)
    }
    let preview = try rail(Transient(browsePosition: 1))
    #expect(preview.chapter == "Second")
    #expect(preview.counter == "2/1001")
    #expect(preview.needle != nil)
    state.controls[1] = Control(kind: "progress", label: "Title", selected: false, enabled: true, current: 4, total: 8)
    let progress = try rail(Transient())
    #expect(progress.chapter == "Title")
    #expect(progress.counter == "4/8")
    #expect(progress.needle == nil)
    let fill = try #require(progress.bars.first { $0.color == .hex(0x96B4FE) })
    #expect(fill.rect.width == progress.counterFrame.width / 2)
}

@Test func chapterRailPreservesReadingState() {
    let rail = BrowseRail(rect: CGRect(x: 0, y: 0, width: 240, height: 30))
    var c = browseSample().controls[1]
    c.chapters = [
        ChapterState(read: false, started: false, downloaded: true, bookmarked: false),
        ChapterState(read: true, started: false, downloaded: false, bookmarked: false),
        ChapterState(read: false, started: true, downloaded: false, bookmarked: true)
    ]
    c.total = c.chapters.count
    let accent = RGBA.hex(0x80C0FF)
    let track = rail.track(c, preview: 2, accent: accent)
    #expect(track.bars.map(\.color) == [.white(0.24), accent, .white(0.24)])
    #expect(track.bars.last?.rect.height == 8)
    #expect(track.dots.count == 2)
    #expect(track.counter == "3/3")
    c.chapters = Array(repeating: c.chapters[0], count: 2000)
    c.total = c.chapters.count
    let long = rail.track(c, preview: 1999, accent: accent)
    #expect(long.bars.count <= 110)
    #expect(long.counter == "2000/2000")
}

@MainActor @Test func shelfCategoriesTapAndSwipeIndependently() throws {
    for env in [Env(width: 685, compact: true, tray: true), Env(width: 1004, tray: true)] {
        let view = ConsoleView(frame: CGRect(x: 0, y: 0, width: env.width, height: 30))
        view.env = env
        var s = browseSample()
        let labels = (0..<27).map { "Shelf \($0) — Long category name" }
        s.controls[1] = Control(kind: "categories", label: labels[0], selected: false, enabled: true,
                                current: 0, total: labels.count, labels: labels)
        var events: [Intent] = []
        view.emit = { events.append($0) }
        view.update(state: s)
        let initial = try #require(view.scene)
        let selected = try #require(initial.hits.first { $0.role == .radio(true) })
        #expect(selected.label == labels[0] && selected.radius == 15)
        #expect(!initial.hits.contains { $0.role == .slider })
        func swipe(_ hit: Hit, by dx: CGFloat) {
            view.down(at: CGPoint(x: hit.rect.midX, y: 15), time: 0)
            view.drag(x: hit.rect.midX + dx, fingers: 1, time: 0.1)
            view.up(x: hit.rect.midX + dx)
        }
        swipe(selected, by: -40)
        let second = try #require(view.scene)
        #expect(second.categoryPage == 1 && events.isEmpty)
        #expect(initial.hits.first { $0.label == "Read" } == second.hits.first { $0.label == "Read" })
        let next = try #require(second.hits.first { $0.role == .radio(false) })
        swipe(next, by: 40)
        #expect(view.scene == initial && events.isEmpty)
        swipe(selected, by: -40)
        view.down(at: CGPoint(x: next.rect.midX, y: 15), time: 0)
        view.up(x: next.rect.midX)
        let pos = try #require(labels.firstIndex(of: next.label))
        #expect(events == [s.intent(.browse, index: 1, position: pos)])
        s.browseID = "external"
        s.controls[1].current = labels.count - 1
        view.update(state: s)
        #expect(view.scene?.hits.contains { $0.role == .radio(true) && $0.label == labels.last } == true)
    }
}
