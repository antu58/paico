import Foundation

struct CanvasCapabilities: Decodable { let canvas: Int? }

struct CanvasMarker: Codable, Equatable {
    let schema: Int
    let kind, mode: String
    let complete: Bool
    let assets: [String]
}

extension KeyedDecodingContainer {
    func decodeIfPresent(_ type: CanvasCapabilities.Type, forKey key: Key) -> CanvasCapabilities? {
        try? decode(type, forKey: key)
    }

    func decodeIfPresent(_ type: [CanvasState.Ack].Type, forKey key: Key) -> [CanvasState.Ack]? {
        guard let acks = try? decode(type, forKey: key), (1...3).contains(acks.count) else { return nil }
        return acks
    }

    func decodeIfPresent(_ type: CanvasMarker.Type, forKey key: Key) -> CanvasMarker? {
        try? decode(type, forKey: key)
    }
}

extension ChatMessage {
    // A request for authorization only. A marker never grants permission to render.
    var canvasCandidate: MessageResource.Item? {
        guard status == "sent", interrupted != true, task_card == nil, secret_export_card == nil,
              question_card == nil, execution_route == nil, source == nil, card_status == nil,
              engine_switch == nil, !replyQuestion,
              (attachment_count ?? 0) == 0, attachments?.isEmpty != false, local_files?.isEmpty != false,
              let card = resource, card.kind == .artifact, card.status != .cleared, let versions = card.versions, versions.count <= 50,
              let item = versions.last, item.status != .cleared, let version = item.version, (1...50).contains(version),
              item.mime_type == "text/html", item.name.wholeMatch(of: #/(?i).+\.html?/#) != nil,
              (1...65536).contains(item.size_bytes), let marker = item.canvas, marker.schema == 1, marker.complete,
              marker.assets.count <= 4, Set(marker.assets).count == marker.assets.count,
              marker.assets.allSatisfy({ $0.wholeMatch(of: #/[A-Za-z0-9_-]{1,96}/#) != nil }) else { return nil }
        switch (marker.kind, marker.mode, marker.assets.isEmpty) {
        case ("html", "standalone", true), ("html", "isolated", true), ("html", "images", false), ("snapshot", "snapshot", true): return item
        default: return nil
        }
    }
}

// One instance per authenticated session, installed only by a verified isolated host.
// No default transport or renderer: absent capabilities leave native cards untouched.
@MainActor final class CanvasState {
    enum Issue: Error { case invalid, expired, conflict, offline, revoked }
    struct Scope: Equatable {
        let account, session: String
    }
    struct Snapshot: Equatable {
        let message_id: String
        let version, base_rev: Int
        let edit_id: String
        let state: Data
        let alreadySaved: Bool

        func fields() throws -> [String: Any] {
            ["message_id": message_id, "version": version, "base_rev": base_rev, "edit_id": edit_id,
             "state": try JSONSerialization.jsonObject(with: state)]
        }

        func matches(_ ack: Ack) -> Bool {
            ack.message_id == message_id && ack.version == version && ack.edit_id == edit_id &&
                ack.state_rev == base_rev + (alreadySaved ? 0 : 1) && ack.state_rev <= CanvasState.maxSafe
        }
    }
    struct Ack: Codable, Equatable {
        let message_id: String
        let version: Int
        let edit_id: String
        let state_rev: Int
    }
    struct Lease: Equatable {
        let source: ObjectIdentifier
        let origin: String
        let instance = UUID()
        let message: String
        let version: Int
    }
    enum Change { case user, restore, sensitive }
    private struct Edit {
        var id = UUID().uuidString
        let at: Date
        let state: Data
        var held: String?
    }
    private final class Entry {
        var lease: Lease
        var rev: Int
        var saved: Data
        var savedID: String?
        var delivered = 0
        var expires = Date.distantFuture
        var writing: Snapshot?
        var dirty: Edit?
        var sequence = 0
        var started = Date()
        var count = 0
        var conflict = false
        var timer: Task<Void, Never>?
        var saving: Task<Void, Never>?
        init(lease: Lease, rev: Int, saved: Data) {
            self.lease = lease
            self.rev = rev
            self.saved = saved
        }
        var snapshot: Snapshot? {
            dirty.map { Snapshot(message_id: lease.message, version: lease.version, base_rev: rev, edit_id: $0.id, state: $0.state, alreadySaved: savedID == $0.id) }
        }
    }

    let scope: Scope
    private var current: () -> Bool
    private let put: (Snapshot) async throws -> Ack
    private let issue: (Issue) -> Void
    private var entries = [String: Entry]()
    private var frozen = [String: [(Snapshot, Date)]]()
    private nonisolated static let maxSafe = 9_007_199_254_740_991

    init(scope: Scope, current: @escaping () -> Bool, put: @escaping (Snapshot) async throws -> Ack,
         issue: @escaping (Issue) -> Void) {
        self.scope = scope
        self.current = current
        self.put = put
        self.issue = issue
    }

    nonisolated static func json(_ bytes: Data) throws -> Data {
        guard bytes.count <= 4096, CanvasDocument.uniqueKeys(bytes), String(data: bytes, encoding: .utf8) != nil,
              let root = try JSONSerialization.jsonObject(with: bytes) as? [String: Any] else { throw Issue.invalid }
        var nodes = 0
        func valid(_ value: Any, _ depth: Int) -> Bool {
            nodes += 1
            guard nodes <= 128 else { return false }
            if let s = value as? String { return s.utf8.count <= 512 && !s.utf8.contains(0) }
            if let n = value as? NSNumber { return abs(n.doubleValue) <= Double(maxSafe) }
            if value is NSNull { return true }
            guard depth <= 6 else { return false }
            if let a = value as? [Any] { return a.allSatisfy { valid($0, depth + 1) } }
            guard let o = value as? [String: Any] else { return false }
            return o.allSatisfy { key, child in
                key.wholeMatch(of: #/[A-Za-z][A-Za-z0-9_]{0,39}/#) != nil &&
                !["constructor", "prototype", "password", "passcode", "secret", "token", "credential"].contains(key.lowercased()) &&
                valid(child, depth + 1)
            }
        }
        guard valid(root, 1) else { throw Issue.invalid }
        let canonical = try JSONSerialization.data(withJSONObject: root, options: [.sortedKeys, .withoutEscapingSlashes])
        guard canonical.count <= 4096 else { throw Issue.invalid }
        return canonical
    }

    var pendingLeases: [String: Lease] {
        entries.compactMapValues { $0.dirty == nil ? nil : $0.lease }
    }

    func conflicted(_ message: String) -> Bool { entries[message]?.conflict == true }

    func revoke(_ message: String) {
        let entry = entries.removeValue(forKey: message)
        entry?.timer?.cancel()
        entry?.saving?.cancel()
        for key in frozen.keys where frozen[key]?.contains(where: { $0.0.message_id == message }) == true { release(key) }
    }

    func close() {
        current = { false }
        for message in entries.keys { revoke(message) }
    }

    // GET after authorization or SSE invalidation. Returned data is for passive restoration.
    func open(_ lease: Lease, rev: Int, editID: String?, state: Data, delivered: Int = 0,
              savedAt: Date? = nil, expires: Date = .distantFuture) throws -> Data {
        guard current(), !scope.account.isEmpty, !scope.session.isEmpty, !lease.origin.isEmpty, !lease.message.isEmpty, lease.version > 0,
              (0...Self.maxSafe).contains(rev), (0...rev).contains(delivered), expires > .now else { throw Issue.revoked }
        let saved = try Self.json(state)
        if let prior = entries[lease.message] {
            guard prior.lease.version <= lease.version else { throw Issue.conflict }
            if prior.lease.version < lease.version { revoke(lease.message) }
        }
        let e = entries[lease.message] ?? Entry(lease: lease, rev: rev, saved: saved)
        if entries[lease.message] == nil { e.savedID = editID }
        guard !e.conflict else { throw Issue.conflict }
        if e.lease != lease { e.sequence = 0; e.lease = lease }
        if rev > e.rev, editID == nil || e.savedID != editID {
            let ours: (Snapshot) -> Bool = {
                $0.message_id == lease.message && $0.version == lease.version && $0.edit_id == editID &&
                    $0.state == saved && $0.base_rev + 1 == rev && !$0.alreadySaved
            }
            if let dirty = e.dirty, dirty.id != e.savedID, !(dirty.id == editID && dirty.state == saved),
               e.writing.map(ours) != true,
               !frozen.values.contains(where: { $0.contains { ours($0.0) } }) {
                e.conflict = true
                e.timer?.cancel()
                throw Issue.conflict
            }
            // A frozen request keeps its own bytes. A newer remote save supersedes its preview.
            if e.dirty?.id == e.savedID { e.dirty = nil }
            e.rev = rev
            e.savedID = editID
            e.saved = saved
        }
        e.expires = expires
        if e.rev == rev, e.savedID == editID {
            e.delivered = max(e.delivered, delivered)
            if e.delivered >= rev {
                if e.dirty?.id == editID && e.dirty?.held == nil { e.dirty = nil }
            } else if let savedAt, let editID, e.dirty == nil, (-600...0).contains(savedAt.timeIntervalSinceNow) {
                e.dirty = Edit(id: editID, at: savedAt, state: saved)
            }
        }
        entries[lease.message] = e
        return e.dirty?.state ?? e.saved
    }

    // Source, visibility and gesture provenance come from the host, never from author JSON.
    func report(_ lease: Lease, sequence: Int, visible: Bool, change: Change, state: Data) throws {
        guard current(), visible, let e = entries[lease.message], e.lease == lease, e.expires > .now,
              sequence > e.sequence, !e.conflict else { throw Issue.revoked }
        e.sequence = sequence
        if e.started.timeIntervalSinceNow <= -1 { e.started = Date(); e.count = 0 }
        e.count += 1
        guard e.count <= 30 else { throw Issue.invalid }
        guard change == .user else { return }
        let value = try Self.json(state)
        guard value != (e.dirty?.state ?? e.saved) else { return }
        e.dirty = Edit(at: Date(), state: value)
        e.timer?.cancel()
        e.timer = Task { [weak self, weak e] in
            do { try await Task.sleep(for: .milliseconds(300)) } catch { return }
            guard let e, let self else { return }
            await e.saving?.value
            guard !Task.isCancelled, self.current(), !e.conflict, e.dirty?.held == nil,
                  let snap = e.snapshot, snap.state != e.saved else { return }
            e.writing = snap
            e.saving = Task {
                defer { e.saving = nil; e.writing = nil }
                do {
                    let ack = try await self.put(snap)
                    guard !Task.isCancelled, self.current() else { return }
                    guard snap.matches(ack) else { throw Issue.conflict }
                    guard ack.state_rev > e.rev else { return }
                    e.rev = ack.state_rev
                    e.savedID = ack.edit_id
                    e.saved = snap.state
                } catch {
                    guard !Task.isCancelled, self.current(), e.rev == snap.base_rev else { return }
                    let reason = error as? Issue ?? .offline
                    if reason == .conflict { e.conflict = true }
                    if reason == .revoked { self.revoke(snap.message_id) }
                    self.issue(reason)
                }
            }
        }
    }

    func freeze(_ key: String, flush: () async throws -> Void) async throws -> [Snapshot] {
        guard current(), !key.isEmpty, frozen[key] == nil else { throw Issue.invalid }
        try await flush()
        for e in entries.values {
            e.timer?.cancel()
            await e.saving?.value
        }
        return try reserve(key, in: scope) {}
    }

    // Synchronous host drain at the outbox boundary, even for offline sends.
    func reserve(_ key: String, in owner: Scope, drain: () throws -> Void) throws -> [Snapshot] {
        guard current(), owner == scope, !key.isEmpty, frozen[key] == nil else { throw Issue.revoked }
        try drain()
        guard current(), frozen[key] == nil else { throw Issue.revoked }
        let chosen = entries.values.filter { e in
            guard let edit = e.dirty else { return false }
            return edit.held == nil && e.expires > .now && (-600...0).contains(edit.at.timeIntervalSinceNow)
        }
            .sorted { $0.dirty!.at > $1.dirty!.at }.prefix(3)
        let batch = try chosen.map { e in
            guard !e.conflict else { throw Issue.conflict }
            guard (-600...0).contains(e.dirty!.at.timeIntervalSinceNow) else { throw Issue.expired }
            return (e.snapshot!, e.dirty!.at)
        }
        guard !batch.isEmpty else { return [] }
        for e in chosen { e.timer?.cancel(); e.dirty?.held = key }
        frozen[key] = batch
        return batch.map(\.0)
    }

    func retry(_ key: String, in owner: Scope) throws -> [Snapshot] {
        guard current(), owner == scope, let batch = frozen[key],
              batch.allSatisfy({ entries[$0.0.message_id]?.conflict == false &&
                  (entries[$0.0.message_id]?.expires ?? .distantPast) > .now && (-600...0).contains($0.1.timeIntervalSinceNow) })
        else { throw Issue.expired }
        return batch.map(\.0)
    }

    func release(_ key: String) {
        frozen[key] = nil
        for e in entries.values where e.dirty?.held == key {
            if e.dirty?.id == e.savedID, e.delivered >= e.rev { e.dirty = nil }
            else { e.dirty?.held = nil }
        }
    }

    func matches(_ key: String, in owner: Scope, receipts: [Ack]) -> Bool {
        guard current(), owner == scope, let batch = frozen[key], batch.count == receipts.count else { return false }
        return batch.allSatisfy { receipts.contains(where: $0.0.matches) }
    }

    func accept(_ key: String, in owner: Scope, receipts: [Ack]) -> Bool {
        guard matches(key, in: owner, receipts: receipts), let batch = frozen[key] else { return false }
        for (snap, _) in batch {
            guard let e = entries[snap.message_id], let ack = receipts.first(where: snap.matches) else { continue }
            if ack.state_rev > e.rev { e.rev = ack.state_rev; e.savedID = ack.edit_id; e.saved = snap.state }
            e.delivered = max(e.delivered, ack.state_rev)
            if e.dirty?.id == snap.edit_id { e.dirty = nil }
        }
        release(key)
        return true
    }
}
