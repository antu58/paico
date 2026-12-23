import Foundation
import ImageIO
import CryptoKit
import UIKit

/// Only image bytes are retained; neither tickets nor their URLs enter this cache.
actor BotAvatarCache {
    let directory: URL
    private let memory = NSCache<NSString, NSData>()
    private var pending: [String: Task<Data, Error>] = [:]

    init(directory: URL = SkiffStorage.current.cachesDirectory
        .appendingPathComponent("SkiffBotAvatars", isDirectory: true)) {
        self.directory = directory
        memory.totalCostLimit = 12 * 1024 * 1024
    }

    static let maximumBytes = 262_144
    static func validFilename(_ filename: String) -> Bool {
        filename.utf8.count <= 255 &&
            (filename.range(of: #"^[a-z0-9]+(?:-[a-z0-9]+)*-[a-f0-9]{64}\.png\z"#, options: .regularExpression) != nil ||
             filename.range(of: #"^[A-Z][0-9]+-[a-f0-9]{64}\.webp\z"#, options: .regularExpression) != nil)
    }
    static func mimeType(for filename: String) -> String? {
        guard validFilename(filename) else { return nil }
        return filename.hasSuffix(".png") ? "image/png" : "image/webp"
    }
    static func validImage(_ data: Data, filename: String) -> Bool {
        guard let mime = mimeType(for: filename), data.count <= maximumBytes else { return false }
        if mime == "image/png" {
            guard data.starts(with: [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]) else { return false }
        } else {
            guard data.count >= 12, data.prefix(4) == Data("RIFF".utf8),
                  data.dropFirst(8).prefix(4) == Data("WEBP".utf8) else { return false }
        }
        let digest = filename.split(separator: ".").first?.split(separator: "-").last.map(String.init)
        guard SHA256.hash(data: data).map({ String(format: "%02x", $0) }).joined() == digest,
              let source = CGImageSourceCreateWithData(data as CFData, nil),
              let image = CGImageSourceCreateImageAtIndex(source, 0, nil) else { return false }
        return image.width > 0 && image.height > 0
    }

    func data(filename: String, download: @escaping @Sendable () async throws -> Data) async throws -> Data {
        guard Self.validFilename(filename) else { throw SkiffError.invalidInput }
        if let cached = memory.object(forKey: filename as NSString) { return cached as Data }
        let file = directory.appendingPathComponent(filename, isDirectory: false)
        if let bytes = try? Data(contentsOf: file), Self.validImage(bytes, filename: filename) {
            memory.setObject(bytes as NSData, forKey: filename as NSString, cost: bytes.count)
            return bytes
        }
        if let task = pending[filename] { return try await task.value }
        let task = Task<Data, Error> {
            let bytes = try await download()
            guard Self.validImage(bytes, filename: filename) else { throw SkiffError.invalidResponse }
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            try bytes.write(to: file, options: .atomic)
            return bytes
        }
        pending[filename] = task
        defer { pending[filename] = nil }
        let bytes = try await task.value
        memory.setObject(bytes as NSData, forKey: filename as NSString, cost: bytes.count)
        return bytes
    }
}

/// Private disk + memory cache for user custom avatars, keyed strictly by (userID, sha256).
/// Cache hits read directly from disk with zero network requests. Replacing or removing an
/// avatar evicts stale fingerprint files immediately; logout wipes the entire directory.
actor UserAvatarCache {
    let directory: URL
    private let memory = NSCache<NSString, NSData>()
    private var memoryKeys: Set<String> = []
    private var pending: [String: Task<Data, Error>] = [:]

    init(directory: URL = SkiffStorage.current.cachesDirectory
        .appendingPathComponent("UserAvatars", isDirectory: true)) {
        self.directory = directory
        memory.totalCostLimit = 8 * 1024 * 1024
    }

    static let maximumUploadBytes = 2 * 1024 * 1024
    static let maximumResponseBytes = 512 * 1024
    static let maximumCacheBytes = 2 * 1024 * 1024
    static let maximumUploadDimension = 512

    static func validUserID(_ userID: String) -> Bool {
        userID.range(of: #"^[A-Za-z0-9_-]{1,128}\z"#, options: .regularExpression) != nil
    }

    static func validSHA256(_ sha256: String) -> Bool {
        sha256.range(of: #"^[a-f0-9]{64}\z"#, options: .regularExpression) != nil
    }

    static func validAvatarPath(_ path: String, userID: String, sha256: String) -> Bool {
        validUserID(userID) && validSHA256(sha256) && path == "/api/v1/users/\(userID)/avatar/\(sha256)"
    }

    static func sha256Hex(_ data: Data) -> String {
        SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
    }

    static func validRasterBytes(_ data: Data, maxBytes: Int = maximumCacheBytes) -> Bool {
        guard data.count >= 8, data.count <= maxBytes else { return false }
        let isPNG = data.starts(with: [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])
        let isJPEG = data.count >= 3 && data.starts(with: [0xff, 0xd8, 0xff])
        let isWebP = data.count >= 12 &&
            data.prefix(4) == Data("RIFF".utf8) &&
            data.dropFirst(8).prefix(4) == Data("WEBP".utf8)
        guard isPNG || isJPEG || isWebP else { return false }
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
              let image = CGImageSourceCreateImageAtIndex(source, 0, nil) else { return false }
        return image.width > 0 && image.height > 0
    }

    static func validImage(_ data: Data, expectedSHA256: String, maxBytes: Int = maximumCacheBytes) -> Bool {
        validSHA256(expectedSHA256) &&
            validRasterBytes(data, maxBytes: maxBytes) &&
            sha256Hex(data) == expectedSHA256
    }

    nonisolated func userDirectory(for userID: String) -> URL {
        directory.appendingPathComponent(userID, isDirectory: true)
    }

    nonisolated func fileURL(userID: String, sha256: String) -> URL {
        userDirectory(for: userID).appendingPathComponent("\(sha256).png", isDirectory: false)
    }

    func data(userID: String, sha256: String, url: String,
              download: @escaping @Sendable () async throws -> Data) async throws -> Data {
        guard Self.validAvatarPath(url, userID: userID, sha256: sha256) else { throw SkiffError.invalidInput }
        let key = "\(userID):\(sha256)"
        if let cached = memory.object(forKey: key as NSString) { return cached as Data }
        let file = fileURL(userID: userID, sha256: sha256)
        if let bytes = try? Data(contentsOf: file), Self.validImage(bytes, expectedSHA256: sha256) {
            storeMemory(bytes, forKey: key)
            return bytes
        }
        if let task = pending[key] { return try await task.value }
        let dir = userDirectory(for: userID)
        let task = Task<Data, Error> {
            let bytes = try await download()
            try Task.checkCancellation()
            guard Self.validImage(bytes, expectedSHA256: sha256) else { throw SkiffError.invalidResponse }
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            try bytes.write(to: file, options: .atomic)
            return bytes
        }
        pending[key] = task
        defer { if pending[key] == task { pending[key] = nil } }
        let bytes = try await task.value
        guard !task.isCancelled else { throw CancellationError() }
        pruneUser(userID, keeping: sha256)
        storeMemory(bytes, forKey: key)
        return bytes
    }

    func reconcile(userID: String, currentSHA256: String?) {
        guard Self.validUserID(userID) else { return }
        let keep = currentSHA256.flatMap { Self.validSHA256($0) ? $0 : nil }
        pruneUser(userID, keeping: keep)
    }

    func clearAll() {
        for task in pending.values { task.cancel() }
        pending.removeAll()
        memory.removeAllObjects()
        memoryKeys.removeAll()
        try? FileManager.default.removeItem(at: directory)
    }

    private func storeMemory(_ bytes: Data, forKey key: String) {
        memory.setObject(bytes as NSData, forKey: key as NSString, cost: bytes.count)
        memoryKeys.insert(key)
    }

    private func pruneUser(_ userID: String, keeping sha256: String?) {
        let prefix = "\(userID):"
        let keepKey = sha256.map { "\(userID):\($0)" }
        for key in memoryKeys where key.hasPrefix(prefix) && key != keepKey {
            memory.removeObject(forKey: key as NSString)
            memoryKeys.remove(key)
        }
        let dir = userDirectory(for: userID)
        let fm = FileManager.default
        guard fm.fileExists(atPath: dir.path) else { return }
        if let sha256 {
            let keepName = "\(sha256).png"
            if let children = try? fm.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil) {
                for child in children where child.lastPathComponent != keepName {
                    try? fm.removeItem(at: child)
                }
            }
        } else {
            try? fm.removeItem(at: dir)
        }
    }
}

enum UserAvatarImageProcessor {
    struct PreparedUpload: Sendable {
        let data: Data
        let contentType: String
    }

    /// Decodes raw picker data with EXIF orientation applied, center-crops to a square,
    /// scales down (without upscaling) to <= 512px, and encodes PNG (or JPEG fallback <= 2 MiB).
    static func prepareUpload(from rawData: Data, maxDimension: Int = UserAvatarCache.maximumUploadDimension) throws -> PreparedUpload {
        guard !rawData.isEmpty,
              let source = CGImageSourceCreateWithData(rawData as CFData, nil) else {
            throw SkiffError.invalidInput
        }
        let oriented: CGImage
        if let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
           let rawWidth = properties[kCGImagePropertyPixelWidth] as? Int,
           let rawHeight = properties[kCGImagePropertyPixelHeight] as? Int,
           rawWidth > 0, rawHeight > 0 {
            let minSide = min(rawWidth, rawHeight)
            let maxSide = max(rawWidth, rawHeight)
            let targetLongEdge: Int
            if minSide > maxDimension {
                let scaled = Int(ceil(Double(maxDimension) * Double(maxSide) / Double(minSide)))
                targetLongEdge = min(max(scaled, maxDimension), 4096)
            } else {
                targetLongEdge = min(maxSide, 4096)
            }
            let options: [CFString: Any] = [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceShouldCacheImmediately: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceThumbnailMaxPixelSize: targetLongEdge
            ]
            guard let thumb = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else {
                throw SkiffError.invalidInput
            }
            oriented = thumb
        } else {
            let options: [CFString: Any] = [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceThumbnailMaxPixelSize: maxDimension * 2
            ]
            guard let thumb = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else {
                throw SkiffError.invalidInput
            }
            oriented = thumb
        }

        let side = min(oriented.width, oriented.height)
        guard side > 0 else { throw SkiffError.invalidInput }
        let cropRect = CGRect(
            x: (oriented.width - side) / 2,
            y: (oriented.height - side) / 2,
            width: side,
            height: side
        )
        guard let cropped = oriented.cropping(to: cropRect) else {
            throw SkiffError.invalidInput
        }
        let target = min(side, maxDimension)
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = false
        let renderer = UIGraphicsImageRenderer(size: CGSize(width: target, height: target), format: format)
        let rendered = renderer.image { _ in
            UIImage(cgImage: cropped).draw(in: CGRect(x: 0, y: 0, width: target, height: target))
        }
        if let png = rendered.pngData(), png.count >= 8, png.count <= UserAvatarCache.maximumUploadBytes {
            return PreparedUpload(data: png, contentType: "image/png")
        }
        for quality in [CGFloat(0.9), 0.8, 0.7] {
            if let jpeg = rendered.jpegData(compressionQuality: quality),
               jpeg.count >= 8, jpeg.count <= UserAvatarCache.maximumUploadBytes {
                return PreparedUpload(data: jpeg, contentType: "image/jpeg")
            }
        }
        throw SkiffError.invalidInput
    }
}
