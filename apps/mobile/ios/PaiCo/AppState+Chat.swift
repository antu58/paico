import SwiftUI
import NetworkBasePush

extension AppState {
    func activeReply(in conversation: Conversation) -> String? {
        liveChatStreams.foregroundTurn(in: conversation)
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

    func selectReply(_ target: ReplyTarget?, in sessionID: String) {
        guard replyDrafts[sessionID] != target else { return }
        submittedDrafts[sessionID] = nil
        replyDrafts[sessionID] = target
        persistReplies()
    }

    private func replyUnavailable(_ id: String) {
        showLocalToast(zh: "引用已失效，请重新选择", en: "This quote is unavailable. Choose another message.",
                       resourceType: "session", resourceID: id, error: true)
        requestSync(workspace: true, transfers: false, refreshTasks: true, sessionIDs: [id])
    }

    private func admitted(_ send: LocalSend, user: ChatMessage? = nil) {
        if let canvas = send.canvas {
            guard let user, send.matches(user), canvas.accept(send.id, in: send.scope, receipts: user.canvas_ack ?? []) else { return }
        }
        localSends.removeAll { $0.id == send.id }
        guard submittedDrafts[send.sessionID] == send.id else { return }
        if send.reply != nil { takeDraft(send) } // A late SSE may settle a restored reply.
        submittedDrafts[send.sessionID] = nil
    }

    private func takeDraft(_ send: LocalSend) {
        selectReply(nil, in: send.sessionID)
        consumeDraft(sessionID: send.sessionID, message: send.message.content,
                     attachments: send.message.attachments ?? [], localFiles: send.message.local_files ?? [])
        submittedDrafts[send.sessionID] = send.id
    }

    @discardableResult
    private func restoreDraft(_ send: LocalSend) -> Bool {
        guard submittedDrafts[send.sessionID] == send.id, drafts(for: send.sessionID).isEmpty else { return false }
        restoreDraftIfEmpty(sessionID: send.sessionID, text: send.message.content, attachments: send.slots)
        selectReply(send.reply, in: send.sessionID)
        submittedDrafts[send.sessionID] = send.id
        return true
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
        let reply: ReplyTarget?
        let dispatch: Bool
        let agent: AgentChoice?
        let interrupt: Bool
        let observedTurn: String?
        let explicitQueue: Bool
        enum Failure { case offline, hostOffline, unconfirmed, rejected }
        var failure: Failure?
        var failed: Bool { failure != nil }

        var canvas: CanvasState?
        var pendingHost: CoreCanvasHost?
        var scope: CanvasState.Scope { .init(account: account, session: sessionID) }

        @MainActor func matches(_ user: ChatMessage) -> Bool {
            user.user && user.client_message_id == id && user.quote?.message_id == reply?.id &&
                (canvas == nil || (!user.id.isEmpty && canvas?.matches(id, in: scope, receipts: user.canvas_ack ?? []) == true))
        }

        @MainActor func matches(_ row: Conversation) -> Bool {
            // A workspace projection can contain a canvas ACK, but is not the keyed response.
            canvas == nil && row.id == sessionID && row.botID == bot.id &&
                row.messages.contains(where: matches)
        }
    }

    func observeAdmissions(_ rows: [Conversation]) {
        guard !localSends.isEmpty else { return }
        for send in localSends where workspace.account?.user_id == send.account {
            if let row = rows.first(where: send.matches) { admitted(send, user: row.messages.first(where: send.matches)) }
        }
    }

    func outbox(for row: Conversation) -> [LocalSend] {
        localSends.filter { $0.sessionID == row.id && $0.bot.id == row.botID &&
            $0.account == workspace.account?.user_id && !$0.matches(row) }
    }

    func sending(_ id: String?) -> Bool {
        localSends.contains { $0.sessionID == id && !$0.failed }
    }

    func blocksFirstSend(_ id: String?) -> Bool {
        newChatDraft(for: id) != nil && localSends.contains { $0.sessionID == id }
    }

    func beginSend(bot: Bot, conversation id: String, message: String, dispatch: Bool, agent: AgentChoice?,
                   attachmentIDs: [String]? = nil, interrupt: Bool = false, explicitQueue: Bool = false) -> LocalSend? {
        let slots = drafts(for: id)
        let files = slots.compactMap(\.deviceFile), attachments = slots.compactMap(\.attachment)
        guard hosts?.canChat(bot.id) != false, let account = workspace.account?.user_id,
              let row = chatConversation(id), row.botID == bot.id,
              !row.archived, row.closed_at == nil, row.deleting_at == nil, !sending(id), !blocksFirstSend(id),
              !slots.contains(where: { $0.pending || $0.attachment?.deleting == true }),
              hasDraftText(message) || !slots.isEmpty, files.count <= DeviceFileRef.maximum,
              !dispatch || slots.isEmpty, attachmentIDs == nil || attachmentIDs == attachments.map(\.id) else { return nil }
        let reply = replyDrafts[id]
        if let reply {
            guard reply.valid, reply.source(in: row) != nil else { replyUnavailable(id); return nil }
            guard !dispatch else { error = SkiffError.invalidInput; return nil }
            if reply.question && !slots.isEmpty {
                showLocalToast(zh: "回答只支持文字，请先移除附件", en: "Answers must be text only. Remove attachments first.",
                               resourceType: "session", resourceID: id, error: true)
                return nil
            }
            if let index = localSends.firstIndex(where: {
                $0.account == account && $0.sessionID == id && $0.reply == reply && $0.message.content == message &&
                $0.slots == slots && $0.dispatch == dispatch && $0.agent == agent
            }) {
                guard localSends[index].failed else { return nil }
                localSends[index].failure = nil
                takeDraft(localSends[index])
                return localSends[index]
            }
        }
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
        var send = LocalSend(id: key, account: account, bot: bot, sessionID: id,
                             lazySession: draft != nil && draft?.shell == nil && draft?.shellRequested == false,
                             message: user, slots: slots, reply: reply, dispatch: dispatch, agent: agent, interrupt: reply?.question == true ? false : interrupt,
                             observedTurn: interrupt ? activeReply(in: row) ?? row.active_turn_id : nil,
                             explicitQueue: explicitQueue && reply?.question != true)
        if let host = canvasHost, host.state.scope == send.scope, draft == nil, reply == nil,
           !dispatch, agent == nil, hasDraftText(message) {
            do {
                if try !host.state.reserve(key, in: send.scope, drain: host.drain).isEmpty {
                    send.canvas = host.state
                    send.pendingHost = host as? CoreCanvasHost
                }
            } catch {
                showLocalToast(zh: "作品状态未确认，请重试。", en: "Could not confirm the artifact state. Try again.",
                               resourceType: "session", resourceID: id, error: true)
                return nil
            }
        }
        localSends.append(send)
        if let draft { newChatDrafts[draft.storageKey]?.submitting = true }
        takeDraft(send)
        return send
    }

    func send(bot: Bot, conversation: String, message: String, dispatch: Bool, agent: AgentChoice?,
              attachmentIDs: [String]? = nil, interrupt: Bool = false) async -> Bool {
        guard let send = beginSend(bot: bot, conversation: conversation, message: message, dispatch: dispatch,
                                   agent: agent, attachmentIDs: attachmentIDs, interrupt: interrupt) else { return false }
        return await deliver(send)
    }

    private func discardRejected(_ send: LocalSend) {
        send.canvas?.release(send.id)
        localSends.removeAll { $0.id == send.id }
        if submittedDrafts[send.sessionID] == send.id { submittedDrafts[send.sessionID] = nil }
    }

    func discardSend(_ key: String) {
        guard let send = localSends.first(where: { $0.failed && $0.id == key }) else { return }
        discardRejected(send)
    }

    @discardableResult
    func retrySend(_ key: String) async -> Bool {
        guard let index = localSends.firstIndex(where: { $0.id == key && $0.failed }) else { return false }
        let send = localSends[index]
        guard !sending(send.sessionID), hosts?.canChat(send.bot.id) != false, current(send), let row = chatConversation(send.sessionID), !row.archived, row.closed_at == nil,
              row.deleting_at == nil, !send.matches(row) else { return false }
        guard networkAvailable != false else {
            showLocalToast(zh: "网络未连接，请联网后重发。", en: "You’re offline. Reconnect before resending.",
                           resourceType: "session", resourceID: send.sessionID, error: true)
            return false
        }
        localSends[index].failure = nil
        if submittedDrafts[send.sessionID] == key { takeDraft(send) }
        if let draft = newChatDraft(for: send.sessionID) { newChatDrafts[draft.storageKey]?.submitting = true }
        return await deliver(send)
    }

    private func current(_ send: LocalSend) -> Bool {
        workspace.account?.user_id == send.account && !deletingBotIDs.contains(send.bot.id) &&
            chatConversation(send.sessionID)?.botID == send.bot.id && localSends.contains { $0.id == send.id }
    }

    private func lookup(_ send: LocalSend) async throws -> ChatMessage? {
        let path = sessionPath(send.sessionID, suffix: "/messages?")
        var query = "client_message_id=" + HTTPClient.segment(send.id)
        var seen = Set<String>()
        // Older servers may ignore the key and return a history page.
        for _ in 0..<3 {
            let page: ItemsPage<ChatMessage> = try await ChatRecovery.$canvasLookup.withValue(send.canvas != nil) {
                try await repository.get(path + query)
            }
            guard current(send) else { return nil }
            let matches = page.items.filter {
                ($0.session_id ?? send.sessionID) == send.sessionID && !$0.id.isEmpty && send.matches($0)
            }
            if send.canvas != nil {
                return page.items.count == 1 && matches.count == 1 ? matches[0] : nil
            }
            if !matches.isEmpty { return matches.count == 1 ? matches[0] : nil }
            guard let cursor = page.next_before_cursor, !cursor.isEmpty, seen.insert(cursor).inserted else { break }
            query = "message_limit=30&before_cursor=" + HTTPClient.segment(cursor)
        }
        return nil
    }

    // Merge only the matching user row. A concurrent SSE may already be newer.
    private func recover(_ send: LocalSend, messageID: String? = nil, uncertain: Bool = false) async {
        let id = send.sessionID
        let result = await ChatRecovery.$deadline.withValue(Date().addingTimeInterval(5)) { () -> (Conversation, ChatMessage)? in
            if uncertain || send.canvas != nil {
                do {
                    if let user = try await lookup(send), let row = chatConversation(id) { return (row, user) }
                } catch { return nil }
                // A reply also depends on the current question and task version.
                guard send.reply != nil else { return nil }
            }
            guard current(send), let fresh = try? await loadWorkspace(from: syncBase, refreshTasks: send.reply != nil, sessionIDs: [id]),
                  let row = fresh.sessions.first(where: { $0.id == id && $0.botID == send.bot.id }),
                  let user = row.messages.first(where: { send.matches($0) || (send.canvas == nil && send.reply == nil && $0.user && $0.id == messageID) }) else { return nil }
            return (row, user)
        }
        guard let (row, user) = result, current(send) else { return }
        if newChatDraft(for: id) != nil { promoteNewChat(row, admittedMessage: true) }
        mergeAdmission(ChatResponse(session_id: id, session: row, message: user), sessionID: id, observedTurn: nil)
        admitted(send, user: user)
        requestSync(workspace: true, transfers: false, refreshTasks: send.reply != nil, sessionIDs: [id])
    }

    @discardableResult
    func deliver(_ send: LocalSend) async -> Bool {
        let id = send.sessionID
        guard current(send), let previous = chatConversation(id) else { return false }
        if let reply = send.reply, reply.source(in: previous) == nil {
            restoreDraft(send)
            discardRejected(send)
            replyUnavailable(id)
            return false
        }
        var accepted = true
        let succeeded = await perform(chatSession: id, concurrentChat: true) {
            @MainActor func fail(_ reason: LocalSend.Failure) {
                guard let index = localSends.firstIndex(where: { $0.id == send.id }) else { return }
                localSends[index].failure = reason
                if case .unconfirmed = reason { observe(.unconfirmed) }
                if send.reply != nil && reason != .rejected { restoreDraft(send) }
                if let draft = newChatDraft(for: id) { newChatDrafts[draft.storageKey]?.submitting = false }
                accepted = false
            }
            guard networkAvailable != false else { fail(.offline); return }
            do {
                if !send.lazySession, let draft = newChatDraft(for: id), draft.shell == nil {
                    try await ensureAttachmentShell(botID: send.bot.id, sessionID: id)
                    guard current(send) else { return }
                }
                guard let result = try await endpoint.send(self, bot: send.bot, previous: previous, lazySession: send.lazySession,
                    userMessage: send.message, reply: send.reply, agent: send.agent, dispatch: send.dispatch, interrupt: send.interrupt, explicitQueue: send.explicitQueue) else {
                    guard send.canvas == nil else { throw SkiffError.invalidResponse }
                    admitted(send)
                    return
                }
                guard current(send) else { return }
                guard send.canvas == nil || result.message.map(send.matches) == true,
                      send.reply == nil || (result.message.map(send.matches) ?? result.messages?.contains(where: send.matches)) == true,
                      result.message != nil || result.messages?.isEmpty == false || result.text != nil,
                      result.session_id == id, result.session.map({ $0.id == id && $0.botID == send.bot.id }) != false,
                      result.message.map({ $0.user && !$0.id.isEmpty && $0.quote?.message_id == send.reply?.id &&
                          ($0.client_message_id ?? send.id) == send.id &&
                          (result.message_id ?? $0.id) == $0.id }) != false else { throw SkiffError.invalidResponse }
                if let draft = newChatDraft(for: id) {
                    guard let row = result.session ?? draft.shell else { throw SkiffError.invalidResponse }
                    promoteNewChat(row, admittedMessage: true)
                }
                revision += 1
                admitted(send, user: result.message)
                if result.message != nil {
                    mergeAdmission(result, sessionID: id, observedTurn: send.observedTurn ?? previous.active_turn_id)
                    requestSync(workspace: true, transfers: false, refreshTasks: send.reply != nil, sessionIDs: [id])
                    return
                }
                // Older synchronous servers can return a reply without a receipt.
                if let index = conversations.firstIndex(where: { $0.id == id }), let messages = result.messages {
                    let reply = messages.last(where: { $0.role == "assistant" })?.id
                    for var item in messages.mergingResources(from: conversations[index].messages) {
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
                try? await reload(refreshTasks: send.reply != nil, sessionIDs: [id])
            } catch {
                guard current(send) else { return }
                if case SkiffError.http(409, "PAI_HOST_OFFLINE") = error {
                    fail(.hostOffline)
                    return
                }
                if case SkiffError.persistedMessageFailure(_, _, let sid, let messageID) = error, sid == id, send.canvas == nil {
                    await recover(send, messageID: messageID)
                    guard current(send) else { return }
                    if newChatDraft(for: id) != nil { promoteNewChat(previous, admittedMessage: true) }
                    if let index = conversations.firstIndex(where: { $0.id == id }),
                       !conversations[index].messages.contains(where: { $0.id == messageID }) {
                        var sent = send.message
                        sent.id = messageID
                        sent.status = "sent"
                        sent.quote = send.reply?.quote(in: previous)
                        conversations[index].messages.append(sent)
                        requestSync(workspace: true, transfers: false, sessionIDs: [id])
                    }
                    admitted(send)
                    return
                }
                if let host = send.pendingHost, case SkiffError.http(let status, _) = error {
                    if [403, 404, 410].contains(status) {
                        for edit in (try? host.state.retry(send.id, in: send.scope)) ?? [] { host.revoke(edit.message_id) }
                    } else if status == 409 { host.refresh() }
                }
                if case SkiffError.http(409, _) = error {
                    await recover(send)
                    guard current(send) else { return }
                    requestSync(workspace: true, transfers: false, refreshTasks: send.reply != nil, sessionIDs: [id])
                }
                let rejected: Bool
                switch error {
                case SkiffError.http(let status, _): rejected = (400..<500).contains(status) && ![408, 429, 499].contains(status)
                case SkiffError.expired, SkiffError.sessionEngineUnavailable, SkiffError.invalidInput,
                     SkiffError.executionRoute, SkiffError.workspaceActionExpired, SkiffError.skillReferenced:
                    rejected = true
                default: rejected = false
                }
                if !rejected {
                    await recover(send, uncertain: true)
                    fail(.unconfirmed)
                    return
                }
                if case SkiffError.http(409, _) = error { observe(.conflict) }
                else { observe(.failure) }
                if restoreDraft(send) { discardRejected(send) }
                else { fail(.rejected) }
                if let draft = newChatDraft(for: id) { newChatDrafts[draft.storageKey]?.submitting = false }
                if case SkiffError.http(409, "HOST_AGENT_UNAVAILABLE") = error {
                    showLocalToast(zh: "请在派派所在设备上启用并登录支持对话的智能体。", en: "Enable a chat agent and sign in on this Pai’s device.",
                                   resourceType: "session", resourceID: id, error: true)
                    accepted = false
                    return
                }
                if case SkiffError.http(409, let code) = error {
                    showChatConflict(code, sessionID: id)
                    accepted = false
                    return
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
        guard summary.id == sessionID, summary.botID == local.botID, !summary.older(than: local) else { return false }
        if local.revision == nil && Conversation.parseDate(local.updated_at) > Conversation.parseDate(summary.updated_at) { return false }
        let previousTurn = local.active_turn_id
        // A later SSE start is already visible even if its workspace delta has
        // not yet updated the summary timestamp.
        if let previousTurn, previousTurn != observedTurn && previousTurn != summary.active_turn_id { return false }
        if let responseTurn = summary.active_turn_id, liveChatStreams.isFinished(sessionID, turn: responseTurn) { return false }
        var next = summary
        if !next.sameHistory(as: local), next.history_cleared_through != nil {
            forgetHistory(sessionID)
            conversations[i] = next
            bindMedia()
            return true
        }
        next.history_cleared_through = local.history_cleared_through
        next.messages = local.messages
        next.window = local.window
        next.next_before_cursor = local.next_before_cursor
        next.history_pending = local.history_pending
        // Admission can arrive from a prior engine after a settings receipt.
        next.chatEngine = local.chatEngine ?? summary.chatEngine
        next.chat_model = local.chat_model ?? summary.chat_model
        next.chat_thinking = local.chat_thinking ?? summary.chat_thinking
        next.draft_attachments = local.draft_attachments
        if let previousTurn, previousTurn != next.active_turn_id { liveChatStreams.retire(sessionID, turn: previousTurn) }
        conversations[i] = next
        return true
    }

    func mergeAdmission(_ result: ChatResponse, sessionID: String, observedTurn: String?) {
        guard result.session_id == sessionID, let message = result.message,
              let i = conversations.firstIndex(where: { $0.id == sessionID }) else { return }
        if let through = conversations[i].history_cleared_through,
           (message.position ?? result.session?.revision ?? 0) <= through { return }
        if message.user, let quote = message.quote, quote.answered == true,
           let source = conversations[i].messages.firstIndex(where: { $0.id == quote.message_id && $0.awaitingReply }) {
            conversations[i].messages[source].card_status = "confirmed"
        }
        if let summary = result.session {
            if message.status == "queued", Conversation.parseDate(conversations[i].updated_at) > Conversation.parseDate(summary.updated_at) { return }
            mergeSessionSummary(summary, sessionID: sessionID, observedTurn: observedTurn) }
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
        guard let row = chatConversation(sessionID),
              let message = row.messages.first(where: { $0.id == messageID && $0.allowsQueuedActions }),
              queueActions.insert(messageID).inserted else { return }
        let owner = draftGeneration, source = endpoint, account = workspace.account
        func stillOwned() -> Bool {
            owner == draftGeneration && endpoint === source && account?.user_id == workspace.account?.user_id &&
                account?.subject == workspace.account?.subject && !deletingBotIDs.contains(row.botID)
        }
        defer { if owner == draftGeneration { queueActions.remove(messageID) } }
        await perform(chatSession: sessionID, concurrentChat: true) {
            var text = message.content
            // Cancellation retires the full text and uploaded files on the server.
            if let length = message.full_text_length {
                guard let full = await messageFullText(bot: row.botID, session: sessionID, message: messageID),
                      stillOwned(),
                      let current = chatConversation(sessionID), current.sameHistory(as: row),
                      current.messages.contains(where: { $0.id == messageID && $0.allowsQueuedActions }) else { return }
                guard full.unicodeScalars.count == length else { throw SkiffError.invalidResponse }
                text = full
            }
            try await source.cancelQueued(self, sessionID: sessionID, messageID: messageID) {
                guard stillOwned(), let i = conversations.firstIndex(where: { $0.sameHistory(as: row) }),
                      conversations[i].deleting_at == nil else { return }
                conversations[i].messages.removeAll { $0.id == messageID }
                restoreQueuedText(text, sessionID: sessionID)
            }
        }
    }

    func showChatConflict(_ code: String, sessionID: String, queued: Bool = false) {
        let hint: (String, String)
        switch code {
        case "TURN_CHANGED": hint = ("当前轮次已变化，请确认后重试。", "The active turn changed. Check the chat and try again.")
        case "TOPIC_ARCHIVED": hint = ("话题已归档，请先恢复话题。", "This topic is archived. Restore it first.")
        default:
            if queued { return }
            hint = ("消息未发送，请核对会话和内容。", "Message not sent. Check the conversation and content.")
        }
        showLocalToast(zh: hint.0, en: hint.1, resourceType: "session", resourceID: sessionID, error: true)
    }

    func interruptQueuedMessage(sessionID: String, messageID: String, observedTurn: String?) async {
        guard conversations.first(where: { $0.id == sessionID })?.messages.contains(where: { $0.id == messageID && $0.allowsQueuedActions }) == true,
              queueActions.insert(messageID).inserted else { return }
        defer { queueActions.remove(messageID) }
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
            guard let c = conversations.firstIndex(where: { $0.id == sessionID && !$0.archived }),
                  let m = conversations[c].messages.firstIndex(where: { $0.id == messageID && $0.allowsRetry }) else { throw SkiffError.invalidInput }
            try await endpoint.retry(self, sessionID: sessionID, messageID: messageID, c: c, m: m)
        }
    }
}
