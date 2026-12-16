import SwiftUI
import NetworkBasePush

extension AppState {
    func activeReply(in conversation: Conversation) -> String? {
        if let entry = liveChatStreams.entries[conversation.id], !entry.ended { return entry.stream.turn_id }
        return conversation.active_turn_id
    }

    func turnIsActive(in conversation: Conversation) -> Bool {
        (conversations.first { $0.id == conversation.id } ?? conversation).foregroundBusy
    }

    func consumeDraft(sessionID: String, message: String, attachments: [Attachment], localFiles: [DeviceFileRef]) {
        let ids = Set(attachments.map(\.id))
        attachmentDrafts[sessionID]?.removeAll { entry in
            entry.attachment.map { ids.contains($0.id) } == true ||
            entry.deviceFile.map { localFiles.contains($0) } == true
        }
        if let index = conversations.firstIndex(where: { $0.id == sessionID }) {
            conversations[index].draft_attachments?.removeAll { ids.contains($0.id) }
        }
        if draftText(for: sessionID) == message { setDraftText("", sessionID: sessionID) }
    }

    func restoreDraftIfEmpty(sessionID: String, text: String?, attachments: [PendingAttachment]) {
        if let text, !text.isEmpty, draftText(for: sessionID).isEmpty {
            setDraftText(text, sessionID: sessionID)
        }
        if !attachments.isEmpty {
            var current = attachmentDrafts[sessionID] ?? []
            for slot in attachments where !current.contains(where: { $0.id == slot.id || ($0.attachment != nil && $0.attachment?.id == slot.attachment?.id) || ($0.deviceFile != nil && $0.deviceFile == slot.deviceFile) }) {
                current.append(slot)
            }
            attachmentDrafts[sessionID] = current
            if let index = conversations.firstIndex(where: { $0.id == sessionID }) {
                var serverDrafts = conversations[index].draft_attachments ?? []
                for attachment in attachments.compactMap(\.attachment) where !serverDrafts.contains(where: { $0.id == attachment.id }) {
                    serverDrafts.append(attachment)
                }
                conversations[index].draft_attachments = serverDrafts
            }
        }
    }

    // Outbox entries never enter the authoritative workspace or assistant streams.
    struct LocalSend: Identifiable {
        let id: String
        let account: String
        let bot: Bot
        let sessionID: String
        let lazySession: Bool
        let message: ChatMessage
        let slots: [PendingAttachment]
        let dispatch: Bool
        let agent: AgentChoice?
        let interrupt: Bool
        var failed = false

        func matches(_ row: Conversation) -> Bool {
            row.id == sessionID && row.botID == bot.id &&
                row.messages.contains { $0.user && $0.client_message_id == id }
        }
    }

    func observeAdmissions(_ rows: [Conversation]) {
        guard !localSends.isEmpty else { return }
        localSends.removeAll { send in rows.contains(where: send.matches) }
    }

    func outbox(for row: Conversation) -> [LocalSend] {
        localSends.filter { $0.sessionID == row.id && $0.bot.id == row.botID &&
            $0.account == workspace.account?.user_id && !$0.matches(row) }
    }

    func blocksFirstSend(_ id: String?) -> Bool {
        newChatDraft(for: id) != nil && localSends.contains { $0.sessionID == id }
    }

    func beginSend(bot: Bot, conversation id: String, message: String, dispatch: Bool, agent: AgentChoice?,
                   attachmentIDs: [String]? = nil, interrupt: Bool = false) -> LocalSend? {
        let slots = drafts(for: id)
        let files = slots.compactMap(\.deviceFile), attachments = slots.compactMap(\.attachment)
        guard let account = workspace.account?.user_id, let row = chatConversation(id), row.botID == bot.id,
              row.closed_at == nil, row.deleting_at == nil, !blocksFirstSend(id),
              !slots.contains(where: { $0.pending || $0.attachment?.deleting == true }),
              hasDraftText(message) || !slots.isEmpty, files.count <= DeviceFileRef.maximum,
              !dispatch || slots.isEmpty, attachmentIDs == nil || attachmentIDs == attachments.map(\.id) else { return nil }
        if dispatch && row.pendingCard != nil { error = SkiffError.http(409, "PENDING_CONFIRMATION"); return nil }
        if newChatDraft(for: id) != nil {
            guard !interrupt else { return nil }
            _ = endpoint.prepareDraft(self, conversation: id, bot: bot)
        }
        let draft = newChatDraft(for: id)
        let key = UUID().uuidString.lowercased()
        var user = ChatMessage(id: "local-" + key, user: true, content: message)
        user.client_message_id = key
        user.created_at = Conversation.now()
        user.attachments = attachments
        user.local_files = files
        let send = LocalSend(id: key, account: account, bot: bot, sessionID: id,
                             lazySession: draft != nil && draft?.shell == nil && draft?.shellRequested == false,
                             message: user, slots: slots, dispatch: dispatch, agent: agent, interrupt: interrupt)
        localSends.append(send)
        if let draft { newChatDrafts[draft.storageKey]?.submitting = true }
        consumeDraft(sessionID: id, message: message, attachments: attachments, localFiles: files)
        return send
    }

    func send(bot: Bot, conversation: String, message: String, dispatch: Bool, agent: AgentChoice?,
              attachmentIDs: [String]? = nil, interrupt: Bool = false) async -> Bool {
        guard let send = beginSend(bot: bot, conversation: conversation, message: message, dispatch: dispatch,
                                   agent: agent, attachmentIDs: attachmentIDs, interrupt: interrupt) else { return false }
        return await deliver(send)
    }

    func discardSend(_ key: String) {
        localSends.removeAll { $0.failed && $0.id == key }
    }

    @discardableResult
    func retrySend(_ key: String) async -> Bool {
        guard let index = localSends.firstIndex(where: { $0.id == key && $0.failed }) else { return false }
        localSends[index].failed = false
        let send = localSends[index]
        if let draft = newChatDraft(for: send.sessionID) { newChatDrafts[draft.storageKey]?.submitting = true }
        return await deliver(send)
    }

    private func current(_ send: LocalSend) -> Bool {
        workspace.account?.user_id == send.account && !deletingBotIDs.contains(send.bot.id) &&
            chatConversation(send.sessionID)?.botID == send.bot.id && localSends.contains { $0.id == send.id }
    }

    private func replaceConflictingDraft(_ id: String) {
        guard let old = newChatDraft(for: id) else { return }
        let next = UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
        let draft = NewChatDraft(accountID: old.accountID, botID: old.botID, draftSessionId: next,
                                 isDelegation: old.isDelegation, text: old.text)
        newChatDrafts.removeValue(forKey: old.storageKey)
        newChatDrafts[draft.storageKey] = draft
        attachmentDrafts[next] = attachmentDrafts.removeValue(forKey: id)
        if activeConversation == id {
            activeConversation = next
            navigationRequest = Destination(id: old.botID, conversation: next)
        }
        replacedDraft = (id, next)
    }

    // Only a matching user row can settle an ambiguous POST. Do not replace the
    // workspace with this read: another admission or SSE may already be newer.
    private func recover(_ send: LocalSend, messageID: String? = nil) async {
        let id = send.sessionID
        guard let fresh = try? await ChatRecovery.$reading.withValue(true, operation: {
            try await repository.loadChanges(from: workspace, sessionIDs: [id])
        }), current(send), let row = fresh.sessions.first(where: { $0.id == id && $0.botID == send.bot.id }),
              let user = row.messages.first(where: { $0.user && ($0.client_message_id == send.id || $0.id == messageID) }) else { return }
        if newChatDraft(for: id) != nil { promoteNewChat(row, admittedMessage: true) }
        mergeAdmission(ChatResponse(session_id: id, session: row, message: user), sessionID: id, observedTurn: nil)
        localSends.removeAll { $0.id == send.id }
        requestSync(workspace: true, transfers: false, sessionIDs: [id])
    }

    @discardableResult
    func deliver(_ send: LocalSend) async -> Bool {
        let id = send.sessionID
        guard current(send), let previous = chatConversation(id) else { return false }
        var accepted = true
        let succeeded = await perform(chatSession: id, concurrentChat: true) {
            do {
                if !send.lazySession, let draft = newChatDraft(for: id), draft.shell == nil {
                    try await ensureAttachmentShell(botID: send.bot.id, sessionID: id)
                    guard current(send) else { return }
                }
                guard let result = try await endpoint.send(self, bot: send.bot, previous: previous, lazySession: send.lazySession,
                    userMessage: send.message, agent: send.agent, dispatch: send.dispatch, interrupt: send.interrupt) else {
                    localSends.removeAll { $0.id == send.id }
                    return
                }
                guard current(send) else { return }
                guard result.message != nil || result.messages?.isEmpty == false || result.text != nil,
                      result.session_id == id, result.session.map({ $0.id == id && $0.botID == send.bot.id }) != false,
                      result.message.map({ $0.user && !$0.id.isEmpty && ($0.client_message_id ?? send.id) == send.id &&
                          (result.message_id ?? $0.id) == $0.id }) != false else { throw SkiffError.invalidResponse }
                if let draft = newChatDraft(for: id) {
                    guard let row = result.session ?? draft.shell else { throw SkiffError.invalidResponse }
                    promoteNewChat(row, admittedMessage: true)
                }
                revision += 1
                localSends.removeAll { $0.id == send.id }
                if result.message != nil {
                    mergeAdmission(result, sessionID: id, observedTurn: previous.active_turn_id)
                    requestSync(workspace: true, transfers: false, sessionIDs: [id])
                    return
                }
                // Older synchronous servers can return a reply without a receipt.
                if let index = conversations.firstIndex(where: { $0.id == id }), let messages = result.messages {
                    let reply = messages.last(where: { !$0.user })?.id
                    for var item in messages {
                        if let turn = item.turn_id, item.completes(turn) { liveChatStreams.retire(id, turn: turn) }
                        if item.id == reply {
                            if let card = result.question_card { item.question_card = card }
                            if let route = result.execution_route { item.execution_route = route }
                        }
                        conversations[index].messages.upsert(item)
                    }
                    if let turn = conversations[index].active_turn_id, messages.contains(where: { $0.completes(turn) }) {
                        conversations[index].active_turn_id = nil
                        conversations[index].status = hasBackgroundWork(id) ? "running" : "idle"
                    }
                }
                try? await reload(sessionIDs: [id])
            } catch {
                guard current(send) else { return }
                if case SkiffError.persistedMessageFailure(let status, let reason, let sid, let messageID) = error,
                   sid.isEmpty || sid == id {
                    await recover(send, messageID: messageID)
                    guard current(send) else { return }
                    if newChatDraft(for: id) != nil { promoteNewChat(previous, admittedMessage: true) }
                    if let index = conversations.firstIndex(where: { $0.id == id }),
                       !conversations[index].messages.contains(where: { $0.id == messageID }) {
                        var failed = send.message
                        failed.id = messageID
                        failed.status = "failed"
                        failed.error = preferences.message(SkiffError.http(status, reason))
                        conversations[index].messages.append(failed)
                    }
                    localSends.removeAll { $0.id == send.id }
                    return
                }
                if case SkiffError.http(409, "session was reset or deleted") = error {
                    localSends.removeAll { $0.id == send.id }
                    try? await reload(sessionIDs: [id])
                    return
                }
                let rejected: Bool
                switch error {
                case SkiffError.http(let status, _): rejected = (400..<500).contains(status) && ![408, 429, 499].contains(status)
                case SkiffError.expired, SkiffError.sessionEngineUnavailable, SkiffError.invalidInput,
                     SkiffError.executionRoute, SkiffError.workspaceActionExpired, SkiffError.skillReferenced, is CloudFailure:
                    rejected = true
                default: rejected = false
                }
                if !rejected {
                    await recover(send)
                    guard current(send), let index = localSends.firstIndex(where: { $0.id == send.id }) else { return }
                    localSends[index].failed = true
                    if let draft = newChatDraft(for: id) { newChatDrafts[draft.storageKey]?.submitting = false }
                    accepted = false
                    return
                }
                localSends.removeAll { $0.id == send.id }
                if let draft = newChatDraft(for: id) { newChatDrafts[draft.storageKey]?.submitting = false }
                restoreDraftIfEmpty(sessionID: id, text: send.message.content, attachments: send.slots)
                if case SkiffError.http(409, "SESSION_ID_CONFLICT") = error { replaceConflictingDraft(id) }
                if case SkiffError.http(409, let reason) = error {
                    let normalized = reason.lowercased().replacingOccurrences(of: "_", with: " ")
                    if normalized.contains("session busy") || normalized.contains("session is busy") {
                        accepted = false
                        return
                    }
                }
                throw error
            }
        }
        return succeeded && accepted
    }

    func hasBackgroundWork(_ sessionID: String) -> Bool {
        conversations.first(where: { $0.id == sessionID })?.activeWorkers == true ||
        workspace.workers.contains { $0.session_id == sessionID && $0.active } ||
        workspace.collaborations.contains { $0.active && $0.affectsSession(sessionID) }
    }

    @discardableResult
    func mergeSessionSummary(_ summary: Conversation, sessionID: String, observedTurn: String?) -> Bool {
        guard let i = conversations.firstIndex(where: { $0.id == sessionID }) else { return false }
        // The acceptance response can lag behind a subsequently committed SSE
        // snapshot. Do not overwrite a newer observed turn or its history.
        let local = conversations[i]
        if Conversation.parseDate(local.updated_at) > Conversation.parseDate(summary.updated_at) { return false }
        let previousTurn = local.active_turn_id
        // A later SSE start is already visible even if its workspace delta has
        // not yet updated the summary timestamp.
        if let previousTurn, previousTurn != observedTurn && previousTurn != summary.active_turn_id { return false }
        if let responseTurn = summary.active_turn_id, liveChatStreams.isFinished(sessionID, turn: responseTurn) { return false }
        var next = summary
        next.messages = local.messages
        // Admission can arrive from a prior engine after a settings receipt.
        next.chatEngine = local.chatEngine ?? summary.chatEngine
        next.chat_model = local.chat_model ?? summary.chat_model
        next.chat_thinking = local.chat_thinking ?? summary.chat_thinking
        next.workers = summary.workers ?? local.workers
        next.worker_ids = summary.worker_ids ?? local.worker_ids
        next.draft_attachments = local.draft_attachments
        if let previousTurn, previousTurn != next.active_turn_id { liveChatStreams.retire(sessionID, turn: previousTurn) }
        conversations[i] = next
        return true
    }

    func mergeAdmission(_ result: ChatResponse, sessionID: String, observedTurn: String?) {
        guard result.session_id == sessionID, let message = result.message,
              let i = conversations.firstIndex(where: { $0.id == sessionID }) else { return }
        if let summary = result.session { mergeSessionSummary(summary, sessionID: sessionID, observedTurn: observedTurn) }
        if let index = conversations[i].messages.firstIndex(where: {
            $0.id == message.id || ($0.user && message.user && message.client_message_id?.isEmpty == false && $0.client_message_id == message.client_message_id)
        }) {
            guard conversations[i].messages[index].status == "queued", message.status != "queued" else { return }
            conversations[i].messages[index] = message
        } else {
            conversations[i].messages.append(message)
        }
    }

    func cancelQueuedMessage(sessionID: String, messageID: String) async {
        guard conversations.first(where: { $0.id == sessionID })?.messages.contains(where: { $0.id == messageID && $0.allowsQueuedActions }) == true,
              queueActions.insert(messageID).inserted else { return }
        defer { queueActions.remove(messageID) }
        await perform(chatSession: sessionID, concurrentChat: true) {
            try await endpoint.cancelQueued(self, sessionID: sessionID, messageID: messageID)
        }
    }

    func interruptQueuedMessage(sessionID: String, messageID: String) async {
        guard conversations.first(where: { $0.id == sessionID })?.messages.contains(where: { $0.id == messageID && $0.allowsQueuedActions }) == true,
              queueActions.insert(messageID).inserted else { return }
        defer { queueActions.remove(messageID) }
        let observedTurn = conversations.first { $0.id == sessionID }?.active_turn_id
        await perform(chatSession: sessionID, concurrentChat: true) {
            try await endpoint.interrupt(self, sessionID: sessionID, messageID: messageID, observedTurn: observedTurn)
        }
    }

    func stopAll(sessionID: String, fromActivityBar: Bool = false) async {
        guard let chat = chatConversation(sessionID),
              chat.runtime_activity?.running == true || (fromActivityBar && chat.runtime_activity == nil &&
                !chat.backgroundWork(workspaceWorkers: workspace.workers, collaborations: workspace.collaborations).isEmpty),
              stoppingSessions.insert(sessionID).inserted else { return }
        defer { stoppingSessions.remove(sessionID) }
        await perform(chatSession: sessionID, concurrentChat: true) {
            try await endpoint.stopAll(self, sessionID: sessionID)
        }
    }

    func stopChat(sessionID: String, turnID: String) async {
        guard !turnID.isEmpty, let chat = chatConversation(sessionID), activeReply(in: chat) == turnID,
              stoppingTurns.insert(turnID).inserted else { return }
        defer { stoppingTurns.remove(turnID) }
        await perform(chatSession: sessionID, concurrentChat: true) {
            try await endpoint.stop(self, sessionID: sessionID, turnID: turnID)
        }
    }

    func retryMessage(sessionID: String, messageID: String) async -> Bool {
        guard let current = conversations.first(where: { $0.id == sessionID }), !turnIsActive(in: current) else { return false }
        return await perform(chatSession: sessionID) {
            guard let c = conversations.firstIndex(where: { $0.id == sessionID }),
                  let m = conversations[c].messages.firstIndex(where: { $0.id == messageID && $0.allowsRetry }) else { throw SkiffError.invalidInput }
            try await endpoint.retry(self, sessionID: sessionID, messageID: messageID, c: c, m: m)
        }
    }
}
