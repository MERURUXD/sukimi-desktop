// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "Touchbar",
    platforms: [.macOS(.v13)],
    products: [.library(name: "Touchbar", type: .dynamic, targets: ["Touchbar"])],
    dependencies: [],
    targets: [
        .target(name: "Touchbar"),
        .testTarget(name: "TouchbarTests", dependencies: ["Touchbar"]),
    ],
    swiftLanguageModes: [.v5]
)
