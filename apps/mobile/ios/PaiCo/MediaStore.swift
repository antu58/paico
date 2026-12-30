import Foundation
import Observation

struct MediaRef {
    let session: String
    let id: String
    var source: String?

    init(_ session: String, _ id: String, source: String? = nil) {
        self.session = session
        self.id = id
        self.source = source
    }

    init(_ session: String, _ card: MessageResource, _ item: MessageResource.Item) {
        self.init(session, card.id + item.suffix, source: item.node_id)
    }

    var key: String { UserAvatarCache.sha256Hex(Data((session + "\n" + id).utf8)) }
}

// Only small raster images and source HTML can enter this directory. Preview
// streams and files the user chose to save have separate lifetimes.
@MainActor @Observable final class MediaStore {
    private struct Copy: Codable {
        let session: String
        let source: String?
        let scope: String
        let bytes: Int
        var used: Date
    }
    private struct Index: Codable {
        var copies = [String: Copy]()
        var sources: Set<String>?
        var cleared: Date?
        var positions = [String: Int]()
    }
    private let root: URL
    private let limit: Int
    @ObservationIgnored private var directory: URL?
    @ObservationIgnored private var index = Index()
    @ObservationIgnored private var scopes = [String: String]()
    @ObservationIgnored private var revoked = Set<String>()
    private(set) var bytes = 0
    private(set) var generation = 0

    init(directory: URL, limit: Int = 64 << 20) {
        root = directory.appendingPathComponent("ChatMedia", isDirectory: true)
        self.limit = limit
    }

    func bind(account: String, rows: [Conversation], sources: Set<String>) {
        guard !account.isEmpty else { reset(); return }
        let dir = root.appendingPathComponent(UserAvatarCache.sha256Hex(Data(account.utf8)), isDirectory: true)
        if directory != dir {
            if directory != nil { reset() }
            directory = dir
            for other in (try? FileManager.default.contentsOfDirectory(at: root, includingPropertiesForKeys: nil)) ?? []
                where other.lastPathComponent != dir.lastPathComponent { try? FileManager.default.removeItem(at: other) }
            if let data = try? Data(contentsOf: dir.appendingPathComponent("index")),
               let saved = try? JSONDecoder().decode(Index.self, from: data) {
                index = saved
                index.copies = index.copies.filter { key, copy in
                    key.count == 64 && key.allSatisfy(\.isHexDigit) && (1...2 << 20).contains(copy.bytes) &&
                        (try? dir.appendingPathComponent(key).resourceValues(forKeys: [.fileSizeKey]).fileSize) == copy.bytes
                }
                bytes = index.copies.values.reduce(0) { $0 + $1.bytes }
            }
            for url in (try? FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil)) ?? []
                where url.lastPathComponent != "index" && index.copies[url.lastPathComponent] == nil {
                try? FileManager.default.removeItem(at: url)
            }
        }
        let previous = scopes
        scopes = [:]
        for row in rows where row.deleting_at == nil {
            scopes[row.id] = (row.created_at ?? "") + "/" + String(row.history_cleared_through ?? 0)
        }
        var denied = Set<String>()
        for row in rows {
            for message in row.messages {
                for item in message.attachments ?? [] where item.cleared == true || item.deleting == true {
                    denied.insert(MediaRef(row.id, "a/" + item.id).key)
                }
                for card in (message.resource_links ?? []) + [message.resource_card].compactMap({ $0 }) {
                    for item in card.items ?? card.versions ?? [] where item.status == .cleared || card.status == .cleared {
                        denied.insert(MediaRef(row.id, card, item).key)
                    }
                }
            }
        }
        let lost = index.sources?.isSubset(of: sources) == false
        var changed = lost || !denied.isSubset(of: revoked) || previous.contains { scopes[$0.key] != $0.value }
        revoked = denied
        index.sources = sources
        for (key, copy) in index.copies where scopes[copy.session] != copy.scope || denied.contains(key)
                || (copy.source.map { !sources.contains($0) } ?? lost) {
            discard(key)
            changed = true
        }
        index.positions = index.positions.filter { scopes[$0.key] != nil }
        if changed { generation += 1; save() }
    }

    func reset() {
        try? FileManager.default.removeItem(at: root)
        directory = nil
        index = Index()
        scopes = [:]
        revoked = []
        bytes = 0
        generation += 1
    }

    func clear(_ rows: [Conversation]) throws -> Int {
        guard let directory else { return 0 }
        if FileManager.default.fileExists(atPath: directory.path) { try FileManager.default.removeItem(at: directory) }
        let freed = bytes
        bytes = 0
        generation += 1
        index = Index(sources: index.sources, cleared: Date())
        for row in rows { index.positions[row.id] = row.revision ?? 0 }
        save()
        return freed
    }

    func remove(_ session: String) {
        scopes[session] = nil
        index.positions[session] = nil
        for (key, copy) in index.copies where copy.session == session { discard(key) }
        generation += 1
        save()
    }

    func contains(_ ref: MediaRef) -> Bool {
        guard let directory, index.copies[ref.key] != nil else { return false }
        return FileManager.default.fileExists(atPath: directory.appendingPathComponent(ref.key).path)
    }

    func manual(_ ref: MediaRef, message: ChatMessage?, size: Int64 = 0) -> Bool {
        if contains(ref) { return false }
        if size > 2 << 20 { return true }
        guard let date = index.cleared else { return false }
        if let through = index.positions[ref.session], through > 0, let position = message?.position {
            return position <= through
        }
        return Conversation.parseDate(message?.created_at) <= date
    }

    func load(_ ref: MediaRef, html: Bool = false, read: () async throws -> Data) async throws -> Data {
        guard let directory, let scope = scopes[ref.session] else { throw CancellationError() }
        let key = ref.key, url = directory.appendingPathComponent(key)
        guard !revoked.contains(key), ref.source.map({ index.sources?.contains($0) == true }) != false else { throw CancellationError() }
        if let copy = index.copies[key], let data = try? Data(contentsOf: url, options: .mappedIfSafe), data.count == copy.bytes {
            index.copies[key]?.used = Date()
            save()
            return data
        }
        let token = generation
        let data: Data
        do { data = try await read() }
        catch {
            if token == generation && MessageResourceControls.code(error) == "ACCESS_REVOKED" { remove(ref.session) }
            throw error
        }
        try Task.checkCancellation()
        guard token == generation, scope == scopes[ref.session] else { throw CancellationError() }
        guard !data.isEmpty, data.count <= min(limit, (html ? 1 : 2) << 20),
              html ? String(data: data, encoding: .utf8) != nil && !data.contains(0) : AppState.UploadInput.rasterMIME(data) != nil else { return data }
        discard(key)
        while bytes + data.count > limit || index.copies.count >= 256 {
            guard let oldest = index.copies.min(by: { $0.value.used < $1.value.used }) else { break }
            discard(oldest.key)
        }
        do {
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            try data.write(to: url, options: [.atomic, .completeFileProtection])
            index.copies[key] = Copy(session: ref.session, source: ref.source, scope: scope, bytes: data.count, used: Date())
            bytes += data.count
            save()
        } catch { /* A full disk must not prevent viewing. */ }
        return data
    }

    private func discard(_ key: String) {
        guard let directory, let old = index.copies.removeValue(forKey: key) else { return }
        bytes -= old.bytes
        try? FileManager.default.removeItem(at: directory.appendingPathComponent(key))
    }

    private func save() {
        guard let directory else { return }
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try? JSONEncoder().encode(index).write(to: directory.appendingPathComponent("index"), options: [.atomic, .completeFileProtection])
    }
}
