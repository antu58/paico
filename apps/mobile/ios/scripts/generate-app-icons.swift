// Run with: swift apps/mobile/ios/scripts/generate-app-icons.swift <delivery-pack-directory>
// Sync approved launcher and brand artwork byte-for-byte; never generate substitute artwork.
import CoreGraphics
import CryptoKit
import Foundation
import ImageIO
import UniformTypeIdentifiers

struct Manifest: Decodable {
    struct Entry: Decodable {
        let bytes: Int
        let sha256: String
    }
    let version: String
    let files: [String: Entry]
}

struct SyncError: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

enum IconRole {
    case launcher, brand

    var colorType: UInt8 { self == .launcher ? 2 : 6 }
    var description: String { self == .launcher ? "opaque RGB" : "RGBA with transparent corners" }
}

func hasTransparentCorners(_ image: CGImage) -> Bool {
    // Normalize the decoded image to RGBA8 so the alpha byte is independent of
    // ImageIO's native byte order and premultiplication.
    let width = image.width, height = image.height
    var pixels = [UInt8](repeating: 0, count: width * height * 4)
    return pixels.withUnsafeMutableBytes { buffer in
        guard let context = CGContext(data: buffer.baseAddress, width: width, height: height,
                                      bitsPerComponent: 8, bytesPerRow: width * 4,
                                      space: CGColorSpaceCreateDeviceRGB(),
                                      bitmapInfo: CGBitmapInfo.byteOrder32Big.rawValue | CGImageAlphaInfo.premultipliedLast.rawValue) else {
            return false
        }
        context.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
        let corners = [0, width - 1, (height - 1) * width, width * height - 1]
        return corners.allSatisfy { buffer[$0 * 4 + 3] == 0 }
    }
}

func verifiedPNG(_ relativePath: String, role: IconRole, in pack: URL, manifest: Manifest) throws -> Data {
    let data = try Data(contentsOf: pack.appendingPathComponent(relativePath))
    let digest = SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
    guard let entry = manifest.files[relativePath], entry.bytes == data.count, entry.sha256 == digest else {
        throw SyncError(message: "Manifest size or SHA-256 mismatch: \(relativePath)")
    }
    // PNG IHDR color type 2 is truecolor RGB, 6 is truecolor RGBA.
    // A tRNS chunk can introduce transparency even without an alpha channel.
    let bytes = [UInt8](data)
    guard bytes.count >= 33, Array(bytes.prefix(8)) == [137, 80, 78, 71, 13, 10, 26, 10],
          Array(bytes[12..<16]) == Array("IHDR".utf8), bytes[24] == 8, bytes[25] == role.colorType else {
        throw SyncError(message: "Expected an 8-bit \(role.description) PNG: \(relativePath)")
    }
    var offset = 8
    while offset + 12 <= bytes.count {
        let length = bytes[offset..<(offset + 4)].reduce(0) { ($0 << 8) | Int($1) }
        guard length <= bytes.count - offset - 12 else {
            throw SyncError(message: "Malformed PNG: \(relativePath)")
        }
        guard Array(bytes[(offset + 4)..<(offset + 8)]) != Array("tRNS".utf8) else {
            throw SyncError(message: "PNG contains transparency: \(relativePath)")
        }
        offset += length + 12
    }
    guard offset == bytes.count,
          let source = CGImageSourceCreateWithData(data as CFData, nil),
          CGImageSourceGetType(source) as String? == UTType.png.identifier,
          let image = CGImageSourceCreateImageAtIndex(source, 0, nil),
          image.width == 1024, image.height == 1024,
          image.bitsPerComponent == 8, image.colorSpace?.model == .rgb else {
        throw SyncError(message: "Expected a 1024×1024 RGB-family 8-bit PNG: \(relativePath)")
    }
    switch role {
    case .launcher:
        guard [.none, .noneSkipFirst, .noneSkipLast].contains(image.alphaInfo) else {
            throw SyncError(message: "Expected an opaque launcher PNG: \(relativePath)")
        }
    case .brand:
        guard [.first, .last, .premultipliedFirst, .premultipliedLast].contains(image.alphaInfo),
              hasTransparentCorners(image) else {
            throw SyncError(message: "Expected an RGBA brand PNG with transparent corners: \(relativePath)")
        }
    }
    print("Verified \(relativePath) (\(digest))")
    return data
}

func sync(_ data: Data, to url: URL) throws {
    if (try? Data(contentsOf: url)) != data {
        try data.write(to: url, options: .atomic)
        print("Updated \(url.lastPathComponent)")
    }
}

func run() throws {
    guard CommandLine.arguments.count == 2 else {
        throw SyncError(message: "Usage: swift generate-app-icons.swift <delivery-pack-directory>")
    }
    let pack = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
    let assets = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent()
        .appendingPathComponent("PaiCo/Assets.xcassets", isDirectory: true)
    let packPath = pack.resolvingSymlinksInPath().standardizedFileURL.path
    let assetsPath = assets.resolvingSymlinksInPath().standardizedFileURL.path
    guard packPath != assetsPath, !assetsPath.hasPrefix(packPath + "/") else {
        throw SyncError(message: "Delivery pack must be separate from the target asset catalog")
    }
    let manifest = try JSONDecoder().decode(Manifest.self, from: Data(contentsOf: pack.appendingPathComponent("manifest.json")))
    guard manifest.version == "3.0.0" else {
        throw SyncError(message: "Expected delivery pack version 3.0.0; got \(manifest.version)")
    }
    // Validate every source before modifying any target files.
    let dark = try verifiedPNG("ios/AppIcon-1024-dark.png", role: .launcher, in: pack, manifest: manifest)
    let light = try verifiedPNG("ios/AppIcon-1024-light.png", role: .launcher, in: pack, manifest: manifest)
    let brandDark = try verifiedPNG("png/dark/icon-1024.png", role: .brand, in: pack, manifest: manifest)
    let brandLight = try verifiedPNG("png/light/icon-1024.png", role: .brand, in: pack, manifest: manifest)

    func writeMetadata(_ metadata: [String: Any], to directory: URL) throws {
        let contents = directory.appendingPathComponent("Contents.json")
        let existing = (try? Data(contentsOf: contents)).flatMap { try? JSONSerialization.jsonObject(with: $0) as? NSDictionary }
        if existing != metadata as NSDictionary {
            var json = try JSONSerialization.data(withJSONObject: metadata, options: [.prettyPrinted, .sortedKeys])
            json.append(10)
            try sync(json, to: contents)
        }
    }

    // Standard icons use the light artwork; the dark appearance has its own slot.
    let primaryDirectory = assets.appendingPathComponent("AppIcon.appiconset", isDirectory: true)
    try FileManager.default.createDirectory(at: primaryDirectory, withIntermediateDirectories: true)
    try sync(light, to: primaryDirectory.appendingPathComponent("AppIcon.png"))
    try sync(dark, to: primaryDirectory.appendingPathComponent("AppIconDark.png"))
    try writeMetadata([
        "images": [
            [
                "filename": "AppIcon.png",
                "idiom": "universal",
                "platform": "ios",
                "size": "1024x1024",
            ],
            [
                "appearances": [
                    ["appearance": "luminosity", "value": "dark"],
                ],
                "filename": "AppIconDark.png",
                "idiom": "universal",
                "platform": "ios",
                "size": "1024x1024",
            ],
        ],
        "info": ["author": "xcode", "version": 1],
    ], to: primaryDirectory)

    for (name, artwork) in [("BrandIconDark", brandDark), ("BrandIconLight", brandLight)] {
        let directory = assets.appendingPathComponent(name + ".imageset", isDirectory: true)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try sync(artwork, to: directory.appendingPathComponent(name + ".png"))
        let image = ["filename": name + ".png", "idiom": "universal"]
        try writeMetadata(["images": [image], "info": ["author": "xcode", "version": 1]], to: directory)
    }
    let obsolete = assets.appendingPathComponent("BrandIconIndigo.imageset", isDirectory: true)
    if FileManager.default.fileExists(atPath: obsolete.path) {
        try FileManager.default.removeItem(at: obsolete)
    }
}

do {
    try run()
} catch {
    FileHandle.standardError.write(Data((error.localizedDescription + "\n").utf8))
    exit(1)
}
