import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
    func clearAvatarPulse(_ sessionID: String) {
        avatarPulseTasks.removeValue(forKey: sessionID)?.cancel()
        avatarPulses.removeValue(forKey: sessionID)
    }
    func setAvatarPulse(_ sessionID: String, turn: String, mood: SoftAvatarState, duration: Duration) {
        clearAvatarPulse(sessionID)
        let pulse = SoftAvatarPulse(turn: turn, state: mood)
        avatarPulses[sessionID] = pulse
        avatarPulseTasks[sessionID] = Task { [weak self] in
            do { try await Task.sleep(for: duration) } catch { return }
            guard let self, self.avatarPulses[sessionID] == pulse else { return }
            self.clearAvatarPulse(sessionID)
        }
    }
    func reconcileAvatarTurnPulses(previous: [Conversation]) {
        for conversation in conversations {
            if let pulse = avatarPulses[conversation.id], let next = conversation.active_turn_id, next != pulse.turn {
                clearAvatarPulse(conversation.id)
            }
        }
        // A durable reply can arrive before the ephemeral stream-end event,
        // or when a reconnect missed it. Only a settled, non-interrupted
        // assistant reply for the previously active turn counts as complete.
        for former in previous {
            guard let turn = former.active_turn_id,
                  let next = conversations.first(where: { $0.id == former.id }),
                  !next.foregroundBusy,
                  avatarPulses[next.id]?.state != .complete,
                  next.messages.contains(where: {
                      $0.completes(turn) && $0.interrupted != true &&
                          !["failed", "canceled", "cancelled"].contains($0.status ?? "") && $0.error == nil
                  }),
                  next.messages.contains(where: { $0.user && $0.turn_id == turn && $0.status == "sent" }) else { continue }
            setAvatarPulse(next.id, turn: turn, mood: .complete, duration: .milliseconds(2500))
        }
    }
    func softAvatarState(for conversation: Conversation) -> SoftAvatarState {
        let stream = liveChatStreams.entry(for: conversation)
        let backgroundWork = conversation.executingWorkers ||
            conversation.runtime_activity == nil && workspace.workers.contains { $0.session_id == conversation.id && ["queued", "running"].contains($0.status) }
        return SoftAvatarState.resolve(
            conversation: conversation, stream: stream, pulse: avatarPulses[conversation.id],
            sending: sendingConversationIDs.contains(conversation.id), backgroundWork: backgroundWork)
    }

    func sessionPath(_ id: String, suffix: String = "") -> String {
        "/api/v1/sessions/" + HTTPClient.segment(id) + suffix
    }
    func botSessionsPath(_ bot: String) -> String {
        "/api/v1/bots/" + HTTPClient.segment(bot) + "/sessions"
    }
    func conversations(for botID: String, shortlist: Bool = false) -> [Conversation] {
        let list = conversations.filter { $0.botID == botID }
        return shortlist ? sidebarConversations(for: botID) : Conversation.ordered(list)
    }
    // Closing a tab is local presentation state, never a server-side deletion.
    struct CollapsedConversation: Equatable {
        let last_message_at: String?
        let unread_count: Int
        let unread: Bool
        let status: String
        let needs_you: Bool

        init(_ c: Conversation) {
            last_message_at = c.last_message_at
            unread_count = c.unread_count
            unread = c.unread
            status = c.status
            needs_you = c.needs_you
        }
    }

    func reconcileCollapsedConversations() {
        guard !collapsedConversations.isEmpty || !revealedClosedConversations.isEmpty else { return }
        let ids = Set(conversations.map(\.id))
        let revealed = revealedClosedConversations.intersection(ids)
        if revealed != revealedClosedConversations { revealedClosedConversations = revealed }
        var unchanged = collapsedConversations.filter { ids.contains($0.key) }
        for c in conversations {
            if let closed = unchanged[c.id], closed != CollapsedConversation(c) {
                unchanged.removeValue(forKey: c.id)
            }
        }
        if unchanged != collapsedConversations { collapsedConversations = unchanged }
    }
    func collapseConversation(_ id: String, confirmed: Bool = false) -> Bool {
        guard let c = conversations.first(where: { $0.id == id }),
              c.is_main != true, confirmed || !c.requiresCloseConfirmation else { return false }
        if activeConversation == id { leaveConversation(id, owner: conversationOwner) }
        revealedClosedConversations.remove(id)
        if attachmentShellByBot[c.botID] == id { attachmentShellByBot.removeValue(forKey: c.botID) }
        collapsedConversations[id] = CollapsedConversation(c)
        return true
    }
    func revealConversation(_ id: String) {
        guard let row = conversations.first(where: { $0.id == id }) else { return }
        if collapsedConversations[id] != nil { collapsedConversations.removeValue(forKey: id) }
        if row.closed_at != nil, !revealedClosedConversations.contains(id) { revealedClosedConversations.insert(id) }
    }
    func sidebarConversations(for botID: String) -> [Conversation] {
        let rows = conversations.filter {
            $0.botID == botID && collapsedConversations[$0.id] == nil && ($0.closed_at == nil || revealedClosedConversations.contains($0.id))
        }
        let drafts = Set(rows.filter { hasDraftContent($0.id) }.map(\.id))
        // Reserve room for the local conversation before adding it to the visible rows.
        let reserved = newChatDrafts[botID].map { hasDraftContent($0.draftSessionId) ? 1 : 0 } ?? 0
        return Conversation.shortlist(rows, draftIDs: drafts, reservedDrafts: reserved)
    }
    func ensureConversations() {
        conversations.removeAll { c in !workspace.bots.contains { $0.id == c.botID } }
        let invalid = newChatDrafts.values.filter { draft in
            draft.accountID != workspace.account?.user_id || !workspace.bots.contains { $0.id == draft.botID && $0.deleting_at == nil }
        }
        for draft in invalid { discardNewChat(draft.draftSessionId) }
    }
    func newConversation(_ botID: String) async -> String? {
        newChat(botID)
    }
    func newChat(_ botID: String, focus: Bool = false) -> String? {
        guard let account = workspace.account?.user_id, signedIn, !deletingBotIDs.contains(botID), hosts?.baseline?.bots[botID]?.needsSetup != true,
              workspace.bots.contains(where: { $0.id == botID && $0.deleting_at == nil }) else { return nil }
        if let id = pendingNewChat(botID) ?? newChatDrafts[botID]?.draftSessionId {
            if focus { requestDraftFocus(id) }
            return id
        }
        let id = UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
        newChatDrafts[botID] = NewChatDraft(accountID: account, botID: botID, draftSessionId: id)
        if focus { requestDraftFocus(id) }
        return id
    }
    func activateConversation(_ id: String, owner: UUID? = nil, readingEarlier: Bool = false) async {
        guard chatConversation(id) != nil else { return }
        if let previous = activeConversation, previous != id { discardEmptyComposer(previous) }
        revealConversation(id)
        conversationOwner = owner
        if activeConversation != id { activeConversation = id }
        if self.readingEarlier != readingEarlier {
            self.readingEarlier = readingEarlier
            renewViewLease()
        }
        if newChatDraft(for: id) != nil { pendingConversationActivation = nil; return }
        if let row = chatConversation(id), row.window != nil || (!preview && row.next_before_cursor != nil && !row.unread) { return }
        if busy {
            endpoint.deferRead(self, id: id)
            return
        }
        pendingConversationActivation = nil
        await perform(automatic: true, retrySessionIDs: [id]) { try await loadMessagesAndRead(id) }
    }
    func activatePendingConversation() async {
        guard !busy, let id = pendingConversationActivation else { return }
        pendingConversationActivation = nil
        guard activeConversation == id else { return }
        await activateConversation(id, owner: conversationOwner)
    }
    func leaveConversation(_ id: String, owner: UUID? = nil, preserveComposer: Bool = false) {
        // SwiftUI may mount the next chat before the previous view disappears,
        // even for the same conversation when a split view changes layout.
        guard activeConversation == id, conversationOwner == owner else { return }
        activeConversation = nil
        conversationOwner = nil
        if pendingConversationActivation == id { pendingConversationActivation = nil }
        if !preserveComposer { discardEmptyComposer(id) }
    }
    func markReadLocally(_ id: String, receipt: Conversation? = nil, preservingCollapse: Bool = false) {
        guard let index = conversations.firstIndex(where: { $0.id == id }) else { return }
        var read = conversations[index]
        if let receipt {
            read.unread_count = 0
            read.revision = receipt.revision
            read.last_read_at = receipt.last_read_at
        } else { read.markRead() }
        // A read request started by a visible chat can finish after its tab was
        // closed. Its own acknowledgement is not new activity in that chat.
        if preservingCollapse, collapsedConversations[id] != nil {
            collapsedConversations[id] = CollapsedConversation(read)
        }
        conversations[index] = read
    }
    func historyPage(_ id: String, before: String = "", after: String = "", through target: String? = nil) async throws -> ItemsPage<ChatMessage> {
        var path = sessionPath(id, suffix: "/messages?message_limit=48")
        if let target { path += "&message_id=" + HTTPClient.segment(target) }
        else if !before.isEmpty { path += "&before_cursor=" + HTTPClient.segment(before) }
        else if !after.isEmpty { path += "&after_cursor=" + HTTPClient.segment(after) }
        let part: ItemsPage<TranscriptRow> = try await repository.get(path)
        try Task.checkCancellation()
        let items = part.items.compactMap(\.message).filter {
            $0.session_id == id || $0.session_id == nil && $0.position == nil
        }.validatingNotices(in: id)
        if let target, !items.contains(where: { $0.id == target && $0.engine_switch == nil }) {
            throw SkiffError.http(404, "Message unavailable")
        }
        return ItemsPage(items: items, next_before_cursor: part.next_before_cursor ?? "",
                         next_after_cursor: part.next_after_cursor, draft_attachments: part.draft_attachments)
    }

    func loadHistory(_ id: String, before: String = "", after: String = "", through target: String? = nil, latest: Bool = false) async throws {
        guard let old = chatConversation(id) else { return }
        if target == nil {
            guard loadingHistory[id] == nil else { return }
            if !after.isEmpty { guard old.window?.after == after else { return } }
            else if !before.isEmpty { guard old.olderCursor == before else { return } }
            else if old.next_before_cursor != nil || (old.window != nil && !latest) { return }
        }
        let generation = draftGeneration, request = UUID()
        loadingHistory[id] = request
        defer { if loadingHistory[id] == request { loadingHistory[id] = nil } }
        let page = try await historyPage(id, before: before, after: after, through: target)
        guard generation == draftGeneration, loadingHistory[id] == request,
              let index = conversations.firstIndex(where: { $0.id == id && $0.botID == old.botID }) else { return }
        var row = conversations[index]
        if !latest && (target != nil || row.window != nil) {
            let window = target == nil ? row.window : nil
            let keep = window?.history.messages ?? []
            let known = Set(keep.map(\.id))
            let extra = page.items.filter { !known.contains($0.id) }
            let messages = after.isEmpty ? extra + keep : keep + extra
            row.window = .init(history: ChatHistory(messages),
                               before: after.isEmpty ? page.next_before_cursor : window?.before,
                               after: window != nil && !before.isEmpty ? window?.after : page.next_after_cursor)
            conversations[index] = row
            renewViewLease()
            return
        }
        guard row.next_before_cursor == old.next_before_cursor else { return }
        let keep = !before.isEmpty || row.messages != old.messages
        let known = Set((keep ? row.messages : []).map(\.id))
        let removed = Set(old.messages.map(\.id)).subtracting(row.messages.map(\.id))
        let rows = page.items.filter { !known.contains($0.id) && !removed.contains($0.id) } + (keep ? row.messages : [])
        row.messages = rows.mergingResources(from: row.messages)
        row.next_before_cursor = page.next_before_cursor
        row.history_pending = nil
        if before.isEmpty, row.draft_attachments == old.draft_attachments {
            row.draft_attachments = page.draft_attachments
            reconcileDrafts(sessionID: id, attachments: page.draft_attachments)
        }
        revision += 1
        conversations[index] = row
        observeAdmissions([row])
        if activeConversation == id, old.history_pending == true { renewViewLease() }
    }

    func showLatest(_ id: String) async throws {
        guard let chat = chatConversation(id) else { return }
        loadingHistory[id] = nil
        if chat.next_before_cursor == nil {
            try await loadHistory(id, latest: true)
        }
        guard let index = conversations.firstIndex(where: { $0.id == id && $0.botID == chat.botID }),
              loadingHistory[id] == nil, conversations[index].history_pending != true else { return }
        searchMessageJump = nil
        conversations[index].window = nil
        guard activeConversation == id else { return }
        readingEarlier = false
        renewViewLease()
        if chatConversation(id)?.unread == true { await markConversationRead(id) }
    }

    func loadMessagesAndRead(_ id: String) async throws {
        try await endpoint.loadMessages(self, id: id)
    }

    func recordConversationRead(_ id: String) async throws {
        let identity = session
        guard let chat = chatConversation(id) else { pendingReads[id] = nil; return }
        if let pending = pendingReads[id], pending != (chat.revision ?? 0) {
            pendingReads[id] = nil
            guard viewingLatest(id), chat.unread else { return }
        }
        let receipt = try await endpoint.recordRead(self, id: id, through: chat.revision)
        guard session == identity else { return }
        if pendingReads[id] == (chat.revision ?? 0) { pendingReads[id] = nil }
        guard let current = chatConversation(id), current.botID == chat.botID, current.revision == chat.revision else { return }
        if let receipt {
            guard receipt.id == chat.id, receipt.botID == chat.botID, !receipt.unread,
                  let revision = receipt.revision, revision > 0, let seen = chat.revision, revision == seen || revision - 1 == seen else {
                requestSync(workspace: true, transfers: false, sessionIDs: [id])
                return
            }
        }
        markReadLocally(id, receipt: receipt, preservingCollapse: activeConversation != id)
    }

    func markConversationRead(_ id: String) async {
        let identity = session
        guard preview || identity != nil else { return }
        let seen = chatConversation(id)?.revision
        do {
            guard sceneActive else { throw CancellationError() }
            try await recordConversationRead(id)
        } catch SkiffError.expired {
            if let identity, session == identity, !Task.isCancelled { await expireSession(identity) }
        } catch {
            if session == identity && chatConversation(id)?.revision == seen &&
                (!sceneActive || MobileConnectionFailure.isTransient(error)) {
                pendingReads[id] = seen ?? 0
                requestSync(workspace: false, transfers: false)
            }
        }
    }
    func canClearAttention(_ c: Conversation) -> Bool {
        c.needs_you && !workspace.collaborations.contains { $0.origin_session_id == c.id && $0.expectsReply && $0.status == "waiting_user" } && c.pendingCard == nil
    }
    func canResetConversation(_ c: Conversation) -> Bool {
        c.canReset && !workspace.collaborations.contains { $0.active && ($0.origin_session_id == c.id || $0.target_session_id == c.id) } && !sendingConversationIDs.contains(c.id) && !workspace.workers.contains { $0.session_id == c.id && $0.active }
    }
    func resetConversationState(_ id: String, status: String? = nil, needsYou: Bool? = nil) async -> Bool {
        await perform {
            guard let c = conversations.first(where: { $0.id == id }),
                  status != "idle" || canResetConversation(c),
                  needsYou != false || canClearAttention(c) else { throw SkiffError.invalidInput }
            try await endpoint.resetConversation(self, id: id, status: status, needsYou: needsYou)
        }
    }
    func requestConversationDeletion(_ c: Conversation) async {
        guard let latest = conversations.first(where: { $0.id == c.id }), latest.is_main != true else { return }
        if requiresDeleteConfirmation(latest) { conversationToDelete = latest }
        else { await deleteConversation(latest) }
    }
    func deleteConversation(_ c: Conversation) async {
        guard c.is_main != true, chatConversation(c.id)?.is_main != true else { return }
        conversationToDelete = nil
        await perform {
            try await endpoint.deleteConversation(self, c: c)
            clearDrafts(sessionID: c.id)
            conversations.removeAll { $0.id == c.id }

            if activeConversation == c.id { activeConversation = nil }
        }
    }
    func prepareSourceConversation(_ botID: String, sessionID: String) async throws {
        if !conversations.contains(where: { $0.id == sessionID && $0.botID == botID }), !preview {
            try await mutateMemberResource(botID) {
                let fresh = try await loadWorkspace(from: workspace, sessionIDs: [sessionID])
                try await applySnapshot(fresh)
            }
        }
        guard conversations.contains(where: { $0.id == sessionID && $0.botID == botID }) else { throw SkiffError.invalidInput }
        revealConversation(sessionID)
    }
    func searchWorkspace(_ request: SearchRequest) async throws -> SearchResponse {
        guard request.valid, signedIn else { throw SkiffError.invalidInput }
        return try await endpoint.search(self, request: request)
    }

    // Resolve the exact server object before leaving the search sheet. A
    // result can be stale, even when the current workspace still has its row.
    // Never use the create-chat path or the sidebar shortlist for navigation.
    @discardableResult func prepareSearchTarget(_ target: SearchTarget) async throws -> WorkspaceTask? {
        guard signedIn else { throw SkiffError.expired }
        return try await endpoint.resolveSearch(self, target: target)
    }

    func resolveRemoteTarget(_ target: SearchTarget) async throws -> WorkspaceTask? {
        let missing = SkiffError.http(404, "search result not found")
        guard !busy, let account = workspace.account, let expectedSession = session else { throw SkiffError.invalidInput }
        busy = true; revision += 1
        defer {
            busy = false; revision += 1
            if pendingConversationActivation != nil { Task { await activatePendingConversation() } }
        }
        func checkAccount() throws {
            try Task.checkCancellation()
            guard !preview, session == expectedSession, workspace.account?.user_id == account.user_id else { throw CancellationError() }
        }
        do {
            switch target {
            case .conversation(let botID, let sessionID, let messageID):
                if !workspace.bots.contains(where: { $0.id == botID }) {
                    let fresh = try await loadWorkspace(from: Workspace(account: account))
                    try checkAccount()
                    try await applySnapshot(fresh)
                }
                let metadata: ItemsPage<Conversation> = try await repository.get(botSessionsPath(botID))
                try checkAccount()
                guard workspace.bots.contains(where: { $0.id == botID && $0.deleting_at == nil }),
                      var found = metadata.items.first(where: { $0.id == sessionID && $0.botID == botID && $0.deleting_at == nil })
                    else { throw missing }
                let history = try await historyPage(sessionID, through: messageID)
                try checkAccount()
                let previous = chatConversation(sessionID)
                guard previous?.botID == nil || previous?.botID == botID else { throw missing }
                if let previous, found.older(than: previous) { found = previous }
                let rows = history.items.mergingResources(from: previous?.messages ?? [])
                if let messageID, !rows.contains(where: { $0.id == messageID }) { throw missing }
                if messageID != nil && (history.next_after_cursor != nil || history.next_before_cursor?.isEmpty == false) {
                    found.window = .init(history: ChatHistory(rows), before: history.next_before_cursor, after: history.next_after_cursor)
                    found.messages = previous?.messages ?? []
                    found.next_before_cursor = previous?.next_before_cursor
                    found.history_pending = found.next_before_cursor == nil
                } else {
                    found.window = nil
                    found.next_before_cursor = history.next_before_cursor
                    found.messages = rows
                    found.draft_attachments = history.draft_attachments
                    observeAdmissions([found])
                    reconcileDrafts(sessionID: sessionID, attachments: history.draft_attachments)
                }
                conversations.upsert(found)
                workspace.sessions.upsert(found)
                revealConversation(sessionID)
                return nil
            case .task(let id):
                guard !id.isEmpty else { throw missing }
                let tasks = try await repository.tasks(status: "all", taskID: id).tasks
                try checkAccount()
                guard let task = tasks.first(where: { $0.id == id }) else { throw missing }
                return task
            }
        } catch SkiffError.expired {
            if !Task.isCancelled { await expireSession(expectedSession) }
            throw SkiffError.expired
        }
    }

}
