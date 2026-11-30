// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "Jamkit",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [
        .library(name: "JamkitProtocol", targets: ["JamkitProtocol"]),
        .library(name: "JamkitCore", targets: ["JamkitCore"]),
        .library(name: "JamkitNetwork", targets: ["JamkitNetwork"]),
        .library(name: "JamkitAudio", targets: ["JamkitAudio"]),
        .library(name: "JamkitApple", targets: ["JamkitApple"]),
        .library(name: "JamkitUI", targets: ["JamkitUI"]),
    ],
    dependencies: [
        .package(url: "https://github.com/apple/swift-protobuf.git", exact: "1.41.0"),
        .package(url: "https://github.com/grpc/grpc-swift-2.git", exact: "2.4.4"),
        .package(url: "https://github.com/grpc/grpc-swift-protobuf.git", exact: "2.5.0"),
        .package(url: "https://github.com/grpc/grpc-swift-nio-transport.git", exact: "2.13.3"),
        .package(url: "https://github.com/apple/swift-nio.git", exact: "2.105.2"),
        .package(url: "https://github.com/apple/swift-nio-ssl.git", exact: "2.37.8"),
    ],
    targets: [
        .target(name: "JamkitUI", dependencies: ["JamkitCore", "JamkitApple"], resources: [.process("Resources")]),
        .target(name: "JamkitApple", dependencies: ["JamkitCore", "JamkitNetwork", "JamkitAudio"]),
        .target(name: "JamkitAudio", dependencies: ["JamkitCore"]),
        .testTarget(name: "JamkitAudioTests", dependencies: ["JamkitAudio", "JamkitCore"]),
        .target(
            name: "JamkitProtocol",
            dependencies: [
                .product(name: "SwiftProtobuf", package: "swift-protobuf"),
                .product(name: "GRPCCore", package: "grpc-swift-2"),
                .product(name: "GRPCProtobuf", package: "grpc-swift-protobuf"),
            ]),
        .target(
            name: "JamkitCore",
            dependencies: [
                "JamkitProtocol",
                .product(name: "SwiftProtobuf", package: "swift-protobuf"),
            ]),
        .testTarget(
            name: "JamkitCoreTests",
            dependencies: [
                "JamkitCore", "JamkitProtocol",
                .product(name: "SwiftProtobuf", package: "swift-protobuf"),
                .product(name: "GRPCCore", package: "grpc-swift-2"),
            ]),
        .target(
            name: "JamkitNetwork",
            dependencies: [
                "JamkitProtocol", "JamkitCore",
                .product(name: "GRPCCore", package: "grpc-swift-2"),
                .product(name: "GRPCNIOTransportHTTP2Posix", package: "grpc-swift-nio-transport"),
                .product(name: "NIOCore", package: "swift-nio"),
                .product(name: "NIOSSL", package: "swift-nio-ssl"),
                .product(name: "SwiftProtobuf", package: "swift-protobuf"),
                .product(name: "GRPCProtobuf", package: "grpc-swift-protobuf"),
            ]),
        .testTarget(
            name: "JamkitNetworkTests",
            dependencies: [
                "JamkitNetwork", "JamkitCore", "JamkitProtocol", "JamkitApple", "JamkitAudio",
                .product(name: "GRPCCore", package: "grpc-swift-2"),
            ]),
    ]
)
