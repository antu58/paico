import Foundation
import ImageIO
import UniformTypeIdentifiers

struct MessageResource: Codable, Equatable {
    enum Kind: String, Codable { case files, artifact, transfer }
    enum Action: String { case confirm, cancel, retry }
    enum Status: String, Codable { case pending, running, completed, failed, partial, canceled, cleared }

    struct Item: Codable, Equatable {
        let id, node_id, device_name: String?
        let version: Int?
        let name, mime_type: String
        let size_bytes: Int64
        let bytes_done: Int64?
        let status: Status?
        let error_code: String?
        let retryable: Bool?
        var canvas: CanvasMarker? = nil
        var timeline: MediaTimeline? = nil
        var preview_kind: String? = nil

        var canRetry: Bool {
            retryable == true && (status == .failed || status == .canceled)
                && error_code != "SOURCE_RETAINED" && error_code != "DELIVERY_UNKNOWN"
        }
        var key: String { version.map(String.init) ?? id ?? "" }
        var suffix: String {
            if let version { return "/versions/\(version)" }
            return "/files/" + HTTPClient.segment(key)
        }
    }

    let schema, rev: Int
    let id, title: String
    let kind: Kind
    let items, versions: [Item]?
    let operation, target_node_id, target_name: String?
    let status: Status?

    private var retired: Int {
        (items ?? versions ?? []).filter { $0.status == .cleared }.count + (status == .cleared ? 1 : 0)
    }

    func supersedes(_ old: MessageResource?) -> Bool {
        guard let old else { return true }
        return rev > old.rev || rev == old.rev && retired > old.retired
    }

    private static func safeID(_ id: String) -> Bool {
        !id.isEmpty && id != "." && id != ".." && id.rangeOfCharacter(from:
            CharacterSet(charactersIn: "/\\%?#").union(.controlCharacters)) == nil
    }

    func valid(for messageID: String) -> Bool {
        guard schema == 1, rev > 0, id == messageID, Self.safeID(id) else { return false }
        if kind == .artifact {
            guard items == nil, let versions, !versions.isEmpty else { return false }
            var previous = 0
            for item in versions {
                guard item.id == nil, let v = item.version, v > previous, !item.name.isEmpty, item.size_bytes >= 0 else { return false }
                previous = v
            }
            return true
        }
        guard versions == nil, let items, !items.isEmpty, Set(items.map(\.key)).count == items.count else { return false }
        for item in items {
            guard item.version == nil, Self.safeID(item.key), item.node_id?.isEmpty == false,
                  item.device_name?.isEmpty == false, !item.name.isEmpty, item.size_bytes >= 0 else { return false }
            if kind == .transfer {
                guard item.status != nil, item.status != .partial, item.status != .cleared, item.node_id != target_node_id,
                      (0...item.size_bytes).contains(item.bytes_done ?? 0) else { return false }
            }
        }
        return kind == .files || (status != nil && status != .cleared && ["move", "copy"].contains(operation)
            && target_node_id?.isEmpty == false && target_name?.isEmpty == false)
    }

    var visibleItems: [Item] {
        let rows = items ?? []
        if kind == .files { return rows.filter { $0.status != .cleared } }
        return kind == .transfer && status == .pending ? rows.filter { $0.status == .pending } : rows
    }

    var actions: [Action] {
        guard kind == .transfer else { return [] }
        switch status {
        case .pending: return visibleItems.isEmpty ? [.cancel] : [.confirm, .cancel]
        case .running: return [.cancel]
        case .failed, .partial, .canceled: return visibleItems.contains(where: \.canRetry) ? [.retry] : []
        default: return []
        }
    }

    var path: String { "/api/v1/message-resources/" + HTTPClient.segment(id) }
}

// A malformed optional card must not reject its message or the enclosing workspace.
extension KeyedDecodingContainer {
    func decodeIfPresent(_ type: MediaTimeline.Type, forKey key: Key) -> MediaTimeline? {
        try? decode(type, forKey: key)
    }

    func decodeIfPresent(_ type: [MessageResource].Type, forKey key: Key) -> [MessageResource]? {
        try? decode(type, forKey: key)
    }

    func decodeIfPresent(_ type: MessageResource.Type, forKey key: Key) -> MessageResource? {
        try? decode(type, forKey: key)
    }
}

struct MessageResult: Equatable {
    let card: MessageResource
    let item: MessageResource.Item
}

extension ChatMessage {
    private var linkedItems: [MessageResult] {
        guard role == "assistant", status == "sent", interrupted != true, let resource_links else { return [] }
        var links = [MessageResult]()
        for card in resource_links where card.kind != .transfer && card.valid(for: card.id) && card.status != .cleared {
            for item in card.versions?.last.map({ [$0] }) ?? card.visibleItems where item.status != .cleared {
                links.append(MessageResult(card: card, item: item))
            }
        }
        return links
    }

    var results: [String: MessageResult] {
        linkedItems.reduce(into: [:]) { $0[$1.card.path + $1.item.suffix] = $1 }
    }

    var resultImages: [MessageResult] {
        linkedItems.filter { $0.card.kind == .files && $0.item.previewKind() == .image }
    }

    var resource: MessageResource? {
        guard role == "assistant", let card = resource_card, card.valid(for: id) else { return nil }
        return card
    }
}

extension Array where Element == ChatMessage {
    func mergingResources(from current: [ChatMessage], keepingRows: Bool = false) -> [ChatMessage] {
        var latest = [String: MessageResource]()
        for rows in [current, self] {
            for message in rows where message.resource_card != nil {
                if let card = message.resource, card.supersedes(latest[card.id]) {
                    latest[card.id] = card
                }
            }
        }
        let rows = keepingRows ? current : self
        guard !latest.isEmpty else { return rows }
        var original = [String: String]()
        for message in current where latest[message.id] != nil && message.role == "assistant" && !message.content.isEmpty {
            original[message.id] = message.content
        }
        var result = [ChatMessage]()
        var positions = [String: Int]()
        for var row in rows {
            if row.role == "assistant", let card = latest[row.id] {
                if let index = positions[row.id] {
                    if result[index].content.isEmpty { result[index].content = row.content }
                    continue
                }
                if row.content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    row.content = original[row.id] ?? row.content
                }
                row.resource_card = card
                positions[row.id] = result.count
            }
            result.append(row)
        }
        return result
    }
}

enum ResourcePreview {
    case source(String)
    case image(CGImage)

    init(data: Data) throws {
        guard data.count <= 1_048_576 else { throw SkiffError.http(413, "TOO_LARGE") }
        if data.starts(with: [137,80,78,71,13,10,26,10]) || data.starts(with: [255,216,255]) {
            guard let source = CGImageSourceCreateWithData(data as CFData, nil),
                  let type = CGImageSourceGetType(source) as String?,
                  [UTType.png.identifier, UTType.jpeg.identifier].contains(type),
                  let info = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
                  let w = info[kCGImagePropertyPixelWidth] as? Int, let h = info[kCGImagePropertyPixelHeight] as? Int,
                  (1...4096).contains(w), (1...4096).contains(h),
                  let image = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                      kCGImageSourceCreateThumbnailFromImageAlways: true,
                      kCGImageSourceCreateThumbnailWithTransform: true,
                      kCGImageSourceThumbnailMaxPixelSize: 1280
                  ] as CFDictionary) else { throw SkiffError.http(415, "UNSUPPORTED") }
            self = .image(image)
        } else {
            guard !data.contains(0), !data.starts(with: "%PDF-".utf8), let text = String(data: data, encoding: .utf8)
            else { throw SkiffError.http(415, "UNSUPPORTED") }
            self = .source(text)
        }
    }
}

extension MessageResource.Item {
    // Only a single leaf name may enter the folder explicitly chosen by the user.
    func save(_ data: Data, in folder: URL) throws {
        guard size_bytes == data.count else { throw SkiffError.http(0, "INTERRUPTED") }
        try saveDownload(data, as: name, in: folder)
    }
}

func saveDownload(_ data: Data, as name: String, in folder: URL) throws {
    let delimiters = CharacterSet(charactersIn: "/\\:").union(.controlCharacters)
    let clean = name.components(separatedBy: delimiters).joined(separator: "_")
        .trimmingCharacters(in: .whitespacesAndNewlines.union(CharacterSet(charactersIn: ".")))
    let ext = (clean as NSString).pathExtension
    let suffix = ext.isEmpty || ext.utf8.count > 32 ? "" : "." + ext
    var base = suffix.isEmpty ? clean : String(clean.dropLast(suffix.count))
    if base.utf8.count > 200 { base = String(decoding: base.utf8.prefix(197), as: UTF8.self) }
    if base.isEmpty { base = "File" }
    for n in 0...999 {
        try Task.checkCancellation()
        let leaf = base + (n == 0 ? "" : " (\(n))") + suffix
        let file = folder.appendingPathComponent(leaf, isDirectory: false)
        do {
            try data.write(to: file, options: .withoutOverwriting)
            return
        } catch CocoaError.fileWriteFileExists { continue }
    }
    throw SkiffError.storage
}
