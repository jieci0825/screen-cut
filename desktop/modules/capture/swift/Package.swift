// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "Capture",
    platforms: [.macOS("14.4")],
    products: [.library(name: "Capture", type: .dynamic, targets: ["Capture"])],
    targets: [.target(name: "Capture")],
    swiftLanguageModes: [.v5]
)
