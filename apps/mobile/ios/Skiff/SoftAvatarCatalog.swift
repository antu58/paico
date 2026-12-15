import Foundation
import UIKit
import ImageIO
import CryptoKit

struct SoftAvatarPulse: Equatable {
    let turn: String
    let state: SoftAvatarState
}

enum SoftAvatarState: Int, CaseIterable {
    case idle, listening, thinking, working, idea, complete

    static func resolve(conversation: Conversation, stream: LiveChatStreams.Entry?, pulse: SoftAvatarPulse?,
                        sending: Bool, backgroundWork: Bool) -> Self {
        if conversation.needs_you { return .listening }
        if let turn = conversation.active_turn_id, !turn.isEmpty {
            if stream?.stream.turn_id == turn, stream?.stream.text.isEmpty == false {
                return pulse == SoftAvatarPulse(turn: turn, state: .idea) ? .idea : .working
            }
            return .thinking
        }
        // Completed is an explicit server terminal result, never a mere
        // transition from busy to idle (which can also be a cancellation).
        if pulse?.state == .complete { return .complete }
        if backgroundWork { return .working }
        if sending || conversation.messages.contains(where: { $0.user && $0.status == "sending" }) { return .listening }
        return .idle
    }
}

/// The bundled manifest is the source of geometry, colors and identity.
struct SoftAvatar: Decodable, Equatable {
    let id: String
    let name: String
    let shape: Int
    let color: String
    let shadow: String
    let accent: String
    let blush: String
    let width: Float
    let height: Float
    let irregular: Float
    let png: String
    let png512: String
    var canonicalID: String { "mascot:" + id }

    func colorVector(_ hex: String) -> SIMD4<Float> {
        let rgb = UInt32(hex.dropFirst(), radix: 16) ?? 0
        return SIMD4(Float((rgb >> 16) & 255) / 255, Float((rgb >> 8) & 255) / 255, Float(rgb & 255) / 255, 1)
    }
}

final class SoftAvatarCatalog {
    private struct Manifest: Decodable { let avatars: [SoftAvatar] }
    private struct Mapping: Decodable {
        let defaultId: String
        let ids: [String]
        let legacyToCanonical: [String: String]
    }

    static let shared = SoftAvatarCatalog()
    static let defaultID = "mascot:cloudlet"
    static let ellaID = "mascot:ella"
    let avatars: [SoftAvatar]
    let legacyMapping: [String: String]
    private let root: URL?
    private struct FlatManifest: Decodable {
        struct Background: Decodable { let light, dark: String }
        let backgrounds: [String: Background]
    }
    private let backgrounds: [String: (light: UInt32, dark: UInt32)]

    func background(_ id: String?) -> (light: UInt32, dark: UInt32)? {
        guard let id else { return nil }
        return backgrounds[legacyMapping[id] ?? id]
    }

    private let flatRoot: URL?
    private let byID: [String: SoftAvatar]
    private let images = NSCache<NSString, UIImage>()

    init(bundle: Bundle = .main) {
        let root = bundle.resourceURL?.appendingPathComponent("SoftAvatars", isDirectory: true)
        self.root = root
        self.flatRoot = bundle.resourceURL?.appendingPathComponent("FlatAvatars", isDirectory: true)
        let flat = flatRoot.flatMap { try? Data(contentsOf: $0.appendingPathComponent("manifest.json")) }
            .flatMap { try? JSONDecoder().decode(FlatManifest.self, from: $0) }
        backgrounds = flat?.backgrounds.compactMapValues { pair in
            guard let light = UInt32(pair.light.dropFirst(), radix: 16),
                  let dark = UInt32(pair.dark.dropFirst(), radix: 16) else { return nil }
            return (light, dark)
        } ?? [:]
        let manifest = root.flatMap { try? Data(contentsOf: $0.appendingPathComponent("manifest.json")) }
            .flatMap { try? JSONDecoder().decode(Manifest.self, from: $0) }
        let mapping = root.flatMap { try? Data(contentsOf: $0.appendingPathComponent("legacy-mapping.json")) }
            .flatMap { try? JSONDecoder().decode(Mapping.self, from: $0) }
        avatars = manifest?.avatars ?? []
        legacyMapping = mapping?.legacyToCanonical ?? [:]
        byID = Dictionary(avatars.map { ($0.canonicalID, $0) }, uniquingKeysWith: { first, _ in first })
        images.totalCostLimit = 32 * 1024 * 1024
    }

    func normalize(_ id: String?, ella: Bool = false) -> String {
        let fallback = ella ? Self.ellaID : Self.defaultID
        guard let id else { return fallback }
        let mapped = legacyMapping[id] ?? id
        return mapped == Self.ellaID || byID[mapped] != nil ? mapped : fallback
    }

    func avatar(_ id: String?) -> SoftAvatar? { byID[normalize(id)] }

    func name(_ id: String) -> String {
        normalize(id) == Self.ellaID ? "艾拉专属 · 品牌云耳" : avatar(id)?.name ?? id
    }

    func data(_ id: String?, highResolution: Bool = false) -> Data? {
        guard let avatar = avatar(id), let root else { return nil }
        return try? Data(contentsOf: root.appendingPathComponent(highResolution ? avatar.png512 : avatar.png))
    }

    // The old paths remain exclusive to the retained Metal renderer. Both
    // collections use the same numbered basenames and canonical IDs.
    func flatData(_ id: String?, highResolution: Bool = false) -> Data? {
        guard let flatRoot else { return nil }
        let name: String
        if normalize(id) == Self.ellaID { name = "00-ella.png" }
        else if let avatar = avatar(id) { name = ((highResolution ? avatar.png512 : avatar.png) as NSString).lastPathComponent }
        else { return nil }
        return try? Data(contentsOf: flatRoot.appendingPathComponent(highResolution ? "png-512" : "png-256").appendingPathComponent(name))
    }

    func image(_ id: String?, highResolution: Bool = false) -> UIImage? {
        cachedImage(id, highResolution: highResolution, flat: false)
    }

    func flatImage(_ id: String?, highResolution: Bool = false) -> UIImage? {
        cachedImage(id, highResolution: highResolution, flat: true)
    }

    private func cachedImage(_ id: String?, highResolution: Bool, flat: Bool) -> UIImage? {
        let key = ((flat ? "flat:" : "soft:") + normalize(id) + (highResolution ? ":512" : ":256")) as NSString
        if let image = images.object(forKey: key) { return image }
        guard let data = flat ? flatData(id, highResolution: highResolution) : data(id, highResolution: highResolution),
              let source = CGImageSourceCreateWithData(data as CFData, nil),
              let decoded = CGImageSourceCreateImageAtIndex(source, 0, [kCGImageSourceShouldCacheImmediately: true] as CFDictionary) else {
            return highResolution ? cachedImage(id, highResolution: false, flat: flat) : nil
        }
        let image = UIImage(cgImage: decoded)
        images.setObject(image, forKey: key, cost: (highResolution ? 512 * 512 : 256 * 256) * 4)
        return image
    }

    /// Local choices are available offline. The server assigns its file ID on save.
    lazy var assets: [AvatarAsset] = {
        ([Self.ellaID] + avatars.map(\.canonicalID)).compactMap { id in
            guard let bytes = flatData(id) else { return nil }
            let digest = SHA256.hash(data: bytes).map { String(format: "%02x", $0) }.joined()
            return AvatarAsset(id: id, file_id: id,
                               filename: id.dropFirst(7) + "-" + digest + ".png", protected: false,
                               exclusive_to: id == Self.ellaID ? "ella" : nil)
        }
    }()

    func choices(ella: Bool, pool: [AvatarAsset] = []) -> [AvatarAsset] {
        let remote = Dictionary(pool.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        return assets.filter { ella || $0.id != Self.ellaID }.map { remote[$0.id] ?? $0 }
    }
}
