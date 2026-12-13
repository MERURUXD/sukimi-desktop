import AppKit

@MainActor func makeBar() -> any Bar { ConsoleBar() }

@MainActor final class ConsoleBar: NSObject, Bar {
    private var session: Session?

    func present() -> Bool { SystemModal.hasTouchBar }

    func attach(win: NSWindow, onIntent: @escaping @Sendable (Intent) -> Void) -> any Closer {
        session?.close()
        let s = Session(win: win, onIntent: onIntent)
        session = s
        // 关闭须同步归还；Closer 留住这次挂载，即使 Go 先放掉 Bar 也能还回去
        return NativeCloser { [weak self] in
            if Thread.isMainThread {
                MainActor.assumeIsolated { self?.detach(s) ?? s.close() }
            } else {
                DispatchQueue.main.async { MainActor.assumeIsolated { self?.detach(s) ?? s.close() } }
            }
        }
    }

    private func detach(_ s: Session) {
        s.close()
        if session === s { session = nil }
    }

    func show(s: State) { session?.show(s) }
}
