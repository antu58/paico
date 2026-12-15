import SwiftUI
import NetworkBasePush
import CryptoKit

extension AppState {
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
        if unsentMessages[sessionID] == message { setDraftText("", sessionID: sessionID, preservingIntent: true) }
    }

    func restoreDraftIfEmpty(sessionID: String, text: String?, attachments: [PendingAttachment]) {
        if let text, !text.isEmpty, (unsentMessages[sessionID] ?? "").isEmpty {
            setDraftText(text, sessionID: sessionID, preservingIntent: true)
        }
        if !attachments.isEmpty {
            var current = attachmentDrafts[sessionID] ?? []
            for slot in attachments where !current.contains(where: { $0.id == slot.id || ($0.attachment != nil && $0.attachment?.id == slot.attachment?.id) }) {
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

    // Queue admission is a separate request from the currently executing turn.
    // Do not insert a speculative bubble: SSE and the server-assigned message ID
    // are the only owners of a durable message.
    func send(bot: Bot, conversation: String, message: String, dispatch: Bool, agent: AgentChoice?, attachmentIDs: [String]? = nil, interrupt: Bool = false) async -> Bool {
        let localFiles = drafts(for: conversation).compactMap(\.deviceFile)
        guard localFiles.count <= DeviceFileRef.maximum, !dispatch || localFiles.isEmpty,
              !drafts(for: conversation).contains(where: \.pending) else { return false }
        if let draft = newChatDraft(for: conversation) {
            guard draft.botID == bot.id, !draft.submitting, !interrupt,
                  drafts(for: conversation).allSatisfy({ $0.deviceFile != nil }), attachmentIDs?.isEmpty != false,
                  !message.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !localFiles.isEmpty else { return false }
            guard endpoint.prepareDraft(self, conversation: conversation, bot: bot) else {
                return await sendFirstMessage(draft: draft, bot: bot, message: message, dispatch: dispatch, agent: agent, localFiles: localFiles)
            }
        }
        var admitted = true
        let succeeded = await perform(chatSession: conversation, concurrentChat: true) {
            let attachments = drafts(for: conversation).compactMap(\.attachment)
            guard !drafts(for: conversation).contains(where: { $0.pending || $0.attachment?.deleting == true }),
                  (!message.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !attachments.isEmpty || !localFiles.isEmpty),
                  !dispatch || attachments.isEmpty,
                  let index = conversations.firstIndex(where: { $0.id == conversation && $0.botID == bot.id && $0.closed_at == nil }) else { throw SkiffError.invalidInput }
            guard attachmentIDs == nil || attachmentIDs == attachments.map(\.id) else { throw SkiffError.invalidInput }
            guard !dispatch || conversations[index].pendingCard == nil else { throw SkiffError.http(409, "PENDING_CONFIRMATION") }
            let previous = conversations[index]
            let intentParts = [message, String(dispatch), String(interrupt), dispatch ? agent?.node ?? "" : ""] + attachments.map(\.id)
            let signature = try Self.sendSignature(intentParts, localFiles: localFiles)
            let intent = sendIntents[conversation].flatMap { $0.signature == signature ? $0 : nil } ?? SendIntent(key: UUID().uuidString.lowercased(), signature: signature)
            sendIntents[conversation] = intent
            persistDrafts()
            var uncertain = false
            defer {
                if !uncertain && sendIntents[conversation]?.key == intent.key { sendIntents.removeValue(forKey: conversation); persistDrafts() }
            }
            let submittedAttachmentIDs = Set(attachments.map(\.id))
            let clearedDraftText = (!message.isEmpty && unsentMessages[conversation] == message) ? message : nil
            let clearedAttachmentSlots = drafts(for: conversation).filter { slot in
                slot.attachment.map { submittedAttachmentIDs.contains($0.id) } == true ||
                slot.deviceFile.map { localFiles.contains($0) } == true
            }
            let account = workspace.account?.user_id
            sendingAttachmentIDs[conversation, default: []].formUnion(submittedAttachmentIDs)
            defer {
                sendingAttachmentIDs[conversation]?.subtract(submittedAttachmentIDs)
                if sendingAttachmentIDs[conversation]?.isEmpty == true { sendingAttachmentIDs.removeValue(forKey: conversation) }
            }
            consumeDraft(sessionID: conversation, message: message, attachments: attachments, localFiles: localFiles)
            var userMessage = ChatMessage(user: true, content: message)
            userMessage.client_message_id = intent.key
            userMessage.attachments = attachments
            userMessage.local_files = localFiles
            do {
                guard let result = try await endpoint.send(self, bot: bot, previous: previous, userMessage: userMessage,
                                                           agent: agent, dispatch: dispatch, interrupt: interrupt) else { return }

                guard workspace.account?.user_id == account else { return }
                revision += 1
                if result.message != nil {
                    mergeAdmission(result, sessionID: conversation, observedTurn: previous.active_turn_id)
                } else if let current = conversations.firstIndex(where: { $0.id == conversation }),
                          let messages = result.messages, !messages.isEmpty {
                    let replyID = messages.last(where: { !$0.user })?.id
                    for var item in messages {
                        if let turn = item.turn_id, item.completes(turn) { liveChatStreams.retire(conversation, turn: turn) }
                        if item.id == replyID {
                            if let card = result.question_card { item.question_card = card }
                            if let route = result.execution_route { item.execution_route = route }
                        }
                        conversations[current].messages.upsert(item)
                    }
                    if let turn = conversations[current].active_turn_id, messages.contains(where: { $0.completes(turn) }) {
                        conversations[current].active_turn_id = nil
                        conversations[current].status = hasBackgroundWork(conversation) ? "running" : "idle"
                    }

                }
                // Deterministic confirmation cards can return only text and
                // session_id. Their actual message IDs arrive in this refresh;
                // never fabricate local IDs for a persisted reply.
                do { try await reload(sessionIDs: [conversation]) } catch {
                    if MobileConnectionFailure.isTransient(error) {
                        requestSync(workspace: true, transfers: false, sessionIDs: [conversation])
                    } else { reportActionError(error) }
                }
            } catch SkiffError.persistedMessageFailure(let status, let reason, let sid, let messageID) where sid == conversation {
                guard workspace.account?.user_id == account else { return }
                if let current = conversations.firstIndex(where: { $0.id == conversation }),
                   !conversations[current].messages.contains(where: { $0.id == messageID && $0.status == "sent" }) {
                    var failed = conversations[current].messages.first { $0.id == messageID } ?? userMessage
                    failed.id = messageID; failed.status = "failed"
                    failed.error = preferences.message(SkiffError.http(status, reason))
                    conversations[current].messages.upsert(failed)
                }
                try? await reload(sessionIDs: [conversation])
            } catch SkiffError.http(409, "session was reset or deleted") {
                // The original synchronous HTTP request can finish after Stop
                // and after the successor starts. Its admitted draft is gone.
                guard workspace.account?.user_id == account else { return }
                try? await reload(sessionIDs: [conversation])
                requestSync(workspace: true, transfers: false, recoverStreams: true, sessionIDs: [conversation])
            } catch {
                guard workspace.account?.user_id == account else { return }
                requestSync(workspace: true, transfers: false, recoverStreams: true, sessionIDs: [conversation])
                try? await reload(sessionIDs: [conversation])
                if case SkiffError.sessionEngineUnavailable = error {
                    restoreDraftIfEmpty(sessionID: conversation, text: clearedDraftText, attachments: clearedAttachmentSlots)
                    throw error
                }
                if let current = conversations.first(where: { $0.id == conversation }),
                   current.messages.contains(where: { m in
                       m.user && m.client_message_id == intent.key
                   }) { return }
                guard sendIntents[conversation]?.key == intent.key else { throw error }
                uncertain = true
                restoreDraftIfEmpty(sessionID: conversation, text: clearedDraftText, attachments: clearedAttachmentSlots)
                // Compatibility with an older busy response: it did not admit
                // the message. Keep the draft, refresh, and do not report a
                // failed chat bubble or a raw session-busy error.
                if case SkiffError.http(409, let reason) = error {
                    let normalized = reason.lowercased().replacingOccurrences(of: "_", with: " ")
                    if normalized.contains("session busy") || normalized.contains("session is busy") {
                        admitted = false
                        return
                    }
                }
                throw error
            }
        }
        return succeeded && admitted
    }

    static func sendSignature(_ fields: [String], localFiles: [DeviceFileRef]) throws -> String {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        var data = try encoder.encode(fields)
        data.append(try encoder.encode(localFiles))
        return SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
    }
    func sendFirstMessage(draft: NewChatDraft, bot: Bot, message: String, dispatch: Bool, agent: AgentChoice?,
                                  localFiles: [DeviceFileRef]) async -> Bool {
        let id = draft.draftSessionId, generation = draftGeneration
        guard let signature = try? Self.sendSignature([message, String(dispatch), "false", dispatch ? agent?.node ?? "" : ""],
                                                      localFiles: localFiles) else { return false }
        let intent = sendIntents[id].flatMap { $0.signature == signature ? $0 : nil }
            ?? SendIntent(key: sendIntents[id] == nil ? draft.clientMessageId : UUID().uuidString.lowercased(), signature: signature)
        sendIntents[id] = intent
        func consumeFiles() {
            attachmentDrafts[id]?.removeAll { $0.deviceFile.map { localFiles.contains($0) } == true }
            sendIntents.removeValue(forKey: id)
        }
        newChatDrafts[draft.storageKey]?.submitting = true
        newChatDrafts[draft.storageKey]?.submittedText = message
        newChatDrafts[draft.storageKey]?.text = message
        defer {
            if generation == draftGeneration, newChatDraft(for: id) != nil {
                newChatDrafts[draft.storageKey]?.submitting = false
            }
        }
        return await perform(chatSession: id, concurrentChat: true) {
            do {
                // An attachment attempt may already have created an unused
                // server shell (including after deleting its final attachment).
                // The lazy ID endpoint rejects collisions with such shells.
                if draft.shell == nil && draft.shellRequested {
                    try await ensureAttachmentShell(botID: bot.id, sessionID: id)
                }
                let existingShell = draft.shell != nil || draft.shellRequested ||
                    newChatDraft(for: id)?.shell != nil || conversations.contains(where: { $0.id == id })
                var fields: [String: Any] = ["message": message, "execute": dispatch, "delivery": "queue"]
                fields[existingShell ? "session_id" : "new_session_id"] = id
                fields["client_message_id"] = intent.key
                if dispatch, let agent { fields["node_id"] = agent.node }
                if !localFiles.isEmpty { fields["local_files"] = localFiles.map(\.fields) }
                let result: ChatResponse = try await repository.write(path("bots", bot.id) + "/chat", "POST", fields)
                guard generation == draftGeneration, workspace.account?.user_id == draft.accountID,
                      !deletingBotIDs.contains(bot.id),
                      workspace.bots.contains(where: { $0.id == bot.id && $0.deleting_at == nil }) else { return }
                guard result.session_id == id else { throw SkiffError.invalidResponse }
                if let row = result.session, row.id == id, row.botID == bot.id, result.message != nil {
                    guard existingShell || result.queued == true else { throw SkiffError.invalidResponse }
                    promoteNewChat(row, admittedMessage: true, admittedText: result.message?.content)
                    mergeAdmission(result, sessionID: id, observedTurn: nil)
                } else if existingShell, let shell = newChatDraft(for: id)?.shell {
                    // The legacy synchronous response can contain only the
                    // session ID and reply. Successful admission is confirmed,
                    // even if the next snapshot is temporarily unavailable.
                    var row = shell
                    row.updated_at = nil
                    row.last_message_at = Conversation.now()
                    row.last_message_preview = String(message.prefix(160))
                    row.messages = result.messages ?? []
                    promoteNewChat(row, admittedMessage: true, admittedText: message)
                } else if !existingShell { throw SkiffError.invalidResponse }
                consumeFiles()
                do { try await reload(sessionIDs: [id]) } catch {
                    if MobileConnectionFailure.isTransient(error) {
                        requestSync(workspace: true, transfers: false, sessionIDs: [id])
                    } else { reportActionError(error) }
                }
            } catch {
                guard generation == draftGeneration, workspace.account?.user_id == draft.accountID else { return }
                // Lost receipts are ambiguous. A matching authoritative row or
                // early stream wins; otherwise retain the same text and client
                // message ID for an idempotent retry.
                try? await reload(sessionIDs: [id])
                if conversations.first(where: { $0.id == id })?.messages.contains(where: { $0.client_message_id == intent.key }) == true {
                    consumeFiles()
                    return
                }
                if case SkiffError.persistedMessageFailure(_, _, let sid, _) = error, sid == id { consumeFiles() }
                throw error
            }
        }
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
        if let existing = conversations[i].messages.first(where: { $0.id == message.id }),
           existing.status != "queued" || message.status == "queued" { return }
        conversations[i].messages.upsert(message)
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

    func stopAll(sessionID: String) async {
        guard chatConversation(sessionID)?.runtime_activity?.running == true,
              stoppingSessions.insert(sessionID).inserted else { return }
        defer { stoppingSessions.remove(sessionID) }
        await perform(chatSession: sessionID, concurrentChat: true) {
            try await endpoint.stopAll(self, sessionID: sessionID)
        }
    }

    func stopChat(sessionID: String, turnID: String) async {
        guard !turnID.isEmpty, conversations.first(where: { $0.id == sessionID })?.active_turn_id == turnID,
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
