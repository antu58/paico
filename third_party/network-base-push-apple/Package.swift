// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "NetworkBasePush",
    platforms: [
        .iOS(.v16),
        .macOS(.v13)
    ],
    products: [
        .library(
            name: "NetworkBasePush",
            targets: ["NetworkBasePush"]
        )
    ],
    targets: [
        .target(
            name: "NetworkBasePush",
            path: "Sources/NetworkBasePush"
        ),
        .testTarget(
            name: "NetworkBasePushTests",
            dependencies: ["NetworkBasePush"],
            path: "Tests/NetworkBasePushTests"
        )
    ]
)
