// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "Widgetcenter",
    platforms: [.macOS(.v13)],
    products: [.library(name: "Widgetcenter", type: .dynamic, targets: ["Widgetcenter"])],
    dependencies: [],
    targets: [
        .target(name: "Widgetcenter"),
    ],
    swiftLanguageModes: [.v5]
)
