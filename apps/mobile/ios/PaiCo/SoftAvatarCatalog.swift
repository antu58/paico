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

/// Legacy IDs and filenames still resolve to the same flat portraits.
struct SoftAvatar: Decodable, Equatable {
    let id, png, png512: String
    var canonicalID: String { "mascot:" + id }
}

final class SoftAvatarCatalog {
    private struct Manifest: Decodable { let avatars: [SoftAvatar] }
    private struct FlatAvatar: Decodable {
        let id, name, nameEn, group, png256, png512: String
        let ornament: Int
        var canonicalID: String { "mascot:" + id }
    }
    private struct FlatManifest: Decodable {
        let avatars, retiredAvatars: [FlatAvatar]
        let exclusiveAvatar: FlatAvatar
        let paiScale, headphoneScale: CGFloat
    }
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
    private let flatRoot: URL?
    private let flatByID: [String: FlatAvatar]
    private let choiceIDs: [String]
    private let paiScale, headphoneScale: CGFloat
    private let byID: [String: SoftAvatar]
    private let images = NSCache<NSString, UIImage>()

    init(bundle: Bundle = .main) {
        let root = bundle.resourceURL?.appendingPathComponent("SoftAvatars", isDirectory: true)
        self.root = root
        let flatRoot = bundle.resourceURL?.appendingPathComponent("FlatAvatars", isDirectory: true)
        self.flatRoot = flatRoot
        let flat = flatRoot.flatMap { try? Data(contentsOf: $0.appendingPathComponent("manifest.json")) }
            .flatMap { try? JSONDecoder().decode(FlatManifest.self, from: $0) }
        let choices = flat.map { [$0.exclusiveAvatar] + $0.avatars } ?? []
        choiceIDs = choices.map(\.canonicalID)
        flatByID = Dictionary(uniqueKeysWithValues: (choices + (flat?.retiredAvatars ?? [])).map { ($0.canonicalID, $0) })
        paiScale = flat?.paiScale ?? 1
        headphoneScale = flat?.headphoneScale ?? paiScale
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
        return flatByID[mapped] != nil ? mapped : fallback
    }

    func avatar(_ id: String?) -> SoftAvatar? { byID[normalize(id)] }

    func name(_ id: String, chinese: Bool = true) -> String {
        guard let item = flatByID[normalize(id)] else { return id }
        return chinese ? item.name : item.nameEn
    }

    func hasOrnament(_ id: String) -> Bool { (flatByID[normalize(id)]?.ornament ?? 0) > 0 }

    func data(_ id: String?, highResolution: Bool = false) -> Data? {
        guard let avatar = avatar(id), let root else { return nil }
        return try? Data(contentsOf: root.appendingPathComponent(highResolution ? avatar.png512 : avatar.png))
    }

    func isPai(_ id: String) -> Bool { flatByID[id]?.group == "pai" }

    func transparentScale(_ id: String?) -> CGFloat {
        if let id, id.hasPrefix("jelly:") {
            return id.split(separator: ":", maxSplits: 4).dropFirst(3).first == "1" ? headphoneScale : paiScale
        }
        return flatByID[normalize(id)]?.ornament == 1 ? headphoneScale : paiScale
    }

    func flatData(_ id: String?, highResolution: Bool = false) -> Data? {
        guard let flatRoot, let avatar = flatByID[normalize(id)] else { return nil }
        return try? Data(contentsOf: flatRoot.appendingPathComponent(highResolution ? avatar.png512 : avatar.png256))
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
        choiceIDs.compactMap { id in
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

/// Cache by the complete immutable photo, never by a reusable account or member ID.
enum JellyPhoto {
    private static let cache: NSCache<NSString, UIImage> = {
        let value = NSCache<NSString, UIImage>()
        value.countLimit = 96
        return value
    }()

    static func clearCache() { cache.removeAllObjects() }

    static func image(_ value: String?, ella: Bool) -> UIImage? {
        guard let value, value.hasPrefix("jelly:1:"), value.utf8.count <= 49_152,
              ella || !value.hasPrefix("jelly:1:6068DE:") else { return nil }
        if let image = cache.object(forKey: value as NSString) { return image }
        let fields = value.split(separator: ":", maxSplits: 6, omittingEmptySubsequences: false)
        guard fields.count == 7, fields[2].utf8.count == 6,
              fields[2].utf8.allSatisfy({ (48...57).contains($0) || (65...70).contains($0) }),
              fields[3].count == 1, let ornament = Int(fields[3]), (0...8).contains(ornament),
              let yaw = Int(fields[4]), (-18000...18000).contains(yaw),
              let tilt = Int(fields[5]), (-9000...9000).contains(tilt),
              let data = Data(base64Encoded: String(fields[6])),
              data.starts(with: [137, 80, 78, 71, 13, 10, 26, 10]),
              data.suffix(12).elementsEqual([0, 0, 0, 0, 73, 69, 78, 68, 174, 66, 96, 130]),
              let source = CGImageSourceCreateWithData(data as CFData, nil), CGImageSourceGetCount(source) == 1,
              let facts = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              facts[kCGImagePropertyPixelWidth] as? Int == 128, facts[kCGImagePropertyPixelHeight] as? Int == 128,
              let decoded = CGImageSourceCreateImageAtIndex(source, 0, [kCGImageSourceShouldCacheImmediately: true] as CFDictionary),
              CGImageSourceGetStatusAtIndex(source, 0) == .statusComplete else { return nil }
        let image = UIImage(cgImage: decoded)
        cache.setObject(image, forKey: value as NSString)
        return image
    }
}

extension Bot {
    func animation(for activity: HeaderMotion) -> HeaderMotion? {
        if protected && avatar == SoftAvatarCatalog.ellaID { return activity }
        guard let avatar, JellyPhoto.image(avatar, ella: protected) != nil else { return nil }
        if avatar.hasPrefix("jelly:1:6068DE:0:-3300:-1600:") { return activity }
        guard activity == .work else { return nil }
        let fields = avatar.split(separator: ":", maxSplits: 4)
        guard let rgb = Int(fields[2], radix: 16), let ornament = Int(fields[3]) else { return nil }
        return .customWork(rgb: rgb, ornament: ornament)
    }
}

enum HeaderMotion: Hashable {
    case idle, ponder, work, customWork(rgb: Int, ornament: Int)

    var resource: String {
        switch self {
        case .idle: "nap"
        case .ponder: "ponder"
        case .work: "work"
        case .customWork(_, let ornament): "work-\(ornament)"
        }
    }
}

extension AppState {
    func headerMotion(for bot: String) -> HeaderMotion {
        let owner = workspace.account?.user_id ?? hosts?.account?.userID
        func matches(_ chat: Conversation) -> Bool {
            chat.botID == bot && chat.deleting_at == nil && (chat.user_id == nil || chat.user_id == owner)
        }
        func owns(_ worker: Worker) -> Bool {
            worker.bot_id == bot && (worker.user_id == nil || worker.user_id == owner)
        }
        // Active work can precede hydration of its session. An explicit mismatch always wins.
        func accepts(_ id: String?) -> Bool {
            guard let id, let chat = conversations.first(where: { $0.id == id }) else { return true }
            return matches(chat)
        }
        if workspace.workers.contains(where: {
            owns($0) && ($0.status == "running" || $0.status == "queued") && accepts($0.session_id)
        }) || workspace.collaborations.contains(where: {
            $0.executing && (($0.from_bot_id == bot && $0.expectsReply && accepts($0.origin_session_id)) ||
                             ($0.to_bot_id == bot && accepts($0.target_session_id)))
        }) { return .work }
        var thinking = false
        for chat in conversations where matches(chat) {
            if (chat.runtime_activity?.active_collaborations ?? 0) > 0 { return .work }
            if let workers = chat.runtime_activity?.running_workers, workers > 0 {
                // SessionActivitySQL also counts devices waiting for a decision.
                let waiting = workspace.workers.lazy.filter {
                    owns($0) && $0.session_id == chat.id && $0.status == "waiting_user"
                }.count
                if workers > waiting { return .work }
            }
            if chat.runtime_activity?.active_turn == true || activeReply(in: chat) != nil { thinking = true }
        }
        return thinking ? .ponder : .idle
    }
}

// The decoder belongs to one visible clip. Cache thumbnails, not hundreds of full RGBA frames.
actor HeaderFrames {
    struct Frame {
        let image: CGImage
        let delay: Duration
    }
    nonisolated let count: Int
    private let source: CGImageSource
    private let motion: HeaderMotion
    private var frames: [Int: Frame] = [:]
    private var sheet: CGImage?

    init?(_ motion: HeaderMotion) {
        guard let url = Bundle.main.url(forResource: motion.resource, withExtension: "webp", subdirectory: "motion"),
              let source = CGImageSourceCreateWithURL(url as CFURL, [kCGImageSourceShouldCache: false] as CFDictionary) else { return nil }
        self.motion = motion
        self.source = source
        if case .customWork = motion {
            guard CGImageSourceGetCount(source) == 1 else { return nil }
            count = 48
        } else {
            count = CGImageSourceGetCount(source)
            guard count > 1 else { return nil }
        }
    }

    // Tint one lossless sheet off the main thread. G is body shading, B is the highlight.
    // CGContext premultiplies both channels by alpha, so the result must be capped at alpha too.
    private func tint(_ rgb: Int) -> CGImage? {
        guard let image = CGImageSourceCreateImageAtIndex(source, 0, nil), image.width == 864, image.height == 432,
              let space = CGColorSpace(name: CGColorSpace.sRGB),
              let context = CGContext(data: nil, width: image.width, height: image.height, bitsPerComponent: 8,
                                      bytesPerRow: image.width * 4, space: space, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue),
              let bytes = context.data?.assumingMemoryBound(to: UInt8.self) else { return nil }
        context.draw(image, in: CGRect(x: 0, y: 0, width: image.width, height: image.height))
        let color = [rgb >> 16, rgb >> 8 & 255, rgb & 255]
        for y in 0..<image.height {
            if Task.isCancelled { return nil }
            let row = bytes.advanced(by: y * context.bytesPerRow)
            for i in stride(from: 0, to: context.bytesPerRow, by: 4) where row[i] == 0 && row[i + 3] != 0 {
                let shade = Int(row[i + 1]), highlight = Int(row[i + 2]), alpha = Int(row[i + 3])
                for c in 0..<3 {
                    row[i+c] = UInt8(min(alpha, (color[c] * shade + 64) / 128 + highlight))
                }
            }
        }
        return context.makeImage()
    }

    func frame(_ index: Int) -> Frame? {
        guard (0..<count).contains(index) else { return nil }
        if let cached = frames[index] { return cached }
        if case .customWork(let rgb, _) = motion {
            if sheet == nil { sheet = tint(rgb) }
            let rect = CGRect(x: index % 8 * 108, y: index / 8 * 72, width: 108, height: 72)
            guard let image = sheet?.cropping(to: rect) else { return nil }
            let frame = Frame(image: image, delay: .seconds(1.0 / 12))
            frames[index] = frame
            return frame
        }
        guard let image = CGImageSourceCreateThumbnailAtIndex(source, index, [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceThumbnailMaxPixelSize: 144,
            kCGImageSourceShouldCacheImmediately: true
        ] as CFDictionary) else { return nil }
        let properties = CGImageSourceCopyPropertiesAtIndex(source, index, nil) as? [CFString: Any]
        let webp = properties?[kCGImagePropertyWebPDictionary] as? [CFString: Any]
        let delay = webp?[kCGImagePropertyWebPUnclampedDelayTime] as? Double ?? 1 / 24
        let result = Frame(image: image, delay: .seconds(max(0.03, delay)))
        frames[index] = result
        return result
    }

    func play(_ show: @MainActor (CGImage) -> Void) async {
        var deadline = ContinuousClock.now
        repeat {
            for index in 0..<count {
                guard !Task.isCancelled, let next = frame(index) else { return }
                await show(next.image)
                deadline = max(.now, deadline) + next.delay
                do { try await Task.sleep(until: deadline, clock: .continuous) } catch { return }
            }
        } while motion != .idle
    }
}
