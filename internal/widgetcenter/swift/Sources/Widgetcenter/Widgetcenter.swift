import WidgetKit

func makeCenter() throws -> any Center { SystemCenter() }

final class SystemCenter: Center {
    func reload(kind: String) throws {
        WidgetCenter.shared.reloadTimelines(ofKind: kind)
    }
}
