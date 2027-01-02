import Foundation

@MainActor
final class RemoteWorkspaceRepository: WorkspaceRepository {
    let isRemote = true

    // MARK: - Account and sync

    func identity(_ state: AppState, path: String, method: String, fields: [String: Any]?) async throws -> Data {
        do {
            let body = try fields.map { try JSONSerialization.data(withJSONObject: $0) }
            return try await state.auth.accountRequest(path, method: method, body: body)
        } catch SkiffError.expired {
            if let session = state.session { await state.expireSession(session) }
            throw SkiffError.expired
        }
    }

    func refresh(_ state: AppState, refreshNodes: Bool, refreshTasks: Bool, refreshProfile: Bool, sessionIDs: Set<String>) async throws {
        let session = state.session
        guard let account = try await state.readIdentity() else { return }
        guard state.session == session else { return }
        let initialLoad = state.workspace.account?.user_id != account.user_id
        if let hosts = state.hosts, let session, hosts.account?.userID != account.user_id {
            hosts.reset(.init(origin: session.origin, userID: account.user_id, authEpoch: UUID()))
            hosts.modelWriter = { [weak state] context in state?.modelWriter(context) }
        }
        if state.workspace.account == nil {
            state.initialAccount = account
            state.startNotifications()
        }
        // Keep the device-deletion fence ahead of the authoritative snapshot.
        try await state.registerDevice(account)
        if initialLoad {
            state.initialTransferRefresh?.cancel()
            state.initialTransferRefresh = Task { [weak state] in
                guard let state, !Task.isCancelled, state.session == session,
                      state.transportAccount?.user_id == account.user_id else { return }
                await state.transfers.refresh()
            }
        }
        let noticeRevision = state.notificationRevision
        let ended = state.liveChatStreams.terminalTurns
        let checkedTurns = state.liveChatStreams.activeTurns
        var fresh: Workspace
        var baseTools: [String: [DeviceTool]] = [:]
        if !initialLoad {
            var base: Workspace
            var historyRevision: Int
            repeat {
                base = state.syncBase
                baseTools = AppState.deviceToolSnapshots(base.nodes)
                historyRevision = state.taskRevision
                fresh = try await state.loadWorkspace(from: base, refreshNodes: refreshNodes, refreshTasks: refreshTasks, refreshProfile: refreshProfile, sessionIDs: Set(ended.keys).union(sessionIDs))
                guard state.workspace.account?.user_id == account.user_id else { return }
            } while historyRevision != state.taskRevision || (state.workspace.cursor != base.cursor && state.workspace.cursor != fresh.cursor)
            fresh.account = account
        } else {
            fresh = try await state.loadWorkspace(from: Workspace(account: account))
        }
        guard state.session == session else { return }
        // The first full response supersedes the early bell request. Events
        // overlapping this snapshot are reconciled by the cursor catch-up.
        if !initialLoad && noticeRevision != state.notificationRevision { fresh.notifications = state.workspace.notifications }
        try await state.applySnapshot(fresh, endedBeforeRequest: ended, checkedTurns: checkedTurns, refreshedTasks: refreshTasks, baseTools: baseTools)
        if initialLoad {
            state.initialAccount = nil
            if state.pendingWorkspace || state.pendingTransfers {
                state.requestSync(workspace: false, transfers: false)
            }
        } else {
            await state.transfers.refresh()
        }
        state.startNotifications()
        state.ensureConversations()
    }

    func tools(_ state: AppState) async throws -> any DeviceToolsClient {
        let authorization = try await state.auth.deviceToolsAuthorization()
        return RemoteDeviceToolsClient(auth: state.auth, authorization: authorization)
    }

    func createShell(_ state: AppState, botID: String, sessionID: String) async throws -> Conversation {
        let response: SessionCreationResponse = try await state.repository.write(state.botSessionsPath(botID), "POST", ["session_id": sessionID])
        return response.session
    }

    // MARK: - Files and avatars

    func discardFiles(_ state: AppState, sessionID: String) {}

    func updateRegion(_ state: AppState, change: RegionChange) async throws -> UserProfile {
        try await state.repository.updateRegion(change)
    }

    func sendFile(_ state: AppState, url: URL, computer: Node, name: String, size: Int64, uploadID: String, botID: String, sessionID: String) async throws -> DeviceFileRef {
        let task = Task { try await state.transfers.sendChatFile(url, filename: name, target: computer, botID: botID, sessionID: sessionID) }
        state.outgoingChatTransfers[uploadID] = task
        defer { state.outgoingChatTransfers.removeValue(forKey: uploadID) }
        return try await task.value
    }

    func uploadAttachment(_ state: AppState, file: AppState.UploadInput, botID: String, sessionID: String, hostID: String, uploadID: String) async throws -> Attachment {
        return try await state.repository.uploadAttachment(data: file.bytes, filename: file.filename, mime: file.mime, botID: botID, sessionID: sessionID, hostID: hostID, clientUploadID: uploadID)
    }

    func deleteAttachment(_ state: AppState, id: String) async throws {
        try await state.repository.deleteAttachment(id)
    }

    func finishDeletion(_ state: AppState, sessionID: String, attachment: Attachment) async throws {
        // Keep the prior summary until the authoritative delta. Its
        // attachment reference lets a hidden row revert to a local
        // draft even when the user has switched to another chat.
        try await state.reload(sessionIDs: [sessionID])
    }

    func attachmentData(_ state: AppState, attachment: Attachment) async throws -> Data {
        do { return try await state.repository.attachmentBytes(attachment) }
        catch SkiffError.expired {
            if let session = state.session { await state.expireSession(session) }
            throw SkiffError.expired
        }
    }

    func userAvatar(_ state: AppState, profile: UserProfile, sha: String, url: String) async throws -> Data? {
        let repo = state.repository
        return try? await state.userAvatarCache.data(userID: profile.user_id, sha256: sha, url: url) {
            try await repo.userAvatarBytes(userID: profile.user_id, sha256: sha, url: url)
        }
    }

    func uploadAvatar(_ state: AppState, data: Data, contentType: String) async throws -> UserProfile {
        return try await state.repository.uploadUserAvatar(data: data, contentType: contentType)
    }

    func deleteAvatar(_ state: AppState) async throws -> UserProfile {
        return try await state.repository.deleteUserAvatar()
    }

    // MARK: - Conversations and schedules

    func deferRead(_ state: AppState, id: String) {
        state.pendingConversationActivation = id
    }

    func loadMessages(_ state: AppState, id: String) async throws {
        try await state.loadHistory(id)
        if state.viewingLatest(id), state.chatConversation(id)?.unread == true { await state.markConversationRead(id) }
    }

    func recordRead(_ state: AppState, id: String, through revision: Int?) async throws -> Conversation? {
        try Task.checkCancellation()
        let path = state.sessionPath(id, suffix: "/read")
        guard let revision else {
            try await state.repository.change(path, "POST")
            return nil
        }
        let row: Conversation = try await state.repository.write(path + "?through_revision=" + String(revision), "POST")
        try Task.checkCancellation()
        return row
    }

    func generateChatSessionTitle(_ state: AppState, id: String) async throws -> String {
        struct Candidate: Decodable { let title: String }
        let result: Candidate = try await titleRequest(state, state.sessionPath(id, suffix: "/title/generate"), "POST", [:])
        return result.title
    }

    func updateChatSessionTitle(_ state: AppState, id: String, title: String) async throws -> Conversation {
        try await titleRequest(state, state.sessionPath(id, suffix: "/state"), "PATCH", ["title": title])
    }

    private func titleRequest<T: Decodable>(_ state: AppState, _ path: String, _ method: String, _ fields: [String: String]) async throws -> T {
        guard let edit = state.titleEdit, let row = edit.current(in: state) else { throw CancellationError() }
        let data = try await state.auth.sessionTitle(path, method: method, fields: fields) {
            guard let latest = edit.current(in: state) else { return false }
            return method != "PATCH" || latest.title == row.title
        }
        return try JSONDecoder().decode(T.self, from: data)
    }

    func resetConversation(_ state: AppState, id: String, status: String?, needsYou: Bool?) async throws {
        var fields: [String: Any] = [:]
        if let status { fields["status"] = status }
        if let needsYou { fields["needs_you"] = needsYou }
        try await state.repository.change(state.sessionPath(id, suffix: "/state"), "PATCH", fields)
        try await state.reload()
    }

    func deleteConversation(_ state: AppState, c: Conversation) async throws {
        do { try await state.repository.change(state.sessionPath(c.id), "DELETE") }
        catch { try? await state.reload(); throw error }
    }

    func setSchedule(_ state: AppState, task: ScheduledTask, enabled: Bool) async throws -> ScheduledTask {
        return try await state.repository.setScheduleEnabled(task.id, enabled: enabled)
    }

    func runSchedule(_ state: AppState, task: ScheduledTask) async throws {
        try await state.repository.runSchedule(task.id)
    }

    func deleteSchedule(_ state: AppState, id: String) async throws {
        try await state.repository.deleteSchedule(id)
    }

    // MARK: - Connectors and search

    func saveConnector(_ state: AppState, botID: String, draft: ConnectorDraft, baseline: Connector?) async throws -> ConnectorWriteResponse {
        let fields = draft.fields(from: baseline)
        let previousIDs = Set(state.memberConnectors(botID).map(\.id))
        do {
            return try await state.repository.write(state.repository.connectorsPath(botID, baseline?.id), baseline == nil ? "POST" : "PATCH", fields)
        } catch {
            // A lost response can follow a committed create. Refresh the member before offering a retry.
            if case SkiffError.http(let status, _) = error, status < 500 { throw error }
            guard baseline == nil,
                  let rows: [Connector] = try? await state.repository.get(state.repository.connectorsPath(botID)),
                  rows.allSatisfy({ $0.bot_id == botID }) else { throw error }
            state.replaceConnectors(rows, for: botID)
            let matching = rows.filter { !previousIDs.contains($0.id) && draft.matchesCreated($0) }
            guard matching.count == 1, let saved = matching.first else { throw error }
            return .init(saved)
        }
    }

    func setConnector(_ state: AppState, row: Connector, enabled: Bool) async throws -> Connector {
        return try await state.repository.write(state.repository.connectorsPath(row.bot_id, row.id), "PATCH", ["enabled": enabled])
    }

    func testConnector(_ state: AppState, row: Connector) async throws -> Connector {
        var next = row
        let path = state.repository.connectorsPath(row.bot_id, row.id)
        let test: ConnectorTestResult = try await state.repository.write(path + "/test", "POST", [:])
        next.last_test_ok = test.ok
        next.last_tested_at = test.tested_at
        next.last_test_error = test.ok ? nil : test.message
        next.status = test.status
        try state.storeConnector(next, owner: row.bot_id, id: row.id)
        let status: ConnectorStatus = try await state.repository.get(path + "/status")
        next.status = status.status
        next.enabled = status.enabled
        next.configured = status.configured
        next.last_test_ok = status.last_test_ok
        next.last_tested_at = status.last_tested_at
        next.last_test_error = status.last_test_error
        return next
    }

    func rotateSecret(_ state: AppState, row: Connector, proposed: String) async throws -> ConnectorWriteResponse {
        return try await state.repository.write(state.repository.connectorsPath(row.bot_id, row.id) + "/rotate-secret", "POST",
                                            proposed.isEmpty ? [:] : ["inbound_secret": proposed])
    }

    func deleteConnector(_ state: AppState, row: Connector) async throws {
        try await state.repository.change(state.repository.connectorsPath(row.bot_id, row.id), "DELETE")
    }

    func closeConversation(_ state: AppState, conversation: Conversation) async throws -> String {
        let result: Conversation = try await state.repository.write(state.sessionPath(conversation.id, suffix: "/close"), "POST", [:])
        guard result.id == conversation.id, result.botID == conversation.botID, let closed = result.closed_at else { throw SkiffError.invalidResponse }
        return closed
    }

    func search(_ state: AppState, request: SearchRequest) async throws -> SearchResponse {
        guard let account = state.workspace.account?.user_id, let expectedSession = state.session else { throw SkiffError.invalidInput }
        do {
            let result: SearchResponse = try await state.repository.get(request.path)
            try Task.checkCancellation()
            guard state.workspace.account?.user_id == account, state.session == expectedSession, state.endpoint === self else { throw CancellationError() }
            return result
        } catch SkiffError.expired {
            if !Task.isCancelled { await state.expireSession(expectedSession) }
            throw SkiffError.expired
        }
    }

    func resolveSearch(_ state: AppState, target: SearchTarget) async throws -> WorkspaceTask? {
        try await state.resolveRemoteTarget(target)
    }

    // MARK: - Tasks

    func taskList(_ state: AppState, filter: TaskFilter?) async throws -> [WorkspaceTask] {
        guard let expectedSession = state.session else { throw SkiffError.expired }
        do {
            let rows = try await state.repository.tasks(status: filter?.rawValue ?? "all").tasks
            try Task.checkCancellation()
            guard state.session == expectedSession, state.endpoint === self else { throw CancellationError() }
            return rows
        } catch SkiffError.expired {
            if !Task.isCancelled { await state.expireSession(expectedSession) }
            throw SkiffError.expired
        }
    }

    func createTask(_ state: AppState, cleanTitle: String, cleanDescription: String, status: String, requestID: String) async throws -> WorkspaceTask {
        let expectedSession = state.session
        let task = try await state.repository.createTask(title: cleanTitle, description: cleanDescription, status: status, requestID: requestID)
        try state.applyRemoteTask(task, expectedSession: expectedSession)
        return task
    }

    func startTask(_ state: AppState, taskID: String, version: Int?) async throws {
        let expectedSession = state.session
        let result = try await state.repository.startTask(taskID, version: version)
        try state.applyRemoteTask(result.task, expectedSession: expectedSession, expectedID: taskID)
    }

    func completeTask(_ state: AppState, taskID: String, version: Int?) async throws {
        let expectedSession = state.session
        let result = try await state.repository.completeTask(taskID, version: version)
        try state.applyRemoteTask(result.task, expectedSession: expectedSession, expectedID: taskID)
    }

    func cancelTask(_ state: AppState, taskID: String, version: Int?) async throws -> Bool {
        let expectedSession = state.session
        let result = try await state.repository.cancelTask(taskID, version: version)
        let hasActiveWorkers = result.has_active_workers
        try state.applyRemoteTask(result.task, expectedSession: expectedSession, expectedID: taskID)
        return hasActiveWorkers
    }

    func reopenTask(_ state: AppState, taskID: String, version: Int?, summary: String?) async throws {
        let expectedSession = state.session
        let result = try await state.repository.reopenTask(id: taskID, summary: summary, version: version)
        guard result.task.status == "doing", result.task.closed_at == nil else { throw SkiffError.invalidResponse }
        try state.applyRemoteTask(result.task, expectedSession: expectedSession, expectedID: taskID)
    }

    func editTask(_ state: AppState, taskID: String, version: Int?, cleanTitle: String, cleanSummary: String, description: String?, status: String?) async throws {
        let expectedSession = state.session
        let result = try await state.repository.updateTask(taskID, title: cleanTitle, summary: cleanSummary, description: description, status: status, version: version)
        try state.applyRemoteTask(result.task, expectedSession: expectedSession, expectedID: taskID)
    }

    // MARK: - Decisions

    func didSettle(_ state: AppState, sessionID: String, task: String, activity: String, status: String) {}

    func approve(_ state: AppState, sessionID: String, current: ChatMessage, approval: String, task: String, decision: String) async throws -> String {
        struct Receipt: Decodable { let task_id, activity_id, approval_id, status: String }
        let receipt: Receipt = try await state.repository.write(state.sessionPath(sessionID, suffix: "/approvals/" + HTTPClient.segment(approval)),
            "POST", current.decisionFields(["decision": decision]))
        guard receipt.task_id == task, receipt.activity_id == current.id, receipt.approval_id == approval,
              ["allowed", "denied"].contains(receipt.status) else { throw SkiffError.invalidResponse }
        return receipt.status
    }

    func answerWorkspace(_ state: AppState, sessionID: String, message: ChatMessage, action: WorkspaceAction, choice: String) async throws {
        let owner = state.draftGeneration
        try await state.repository.answerWorkspaceAction(sessionID: sessionID, message: message, proposalID: action.proposal_id, choice: choice) {
            guard owner == state.draftGeneration, state.activeConversation == sessionID,
                  let current = state.chatConversation(sessionID)?.message(message.id) else { return false }
            return current.pendingCard && current.question_card == message.question_card
        }
    }

    func cancelCollaboration(_ state: AppState, collaboration: BotCollaboration) async throws {
        try await state.repository.change(state.path("collaborations", collaboration.id) + "/cancel", "POST", [:])
        try await state.reload()
    }

    func cancelWorkers(_ state: AppState, sessionID: String, activities: [String]) async throws -> Int {
        struct Result: Decodable { let canceled_workers: Int }
        do {
            let result: Result = try await state.repository.write(state.sessionPath(sessionID, suffix: "/workers/cancel"), "POST", ["activities": activities])
            return result.canceled_workers
        }
        catch { try? await state.reload(); throw error }
    }

    func didCancelWorker(_ state: AppState, sessionID: String) {}

    func answerWorker(_ state: AppState, sessionID: String, fields: [String: Any], canceled: Bool, input: String) async throws {
        do { try await state.repository.change(state.sessionPath(sessionID, suffix: "/worker-decision"), "POST", fields) }
        catch { try? await state.reload(sessionIDs: [sessionID]); throw error }
    }

    func execute(_ state: AppState, sessionID: String, fields: [String: Any], nodeID: String?, confirm: Bool) async throws {
        do { try await state.repository.change(state.sessionPath(sessionID, suffix: "/execution"), "POST", fields) }
        catch SkiffError.executionRoute(let route) {
            // Only a persisted replacement message owns the next activity ID.
            try? await state.reload(sessionIDs: [sessionID])
            throw SkiffError.executionRoute(route)
        } catch { try? await state.reload(sessionIDs: [sessionID]); throw error }
    }

    // MARK: - Members

    func saveProfile(_ state: AppState, bot: Bot, baseline: Bot, current: Bot) async throws {
        try await state.repository.change(state.path("bots", bot.id), "PATCH", bot.profileChanges(from: baseline))
    }

    func saveSkills(_ state: AppState, botID: String, current: Set<String>, additions: Set<String>, removals: Set<String>) async throws {
        let base = try state.path("bots", botID) + "/skills"
        do {
            for id in additions.sorted() { try await state.repository.change(base, "POST", ["skill_id": id]) }
            for id in removals.sorted() { try await state.repository.change(base + "/" + HTTPClient.segment(id), "DELETE") }
        } catch {
            // The mount API is per skill; reload any changes that succeeded
            // before exposing the failure and keeping the sheet open.
            try? await state.reload()
            throw error
        }
    }

    func answerTask(_ state: AppState, task: String, fields: [String: Any]) async throws {
        do { try await state.repository.change(state.path("tasks", task), "PATCH", fields) }
        catch { try? await state.reload(); throw error }
    }

    func retryNotification(_ state: AppState, notice: UserNotification) async throws {
        try await state.repository.retryNotification(notice.id)
    }

    func dismissNotification(_ state: AppState, notice: UserNotification) async throws {
        state.applyNotification(try await state.repository.dismissNotification(notice.id))
    }

    func deleteBot(_ state: AppState, bot: Bot) async throws {
        try await state.repository.deleteBot(bot.id)
    }

    // MARK: - Devices

    func deleteNode(_ state: AppState, node: Node) async throws {
        try await DeviceAPI(repository: state.repository).delete(nodeID: node.id)
    }

    func checkClientUpdate(_ state: AppState, nodeID: String) async throws {
        try await state.repository.checkClientUpdate(nodeID: nodeID)
    }
    func setDeviceWork(_ state: AppState, nodeID: String, index: Int, enabled: Bool) async throws {
        try await state.repository.change(state.path("nodes", nodeID) + "/accepting-work", "PUT", ["accepting_work": enabled])
    }
    func renameNode(_ state: AppState, nodeID: String, index: Int, value: String) async throws {
        try await state.repository.change(state.path("nodes", nodeID), "PATCH", ["alias": value])
    }

    func defaultWorker(_ state: AppState, nodeID: String, index: Int, value: String?) async throws {
        try await state.repository.change(state.path("nodes", nodeID), "PATCH", ["default_worker_engine": (value as Any?) ?? NSNull()])
    }

    func manageCLI(_ state: AppState, nodeID: String, engine: String, action: String) async throws {
        try await state.repository.change(state.path("nodes", nodeID) + "/cli/" + HTTPClient.segment(engine), "POST", ["action": action])
    }
    func probe(_ state: AppState, node: Node) async throws -> [AgentProbe] {
        return try await state.repository.probeAgents(nodeID: node.id)
    }

    func setAgent(_ state: AppState, nodeID: String, index: Int, existing: NodeAgent?, engine: String, enabled: Bool) async throws {
        let base = try state.path("nodes", nodeID) + "/agents"
        if enabled { try await state.repository.change(base, "POST", ["engine": engine, "enabled": true]) }
        else if let existing { try await state.repository.change(base + "/" + HTTPClient.segment(existing.id), "PATCH", ["enabled": false]) }
    }

    func credits(_ state: AppState, nodeID: String, agentID: String, agent: NodeAgent) async throws -> CodexResetCredits {
        let account = state.workspace.account?.user_id
        let value = try await state.repository.resetCredits(node: nodeID, agent: agentID)
        guard account == state.workspace.account?.user_id else { throw CancellationError() }
        state.applyResetQuota(value.quota, nodeID: nodeID, agentID: agentID)
        return value
    }

    func consumeCredit(_ state: AppState, nodeID: String, agentID: String, agent: NodeAgent, creditID: String?, idempotencyKey: String) async throws -> CodexResetResult {
        let account = state.workspace.account?.user_id
        let result = try await state.repository.consumeResetCredit(node: nodeID, agent: agentID, creditID: creditID, idempotencyKey: idempotencyKey)
        guard account == state.workspace.account?.user_id else { throw CancellationError() }
        state.applyResetQuota(result.quota, nodeID: nodeID, agentID: agentID)
        return result
    }

    func saveAgent(_ state: AppState, nodeID: String, index: Int, agent: NodeAgent, updated: NodeAgent) async throws {
        let base = try state.path("nodes", nodeID) + "/agents/" + HTTPClient.segment(agent.id)
        try await state.repository.change(base, "PATCH", updated.modelFields)
    }

    func deleteAgent(_ state: AppState, nodeID: String, index: Int, agent: NodeAgent) async throws {
        try await state.repository.change(state.path("nodes", nodeID) + "/agents/" + HTTPClient.segment(agent.id), "DELETE")
    }

    // MARK: - Skills

    func catalog(_ state: AppState) async throws {
        state.mergeRecommendedCatalog(try await state.repository.recommendedSkills())
    }

    func skillDetail(_ state: AppState, id: String) async throws {
        let detail = try await state.repository.recommendedSkill(id)
        guard detail.id == id else { throw SkiffError.invalidResponse }
        state.recommendedSkills.upsert(state.resolveRecommendedInstallation(detail))
    }

    func installSkill(_ state: AppState, item: RecommendedSkill) async throws -> Skill {
        return try await state.repository.installRecommendedSkill(item.id)
    }

    func saveSkill(_ state: AppState, skill: Skill, old: Skill?, content: String, source: String) async throws {
        var fields: [String: Any] = ["name": skill.name, "description": skill.description, "scope": skill.scope, "tags": skill.tags]
        if !source.isEmpty {
            if old == nil || source != old?.source_ref { fields["source_ref"] = source }
        } else if old == nil || content != state.workspace.skillContent[skill.id] || old?.source_type == "external" { fields["content"] = content }
        try await state.repository.change(state.path("skills", old?.id), old == nil ? "POST" : "PATCH", fields)
    }

    func reference(_ state: AppState, skill: Skill, path: String) async throws -> String {
        return try await state.repository.skillReference(skill.id, path: path)
    }

    func deleteSkill(_ state: AppState, request: AppState.SkillDeletion) async throws -> Bool {
        let resource = try state.path("skills", request.skill.id)
        // Always attempt unconfirmed first; a stale cache must not bypass the server's reference guard.
        do {
            try await state.repository.change(resource + (request.requiresServerConfirm ? "?confirm=true" : ""), "DELETE")
        } catch SkiffError.skillReferenced(let refs) {
            if Set(refs.map(\.id)) == Set(request.references.map(\.id)) {
                try await state.repository.change(resource + "?confirm=true", "DELETE")
            } else {
                state.deleteRequest = .init(skill: request.skill, references: refs, requiresServerConfirm: true)
                return false
            }
        }
        return true
    }

    // MARK: - Message admission and queue

    func prepareDraft(_ state: AppState, conversation: String, bot: Bot) -> Bool {
        return false
    }

    func send(_ state: AppState, bot: Bot, previous: Conversation, lazySession: Bool, userMessage: ChatMessage, reply: ReplyTarget?, agent: AgentChoice?, dispatch: Bool, interrupt: Bool, explicitQueue: Bool = false) async throws -> ChatResponse? {
        let conversation = previous.id
        guard let key = userMessage.client_message_id else { throw SkiffError.invalidInput }
        let message = userMessage.content
        let localFiles = userMessage.local_files ?? []
        let attachments = userMessage.attachments ?? []
        var fields: [String: Any] = ["message": message, (lazySession ? "new_session_id" : "session_id"): conversation, "client_message_id": key, "execute": dispatch,
                                      "attachment_ids": attachments.map(\.id), "delivery": interrupt ? "interrupt" : "queue"]
        let send = state.localSends.first { $0.id == key }
        if interrupt, !lazySession, let turn = send?.observedTurn, !turn.isEmpty { fields["turn_id"] = turn }
        if let send, let canvas = send.canvas {
            guard state.canvasHost?.state === canvas, send.sessionID == conversation, send.bot.id == bot.id,
                  send.account == state.workspace.account?.user_id, send.message == userMessage,
                  reply == nil, !dispatch, !lazySession, agent == nil else { throw SkiffError.invalidResponse }
            fields["canvas_states"] = try canvas.retry(key, in: send.scope).map { try $0.fields() }
        }
        if explicitQueue { fields["explicit_queue"] = true }
        if let reply {
            fields["quoted_message_id"] = reply.id
            fields.removeValue(forKey: "execute")
            if reply.question {
                fields.removeValue(forKey: "attachment_ids")
                fields["expected_version"] = reply.version
            }
        }
        if !localFiles.isEmpty { fields["local_files"] = localFiles.map(\.fields) }
        if dispatch, let agent { fields["node_id"] = agent.node }
        return try await state.repository.write(state.path("bots", bot.id) + "/chat", "POST", fields)
    }

    func cancelQueued(_ state: AppState, sessionID: String, messageID: String, onCancelled: @MainActor () -> Void) async throws {
        let path = state.sessionPath(sessionID, suffix: "/queue/" + HTTPClient.segment(messageID))
        let owner = state.draftGeneration
        do {
            _ = try await state.auth.sessionRequest(path, method: "DELETE", fields: nil, expected: 204) {
                state.endpoint === self && state.draftGeneration == owner
            }
            // Commit the undo before refreshing. A failed reload cannot undo a DELETE.
            onCancelled()
        } catch SkiffError.http(409, _) {
            // Already claimed: refresh without returning its text to the draft.
        } catch SkiffError.http(503, _) { throw SkiffError.http(503, "QUEUE_CANCEL_RETRY") }
        guard state.endpoint === self, state.draftGeneration == owner else { return }
        try await state.reload(sessionIDs: [sessionID])
    }

    func interrupt(_ state: AppState, sessionID: String, messageID: String, observedTurn: String?) async throws {
        do {
            let result: ChatResponse = try await state.repository.write(state.sessionPath(sessionID, suffix: "/queue/" + HTTPClient.segment(messageID) + "/interrupt"), "POST",
                observedTurn.flatMap { $0.isEmpty ? nil : ["turn_id": $0] })
            state.mergeAdmission(result, sessionID: sessionID, observedTurn: observedTurn)
        } catch SkiffError.http(409, let code) {
            state.showChatConflict(code, sessionID: sessionID, queued: true)
        }
        try await state.reload(sessionIDs: [sessionID])
    }

    func stopAll(_ state: AppState, sessionID: String) async throws {
        let account = state.transportAccount?.user_id
        let turn = state.chatConversation(sessionID)?.active_turn_id
        do {
            let result: StopChatResponse = try await state.repository.write(
                state.sessionPath(sessionID, suffix: "/stop"), "POST", ["scope": "all"])
            guard account == state.transportAccount?.user_id, state.endpoint === self,
                  result.session.id == sessionID else { return }
            let accepted = state.mergeSessionSummary(result.session, sessionID: sessionID, observedTurn: turn)
            if accepted, result.session.runtime_activity?.running == false,
               let i = state.conversations.firstIndex(where: { $0.id == sessionID }) {
                state.conversations[i].messages.removeAll { $0.user && $0.status == "queued" }
                if !result.stopped_turn_id.isEmpty {
                    state.liveChatStreams.retire(sessionID, turn: result.stopped_turn_id)
                }
            }
        } catch {
            if account == state.transportAccount?.user_id { try? await state.reload(sessionIDs: [sessionID]) }
            throw error
        }
        try await state.reload(sessionIDs: [sessionID])
    }

    func stop(_ state: AppState, sessionID: String, turnID: String) async throws {
        let result: StopChatResponse = try await state.repository.write(state.sessionPath(sessionID, suffix: "/stop"), "POST", ["turn_id": turnID])
        if result.stopped_turn_id == turnID, result.interrupted_message_id.isEmpty { state.liveChatStreams.retire(sessionID, turn: turnID) }
        state.mergeSessionSummary(result.session, sessionID: sessionID, observedTurn: turnID)
        try await state.reload(sessionIDs: [sessionID])
    }

    func retry(_ state: AppState, sessionID: String, messageID: String, c: Int, m: Int) async throws {
        let previous = state.conversations[c].messages[m]
        do {
            let result: ChatResponse = try await state.repository.write(state.sessionPath(sessionID, suffix: "/retry"), "POST", ["message_id": messageID])
            for item in result.messages ?? [] where !item.user {
                if let turn = item.turn_id, item.completes(turn) { state.liveChatStreams.retire(sessionID, turn: turn) }
            }
            if let current = state.conversations.firstIndex(where: { $0.id == sessionID }) {
                if previous.replyFailed {
                    state.conversations[current].messages.removeAll { $0.id == previous.id }
                } else if previous.user {
                    var sent = previous; sent.status = "sent"; sent.error = nil
                    state.conversations[current].messages.upsert(sent)
                }
                for message in result.messages ?? [] { state.conversations[current].messages.upsert(message) }
                if !state.conversations[current].foregroundBusy { state.conversations[current].status = state.hasBackgroundWork(sessionID) ? "running" : "idle" }
            }
            do { try await state.reload(sessionIDs: [sessionID]) } catch {
                if MobileConnectionFailure.isTransient(error) {
                    state.requestSync(workspace: true, transfers: false, sessionIDs: [sessionID])
                } else { state.reportActionError(error) }
            }
        } catch SkiffError.http(409, "session was reset or deleted") {
            try? await state.reload(sessionIDs: [sessionID])
        } catch {
            // SSE may already have replaced this attempt. Never restore a
            // stale failure over a successful answer on a lost HTTP response.
            do { try await state.reload(sessionIDs: [sessionID]) }
            catch { state.requestSync(workspace: true, transfers: false, sessionIDs: [sessionID]) }
            throw error
        }
    }
}
