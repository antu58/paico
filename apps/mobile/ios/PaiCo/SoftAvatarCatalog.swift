import Foundation
import UIKit
import ImageIO

final class SoftAvatarCatalog {
    private struct FlatAvatar: Decodable {
        let id, name, nameEn, group, color, png256, png512: String
        let ornament: Int
        var canonicalID: String { "mascot:" + id }
    }
    private struct FlatManifest: Decodable {
        struct File: Decodable { let sha256: String }
        let files: [String: File]
        let avatars, retiredAvatars: [FlatAvatar]
        let exclusiveAvatar: FlatAvatar
        let paiScale, headphoneScale: CGFloat
    }
    private struct Mapping: Decodable {
        let legacyToCanonical: [String: String]
    }

    static let shared = SoftAvatarCatalog()
    static let defaultID = "mascot:cloudlet"
    static let ellaID = "mascot:ella"
    let legacyMapping: [String: String]
    private let flatRoot: URL?
    private let flatByID: [String: FlatAvatar]
    let assets: [AvatarAsset]
    private let paiScale, headphoneScale: CGFloat
    private let images = NSCache<NSString, UIImage>()

    init(bundle: Bundle = .main) {
        let root = bundle.resourceURL?.appendingPathComponent("SoftAvatars", isDirectory: true)
        let flatRoot = bundle.resourceURL?.appendingPathComponent("FlatAvatars", isDirectory: true)
        self.flatRoot = flatRoot
        let flat = flatRoot.flatMap { try? Data(contentsOf: $0.appendingPathComponent("manifest.json")) }
            .flatMap { try? JSONDecoder().decode(FlatManifest.self, from: $0) }
        let choices = flat.map { [$0.exclusiveAvatar] + $0.avatars } ?? []
        assets = choices.compactMap { item in
            guard let digest = flat?.files[item.png256]?.sha256 else { return nil }
            return AvatarAsset(id: item.canonicalID, file_id: item.canonicalID,
                               filename: item.id + "-" + digest + ".png", protected: false,
                               exclusive_to: item.canonicalID == Self.ellaID ? "ella" : nil)
        }
        flatByID = Dictionary(uniqueKeysWithValues: (choices + (flat?.retiredAvatars ?? [])).map { ($0.canonicalID, $0) })
        paiScale = flat?.paiScale ?? 1
        headphoneScale = flat?.headphoneScale ?? paiScale
        let mapping = root.flatMap { try? Data(contentsOf: $0.appendingPathComponent("legacy-mapping.json")) }
            .flatMap { try? JSONDecoder().decode(Mapping.self, from: $0) }
        legacyMapping = mapping?.legacyToCanonical ?? [:]
        images.totalCostLimit = 32 * 1024 * 1024
    }

    private func preset(_ id: String?, filename: String?) -> FlatAvatar? {
        if let id, let item = flatByID[legacyMapping[id] ?? id] { return item }
        // Old snapshots can carry just a content-addressed filename. Never display those bytes.
        guard let filename, BotAvatarCache.validFilename(filename), let dash = filename.lastIndex(of: "-") else { return nil }
        let key = "mascot:" + filename[..<dash]
        return flatByID[legacyMapping[key] ?? key]
    }

    func normalize(_ id: String?, ella: Bool = false, filename: String? = nil) -> String {
        preset(id, filename: filename)?.canonicalID ?? (ella ? Self.ellaID : Self.defaultID)
    }

    func animation(for bot: Bot, activity: HeaderMotion) -> PortraitMotion? {
        guard let item = preset(bot.avatar, filename: bot.avatar_filename),
              item.canonicalID != Self.ellaID || bot.protected,
              let rgb = Int(item.color.dropFirst(), radix: 16) else { return nil }
        return .init(action: activity, rgb: rgb, ornament: item.ornament)
    }

    func name(_ id: String, chinese: Bool = true) -> String {
        guard let item = flatByID[normalize(id)] else { return id }
        return chinese ? item.name : item.nameEn
    }

    func hasOrnament(_ id: String) -> Bool { (flatByID[normalize(id)]?.ornament ?? 0) > 0 }

    func isPai(_ id: String) -> Bool { flatByID[id]?.group == "pai" }

    func transparentScale(_ id: String?) -> CGFloat {
        if let id, id.hasPrefix("jelly:") {
            return id.split(separator: ":", maxSplits: 4).dropFirst(3).first == "1" ? headphoneScale : paiScale
        }
        return flatByID[normalize(id)]?.ornament == 1 ? headphoneScale : paiScale
    }

    func data(_ id: String?, highResolution: Bool = false) -> Data? {
        guard let flatRoot, let avatar = flatByID[normalize(id)] else { return nil }
        return try? Data(contentsOf: flatRoot.appendingPathComponent(highResolution ? avatar.png512 : avatar.png256))
    }

    private func thumbnail(_ id: String) -> UIImage? {
        guard let url = flatRoot?.appendingPathComponent("fallback.json"),
              let bytes = try? Data(contentsOf: url),
              let entries = try? JSONDecoder().decode([String: String].self, from: bytes),
              let encoded = entries[id]?.split(separator: ",").last,
              let data = Data(base64Encoded: String(encoded)) else { return nil }
        return UIImage(data: data)
    }

    func image(_ id: String?, highResolution: Bool = false) -> UIImage? {
        let id = normalize(id)
        let key = (id + (highResolution ? ":512" : ":256")) as NSString
        if let image = images.object(forKey: key) { return image }
        func png(_ large: Bool) -> UIImage? {
            guard let data = data(id, highResolution: large),
                  let source = CGImageSourceCreateWithData(data as CFData, nil),
                  let image = CGImageSourceCreateImageAtIndex(source, 0, [kCGImageSourceShouldCacheImmediately: true] as CFDictionary)
            else { return nil }
            return UIImage(cgImage: image)
        }
        guard let image = png(highResolution) ?? png(!highResolution) ?? thumbnail(id) ?? UIImage(named: "first-pai")
        else { return nil }
        images.setObject(image, forKey: key, cost: Int(image.size.width * image.size.height) * 4)
        return image
    }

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
    func animation(for activity: HeaderMotion) -> PortraitMotion? {
        guard let avatar, JellyPhoto.image(avatar, ella: protected) != nil else {
            return SoftAvatarCatalog.shared.animation(for: self, activity: activity)
        }
        let fields = avatar.split(separator: ":", maxSplits: 6)
        guard let rgb = Int(fields[2], radix: 16), let ornament = Int(fields[3]),
              let yaw = Int(fields[4]), let tilt = Int(fields[5]) else { return nil }
        return .init(action: activity, rgb: rgb, ornament: ornament, camera: [yaw, tilt])
    }
}

extension AppState {
    func headerMotion(for bot: String) -> HeaderMotion {
        let owner = workspace.account?.user_id ?? hosts?.account?.userID
        func matches(_ chat: Conversation) -> Bool {
            chat.botID == bot && chat.deleting_at == nil && (chat.user_id == nil || chat.user_id == owner)
        }
        // A collaboration can precede hydration of its session. A known mismatch always wins.
        func accepts(_ id: String?) -> Bool {
            guard let id, let chat = conversations.first(where: { $0.id == id }) else { return true }
            return matches(chat)
        }
        if workspace.schedules.contains(where: {
            $0.running && $0.executor_bot_id == bot && ($0.user_id.isEmpty || $0.user_id == owner) && accepts($0.session_id)
        }) || workspace.collaborations.contains(where: {
            $0.executing && (($0.from_bot_id == bot && $0.expectsReply && accepts($0.origin_session_id)) ||
                             ($0.to_bot_id == bot && accepts($0.target_session_id)))
        }) { return .work }
        // Session summaries include waiting_user. Only the remaining count
        // represents execution not yet hydrated as a workspace worker.
        var device = false, thinking = false
        var waiting: [String: Int] = [:]
        for row in workspace.workers where row.active && row.bot_id == bot && (row.user_id == nil || row.user_id == owner) {
            if row.status == "waiting_user" {
                if let id = row.session_id { waiting[id, default: 0] += 1 }
            } else if accepts(row.session_id) {
                device = true
                break
            }
        }
        for chat in conversations where matches(chat) {
            if (chat.runtime_activity?.running_workers ?? 0) > waiting[chat.id, default: 0] { device = true }
            if (chat.runtime_activity?.active_collaborations ?? 0) > 0 { return .work }
            let entry = liveChatStreams.entry(for: chat)
            guard let turn = activeReply(in: chat) else {
                if chat.active_turn_id == nil && entry == nil && chat.runtime_activity?.active_turn == true { thinking = true }
                continue
            }
            let steps = chat.messages.lazy.filter { $0.activity_turn_id == turn }
            if steps.contains(where: { $0.tool_steps?.last?.status == .running }) { return .work }
            // A dispatch can arrive before the worker. Do not promote older
            // narration in that turn to work, or mask another topic's turn.
            if let card = steps.compactMap(\.task_card).last(where: { $0.kind == "request" && $0.to_kind == "device" }) {
                if ["pending", "queued", "running"].contains(card.status),
                   !workspace.workers.contains(where: { $0.id == card.id }) { device = true }
                continue
            }
            if entry?.stream.turn_id == turn && entry?.visible == true { continue }
            if steps.contains(where: {
                $0.tool_steps != nil || ($0.role == "assistant" && $0.task_card == nil && $0.question_card == nil &&
                    $0.execution_route == nil && $0.content.contains { !$0.isWhitespace })
            }) { return .work }
            if entry?.stream.turn_id == turn && entry?.showedBody == true { continue }
            if entry == nil && chat.turn_revision != nil && chat.history_pending != true &&
                !chat.messages.contains(where: { $0.user && $0.turn_id == turn }) { return .work }
            thinking = true
        }
        if thinking { return .ponder }
        return device ? .device : .idle
    }
}
