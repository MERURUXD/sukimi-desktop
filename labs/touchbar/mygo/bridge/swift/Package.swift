// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "Bridge",
    platforms: [.macOS(.v13)],
    products: [.library(name: "Bridge", type: .dynamic, targets: ["Bridge"])],
    dependencies: [],
    targets: [
        .target(name: "Bridge"),
    ],
    swiftLanguageModes: [.v5]
)
