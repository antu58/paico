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
        let stream = liveChatStreams.entries[conversation.id]
        let backgroundWork = conversation.executingWorkers ||
            workspace.workers.contains { $0.session_id == conversation.id && ["queued", "running"].contains($0.status) }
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
              confirmed || !c.requiresCloseConfirmation else { return false }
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
        guard let account = workspace.account?.user_id, signedIn, !deletingBotIDs.contains(botID),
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
    func activateConversation(_ id: String, owner: UUID? = nil) async {
        guard chatConversation(id) != nil else { return }
        if let previous = activeConversation, previous != id { discardEmptyComposer(previous) }
        revealConversation(id)
        conversationOwner = owner
        if activeConversation != id { activeConversation = id }
        if newChatDraft(for: id) != nil { pendingConversationActivation = nil; return }
        if !preview, let row = chatConversation(id), row.next_before_cursor != nil, !row.unread { return }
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
    func markReadLocally(_ id: String, preservingCollapse: Bool = false) {
        guard let index = conversations.firstIndex(where: { $0.id == id }) else { return }
        var read = conversations[index]
        read.markRead()
        // A read request started by a visible chat can finish after its tab was
        // closed. Its own acknowledgement is not new activity in that chat.
        if preservingCollapse, collapsedConversations[id] != nil {
            collapsedConversations[id] = CollapsedConversation(read)
        }
        conversations[index] = read
    }
    func historyPage(_ id: String, before: String = "", through target: String? = nil) async throws -> ItemsPage<ChatMessage> {
        let path = sessionPath(id, suffix: "/messages?message_limit=48")
        var cursor = before
        var page = ItemsPage<ChatMessage>(items: [])
        repeat {
            let part: ItemsPage<ChatMessage> = try await repository.get(path + (cursor.isEmpty ? "" : "&before_cursor=" + HTTPClient.segment(cursor)))
            try Task.checkCancellation()
            if cursor == before { page.draft_attachments = part.draft_attachments }
            page.items.insert(contentsOf: part.items, at: 0)
            page.next_before_cursor = part.next_before_cursor ?? ""
            guard let target, !page.items.contains(where: { $0.id == target }),
                  let next = page.next_before_cursor, !next.isEmpty, next != cursor else { break }
            cursor = next
        } while true
        return page
    }

    func loadHistory(_ id: String, before: String = "", through target: String? = nil) async throws {
        guard let old = chatConversation(id), (old.next_before_cursor ?? "") == before,
              !before.isEmpty || old.next_before_cursor == nil, loadingHistory.insert(id).inserted else { return }
        let generation = draftGeneration
        defer { loadingHistory.remove(id) }
        let page = try await historyPage(id, before: before, through: target)
        guard generation == draftGeneration, let index = conversations.firstIndex(where: { $0.id == id }) else { return }
        var row = conversations[index]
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
    }

    func loadMessagesAndRead(_ id: String) async throws {
        try await endpoint.loadMessages(self, id: id)
    }
    func recordConversationRead(_ id: String) async throws {
        let identity = session
        try await endpoint.recordRead(self, id: id)
        guard session == identity else { return }
        pendingReadIDs.remove(id)
        markReadLocally(id, preservingCollapse: activeConversation != id)
    }
    func markConversationRead(_ id: String) async {
        let identity = session
        guard preview || identity != nil else { return }
        do {
            guard sceneActive else { throw CancellationError() }
            try await recordConversationRead(id)
        } catch SkiffError.expired {
            if let identity, session == identity, !Task.isCancelled { await expireSession(identity) }
        } catch {
            if session == identity && (!sceneActive || MobileConnectionFailure.isTransient(error)) {
                pendingReadIDs.insert(id)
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
        guard let latest = conversations.first(where: { $0.id == c.id }) else { return }
        if requiresDeleteConfirmation(latest) { conversationToDelete = latest }
        else { await deleteConversation(latest) }
    }
    func deleteConversation(_ c: Conversation) async {
        conversationToDelete = nil
        await perform {
            try await endpoint.deleteConversation(self, c: c)
            clearDrafts(sessionID: c.id)
            clearMemorySaveHint(for: c.id)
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
    func prepareSearchTarget(_ target: SearchTarget) async throws {

        guard signedIn else { throw SkiffError.expired }
        try await endpoint.resolveSearch(self, target: target)
    }

        func resolveRemoteTarget(_ target: SearchTarget) async throws {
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
                found.next_before_cursor = history.next_before_cursor
                try checkAccount()
                guard messageID == nil || history.items.contains(where: { $0.id == messageID }) else { throw missing }
                found.messages = history.items.mergingResources(from: conversations.first { $0.id == sessionID }?.messages ?? [])
                found.draft_attachments = history.draft_attachments
                conversations.upsert(found)
                workspace.sessions.upsert(found)
                observeAdmissions([found])
                reconcileDrafts(sessionID: sessionID, attachments: history.draft_attachments)
                revealConversation(sessionID)
            case .project(.group, let id):
                let found: GroupRecord = try await repository.get(try path("project-groups", id))
                try checkAccount()
                guard found.id == id else { throw missing }
                workspace.groups.upsert(found)
            case .project(.project, let id), .projectTask(let id, _):
                var found: Project = try await repository.get(try path("projects", id))
                try checkAccount()
                guard found.id == id else { throw missing }
                var match: ProjectTask?
                if case .projectTask(_, let code) = target {
                    let projection = try await repository.tasks(projectID: id, status: "all", taskCode: code)
                    try checkAccount()
                    match = projection.tasks.first { $0.project_id == id && $0.code.lowercased() == code.lowercased() }
                    guard match != nil else { throw missing }
                }
                let existing = workspace.projects.first(where: { $0.id == id })
                found.active_tasks = found.active_tasks ?? existing?.active_tasks
                found.archived_task_count = found.archived_task_count ?? existing?.archived_task_count
                found.tasks = found.tasks ?? existing?.tasks
                found.node_relations = found.node_relations ?? existing?.node_relations
                workspace.projects.upsert(found)
                if let match { applyProjectTaskMutation(match) }
            }
        } catch SkiffError.expired {
            if !Task.isCancelled { await expireSession(expectedSession) }
            throw SkiffError.expired
        }
    }

}
