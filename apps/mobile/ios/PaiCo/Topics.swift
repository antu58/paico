import SwiftUI

// A broken optional card must not make its message or the rest of the page undecodable.
protocol TopicPayload: Codable, Equatable {}
extension KeyedDecodingContainer {
    func decodeIfPresent<T: TopicPayload>(_ type: T.Type, forKey key: Key) -> T? {
        try? decode(type, forKey: key)
    }
}

struct TopicSplit: TopicPayload {
    let proposal_id: String
    let status: String
    let title: String
    let context_summary: String
    let session_id: String?

    func valid(_ id: String, main: String) -> Bool {
        guard id == proposal_id, !id.isEmpty, topicTitle(title) != nil,
              !context_summary.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
        if status == "accepted" { return session_id?.isEmpty == false && session_id != main }
        return session_id == nil && (status == "pending" || status == "declined" || status == "expired")
    }
}
struct TopicContext: TopicPayload {
    let source_session_id: String
    let proposal_id: String
    let context_summary: String
}
struct TopicMessage: TopicPayload {
    let source_session_id: String
    let source_bot_id: String
    let ask: Bool
    var conclusion: String?
}

enum TopicCard {
    case split(TopicSplit), context(TopicContext), message(TopicMessage)
}

extension ChatMessage {
    var splitTurn: String? {
        guard let split = topic_split, role == "assistant", isSettled,
              split.valid(id, main: session_id ?? ""), topic_context == nil, topic_message == nil,
              question_card == nil, task_card == nil, execution_route == nil, resource_card == nil else { return nil }
        return activity_turn_id
    }

    func topicCard(in row: Conversation) -> TopicCard? {
        guard role == "assistant", isSettled, session_id == nil || session_id == row.id,
              question_card == nil, task_card == nil, execution_route == nil, resource_card == nil else { return nil }
        switch (topic_split, topic_context, topic_message) {
        case (let split?, nil, nil) where row.is_main == true && split.valid(id, main: row.id):
            return .split(split)
        case (nil, let context?, nil) where row.is_main == false && !context.source_session_id.isEmpty &&
            context.source_session_id != row.id && !context.proposal_id.isEmpty &&
            !context.context_summary.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty:
            return .context(context)
        case (nil, nil, var message?) where !message.source_session_id.isEmpty && !message.source_bot_id.isEmpty:
            if message.conclusion?.isEmpty != false { message.conclusion = content }
            return .message(message)
        default: return nil
        }
    }
}

func topicTitle(_ title: String) -> String? {
    let clean = title.trimmingCharacters(in: .whitespacesAndNewlines)
    return (1...60).contains(clean.unicodeScalars.count) ? clean : nil
}

struct TopicPage: Decodable {
    let main_session: Conversation
    let items: [Conversation]
    let has_more: Bool
}

extension TopicPage {
    enum CodingKeys: CodingKey { case main_session, items, has_more }
    init(from decoder: Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        main_session = try fields.decode(Conversation.self, forKey: .main_session)
        items = try fields.decodeIfPresent([Conversation].self, forKey: .items) ?? []
        has_more = try fields.decode(Bool.self, forKey: .has_more)
    }
}

extension Conversation {
    // A delayed page may overlap both the live timeline and a search result.
    mutating func mergeSplitDecisions(from previous: Conversation?) {
        guard is_main == true else { return }
        let current = self
        updateCards { rows in
            for i in rows.indices where rows[i].topic_split?.status == "pending" {
                let key = rows[i].id
                for history in [current.history, current.window?.history, previous?.history, previous?.window?.history] {
                    if let split = history?.byID[key]?.topic_split, split.status != "pending", split.valid(key, main: current.id) {
                        rows[i].topic_split = split
                        break
                    }
                }
            }
        }
    }

    var archived: Bool { is_main == false && (topic_status == "archived" || (topic_status == "active" && closed_at != nil)) }

    fileprivate func belongs(to bot: String, user: String?, status: String?) -> Bool {
        !id.isEmpty && botID == bot && user != nil && user_id == user && deleting_at == nil &&
        connector_id == nil && connector_kind == nil && external_chat_id == nil &&
        is_main == (status == nil) && topic_status == status && (status == "archived" || closed_at == nil)
    }
}

@MainActor @Observable final class TopicIndex {
    var recent: [String: [String]] = [:]
    var changes: [String: Int] = [:]
    var loaded: [String: Int] = [:]
    var pending = Set<String>()
    var edits: [String: String] = [:]
    var needsRead = Set<String>()
    @ObservationIgnored var reading: [String: String] = [:]
    @ObservationIgnored var recheck: String?
    @ObservationIgnored var tail: Task<Void, Never>?

    func invalidate(_ bot: String) { changes[bot, default: 0] += 1 }
}

extension AppState {
    func mainSession(_ bot: String) -> Conversation? {
        let matches = conversations.filter {
            $0.botID == bot && $0.is_main == true && $0.deleting_at == nil && $0.closed_at == nil &&
            !$0.id.isEmpty && $0.topic_status == nil && $0.connector_kind == nil && $0.connector_id == nil && $0.external_chat_id == nil &&
            ($0.user_id == nil || $0.user_id == workspace.account?.user_id)
        }
        return matches.count == 1 ? matches[0] : nil
    }

    func recentTopics(_ bot: String) -> [Conversation] {
        (topics.recent[bot] ?? []).compactMap { id in
            guard let row = chatConversation(id), row.is_main == false, row.botID == bot,
                  row.topic_status == "active", row.deleting_at == nil, row.closed_at == nil else { return nil }
            return row
        }
    }

    // Only mounted groups schedule reads. A single queue bounds startup work and
    // the revision check drops superseded loads before they reach the network.
    func loadRecentTopics(_ bot: String) async {
        let index = topics
        let version = index.changes[bot, default: 0]
        guard index.loaded[bot] != version || mainSession(bot) == nil else { return }
        let previous = index.tail
        let task = Task {
            await previous?.value
            guard !Task.isCancelled, topics === index, version == index.changes[bot, default: 0],
                  index.loaded[bot] != version || mainSession(bot) == nil else { return }
            _ = try? await fetchTopics(bot)
        }
        index.tail = task
        await withTaskCancellationHandler { await task.value } onCancel: { task.cancel() }
        if index.tail == task { index.tail = nil }
    }

    func refreshOpenTopic(_ bot: String, id: String) async {
        await loadRecentTopics(bot)
        guard !Task.isCancelled, let row = chatConversation(id), row.botID == bot,
              row.is_main == false, row.connector_id == nil, !recentTopics(bot).contains(where: { $0.id == id }),
              topics.recheck == id || row.topic_status == nil else { return }
        // Session events carry execution state only. Check a currently open
        // topic that fell outside the four recent rows against the topic API.
        if (try? await findTopic(id, bot: bot)) != nil, topics.recheck == id { topics.recheck = nil }
    }

    private func topicRequest<T: Decodable>(_ bot: String, path: String, method: String = "GET",
                                             fields: [String: String]? = nil, expected: Int = 200) async throws -> T {
        guard !preview, signedIn, let account = workspace.account else { throw SkiffError.invalidInput }
        let owner = draftGeneration
        @MainActor func current() -> Bool {
            owner == draftGeneration && signedIn && workspace.account?.user_id == account.user_id &&
            workspace.account?.subject == account.subject && !deletingBotIDs.contains(bot) &&
            workspace.bots.contains { $0.id == bot && $0.deleting_at == nil }
        }
        let data = try await auth.sessionRequest(path, method: method, fields: fields, expected: expected, active: current)
        try Task.checkCancellation()
        guard current() else { throw CancellationError() }
        return try JSONDecoder().decode(T.self, from: data)
    }

    private func topicsPath(_ bot: String) -> String { "/api/v1/bots/" + HTTPClient.segment(bot) + "/topics" }

    func fetchTopics(_ bot: String, archived: Bool = false, offset: Int = 0, limit: Int = 4) async throws -> TopicPage {
        let status = archived ? "archived" : "active"
        let version = topics.changes[bot, default: 0]
        let path = topicsPath(bot) + "?status=\(status)&limit=\(limit)&offset=\(offset)"
        let page: TopicPage = preview ? previewTopicPage(bot, status: status, offset: offset, limit: limit) :
            try await topicRequest(bot, path: path)
        guard version == topics.changes[bot, default: 0] else { throw CancellationError() }
        let user = workspace.account?.user_id
        guard page.main_session.belongs(to: bot, user: user, status: nil),
              mainSession(bot).map({ $0.id == page.main_session.id }) ?? true,
              page.items.count <= limit, !page.has_more || !page.items.isEmpty,
              Set(page.items.map(\.id)).count == page.items.count,
              page.items.allSatisfy({ $0.id != page.main_session.id && $0.belongs(to: bot, user: user, status: status) })
        else { throw SkiffError.invalidResponse }
        try mergeTopicRows([page.main_session] + page.items)
        if !archived && offset == 0 {
            topics.recent[bot] = page.items.prefix(4).map(\.id)
            topics.loaded[bot] = version
        }
        return page
    }

    // A split receipt also carries the opening page. Fill a preceding SSE
    // summary without overwriting a newer history, draft or read state.
    private func mergeTopicRows(_ metadata: [Conversation]) throws {
        var next = conversations
        for row in metadata {
            guard let i = next.firstIndex(where: { $0.id == row.id }) else { next.append(row); continue }
            guard next[i].botID == row.botID, next[i].user_id == nil || next[i].user_id == row.user_id,
                  next[i].is_main == nil || next[i].is_main == row.is_main else { throw SkiffError.invalidResponse }
            if row.older(than: next[i]) { continue }
            if next[i].messages.isEmpty, next[i].next_before_cursor == nil, !row.messages.isEmpty {
                next[i].messages = row.messages
                next[i].next_before_cursor = row.next_before_cursor
                next[i].history_pending = nil
                if let activity = row.runtime_activity { next[i].runtime_activity = activity }
            }
            next[i].user_id = row.user_id
            next[i].is_main = row.is_main
            next[i].topic_status = row.topic_status
            next[i].closed_at = row.closed_at
            if let title = topicTitle(row.title), Conversation.parseDate(row.updated_at) >= Conversation.parseDate(next[i].updated_at) {
                next[i].title = title
            }
        }
        if conversations != next { conversations = next }
    }

    func createTopic(_ bot: String, title: String) async throws -> String {
        guard let clean = topicTitle(title) else { throw SkiffError.invalidInput }
        var row: Conversation
        if preview {
            row = Conversation(botID: bot, title: clean)
            row.is_main = false
            row.user_id = workspace.account?.user_id
            row.topic_status = "active"
        } else {
            row = try await topicRequest(bot, path: topicsPath(bot), method: "POST", fields: ["title": clean], expected: 201)
        }
        guard row.belongs(to: bot, user: workspace.account?.user_id, status: "active"), row.title == clean
        else { throw SkiffError.invalidResponse }
        try mergeTopicRows([row])
        revision += 1
        topics.invalidate(bot)
        return row.id
    }

    func setArchived(_ row: Conversation, _ value: Bool) async throws {
        let bot = row.botID
        let status = value ? "archived" : "active"
        guard let current = chatConversation(row.id), current.botID == bot, current.is_main == false,
              current.topic_status == (value ? "active" : "archived"), current.deleting_at == nil else { throw SkiffError.invalidInput }
        let index = topics
        guard index.pending.insert(row.id).inserted else { return }
        defer { index.pending.remove(row.id) }
        var response = current
        if preview {
            response.topic_status = status
            if value { retireDestination(row) }
        } else {
            response = try await topicRequest(bot, path: sessionPath(row.id, suffix: "/topic"),
                                              method: "PATCH", fields: ["status": status])
        }
        guard response.id == row.id, response.belongs(to: bot, user: workspace.account?.user_id, status: status)
        else { throw SkiffError.invalidResponse }
        try mergeTopicRows([response])
        revision += 1
        topics.invalidate(bot)
    }

    func findTopic(_ id: String, bot: String) async throws -> Conversation {
        let firstArchived = chatConversation(id)?.archived == true || topics.recheck == id
        for archived in [firstArchived, !firstArchived] {
            var offset = 0
            repeat {
                let page = try await fetchTopics(bot, archived: archived, offset: offset, limit: 100)
                if let row = page.items.first(where: { $0.id == id }) { return row }
                if !page.has_more { break }
                offset += page.items.count
            } while true
        }
        throw SkiffError.invalidResponse
    }

    private func replaceProposal(_ id: String, sessionID: String, with split: TopicSplit) throws {
        guard let i = conversations.firstIndex(where: { $0.id == sessionID && $0.is_main == true }),
              let old = conversations[i].message(id)?.topic_split,
              old.status == "pending" || (old.status == split.status && old.session_id == split.session_id)
        else { throw SkiffError.invalidResponse }
        if let j = conversations[i].messages.firstIndex(where: { $0.id == id }) {
            conversations[i].messages[j].topic_split = split
        }
        if let window = conversations[i].window, let j = window.history.messages.firstIndex(where: { $0.id == id }) {
            var messages = window.history.messages
            messages[j].topic_split = split
            conversations[i].window = .init(history: ChatHistory(messages), before: window.before, after: window.after)
        }
        topics.edits[id] = nil
    }

    func resolveSplit(_ id: String, sessionID: String, title: String?) async throws -> String? {
        struct Receipt: Decodable {
            let topic_split: TopicSplit
            let session_id: String?
            let session: Conversation?
        }
        guard let main = chatConversation(sessionID), mainSession(main.botID)?.id == sessionID,
              let message = main.message(id), case .split(let card) = message.topicCard(in: main),
              card.status == "pending", activeConversation == sessionID else { throw SkiffError.invalidInput }
        let bot = main.botID
        let visit = chatVisit
        let owner = conversationOwner
        let index = topics
        var fields = ["proposal_id": id, "decision": title == nil ? "decline" : "accept"]
        if let title {
            guard let clean = topicTitle(title) else { throw SkiffError.invalidInput }
            fields["title"] = clean
        }
        guard index.pending.insert(id).inserted else { return nil }
        defer { index.pending.remove(id) }
        do {
            if index.needsRead.contains(id) { throw SkiffError.invalidResponse }
            let ack: Receipt = try await topicRequest(bot, path: sessionPath(sessionID, suffix: "/topic-split"),
                                                      method: "POST", fields: fields)
            let split = ack.topic_split
            guard split.valid(id, main: sessionID) else { throw SkiffError.invalidResponse }
            if title == nil {
                guard split.status == "declined", ack.session == nil, ack.session_id == nil else { throw SkiffError.invalidResponse }
                try replaceProposal(id, sessionID: sessionID, with: split)
                return nil
            }
            guard split.status == "accepted", let row = ack.session, row.id == split.session_id, row.id == ack.session_id,
                  row.belongs(to: bot, user: workspace.account?.user_id, status: "active")
            else { throw SkiffError.invalidResponse }
            try replaceProposal(id, sessionID: sessionID, with: split)
            // A remote archive may have reached this window before the receipt.
            guard chatConversation(row.id)?.archived != true else { return nil }
            try mergeTopicRows([row])
            revision += 1
            index.invalidate(bot)
            return chatVisit == visit && conversationOwner == owner && activeConversation == sessionID ? row.id : nil
        } catch {
            guard topics === index, !Task.isCancelled, !(error is CancellationError), signedIn,
                  mainSession(bot)?.id == sessionID else { throw CancellationError() }
            index.needsRead.insert(id)
            // A timeout may hide a successful write. A recovery read never navigates.
            let page = try await historyPage(sessionID, through: id)
            guard topics === index, let fresh = page.items.first(where: { $0.id == id }),
                  case .split(let split) = fresh.topicCard(in: main) else { throw error }
            index.needsRead.remove(id)
            if split.status == "pending" { throw error }
            try replaceProposal(id, sessionID: sessionID, with: split)
            index.invalidate(bot)
            return nil
        }
    }
}

struct SessionCleanup {
    struct Info: Decodable {
        let size_bytes: Int64
        let estimated: Bool
        let version: String
    }
    let row: Conversation
    let info: Info
    let deleting: Bool
    let owner: UUID
}

extension AppState {
    func requestSessionCleanup(_ row: Conversation, deleting: Bool = false) async {
        guard let current = chatConversation(row.id), current.botID == row.botID,
              !deleting || current.is_main != true else { return }
        let owner = draftGeneration
        await perform {
            let info: SessionCleanup.Info
            if preview {
                let files = current.messages.flatMap { $0.attachments ?? [] } + drafts(for: row.id).compactMap(\.attachment)
                info = .init(size_bytes: files.filter { $0.cleared != true }.reduce(0) { $0 + $1.size_bytes },
                             estimated: false, version: "preview")
            } else {
                info = try await topicRequest(current.botID, path: sessionPath(current.id, suffix: "/cache"))
            }
            guard info.size_bytes >= 0, !info.version.isEmpty, owner == draftGeneration else { throw SkiffError.invalidResponse }
            sessionCleanup = SessionCleanup(row: current, info: info, deleting: deleting, owner: owner)
        }
    }

    func confirmSessionCleanup(_ request: SessionCleanup) async {
        let id = request.row.id
        guard request.owner == draftGeneration, let row = chatConversation(id), row.botID == request.row.botID else { return }
        if request.deleting { await deleteConversation(row); return }
        await perform {
            guard !drafts(for: id).contains(where: \.pending) else { throw SkiffError.http(409, "SESSION_CACHE_BUSY") }
            var pending = false
            if preview {
                endpoint.discardFiles(self, sessionID: id)
                if let i = conversations.firstIndex(where: { $0.id == id }) {
                    conversations[i].messages = row.messages.map { message in
                        var item = message
                        item.attachments = message.attachments?.map {
                            var file = $0
                            file.content_url = nil
                            file.cleared = true
                            return file
                        }
                        return item
                    }
                }
            } else {
                struct Receipt: Decodable { let pending: Bool }
                let path = sessionPath(id, suffix: "/cache?version=" + HTTPClient.segment(request.info.version))
                let receipt: Receipt = try await topicRequest(row.botID, path: path, method: "DELETE")
                pending = receipt.pending
            }
            attachmentDrafts[id] = nil
            if canvasHost?.state.scope.session == id { canvasHost = nil }
            if !preview { try await reload(sessionIDs: [id]) }
            showLocalToast(zh: pending ? "设备上线后将自动释放空间" : "会话缓存已清理",
                           en: pending ? "Space will be freed when the device reconnects" : "Chat cache cleared",
                           resourceType: "session", resourceID: id)
        }
    }

    func cleanupMessage(_ request: SessionCleanup) -> String {
        let info = request.info, row = request.row
        let name = row.is_main == true ? preferences.text("主会话", "Main") : row.displayTitle(chinese: preferences.chinese)
        let size = ByteCountFormatter.string(fromByteCount: info.size_bytes, countStyle: .file)
        let sizeText = info.estimated ? preferences.text("预计可释放", "Estimated space") : preferences.text("可释放空间", "Space to free")
        let action = request.deleting ? deleteConfirmationMessage(row) : preferences.text(
            "仅清理「\(name)」中上传的附件和生成的临时文件，保留聊天记录和记忆。",
            "Only uploads and temporary files in “\(name)” will be cleared. Messages and memory will stay.")
        return sizeText + " " + size + "\n\n" + action +
            preferences.text("不影响项目代码和另存到其他位置的文件。", " Project code and files saved elsewhere are unaffected.") +
            (info.estimated ? preferences.text("\n离线设备将在上线后自动清理。", "\nUnavailable devices will clear their files when they reconnect.") : "")
    }
}
