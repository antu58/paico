import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
    struct PendingAttachment: Identifiable, Equatable {
        var id = UUID().uuidString
        var filename: String
        var size: Int64
        var image: Bool
        var attachment: Attachment?
        var deviceFile: DeviceFileRef?
        var pending: Bool { attachment == nil && deviceFile == nil }
    }
    struct UploadInput {
        var bytes: Data; var filename: String; var mime: String
        var isImage: Bool { ["image/png", "image/jpeg", "image/webp", "image/gif"].contains(mime) }
        nonisolated static func rasterMIME(_ bytes: Data) -> String? {
            if bytes.starts(with: [137, 80, 78, 71, 13, 10, 26, 10]) { return "image/png" }
            if bytes.starts(with: [255, 216, 255]) { return "image/jpeg" }
            if bytes.starts(with: "GIF87a".utf8) || bytes.starts(with: "GIF89a".utf8) { return "image/gif" }
            if bytes.starts(with: "RIFF".utf8), bytes.dropFirst(8).starts(with: "WEBP".utf8) { return "image/webp" }
            return nil
        }
    }
    final class DraftText: ObservableObject {
        @Published var value: String
        init(_ value: String = "") { self.value = value }
    }

    // One unused chat per member in the current account. Its preallocated ID is
    // also the server ID after admission, so navigation and stream ownership
    // never need to change identity during promotion.
    struct NewChatDraft {
        let accountID: String
        let botID: String
        let draftSessionId: String
        var storageKey: String { botID }
        let createdAt = Conversation.now()
        var text = DraftText()
        var submitting = false
        var shell: Conversation?
        var shellRequested = false
    }

    func hasDraftText(_ text: String) -> Bool {
        !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
    func hasDraftContent(_ id: String?) -> Bool {
        hasDraftText(draftText(for: id)) || !drafts(for: id).isEmpty || localSends.contains { $0.sessionID == id }
    }
    func initialChat(for botID: String) -> String? {
        mainSession(botID)?.id
    }
    func resumableChat(_ botID: String) -> String? {
        if let draft = pendingNewChat(botID) { return draft }
        let candidates = conversations.filter {
            $0.botID == botID && collapsedConversations[$0.id] == nil && $0.closed_at == nil && hasDraftContent($0.id)
        }
        return candidates.first { $0.id == lastEditedHistory[botID] }?.id ?? Conversation.ordered(candidates).first?.id
    }
    func pendingNewChat(_ botID: String) -> String? {
        if let draft = newChatDrafts[botID], draft.accountID == workspace.account?.user_id,
           hasDraftContent(draft.draftSessionId) { return draft.draftSessionId }
        guard let id = attachmentShellByBot[botID], hasDraftContent(id),
              let row = conversations.first(where: { $0.id == id && $0.botID == botID }),
              !row.hasHistory, !row.foregroundBusy, row.closed_at == nil else { return nil }
        return id
    }
    func isPendingNewChat(_ id: String?) -> Bool {
        guard let id else { return false }
        if newChatDraft(for: id) != nil { return hasDraftContent(id) }
        return attachmentShellByBot.first(where: { $0.value == id }).map { pendingNewChat($0.key) == id } ?? false
    }
    struct DraftFocusRequest: Equatable {
        let targetDraftID: String
        let token: UInt
    }

    // Ordinary navigation/newChat/SSE never request keyboard focus.
    func requestDraftFocus(_ id: String) {
        guard newChatDraft(for: id) != nil || isPendingNewChat(id) else { return }
        draftFocusRequestToken &+= 1
        draftFocusRequest = .init(targetDraftID: id, token: draftFocusRequestToken)
    }
    func consumeDraftFocus(_ request: DraftFocusRequest, selected: String?) -> Bool {
        guard draftFocusRequest == request, request.targetDraftID == selected,
              newChatDraft(for: selected) != nil || isPendingNewChat(selected) else { return false }
        draftFocusRequest = nil
        return true
    }
    func cancelDraftFocus(for id: String) {
        if draftFocusRequest?.targetDraftID == id { draftFocusRequest = nil }
    }

    func newChatDraft(for sessionID: String?) -> NewChatDraft? {
        guard let sessionID else { return nil }
        return newChatDrafts.values.first { $0.draftSessionId == sessionID }
    }
    func chatConversation(_ id: String?) -> Conversation? {
        guard let id else { return nil }
        if let existing = conversations.first(where: { $0.id == id }) { return existing }
        guard let draft = newChatDraft(for: id) else { return nil }
        var presentation = draft.shell ?? Conversation(id: id, botID: draft.botID)
        if draft.shell == nil {
            presentation.created_at = draft.createdAt
            presentation.updated_at = draft.createdAt
        }
        return presentation
    }
    func draftInput(for id: String?) -> DraftText? {
        guard let id else { return nil }
        return newChatDraft(for: id)?.text ?? unsentMessages[id]
    }
    func draftText(for id: String?) -> String { draftInput(for: id)?.value ?? "" }
    func draftPreview(for id: String) -> String? {
        let text = draftText(for: id).split(whereSeparator: \.isWhitespace).joined(separator: " ")
        return text.isEmpty ? nil : text
    }

    // Present unsent text locally without inserting a synthetic record in server history.
    func conversationRows(for botID: String, sidebar: Bool = false) -> [Conversation] {
        let rows = conversations(for: botID, shortlist: sidebar)
        guard let draft = newChatDrafts[botID], draft.accountID == workspace.account?.user_id,
              hasDraftText(draft.text.value) || localSends.contains(where: { $0.sessionID == draft.draftSessionId }),
              !rows.contains(where: { $0.id == draft.draftSessionId }),
              let row = chatConversation(draft.draftSessionId) else { return rows }
        return [row] + rows
    }

    func discardEmptyComposer(_ id: String) {
        guard !hasDraftContent(id) else { return }
        if let draft = newChatDraft(for: id) {
            if !draft.submitting { discardNewChat(id) }
        } else if unsentMessages[id] != nil {
            unsentMessages.removeValue(forKey: id)
            persistDrafts()
        }
    }
    func discardNewChat(_ id: String) {
        guard let draft = newChatDraft(for: id) else { return }
        localSends.removeAll { $0.sessionID == id }
        cancelDraftFocus(for: id)
        invalidateUpload(sessionID: id)
        newChatDrafts.removeValue(forKey: draft.storageKey)
        shellRequests.removeValue(forKey: id)?.task.cancel()
        attachmentDrafts.removeValue(forKey: id)
        if activeConversation == id { leaveConversation(id, owner: conversationOwner) }
    }
    func clearNewChats() {
        flushDrafts()
        draftFocusRequest = nil
        draftGeneration = UUID()
        composingDrafts.removeAll()
        topics = TopicIndex()
        attachmentShellByBot.removeAll()
        lastEditedHistory.removeAll()
        for draft in newChatDrafts.values {
            attachmentDrafts.removeValue(forKey: draft.draftSessionId)
            if activeConversation == draft.draftSessionId { leaveConversation(draft.draftSessionId, owner: conversationOwner) }
        }
        for request in shellRequests.values { request.task.cancel() }
        shellRequests.removeAll()
        newChatDrafts.removeAll()
    }
    func promoteNewChat(_ row: Conversation, admittedMessage: Bool) {
        guard let draft = newChatDraft(for: row.id), draft.botID == row.botID else {
            if !conversations.contains(where: { $0.id == row.id }) { conversations.append(row) }
            return
        }
        // Install the real row before removing the draft. The active view
        // keeps the same ID and owner; a late response cannot navigate.
        revision += 1
        if !conversations.contains(where: { $0.id == row.id }) { conversations.append(row) }
        if !admittedMessage && !(row.draft_attachments ?? []).isEmpty {
            attachmentShellByBot[row.botID] = row.id
        }
        cancelDraftFocus(for: row.id)
        newChatDrafts.removeValue(forKey: draft.storageKey)
        if !draft.text.value.isEmpty {
            setDraftText(draft.text.value, sessionID: row.id)
        }
        if activeConversation == row.id { revealConversation(row.id) }
    }
    func demoteEmptyChat(_ row: Conversation) {
        guard newChatDrafts[row.botID] == nil, collapsedConversations[row.id] == nil, let account = workspace.account?.user_id,
              workspace.bots.contains(where: { $0.id == row.botID && $0.deleting_at == nil }) else { return }
        var draft = NewChatDraft(accountID: account, botID: row.botID, draftSessionId: row.id)
        draft.shell = row
        draft.shell?.draft_attachments = []
        draft.text = unsentMessages.removeValue(forKey: row.id) ?? DraftText()
        newChatDrafts[row.botID] = draft
        persistDrafts()
    }
    func ensureAttachmentShell(botID: String, sessionID: String) async throws {
        if conversations.contains(where: { $0.id == sessionID && $0.botID == botID }) { return }
        guard let draft = newChatDraft(for: sessionID), draft.botID == botID else { throw CancellationError() }
        if draft.shell != nil { return }
        let generation = draftGeneration
        let request: ShellRequest
        if let existing = shellRequests[sessionID] { request = existing }
        else {
            let source = endpoint
            newChatDrafts[draft.storageKey]?.shellRequested = true
            let task = Task { try await source.createShell(self, botID: botID, sessionID: sessionID) }
            request = ShellRequest(task: task)
            shellRequests[sessionID] = request
        }
        defer {
            if generation == draftGeneration, shellRequests[sessionID]?.token == request.token {
                shellRequests.removeValue(forKey: sessionID)
            }
        }
        let row = try await request.task.value
        guard generation == draftGeneration, row.id == sessionID, row.botID == botID else { throw SkiffError.invalidResponse }
        if let current = newChatDraft(for: sessionID) { newChatDrafts[current.storageKey]?.shell = row }
        else if !conversations.contains(where: { $0.id == sessionID }) { throw CancellationError() }
    }

    func drafts(for sessionID: String?) -> [PendingAttachment] { sessionID.flatMap { attachmentDrafts[$0] } ?? [] }
    func requiresDeleteConfirmation(_ c: Conversation) -> Bool {
        let current = chatConversation(c.id) ?? c
        return current.requiresDeleteConfirmation || hasTextDraft(current) || !drafts(for: c.id).isEmpty
    }
    func hasAttachments(_ c: Conversation) -> Bool {
        let current = chatConversation(c.id) ?? c
        return !(current.draft_attachments ?? []).isEmpty || drafts(for: c.id).contains { $0.attachment != nil || $0.image } ||
            current.messages.contains { !($0.attachments ?? []).isEmpty }
    }
    func hasTextDraft(_ c: Conversation) -> Bool { hasDraftText(draftText(for: c.id)) }
    func protectedStatusLabels(_ c: Conversation) -> [String] {
        var labels: [String] = []
        if c.unread { labels.append(preferences.text("未读", "Unread")) }
        if c.status == "running" { labels.append(preferences.text("进行中", "Running")) }
        if c.needs_you { labels.append(preferences.text("需要你", "Needs you")) }
        return labels
    }
    func confirmationStatusLine(_ labels: [String]) -> String {
        guard !labels.isEmpty else { return "" }
        return preferences.text("当前会话：", "Conversation: ") +
            labels.joined(separator: preferences.text("、", ", ")) + "\n"
    }
    func deleteConfirmationMessage(_ c: Conversation) -> String {
        let current = conversations.first { $0.id == c.id } ?? c
        var labels = protectedStatusLabels(current)
        let attachments = hasAttachments(current)
        if attachments { labels.append(preferences.text("含附件", "Has attachments")) }
        if hasTextDraft(current) { labels.append(preferences.text("含草稿", "Has draft text")) }
        let title = current.displayTitle(chinese: preferences.chinese)
        return confirmationStatusLine(labels) + preferences.text(
            "将删除「\(title)」，同步清空所有设备上该话题的聊天记录和相应缓存，无法恢复。离线设备下次上线时补清。保留其他话题和派派的长期记忆。",
            "“\(title)” will be permanently deleted. Chats and caches will clear on all devices, including offline devices when they reconnect. Other topics and long-term memory stay.")
    }
    func closeConfirmationMessage(_ c: Conversation) -> String {
        let current = conversations.first { $0.id == c.id } ?? c
        if current.connector_kind == .feishu || current.connector_kind == .wechat {
            return confirmationStatusLine(protectedStatusLabels(current)) +
                preferences.text("下条渠道消息将新建会话。已有消息可在历史中查看。", "The next channel message will start a new conversation. Past messages remain in history.")
        }
        return confirmationStatusLine(protectedStatusLabels(current)) +
            preferences.text("关闭后将从左侧列表收起，仍可在话题中找回。", "Closing hides it from the sidebar. You can still find it in Topics.")
    }
    func restoreDraftsIfNeeded() {
        guard !preview, let account = workspace.account, let session else { return }
        let hash = SHA256.hash(data: Data((session.origin + "|" + account.user_id).utf8)).map { String(format: "%02x", $0) }.joined()
        let key = "chat.drafts." + hash
        guard draftScope != key else { return }
        draftScope = key
        replyDrafts = preferences.defaults.data(forKey: key + ".replies").flatMap {
            try? JSONDecoder().decode([String: ReplyTarget].self, from: $0)
        } ?? [:]
        preferences.defaults.removeObject(forKey: key + ".intents")
        unsentMessages = (preferences.defaults.dictionary(forKey: key + ".text") as? [String: String] ?? [:]).filter { hasDraftText($0.value) }.mapValues(DraftText.init)
        preferences.defaults.removeObject(forKey: key)
    }
    func persistReplies() {
        guard let draftScope else { return }
        preferences.defaults.set(try? JSONEncoder().encode(replyDrafts), forKey: draftScope + ".replies")
    }
    func flushDrafts() {
        if draftWrite != nil { persistDrafts() }
    }
    func persistDrafts() {
        draftWrite?.cancel()
        draftWrite = nil
        guard let draftScope else { return }
        preferences.defaults.set(unsentMessages.mapValues(\.value).filter { hasDraftText($0.value) }, forKey: draftScope + ".text")
    }
    func reconcileDrafts(_ sessions: [Conversation]) {
        let ids = Set(sessions.map(\.id))
        for id in Set(attachmentDrafts.keys).union(unsentMessages.keys).union(replyDrafts.keys) where !ids.contains(id) && newChatDraft(for: id) == nil { clearDrafts(sessionID: id) }
        for conversation in sessions {
            reconcileDrafts(sessionID: conversation.id, attachments: conversation.draft_attachments)
        }
    }
    func reconcileDrafts(sessionID: String, attachments: [Attachment]?) {
        guard let attachments else { return }
        let existing = drafts(for: sessionID)
        let inFlight = Set(localSends.filter { $0.sessionID == sessionID }.flatMap { $0.slots.compactMap { $0.attachment?.id } })
            .subtracting(existing.compactMap { $0.attachment?.id })
        let available = attachments.filter { !inFlight.contains($0.id) }
        var remaining = Set(available.map(\.id))
        func slot(_ attachment: Attachment, key: String) -> PendingAttachment {
            PendingAttachment(id: key, filename: attachment.filename, size: attachment.size_bytes,
                              image: attachment.isImage, attachment: attachment)
        }
        var next = existing.compactMap { draft -> PendingAttachment? in
            guard let id = draft.attachment?.id else { return draft }
            guard remaining.remove(id) != nil, let item = available.first(where: { $0.id == id }) else { return nil }
            return slot(item, key: draft.id)
        }
        next.append(contentsOf: available.filter { remaining.contains($0.id) }.map { slot($0, key: $0.id) })
        if existing != next { attachmentDrafts[sessionID] = next }
    }
    func clearDrafts(sessionID: String) {
        invalidateUpload(sessionID: sessionID)
        endpoint.discardFiles(self, sessionID: sessionID)
        attachmentDrafts.removeValue(forKey: sessionID)
        if canvasHost?.state.scope.session == sessionID { canvasHost = nil }
        localSends.removeAll { $0.sessionID == sessionID }
        submittedDrafts[sessionID] = nil
        unsentMessages.removeValue(forKey: sessionID)
        if replyDrafts.removeValue(forKey: sessionID) != nil { persistReplies() }
        persistDrafts()
    }
    func clearAttachmentReferences() {
        clearNewChats()
        if let draftScope {
            for suffix in ["", ".text", ".intents", ".replies"] { preferences.defaults.removeObject(forKey: draftScope + suffix) }
        }
        replyDrafts = [:]
        submittedDrafts = [:]
        canvasHost = nil
        localSends = []
        draftScope = nil
        attachmentDrafts = [:]
        unsentMessages = [:]

        uploadScopes = [:]; uploadErrors = [:]; attachmentBatch = nil
        let pendingTransfers = outgoingChatTransfers.values
        outgoingChatTransfers = [:]
        for transfer in pendingTransfers { transfer.cancel() }
    }
    func composing(_ active: Bool, sessionID: String) {
        if active {
            if composingDrafts[sessionID] == nil { composingDrafts[sessionID] = [] }
        } else if let pending = composingDrafts.removeValue(forKey: sessionID) {
            for text in pending { restoreQueuedText(text, sessionID: sessionID) }
        }
    }

    func restoreQueuedText(_ text: String, sessionID: String) {
        guard !text.isEmpty else { return }
        if composingDrafts[sessionID] != nil {
            composingDrafts[sessionID]?.append(text)
            return
        }
        let draft = draftText(for: sessionID)
        setDraftText(draft.isEmpty ? text : text + "\n" + draft, sessionID: sessionID)
    }

    func setDraftText(_ value: String, sessionID: String) {
        submittedDrafts[sessionID] = nil
        let present = hasDraftText(value)
        func update(_ text: DraftText) {
            if hasDraftText(text.value) != present { objectWillChange.send() }
            text.value = value
        }
        if let draft = newChatDraft(for: sessionID) { return update(draft.text) }
        guard let row = conversations.first(where: { $0.id == sessionID }) else { return }
        if present { lastEditedHistory[row.botID] = sessionID }
        if value.isEmpty { unsentMessages.removeValue(forKey: sessionID) }
        else if let text = unsentMessages[sessionID] { update(text) }
        else { unsentMessages[sessionID] = DraftText(value) }
        guard draftScope != nil else { return }
        guard present else { persistDrafts(); return }
        draftWrite?.cancel()
        draftWrite = Task { [weak self] in
            do { try await Task.sleep(for: .milliseconds(250)) } catch { return }
            guard !Task.isCancelled else { return }
            self?.persistDrafts()
        }
    }
}
