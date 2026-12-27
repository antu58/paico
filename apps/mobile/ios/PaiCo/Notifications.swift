import Combine
import Foundation
import SwiftUI

struct SSEFrame: Equatable {
    var event: String
    var id: String?
    var data: String
}

/// Incremental UTF-8 SSE parser. Blank lines dispatch frames; comments (including
/// the gateway's keepalive) and incomplete frames never invalidate application state.
struct SSEParser {
    private var line = Data()
    private var event = ""
    private var id: String?
    private var data: [String] = []
    private var frameSize = 0
    private var afterCR = false
    private var firstLine = true
    private let limit = 1 << 20

    mutating func push(_ byte: UInt8) throws -> SSEFrame? {
        if afterCR {
            afterCR = false
            if byte == 10 { return nil }
        }
        if byte != 10 && byte != 13 {
            line.append(byte)
            guard line.count + frameSize <= limit else { throw SkiffError.invalidResponse }
            return nil
        }
        afterCR = byte == 13
        var value = String(decoding: line, as: UTF8.self)
        line.removeAll(keepingCapacity: true)
        if firstLine {
            firstLine = false
            if value.first == "\u{FEFF}" { value.removeFirst() }
        }
        if value.isEmpty {
            let frame = data.isEmpty ? nil : SSEFrame(event: event.isEmpty ? "message" : event, id: id, data: data.joined(separator: "\n"))
            event = ""; id = nil; data = []; frameSize = 0
            return frame
        }
        guard !value.hasPrefix(":") else { return nil }
        let fields = value.split(separator: ":", maxSplits: 1, omittingEmptySubsequences: false)
        var content = fields.count == 2 ? String(fields[1]) : ""
        if content.hasPrefix(" ") { content.removeFirst() }
        frameSize += value.utf8.count
        guard frameSize <= limit else { throw SkiffError.invalidResponse }
        switch fields[0] {
        case "event": event = content
        case "id": if !content.contains("\0") { id = content }
        case "data": data.append(content)
        default: break
        }
        return nil
    }
}

struct UserNotification: Codable, Equatable, Identifiable {
    var id: String
    var kind: String
    var title: String
    var title_en: String
    var message: String
    var message_en: String
    var error_code: String
    var resource_type: String
    var resource_id: String
    var resource_name: String
    var retry_action: String
    var retry_payload: [String: String]
    var status: String
    var attempts: Int
    var created_at: String
    var updated_at: String
    var resolved_at: String?
    var pending: Bool { status == "pending" }
    var canRetry: Bool { !retry_action.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    func displayTitle(chinese: Bool) -> String { chinese ? title : title_en }
    func displayMessage(chinese: Bool) -> String {
        if kind == "transfer.failed" {
            return transferFailureMessage(chinese || message_en.isEmpty ? message : message_en, chinese: chinese)
        }
        return chinese ? message : message_en
    }

    static func preview(resourceID: String = "preview-member", name: String = "Developer") -> Self {
        .init(id: "preview-failure", kind: "bot.delete", title: "删除派派「\(name)」失败",
              title_en: "Could not delete Pai \(name)", message: "仍有任务正在执行，请等待完成后重试。",
              message_en: "Tasks are still running. Wait for them to finish before retrying.",
              error_code: "ACTIVE_WORKERS_EXIST", resource_type: "bot", resource_id: resourceID,
              resource_name: name, retry_action: "bot.delete", retry_payload: ["bot_id": resourceID, "bot_name": name],
              status: "pending", attempts: 1, created_at: Conversation.now(), updated_at: Conversation.now())
    }
}

struct OperationToast: Codable, Hashable {
    var kind: String
    var title: String
    var title_en: String
    // Transfer completions carry just the localized titles.
    var message: String?
    var message_en: String?
    var resource_type: String
    var resource_id: String
    var resource_name: String
    var resolved_notification_id: String?
    var transfer_id: String? = nil
    var duration_ms: Int? = nil
    var isError: Bool { kind.hasSuffix(".failed") }
    var isInfo: Bool { kind == "local.info" }
    var isCopy: Bool { resource_type == "clipboard" }
    var displayDurationMs: Int { max(1500, duration_ms ?? 2800) }
    var completedTransferID: String? {
        guard kind == "transfer.completed" else { return nil }
        let id = transfer_id ?? resource_id
        return id.isEmpty ? nil : id
    }
    func displayTitle(chinese: Bool) -> String { chinese ? title : title_en }
}

struct NotificationPage: Decodable {
    var notifications: [UserNotification]
    var pending_count: Int

    func mergingPending(with current: [UserNotification]) -> [UserNotification] {
        let pending = notifications.filter(\.pending)
        let ids = Set(pending.map(\.id))
        // Earlier servers return at most 100 rows. Only a complete snapshot
        // can prove an absent notification is no longer pending.
        guard ids.count < pending_count else { return pending }
        return pending + current.filter { $0.pending && !ids.contains($0.id) }
    }
}

struct AcceptedOperation: Decodable {
    var status: String
    var bot_id: String?
    var bot_name: String?
    var notification_id: String?
}

struct WorkspaceEvent: Decodable, Equatable {
    struct Payload: Equatable {
        var node_id: String?
        var task_id: String?
        var activity_id: String?
        var operation: String?
        var source_node_id: String?
        var target_node_id: String?
        var notification: UserNotification?
        var toast: OperationToast?
        var session_id: String?
        var bot_id: String?
        var turn_id: String?
        var turn_revision: Int?
        var waiting_ms: Int?
        var thinking_ms: Int?
        var seq: Int?
        var delta: String?
        var text: String?
        var status: String?
        var message_id: String?
        var version: Int?
        var runtime_activity: RuntimeActivity?

        enum CodingKeys: String, CodingKey { case task_id, activity_id, operation, source_node_id, target_node_id, status, kind, session_id, bot_id, turn_id, turn_revision, waiting_ms, thinking_ms, seq, delta, text, message_id, version, node_id, runtime_activity }
        init(from decoder: Decoder, event: String) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            session_id = try? c.decodeIfPresent(String.self, forKey: .session_id)
            if event == "message.created" { return } // Re-read this session from the workspace delta.
            bot_id = try? c.decodeIfPresent(String.self, forKey: .bot_id)
            operation = try c.decodeIfPresent(String.self, forKey: .operation)
            status = try? c.decodeIfPresent(String.self, forKey: .status)
            node_id = try? c.decodeIfPresent(String.self, forKey: .node_id)
            task_id = try? c.decodeIfPresent(String.self, forKey: .task_id)
            activity_id = try? c.decodeIfPresent(String.self, forKey: .activity_id)
            source_node_id = try c.decodeIfPresent(String.self, forKey: .source_node_id)
            target_node_id = try c.decodeIfPresent(String.self, forKey: .target_node_id)
            turn_id = try? c.decodeIfPresent(String.self, forKey: .turn_id)
            turn_revision = try c.decodeIfPresent(Int.self, forKey: .turn_revision)
            waiting_ms = try c.decodeIfPresent(Int.self, forKey: .waiting_ms)
            thinking_ms = try c.decodeIfPresent(Int.self, forKey: .thinking_ms)
            seq = try? c.decodeIfPresent(Int.self, forKey: .seq)
            delta = try? c.decodeIfPresent(String.self, forKey: .delta)
            text = try? c.decodeIfPresent(String.self, forKey: .text)
            version = try? c.decodeIfPresent(Int.self, forKey: .version)
            message_id = try? c.decodeIfPresent(String.self, forKey: .message_id)
            runtime_activity = try? c.decodeIfPresent(RuntimeActivity.self, forKey: .runtime_activity)
            if c.contains(.kind) {
                if c.contains(.status) { notification = try? UserNotification(from: decoder) }
                else { toast = try? OperationToast(from: decoder) }
            }
        }
    }
    var event_id: String
    var type: String
    var user_id: String
    var resource_type: String
    var resource_id: String
    var occurred_at: String
    var payload: Payload

    enum CodingKeys: CodingKey { case event_id, type, user_id, resource_type, resource_id, occurred_at, payload }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        event_id = try c.decode(String.self, forKey: .event_id)
        type = try c.decode(String.self, forKey: .type)
        guard type != "memory.save.status", type != "bot.memory.changed" else { throw SkiffError.invalidResponse }
        user_id = try c.decode(String.self, forKey: .user_id)
        resource_type = try c.decode(String.self, forKey: .resource_type)
        resource_id = try c.decode(String.self, forKey: .resource_id)
        occurred_at = try c.decode(String.self, forKey: .occurred_at)
        payload = try Payload(from: c.superDecoder(forKey: .payload), event: type)
    }

    var refreshesTasks: Bool {
        ["task", "item", "bot"].contains(resource_type) || type.hasPrefix("bot.") ||
            ["task.updated", "item.updated", "question.updated"].contains(type)
    }
    var refreshesProfile: Bool {
        resource_type == "profile" || type == "profile.updated"
    }
}

// Transient text never enters the workspace/draft cache. The reducer retains
// gaps until an authoritative active-prefix snapshot can fill them.
struct LiveChatStream: Decodable, Equatable {
    var session_id: String
    var bot_id: String
    var turn_id: String
    var seq: Int
    var text: String
    var turn_revision: Int?
    var waiting_ms: Int?
    var thinking_ms: Int?

    func accepts(bot: String, turn: String, revision: Int?) -> Bool {
        guard bot_id == bot else { return false }
        guard let current = turn_revision else { return true }
        guard let revision else { return false }
        return turn_id == turn ? revision == current : revision > current
    }

    func superseded(by chat: Conversation) -> Bool {
        guard chat.botID == bot_id else { return true }
        guard let current = chat.turn_revision, let revision = turn_revision else { return false }
        return current > revision || (current == revision && chat.active_turn_id != turn_id)
    }
}
final class StreamSignal: ObservableObject, Equatable {
    let objectWillChange = ObservableObjectPublisher()
    static func == (lhs: StreamSignal, rhs: StreamSignal) -> Bool { lhs === rhs }
}

struct LiveChatStreams: Equatable {
    enum Thinking: Equatable {
        case running(ContinuousClock.Instant), paused(Duration)
    }
    struct Entry: Equatable {
        let signal = StreamSignal()
        var stream: LiveChatStream
        var thinking: Thinking?
        var visible: Bool { stream.text.contains { !$0.isWhitespace } }
        var ended = false
        var messageID: String?
        var pending: [Int: String] = [:]
        var showedBody = false
        var needsRecovery: Bool { !pending.isEmpty }
    }
    private(set) var entries: [String: Entry] = [:]
    private var retired: [String] = []

    mutating func event(_ event: WorkspaceEvent, start: ContinuousClock.Instant? = nil) -> Bool {
        let p = event.payload
        guard event.type.hasPrefix("chat.stream."), let session = p.session_id, session == event.resource_id,
              let bot = p.bot_id, let turn = p.turn_id, let seq = p.seq, seq >= 0,
              !session.isEmpty, !bot.isEmpty, !turn.isEmpty, !retired.contains(turn) else { return false }
        var entry = entries[session]
        guard (p.turn_revision ?? 1) > 0, (p.thinking_ms ?? 0) >= 0, (p.waiting_ms ?? 0) >= 0,
              entry?.stream.accepts(bot: bot, turn: turn, revision: p.turn_revision) != false else { return false }
        if let current = entry, current.stream.turn_id != turn {
            // A delayed old event cannot take ownership of a newer stream.
            // A replacement start may arrive before the interrupted turn's end.
            // Foreign deltas/ends cannot replace the current turn.
            guard event.type == "chat.stream.start" || event.type == "chat.stream.snapshot" && (current.ended || p.turn_revision != nil) ||
                    event.type == "chat.stream.delta" && p.turn_revision != nil && p.delta != nil else { return false }
            retire(session)
            entry = nil
        }
        var next = entry ?? Entry(stream: .init(session_id: session, bot_id: bot, turn_id: turn, seq: -1, text: ""))
        guard next.stream.bot_id == bot, !next.ended else { return false }
        next.stream.turn_revision = p.turn_revision
        if next.stream.thinking_ms == nil { next.stream.thinking_ms = p.thinking_ms }
        switch event.type {
        case "chat.stream.start":
            guard seq == 0, next.stream.seq < 0 else { return false }
            next.stream.seq = seq
            next.thinking = start.map { .running($0 - .milliseconds(p.waiting_ms ?? 0)) }
        case "chat.stream.delta":
            guard let delta = p.delta, seq > next.stream.seq else { return false }
            if seq == 1 && next.stream.seq < 0 { next.stream.seq = 0 }
            if next.pending[seq] == nil, next.pending.count < 256 { next.pending[seq] = delta }
        case "chat.stream.snapshot":
            guard let text = p.text, seq >= next.stream.seq else { return false }
            if seq - 1 > next.stream.seq { next.thinking = nil }
            next.stream.seq = seq; next.stream.text = text
        case "chat.stream.end":
            guard seq >= next.stream.seq else { return false }
            if p.status == "canceled" || p.status == "completed" && p.message_id?.isEmpty != false {
                retire(session, turn: turn)
                return true
            }
            next.ended = true
            next.messageID = p.message_id
        default: return false
        }
        drain(&next)
        let changed = entries[session] != next
        entries[session] = next
        return changed
    }

    private func drain(_ entry: inout Entry) {
        entry.pending = entry.pending.filter { $0.key > entry.stream.seq }
        while let delta = entry.pending.removeValue(forKey: entry.stream.seq + 1) {
            entry.stream.text += delta
            entry.stream.seq += 1
        }
        entry.showedBody = entry.showedBody || entry.visible || entry.stream.thinking_ms != nil
        if entry.showedBody || entry.ended || entry.needsRecovery { entry.thinking = nil }
    }

    mutating func pauseThinking(at now: ContinuousClock.Instant = .now) {
        for (id, entry) in entries {
            if case .running(let start) = entry.thinking { entries[id]?.thinking = .paused(now - start) }
        }
    }

    mutating func stopThinking(_ id: String) { entries[id]?.thinking = nil }

    // Wait for both the live prefix and the durable session (including cards).
    mutating func resumeThinking(previous: [String: Entry], at now: ContinuousClock.Instant = .now) {
        for (id, entry) in previous {
            if case .paused(let elapsed) = entry.thinking, entries[id] == entry { entries[id]?.thinking = .running(now - elapsed) }
        }
    }

    mutating func restore(_ streams: [LiveChatStream], previous: [String: Entry]) {
        let active = Set(streams.map(\.session_id))
        for stream in streams where stream.seq >= 0 && !retired.contains(stream.turn_id) {
            let id = stream.session_id
            var entry = entries[id]
            guard !id.isEmpty, !stream.turn_id.isEmpty, !stream.bot_id.isEmpty, (stream.turn_revision ?? 1) > 0,
                  entry?.stream.accepts(bot: stream.bot_id, turn: stream.turn_id, revision: stream.turn_revision) != false else { continue }
            if let current = entry, current.stream.turn_id != stream.turn_id {
                guard stream.turn_revision != nil || current == previous[id] else { continue }
                retire(id); entry = nil
            }
            var next = entry ?? Entry(stream: stream)
            guard !next.ended, stream.seq >= next.stream.seq else { continue }
            if let elapsed = stream.waiting_ms, elapsed >= 0 {
                next.thinking = .running(.now - .milliseconds(elapsed))
            } else if stream != next.stream {
                next.thinking = nil
            }
            next.stream = stream
            drain(&next)
            entries[id] = next
        }
        // Do not clear visible text until its durable session has been fetched.
        for (id, before) in previous where !active.contains(id) && entries[id] == before {
            entries[id]?.ended = true
            entries[id]?.thinking = nil
        }
    }

    mutating func reconcile(_ sessions: [Conversation], endedBeforeRequest: [String: String] = [:],
                            checkedTurns: [String: String] = [:], changedSessions: Set<String>? = nil) {
        guard !entries.isEmpty else { return }
        let byID = Dictionary(sessions.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        for (id, entry) in entries {
            let turn = entry.stream.turn_id
            let session = byID[id]
            if let session {
                if entry.stream.superseded(by: session) { retire(id); continue }
                if (entry.stream.turn_revision ?? 0) > (session.turn_revision ?? 0) { continue }
            }
            let persisted = session?.history.persisted(turn, messageID: entry.messageID) == true
            // A durable session whose active turn is gone also fences a
            // missed end frame. Only use this check for turns observed before
            // the request and sessions actually refreshed by it.
            let turnClosed = checkedTurns[id] == turn && (changedSessions == nil || changedSessions?.contains(id) == true) &&
                session?.active_turn_id != turn
            if persisted || turnClosed || (entry.ended && endedBeforeRequest[id] == turn) {
                retire(id)
            }
        }
    }

    func isFinished(_ session: String, turn: String) -> Bool {
        retired.contains(turn) || (entries[session]?.stream.turn_id == turn && entries[session]?.ended == true)
    }

    mutating func retire(_ session: String, turn: String? = nil) {
        if let turn {
            if entries[session]?.stream.turn_id == turn { entries.removeValue(forKey: session) }
            if !retired.contains(turn) { retired.append(turn) }
        } else {
            guard let old = entries.removeValue(forKey: session) else { return }
            if !retired.contains(old.stream.turn_id) { retired.append(old.stream.turn_id) }
        }
        if retired.count > 256 { retired.removeFirst(retired.count - 256) }
    }
    func entry(for chat: Conversation) -> Entry? {
        guard let entry = entries[chat.id], !entry.stream.superseded(by: chat),
              !chat.history.persisted(entry.stream.turn_id, messageID: entry.messageID) else { return nil }
        return entry
    }
    func foregroundTurn(in chat: Conversation) -> String? {
        let entry = entry(for: chat)
        guard let turn = entry?.ended == false ? entry?.stream.turn_id : chat.active_turn_id,
              !turn.isEmpty, !isFinished(chat.id, turn: turn), !chat.history.persisted(turn) else { return nil }
        return turn
    }

    func waitingRow(in chat: Conversation) -> ChatMessage? {
        guard chat.window == nil, let turn = foregroundTurn(in: chat),
              chat.turn_revision == nil || entry(for: chat)?.stream.turn_id == turn ||
                chat.messages.contains(where: { $0.user && $0.turn_id == turn }),
              !chat.history.blocking.contains(turn),
              !(entries[chat.id].map { $0.stream.turn_id == turn && $0.showedBody } ?? false) else { return nil }
        var row = ChatMessage(id: "stream-" + turn, user: false, content: "")
        row.turn_id = turn
        return row
    }

    func message(for session: String) -> ChatMessage? {
        guard let stream = entries[session]?.stream, !stream.text.isEmpty else { return nil }
        var message = ChatMessage(id: "stream-" + stream.turn_id, user: false, content: stream.text)
        message.turn_id = stream.turn_id
        message.thinking_ms = stream.thinking_ms
        return message
    }
    var activeTurns: [String: String] { entries.mapValues { $0.stream.turn_id } }
    var terminalTurns: [String: String] {
        entries.filter { $0.value.ended }.mapValues { $0.stream.turn_id }
    }
}

enum NotificationSignal {
    case ready, changed(WorkspaceEvent), resyncRequired, disconnected, expired
}

struct NotificationStream {
    let gateway: Gateway
    let transport: URLSession?
    var viewIdentity = ""
    var onViewReady: (@MainActor @Sendable (String) -> Void)?

    func request(token: String, lastEventID: String?) -> URLRequest {
        var request = URLRequest(url: URL(string: gateway.origin + "/notifications/stream")!)
        request.timeoutInterval = 40
        request.cachePolicy = .reloadIgnoringLocalCacheData
        request.setValue("Bearer " + token, forHTTPHeaderField: "Authorization")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        request.setValue("chat-stream-v1", forHTTPHeaderField: "X-Skiff-Notification-Features")
        request.setValue(gateway.origin, forHTTPHeaderField: "Origin")
        if let lastEventID { request.setValue(lastEventID, forHTTPHeaderField: "Last-Event-ID") }
        return request
    }

    /// Runs outside the main actor, and owns the long-response session. The
    /// request timeout is an idle-data timeout (keepalive resets it); the
    /// resource timeout is only a long safety bound; idle detection, server
    /// token expiry and EOF—not a periodic snapshot timer—trigger reconnect.
    func run(token: String, userID: String, expiresAt: Date, lastEventID initialEventID: String? = nil, auth: AuthService? = nil,
             signal: @escaping @MainActor (NotificationSignal) async -> Void) async {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.urlCache = nil
        configuration.timeoutIntervalForRequest = 40
        configuration.timeoutIntervalForResource = 7 * 24 * 60 * 60
        let client = transport ?? URLSession(configuration: configuration, delegate: NoRedirect(), delegateQueue: nil)
        defer { if transport == nil { client.invalidateAndCancel() } }
        var delay = 0.25
        var lastEventID = initialEventID
        var order = initialEventID.map { [$0] } ?? []
        var seen = Set(order)
        var rejected: String?
        var retried = false
        while !Task.isCancelled {
            if auth == nil, expiresAt <= .now { await signal(.expired); return }
            do {
                let current = try await auth?.validSession(rejectedToken: rejected).token ?? token
                rejected = nil
                let view = UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
                var streamRequest = request(token: current, lastEventID: lastEventID)
                if !viewIdentity.isEmpty { streamRequest.setValue(viewIdentity + ":" + view, forHTTPHeaderField: "X-Skiff-View") }
                let (bytes, response) = try await client.bytes(for: streamRequest)
                defer { bytes.task.cancel() }
                guard let http = response as? HTTPURLResponse else { throw SkiffError.invalidResponse }
                if http.statusCode == 400 { await signal(.disconnected); return }
                if http.statusCode == 426 { await auth?.http.upgrade.requireUpdate(); return }
                if http.statusCode == 401 {
                    if auth == nil { if !Task.isCancelled { await signal(.expired) }; return }
                    if !retried { rejected = current; retried = true; continue }
                    throw SkiffError.http(401, "Unauthorized")
                }
                guard http.statusCode == 200, http.mimeType == "text/event-stream" else { throw SkiffError.invalidResponse }
                retried = false
                var parser = SSEParser()
                var ready = false
                try await withTaskCancellationHandler {
                    for try await byte in bytes {
                        try Task.checkCancellation()
                        guard let frame = try parser.push(byte) else { continue }
                        if frame.event == "ready" {
                            struct Ready: Decodable { var protocol_version: Int; var requires_snapshot: Bool }
                            guard let payload = try? JSONDecoder().decode(Ready.self, from: Data(frame.data.utf8)),
                                  payload.protocol_version == 1, payload.requires_snapshot else { throw SkiffError.invalidResponse }
                            ready = true; delay = 0.25
                            await onViewReady?(view)
                            await signal(.ready) // Pub/Sub has no replay, even with Last-Event-ID.
                        } else if frame.event == "resync-required" {
                            lastEventID = nil
                            order.removeAll()
                            seen.removeAll()
                            await signal(.resyncRequired)
                            break
                        } else if ready, let event = try? JSONDecoder().decode(WorkspaceEvent.self, from: Data(frame.data.utf8)),
                                  event.type == frame.event, event.user_id == userID,
                                  let id = frame.id, id == event.event_id,
                                  !id.isEmpty, id.utf8.allSatisfy({ (48...57).contains($0) }),
                                  seen.insert(id).inserted {
                            lastEventID = id
                            order.append(id)
                            if order.count > 2048 { seen.remove(order.removeFirst()) }
                            await signal(.changed(event))
                        }
                    }
                } onCancel: {
                    bytes.task.cancel()
                }
            } catch SkiffError.expired {
                if !Task.isCancelled { await signal(.expired) }
                return
            } catch {
                // EOF, timeout, service restarts, and network outages all reconnect.
            }
            guard !Task.isCancelled else { return }
            await signal(.disconnected)
            do { try await Task.sleep(for: .seconds(min(15, delay + Double.random(in: 0...delay * 0.2)))) }
            catch { return }
            delay = min(15, delay * 2)
        }
    }
}
struct NotificationBell: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let action: () -> Void
    var body: some View {
        Button(action: action) {
            NavigationIcon.notifications.image(size: 20)
                .foregroundStyle(SkiffTheme.muted)
                .overlay(alignment: .topTrailing) {
                    if state.hasPendingNotifications {
                        Circle().fill(SkiffTheme.statusComplete).frame(width: 7, height: 7)
                    }
                }
                .frame(width: 44, height: 44)
                .contentShape(Rectangle())
        }
        .accessibilityLabel(p.text("通知中心", "Notifications"))
        .accessibilityValue(state.hasPendingNotifications ? p.text("有待处理通知", "Pending notifications") : "")
        .accessibilityIdentifier("skiff-notification-bell")
    }
}

struct NotificationCenterSheet: View {
    var selection: NotificationSelection?
    @Environment(\.dismiss) private var dismiss
    var body: some View {
        NotificationList(selection: selection)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    SkiffSheetButton(.close) { dismiss() }
                        .keyboardShortcut(.cancelAction)
                        .accessibilityIdentifier("skiff-notification-close")
                }
            }
            .skiffSheetNavigation()
    }
}

enum NotificationSelection: Hashable {
    case update, notice(String)
}

struct NotificationList: View {
    var selection: NotificationSelection?
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var body: some View {
        let notices = state.pendingNotifications.filter { selection == nil || selection == .notice($0.id) }
        let update = state.appUpdate != nil && (selection == nil || selection == .update)
        VStack(spacing: 0) {
            if !update && notices.isEmpty {
                let title = state.hasPendingNotifications ? p.text("该通知已处理", "Notification resolved") :
                    p.text("暂无待处理通知", "No pending notifications")
                SkiffEmptyState(title: title, symbol: "bell")
                    .accessibilityIdentifier("skiff-notifications-empty")
            } else {
                ScrollView {
                    LazyVStack(spacing: 10) {
                        if update { UpdateCard() }
                        ForEach(notices) { notice in
                            SkiffCard {
                                VStack(alignment: .leading, spacing: 8) {
                                    Text(notice.displayTitle(chinese: p.chinese))
                                        .font(.system(size: 14.5, weight: .semibold))
                                        .foregroundStyle(SkiffTheme.ink)
                                    Text(notice.displayMessage(chinese: p.chinese))
                                        .font(.system(size: 13))
                                        .foregroundStyle(SkiffTheme.muted)
                                    Text(Conversation.parseDate(notice.updated_at), format: .dateTime.month().day().hour().minute())
                                        .font(.system(size: 11.5))
                                        .foregroundStyle(SkiffTheme.weak)
                                    HStack(spacing: 8) {
                                        if notice.canRetry {
                                            Button {
                                                Task { await state.retryNotification(notice) }
                                            } label: {
                                                HStack(spacing: 8) {
                                                    if state.pendingNotificationActions.contains(notice.id) {
                                                        ProgressView().controlSize(.small)
                                                    }
                                                    Text(p.text("重试", "Retry"))
                                                }
                                            }
                                            .buttonStyle(SkiffSecondaryButtonStyle(compact: true))
                                            .accessibilityIdentifier("skiff-notification-retry-" + notice.id)
                                        }
                                        SkiffSecondaryButton(title: p.text("忽略", "Dismiss"), compact: true, ghost: true) {
                                            Task { await state.dismissNotification(notice) }
                                        }
                                        .accessibilityIdentifier("skiff-notification-dismiss-" + notice.id)
                                    }
                                    .padding(.top, 2)
                                    .disabled(state.busy || state.pendingNotificationActions.contains(notice.id))
                                }
                            }
                        }
                    }
                    .padding(16)
                }
            }
        }
        .navigationTitle(p.text("通知中心", "Notifications"))
        .navigationBarTitleDisplayMode(.inline)
        .recoveringRead(id: state.workspace.account?.user_id) {
            if selection == nil, let error = await state.refreshNotifications() { throw error }
            return true
        }
        .alert(p.text("提示", "Notice"), isPresented: Binding(
            get: { state.error != nil }, set: { if !$0 { state.error = nil } }
        )) {
            Button(p.text("知道了", "OK"), role: .cancel) { state.error = nil }
        } message: {
            if let error = state.error { Text(p.message(error)) }
        }
    }
}

// A non-key window keeps the same scene coordinates above sheets, without
// taking keyboard focus or intercepting taps outside the dismiss control.
private final class ToastWindow: UIWindow {
    weak var dismissControl: UIView?
    override var canBecomeKey: Bool { false }

    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        guard let control = dismissControl, control.window === self,
              control.bounds.contains(control.convert(point, from: self)) else { return nil }
        return super.hitTest(point, with: event)
    }
}

private struct ToastTouchArea: UIViewRepresentable {
    final class Marker: UIView {
        override func didMoveToWindow() {
            super.didMoveToWindow()
            (window as? ToastWindow)?.dismissControl = self
        }
    }
    func makeUIView(context: Context) -> Marker { Marker() }
    func updateUIView(_ view: Marker, context: Context) {}
}

struct ToastWindowHost: UIViewRepresentable {
    let state: AppState
    let preferences: Preferences

    final class Host: UIView {
        fileprivate var content: ToastLayer?
        private var overlay: ToastWindow?

        override func didMoveToWindow() {
            super.didMoveToWindow()
            overlay?.isHidden = true
            overlay = nil
            guard let scene = window?.windowScene, let content else { return }
            let controller = UIHostingController(rootView: content)
            controller.safeAreaRegions = .container
            controller.view.backgroundColor = .clear
            let overlay = ToastWindow(windowScene: scene)
            overlay.windowLevel = .normal + 1
            overlay.rootViewController = controller
            overlay.isHidden = false
            self.overlay = overlay
        }
    }

    func makeUIView(context: Context) -> Host {
        let host = Host()
        host.content = ToastLayer(state: state, preferences: preferences, transfers: state.transfers)
        host.isUserInteractionEnabled = false
        return host
    }

    func updateUIView(_ view: Host, context: Context) {}
}

private struct ToastLayer: View {
    @ObservedObject var state: AppState
    @ObservedObject var preferences: Preferences
    @ObservedObject var transfers: DeviceTransferController
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    // Keep the anchor in scene coordinates even while a sheet is moving.
    // The inline navigation bar gained 10pt with Liquid Glass.
    private var inlineBarHeight: CGFloat {
        if #available(iOS 26, *) { return 54 }
        return 44
    }

    var body: some View {
        ZStack(alignment: .top) {
            if let toast = state.currentOperationToast {
                OperationToastView(toast: toast)
                    .id(toast)
                    .transition(transition)
            } else if let transfer = transfers.toast {
                TransferToastView(toast: transfer)
                    .id(transfer.id)
                    .transition(transition)
            }
        }
        .frame(maxWidth: 420)
        .padding(.horizontal, 16)
        .padding(.top, inlineBarHeight + 12)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.16), value: state.currentOperationToast)
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.16), value: transfers.toast?.id)
        .environmentObject(preferences)
        .environmentObject(state)
        .environment(\.locale, preferences.locale)
        .preferredColorScheme(preferences.appearance.scheme)
    }

    private var transition: AnyTransition {
        reduceMotion ? .identity : .opacity
    }
}

private struct OperationToastView: View {
    let toast: OperationToast
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState

    private var icon: (symbol: String, tint: Color) {
        if toast.isError { return ("exclamationmark.circle", SkiffTheme.danger) }
        if toast.isInfo { return ("info.circle", SkiffTheme.accentText) }
        return ("checkmark.circle", SkiffTheme.success)
    }

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: icon.symbol)
                .symbolEffect(.bounce, value: state.toastTask)
                .foregroundStyle(icon.tint)
                .accessibilityHidden(true)
            Text(toast.displayTitle(chinese: p.chinese))
                .foregroundStyle(SkiffTheme.ink)
                .accessibilityIdentifier(toast.resource_type == "account" ? "skiff-account-saved" : "skiff-operation-toast")
            if !toast.isCopy {
                Button { state.dismissOperationToast() } label: {
                    Image(systemName: "xmark")
                        .font(.system(size: 12, weight: .medium))
                        .foregroundStyle(SkiffTheme.muted)
                        .frame(width: 44, height: 44)
                        .background { ToastTouchArea().allowsHitTesting(false) }
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(p.text("关闭提示", "Dismiss toast"))
            }
        }
        .font(.system(size: 13.5, weight: .medium))
        .padding(.leading, 13)
        .padding(.trailing, toast.isCopy ? 13 : 4)
        .frame(minHeight: 44)
        .skiffFloating(radius: 13)
        .onChange(of: state.toastTask, initial: true) { _, _ in
            AccessibilityNotification.Announcement(toast.displayTitle(chinese: p.chinese)).post()
        }
    }
}
