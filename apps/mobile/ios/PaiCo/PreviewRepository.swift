import Foundation

// All simulated data, queues and counters have the lifetime of a single preview.
@MainActor
final class PreviewRepository: WorkspaceRepository {
    let isRemote = false
    #if DEBUG
    var previewCloud: PreviewCloudClient?
    #endif
    #if DEBUG
    var previewDeviceTools: PreviewDeviceToolsClient?
    #endif
    var previewTaskSequence = 10
    var previewChatTasks: [String: Task<Void, Never>] = [:]
    struct PreviewDispatch { var agent: AgentChoice? }
    var previewDispatches: [String: PreviewDispatch] = [:]
    var previewQueueScenario = false
    var previewIdentity = PreviewAccountAPI()
    var previewAttachmentBytes: [String: Data] = [:]
    var previewCloudFiles: [String: Int64] = [:]
    var previewComputerPaths: [String: Set<String>] = [:]
    var previewUserAvatarBytes: [String: Data] = [:]
    #if DEBUG
    var failNextPreviewSend = ProcessInfo.processInfo.arguments.contains("--preview-send-failure")
    var failNextPreviewAvatarSave = ProcessInfo.processInfo.arguments.contains("--preview-avatar-save-failure")
    #endif
    var previewProjectSequence = 2
    var previewGroupSequence = 1
    var previewResetCards: [String: [CodexResetCredit]] = [:]
    var previewResetAttempts: [String: CodexResetResult] = [:]

    deinit {
        for task in previewChatTasks.values { task.cancel() }
    }

    private func pending(_ state: AppState, _ sessionID: String, _ fields: [String: Any], kind: String) throws -> (Int, ChatMessage, String) {
        guard let c = state.conversations.firstIndex(where: { $0.id == sessionID }),
              let id = fields["activity_id"] as? String, let task = fields["task_id"] as? String,
              let message = state.conversations[c].messages.first(where: { $0.id == id }),
              message.pendingCard, message.decisionTaskID == task,
              (message.execution_route != nil ? "execution-route" : message.question_card?.kind) == kind,
              (try? message.decisionFields([:])) != nil else { throw SkiffError.invalidInput }
        return (c, message, task)
    }

    private func refreshAttention(_ state: AppState, _ sessionID: String) {
        guard let i = state.conversations.firstIndex(where: { $0.id == sessionID }) else { return }
        let chat = state.conversations[i]
        let space = state.workspace
        let waiting = space.workers.contains { $0.session_id == sessionID && $0.status == "waiting_user" }
        state.conversations[i].needs_you = waiting || !chat.attentionEntries(collaborations: space.collaborations).isEmpty
    }

    // MARK: - Account and sync

    func identity(_ state: AppState, path: String, method: String, fields: [String: Any]?) async throws -> Data {
        return try previewIdentity.request(path, method: method, fields: fields ?? [:])
    }

    func refresh(_ state: AppState, refreshNodes: Bool, refreshProjects: Bool, refreshProfile: Bool, sessionIDs: Set<String>) async throws {
        state.ensureConversations()
        syncPreviewRelations(state)
    }

    func tools(_ state: AppState) async throws -> any DeviceToolsClient {
        #if DEBUG
        if let previewDeviceTools { return previewDeviceTools }
        #endif
        throw DeviceToolFailure.forbidden
    }

    func createShell(_ state: AppState, botID: String, sessionID: String) async throws -> Conversation {
        return Conversation(id: sessionID, botID: botID)
    }

    func cloud(_ state: AppState) -> any CloudClient {
        #if DEBUG
        if let previewCloud { return previewCloud }
        #endif
        return state.repository
    }

    // MARK: - Files and avatars

    func discardFiles(_ state: AppState, sessionID: String) {
        for item in state.drafts(for: sessionID) { if let id = item.attachment?.id { previewAttachmentBytes.removeValue(forKey: id) } }
        for message in state.conversations.first(where: { $0.id == sessionID })?.messages ?? [] {
            for attachment in message.attachments ?? [] { previewAttachmentBytes.removeValue(forKey: attachment.id) }
        }
        updatePreviewStorage(state)
    }

    func updateRegion(_ state: AppState, change: RegionChange) async throws -> UserProfile {
        var profile = state.workspace.profile ?? UserProfile(user_id: state.workspace.account?.user_id ?? "preview")
        switch change {
        case .language: profile.preferred_locale = change.value
        case .timezone: profile.preferred_timezone = change.value
        }
        return profile
    }

    func uploadTarget(_ state: AppState, id: String) async throws -> String {
        return id
    }

    func uploadCloudFile(_ state: AppState, bytes: Data, name: String, size: Int64, sessionID: String, botID: String, uploadID: String) async throws -> DeviceFileRef {
        let node = state.workspace.nodes.first(where: \.isCloud)
        if let used = node?.storage_used_bytes, let quota = node?.storage_quota_bytes, used + size > quota {
            throw SkiffError.http(413, "CLOUD_STORAGE_QUOTA_EXCEEDED")
        }
        let dir = "/uploads/\(sessionID)/"
        let final = DeviceFileRef.uniqueName(name) { previewCloudFiles[dir + $0] != nil }
        let file = DeviceFileRef(node_id: DeviceFileRef.cloud, device_name: "个人云空间", name: final, path: dir + final, size_bytes: size, is_directory: false)
        previewCloudFiles[file.path] = size
        updatePreviewStorage(state)
        return file
    }

    func sendFile(_ state: AppState, url: URL, computer: Node, name: String, size: Int64, uploadID: String) async throws -> DeviceFileRef {
        let dir = "/Downloads/"
        let final = DeviceFileRef.uniqueName(name) { previewComputerPaths[computer.id]?.contains(dir + $0) == true }
        let file = DeviceFileRef(node_id: computer.id, device_name: computer.displayName, name: final,
                     path: dir + final, size_bytes: size, is_directory: false)
        previewComputerPaths[computer.id, default: []].insert(file.path)
        return file
    }

    func uploadAttachment(_ state: AppState, file: AppState.UploadInput, botID: String, sessionID: String, uploadID: String) async throws -> Attachment {
        let uploaded = Attachment(id: UUID().uuidString, filename: file.filename, mime_type: file.mime, size_bytes: Int64(file.bytes.count), kind: file.isImage ? "image" : "file", content_url: "")
        previewAttachmentBytes[uploaded.id] = file.bytes
        updatePreviewStorage(state)
        return uploaded
    }

    func deleteAttachment(_ state: AppState, id: String) async throws {
        previewAttachmentBytes.removeValue(forKey: id)
        updatePreviewStorage(state)
    }

    func finishDeletion(_ state: AppState, sessionID: String, attachment: Attachment) async throws {
        if let c = state.conversations.firstIndex(where: { $0.id == sessionID }) { state.conversations[c].draft_attachments?.removeAll { $0.id == attachment.id } }
        if let row = state.conversations.first(where: { $0.id == sessionID }), !row.hasHistory,
           (row.draft_attachments ?? []).isEmpty, state.drafts(for: sessionID).isEmpty {
            state.demoteEmptyChat(row)
            state.conversations.removeAll { $0.id == sessionID }
        }
    }

    func attachmentData(_ state: AppState, attachment: Attachment) async throws -> Data {
        guard let data = previewAttachmentBytes[attachment.id] else { throw SkiffError.invalidInput }
        return data
    }

    func userAvatar(_ state: AppState, profile: UserProfile, sha: String, url: String) async throws -> Data? {
        let localBytes = previewUserAvatarBytes[sha]
        return try? await state.userAvatarCache.data(userID: profile.user_id, sha256: sha, url: url) {
            guard let localBytes else { throw SkiffError.http(404, "avatar not found") }
            return localBytes
        }
    }

    func uploadAvatar(_ state: AppState, data: Data, contentType: String) async throws -> UserProfile {
        let sha = UserAvatarCache.sha256Hex(data)
        let userID = state.workspace.account?.user_id ?? "preview"
        previewUserAvatarBytes = [sha: data]
        return UserProfile(
            user_id: userID,
            avatar_url: "/api/v1/users/\(userID)/avatar/\(sha)",
            avatar_sha256: sha,
            avatar_updated_at: Conversation.now()
        )
    }

    func deleteAvatar(_ state: AppState) async throws -> UserProfile {
        previewUserAvatarBytes.removeAll()
        return UserProfile(user_id: state.workspace.account?.user_id ?? "preview")
    }

    // MARK: - Conversations and schedules

    func deferRead(_ state: AppState, id: String) {
        state.markReadLocally(id)
    }

    func loadMessages(_ state: AppState, id: String) async throws {
        state.markReadLocally(id)
        if id == "preview-timeline", state.chatConversation(id)?.runtime_activity?.running == true {
            state.setMemorySaveHint(.saved(count: 14), for: id, autoClearAfter: state.memorySaveSavedDuration)
        }
    }

    func recordRead(_ state: AppState, id: String) async throws {}

    func resetConversation(_ state: AppState, id: String, status: String?, needsYou: Bool?) async throws {
        if let index = state.conversations.firstIndex(where: { $0.id == id }) { state.conversations[index].resetState(status: status, needsYou: needsYou) }
    }

    func deleteConversation(_ state: AppState, c: Conversation) async throws {
        if state.workspace.workers.contains(where: { $0.session_id == c.id && $0.active }) { throw SkiffError.invalidInput }
        for i in state.workspace.schedules.indices where state.workspace.schedules[i].session_id == c.id { state.workspace.schedules[i].session_id = nil }
    }

    func setSchedule(_ state: AppState, task: ScheduledTask, enabled: Bool) async throws -> ScheduledTask {
        var task = task
        if enabled, !task.active, state.workspace.activeScheduleCount >= state.workspace.scheduleLimits.max_active {
            throw SkiffError.http(409, "SCHEDULE_LIMIT_REACHED")
        }
        task.enabled = enabled
        task.status = enabled ? "active" : "paused"
        task.next_run_at = enabled ? task.previewNextRun() : nil
        if enabled { task.last_error = ""; task.consecutive_failures = 0 }
        task.updated_at = Conversation.now()
        return task
    }

    func runSchedule(_ state: AppState, task: ScheduledTask) async throws {
        var task = task
        let id = task.id
        let runTime = Conversation.now()
        if task.consecutive_failures >= 3, task.schedule_kind != "once" {
            task.enabled = true; task.status = "active"
        }
        task.last_run_at = runTime
        task.last_run_status = "running"
        task.running_at = runTime
        task.updated_at = runTime
        if task.conversationID == nil {
            let chat = Conversation(botID: task.executor_bot_id, title: task.content)
            state.conversations.append(chat)
            task.session_id = chat.id
        }
        state.workspace.schedules.upsert(task)
        Task { [weak state, weak self] in
            try? await Task.sleep(for: .seconds(2))
            guard let state, let self, state.endpoint === self,
                  let i = state.workspace.schedules.firstIndex(where: { $0.id == id && $0.running_at == runTime }) else { return }
            var finished = state.workspace.schedules[i]
            finished.running_at = nil
            finished.last_run_status = "succeeded"
            finished.last_error = ""; finished.consecutive_failures = 0
            if finished.schedule_kind == "once" {
                finished.enabled = false; finished.status = "completed"; finished.next_run_at = nil
            } else if finished.enabled, finished.next_run_at == nil {
                finished.next_run_at = finished.previewNextRun()
            }
            finished.updated_at = Conversation.now()
            state.workspace.schedules[i] = finished
        }
    }

    func deleteSchedule(_ state: AppState, id: String) async throws {}

    // MARK: - Connectors and search

    func saveConnector(_ state: AppState, botID: String, draft: ConnectorDraft, baseline: Connector?) async throws -> ConnectorWriteResponse {
        let fields = draft.fields(from: baseline)
        var row = state.memberConnectors(botID).first { $0.id == baseline?.id } ?? Connector(
            id: UUID().uuidString, bot_id: botID, kind: draft.kind, name: draft.name,
            enabled: draft.enabled, configured: true, status: "configured", config: .init())
        row.trust_mode = draft.trust.rawValue
        row.name = fields["name"] as? String ?? row.name
        row.enabled = fields["enabled"] as? Bool ?? row.enabled
        var config = try JSONSerialization.jsonObject(with: JSONEncoder().encode(row.config)) as? [String: Any] ?? [:]
        var changes = fields["config"] as? [String: Any] ?? [:]
        for (key, flag) in [("app_secret","has_app_secret"), ("secret","has_secret"), ("outbound_secret","has_outbound_secret")] {
            if let value = changes.removeValue(forKey: key) as? String { changes[flag] = !value.isEmpty }
        }
        if !changes.isEmpty {
            row.last_test_ok = nil
            row.last_tested_at = nil
            row.last_test_error = nil
        }
        config.merge(changes) { _, new in new }
        row.config = try JSONDecoder().decode(ConnectorConfig.self, from: JSONSerialization.data(withJSONObject: config))
        row.status = !row.enabled ? "disabled" : row.kind == .webhook ? "configured" : "connected"
        var secret: String?
        if row.kind == .webhook && row.config.inbound_enabled == true && row.config.inbound_url == nil {
            row.config.inbound_url = "https://preview.example.test/api/v1/webhooks/inbound/" + row.id
            let generated = UUID().uuidString
            secret = generated
            row.config.inbound_secret_hint = "••••" + String(generated.suffix(4))
        }
        return .init(row, secret: secret)
    }

    func setConnector(_ state: AppState, row: Connector, enabled: Bool) async throws -> Connector {
        var next = row
        next.enabled = enabled
        next.status = !enabled ? "disabled" : row.kind == .webhook ? "configured" : "connected"
        return next
    }

    func testConnector(_ state: AppState, row: Connector) async throws -> Connector {
        var next = row
        let outgoingPaused = !row.enabled && row.kind == .webhook && row.config.outbound_enabled == true
        let ok = row.configured && !outgoingPaused
        next.last_test_ok = ok
        next.last_tested_at = Conversation.now()
        next.last_test_error = ok ? nil : outgoingPaused ? "出站推送已关闭" : "连接器配置不完整"
        if next.enabled && next.kind == .webhook { next.status = ok ? "connected" : "error" }
        return next
    }

    func rotateSecret(_ state: AppState, row: Connector, proposed: String) async throws -> ConnectorWriteResponse {
        var next = row
        let secret = proposed.isEmpty ? UUID().uuidString : proposed
        next.config.inbound_secret_hint = "••••" + String(secret.suffix(4))
        return .init(next, secret: secret)
    }

    func deleteConnector(_ state: AppState, row: Connector) async throws {}

    func closeConversation(_ state: AppState, conversation: Conversation) async throws -> String {
        return Conversation.now()
    }

    func search(_ state: AppState, request: SearchRequest) async throws -> SearchResponse {
        return PreviewWorkspaceSearch.search(request, workspace: state.workspace, sessions: state.conversations, chinese: state.preferences.chinese)
    }

    func resolveSearch(_ state: AppState, target: SearchTarget) async throws {
        let missing = SkiffError.http(404, "search result not found")
        switch target {
        case .conversation(let botID, let sessionID, let messageID):
            guard state.workspace.bots.contains(where: { $0.id == botID && $0.deleting_at == nil }),
                  let c = state.conversations.first(where: { $0.id == sessionID && $0.botID == botID && $0.deleting_at == nil }),
                  messageID == nil || c.messages.contains(where: { $0.id == messageID }) else { throw missing }
            state.revealConversation(sessionID)
        case .project(let kind, let id):
            guard kind == .group ? state.workspace.groups.contains(where: { $0.id == id }) : state.workspace.projects.contains(where: { $0.id == id }) else { throw missing }
        case .projectTask(let id, let code):
            guard let project = state.workspace.projects.first(where: { $0.id == id }),
                  (state.workspace.activeTasks(for: project) + (state.workspace.projectTaskHistory[id] ?? []))
                    .contains(where: { $0.code.lowercased() == code.lowercased() }) else { throw missing }
        }
    }

    // MARK: - Project tasks

    func taskHistory(_ state: AppState, projectID: String) async throws -> [ProjectTask] {
        let rows = state.workspace.projectTaskHistory[projectID] ?? []
        if state.workspace.projectTaskHistory[projectID] == nil { state.workspace.projectTaskHistory[projectID] = rows }
        return rows
    }

    func taskList(_ state: AppState, filter: ProjectTaskFilter) async throws -> [ProjectTask] {
        let open = state.workspace.activeTaskRows
        return (open + state.workspace.projectTaskHistory.values.flatMap { $0 }).filter(filter.includes)
    }

    func createTask(_ state: AppState, projectID: String?, cleanTitle: String, cleanDescription: String, status: String, requestID: String) async throws -> ProjectTask {
        let project = state.workspace.projects.first { $0.id == projectID }
        if projectID != nil && project == nil {
            throw SkiffError.http(404, "project not found")
        }
        previewTaskSequence += 1
        let now = Conversation.now()
        let task = ProjectTask(id: UUID().uuidString, project_id: projectID, project_code: project?.code,
                               project_name: project?.name, title: cleanTitle, description: cleanDescription,
                               status: status, created_at: now, updated_at: now,
                               code: String(format: "T-%03d", previewTaskSequence))
        state.applyProjectTaskMutation(task)
        return task
    }

    func linkTask(_ state: AppState, task: ProjectTask, projectID: String?) async throws {
        var row = task
        let project = state.workspace.projects.first { $0.id == projectID }
        row.project_id = projectID
        row.project_code = project?.code
        row.project_name = project?.name
        state.applyProjectTaskMutation(row)
    }

    func startTask(_ state: AppState, taskID: String, version: Int?) async throws {
        try applyPreviewTaskMutation(state, taskID: taskID, newStatus: "doing", title: nil, summary: nil, starting: true)
    }

    func completeTask(_ state: AppState, taskID: String, version: Int?) async throws {
        try applyPreviewTaskMutation(state, taskID: taskID, newStatus: "done", title: nil, summary: nil)
    }

    func cancelTask(_ state: AppState, taskID: String, version: Int?) async throws -> Bool {
        return try applyPreviewTaskMutation(state, taskID: taskID, newStatus: "canceled", title: nil, summary: nil)
    }

    func reopenTask(_ state: AppState, taskID: String, version: Int?, summary: String?) async throws {
        try applyPreviewTaskMutation(state, taskID: taskID, newStatus: "doing", title: nil, summary: summary)
    }

    func editTask(_ state: AppState, taskID: String, version: Int?, cleanTitle: String, cleanSummary: String, description: String?, status: String?) async throws {
        try applyPreviewTaskMutation(state, taskID: taskID, newStatus: status, title: cleanTitle, summary: cleanSummary, description: description)
    }

    func saveNodeRelation(_ state: AppState, projectID: String, nodeID: String, trimmed: String) async throws {
        guard let projectIdx = state.workspace.projects.firstIndex(where: { $0.id == projectID }),
              let node = state.workspace.nodes.first(where: { $0.id == nodeID && $0.isOwnedPersistentDevice }) else {
            throw SkiffError.http(404, "not found")
        }
        if ["sk-", "Bearer ", "ghp_", "-----BEGIN"].contains(where: { trimmed.contains($0) }) {
            throw SkiffError.http(400, "invalid relation_description")
        }
        let relation = ProjectNodeRelation(
            project_id: projectID, node_id: nodeID,
            node_name: node.localizedDisplayName(chinese: state.preferences.chinese),
            relation_description: trimmed
        )
        var rows = state.workspace.projects[projectIdx].node_relations ?? []
        rows.upsert(relation)
        state.workspace.projects[projectIdx].node_relations = rows
        state.revision += 1
    }

    // MARK: - Decisions

    func didSettle(_ state: AppState, sessionID: String, task: String, activity: String, status: String) {
        if var row = state.workspace.activeTaskRows.first(where: { $0.id == task }),
           let index = row.activities.firstIndex(where: { $0.task_id == task && $0.activity_id == activity && $0.session_id == sessionID }) {
            row.activities[index].status = status
            state.applyProjectTaskMutation(row)
        }
        refreshAttention(state, sessionID)
    }

    func approve(_ state: AppState, sessionID: String, current: ChatMessage, approval: String, task: String, decision: String) async throws -> String {
        let (_, card, _) = try pending(state, sessionID, current.decisionFields([:]), kind: "agent-approval")
        guard card.question_card?.approval_id == approval else { throw SkiffError.invalidInput }
        return decision == "allow" ? "allowed" : "denied"
    }

    func answerWorkspace(_ state: AppState, sessionID: String, message: ChatMessage, action: WorkspaceAction, choice: String) async throws {
        let (_, current, _) = try pending(state, sessionID, message.decisionFields([:]), kind: "workspace-action")
        guard current.workspaceAction == action else { throw SkiffError.invalidInput }
        if choice == "confirm" {
            switch action.action {
            case "disable_device_agent":
                guard let nIdx = state.workspace.nodes.firstIndex(where: { node in
                    node.registeredAgents.contains { $0.id == action.target_id || "\(node.node_id):\($0.engine)" == action.target_id }
                }), let aIdx = state.workspace.nodes[nIdx].agents?.firstIndex(where: {
                    $0.id == action.target_id || "\(state.workspace.nodes[nIdx].node_id):\($0.engine)" == action.target_id
                }), let agent = state.workspace.nodes[nIdx].agents?[aIdx] else {
                    throw SkiffError.workspaceActionExpired
                }
                let nodeID = state.workspace.nodes[nIdx].id
                let busyWorkers = state.workspace.workers.contains { $0.active && $0.node_id == nodeID && $0.engine == agent.engine }
                if busyWorkers { throw SkiffError.http(409, "ACTIVE_WORKERS_EXIST") }
                state.workspace.nodes[nIdx].agents?[aIdx].enabled = false
                state.workspace.nodes[nIdx].agents?[aIdx].ready = false
            case "delete_skill":
                guard state.workspace.skills.contains(where: { $0.id == action.target_id }) else {
                    throw SkiffError.workspaceActionExpired
                }
                state.workspace.skills.removeAll { $0.id == action.target_id }
                state.workspace.skillContent.removeValue(forKey: action.target_id)
                for idx in state.workspace.bots.indices {
                    state.workspace.bots[idx].skill_ids?.removeAll { $0 == action.target_id }
                }
                for key in Array(state.workspace.botDetails.keys) {
                    state.workspace.botDetails[key]?.skills.remove(action.target_id)
                }
            default: // update_skill
                guard let sIdx = state.workspace.skills.firstIndex(where: { $0.id == action.target_id }) else {
                    throw SkiffError.workspaceActionExpired
                }
                state.workspace.skills[sIdx].description = state.preferences.text("补充交付前检查步骤。", "Include pre-release checks.")
            }
        }
    }

    func answerRelation(_ state: AppState, sessionID: String, proposal: RelationProposal, choice: String, fields: [String: Any]) async throws {
        let (i, message, task) = try pending(state, sessionID, fields, kind: "project-relation")
        let member = state.conversations[i].bot_id
        let relation = MemberRelation(bot_id: member, relation_description: proposal.relation_description)
        if choice == "link_existing", let p = state.workspace.projects.firstIndex(where: { $0.code == proposal.code }) {
            var relations = state.workspace.projects[p].members ?? []; relations.upsert(relation)
            state.workspace.projects[p].members = relations; state.workspace.projects[p].bot_ids = relations.map(\.bot_id)
        } else if choice == "unlink", let p = state.workspace.projects.firstIndex(where: { $0.code == proposal.code }) {
            state.workspace.projects[p].members?.removeAll { $0.bot_id == member }; state.workspace.projects[p].bot_ids.removeAll { $0 == member }
        } else if choice == "create_and_link" {
            previewProjectSequence += 1
            state.workspace.projects.append(.init(name: proposal.name ?? "", description: proposal.description ?? "", bot_ids: [member], code: String(format: "P-%03d", previewProjectSequence), context_note: proposal.context_note, created_at: Conversation.now(), members: [relation]))
        } else if choice != "skip", let g = state.workspace.groups.firstIndex(where: { $0.code == proposal.code }) {
            var relations = state.workspace.groups[g].members?.filter { $0.direct != false } ?? []
            if choice == "unlink" { relations.removeAll { $0.bot_id == member } } else { relations.upsert(relation) }
            state.workspace.groups[g].members = relations; state.workspace.groups[g].direct_bot_ids = relations.map(\.bot_id)
        }
        state.settleDecision(sessionID: sessionID, task: task, activity: message.id, status: choice == "skip" ? "canceled" : "confirmed")
        state.conversations[i].receive(choice == "skip" ? state.preferences.text("已取消", "Canceled") : state.preferences.text("已确认", "Confirmed"), isVisible: state.activeConversation == sessionID)
    }

    func cancelCollaboration(_ state: AppState, collaboration: BotCollaboration) async throws {
        if let index = state.workspace.collaborations.firstIndex(where: { $0.id == collaboration.id }) {
            state.workspace.collaborations[index].status = "canceled"
        }
        refreshAttention(state, collaboration.origin_session_id)
    }

    func cancelWorker(_ state: AppState, workerID: String) async throws {}

    func didCancelWorker(_ state: AppState, sessionID: String) {
        refreshAttention(state, sessionID)
        refreshRuntime(state, sessionID)
    }

    func answerWorker(_ state: AppState, sessionID: String, fields: [String: Any], canceled: Bool, input: String) async throws {
        let (c, message, _) = try pending(state, sessionID, fields, kind: "worker-decision")
        guard let current = message.workerDecision, fields["worker_id"] as? String == current.worker_id,
              fields["question_id"] as? String == current.question_id else { throw SkiffError.invalidInput }
        if let m = state.conversations[c].messages.firstIndex(where: { $0.id == message.id }) {
            let label = current.options.first { $0.id == fields["option_id"] as? String }?.label ?? ""
            state.conversations[c].messages[m].question_card?.worker_decision?.answer = .init(option_label: label, custom_input: input)
        }
        // Offline preview acknowledges the choice only; it never runs a task.
        let status = canceled ? "canceled" : "succeeded"
        if let w = state.workspace.workers.firstIndex(where: { $0.id == current.worker_id }) {
            state.workspace.workers[w].status = status
            state.workspace.workers[w].log_summary = ""
        }
    }

    func execute(_ state: AppState, sessionID: String, fields: [String: Any], nodeID: String?, confirm: Bool) async throws {
        let (index, pendingMessage, task) = try pending(state, sessionID, fields, kind: "execution-route")
        let conversation = state.conversations[index]
        guard let bot = state.workspace.bots.first(where: { $0.id == conversation.bot_id }) else { throw SkiffError.invalidInput }
        if !confirm {
            state.settleDecision(sessionID: sessionID, task: task, activity: pendingMessage.id, status: "canceled")
            return
        }
        let route = previewRoute(state, bot: bot, nodeID: nodeID)
        if route.status != "ready" {
            state.settleDecision(sessionID: sessionID, task: task, activity: pendingMessage.id, status: "expired")
            appendPreviewRoute(state, route, to: index, taskID: task)
            throw SkiffError.executionRoute(route)
        }
        guard let node = route.node_id, let engine = route.engine else { throw SkiffError.invalidInput }
        let request = conversation.messages.prefix { $0.id != pendingMessage.id }.last(where: \.user)?.content ?? ""
        let worker = Worker(id: UUID().uuidString, bot_id: bot.id, task: request, status: "queued", node_id: node, engine: engine, log_summary: "", session_id: sessionID, model: route.model, thinking: route.thinking)
        state.workspace.workers.append(worker)
        state.settleDecision(sessionID: sessionID, task: task, activity: pendingMessage.id, status: "confirmed")
        var workerMessage = ChatMessage(user: false, content: "")
        workerMessage.task_card = .previewDevice(worker.id, task: request, status: worker.status)
        state.conversations[index].receive(workerMessage, preview: String(worker.task.prefix(160)), isVisible: state.activeConversation == sessionID)
        if state.conversations[index].runtime_activity == nil {
            state.conversations[index].runtime_activity = RuntimeActivity(running: false, active_turn: false, running_workers: 0,
                active_collaborations: 0, pending_receipts: 0, queued_messages: 0)
        }
        refreshRuntime(state, sessionID)

        Task { [weak state, weak self] in
            try? await Task.sleep(for: .milliseconds(100))
            guard let state, let self, state.endpoint === self,
                  let queued = state.workspace.workers.firstIndex(where: { $0.id == worker.id && $0.status == "queued" }),
                  let sessionIndex = state.conversations.firstIndex(where: { $0.id == sessionID }),
                  let messageIndex = state.conversations[sessionIndex].messages.firstIndex(where: { $0.task_card?.id == worker.id }) else { return }
            state.workspace.workers[queued].status = "running"
            state.conversations[sessionIndex].messages[messageIndex].task_card?.status = "running"
            try? await Task.sleep(for: .milliseconds(1900))
            guard state.endpoint === self,
                  let w = state.workspace.workers.firstIndex(where: { $0.id == worker.id && $0.active }),
                  let c = state.conversations.firstIndex(where: { $0.id == sessionID }) else { return }
            state.workspace.workers[w].status = "succeeded"
            state.workspace.workers[w].log_summary = state.preferences.text("演示任务完成", "Demo task completed")
            if let b = state.workspace.bots.firstIndex(where: { $0.id == bot.id }) {
                state.workspace.bots[b].last_node_id = node
                state.workspace.bots[b].last_engine = engine
            }
            if let m = state.conversations[c].messages.firstIndex(where: { $0.task_card?.id == worker.id }) { state.conversations[c].messages[m].task_card?.status = "done" }
            self.refreshRuntime(state, sessionID)
            if state.activeConversation != sessionID { state.conversations[c].unread_count += 1 }
        }
    }

    // MARK: - Members and projects

    func saveProfile(_ state: AppState, bot: Bot, baseline: Bot, current: Bot) async throws {
        #if DEBUG
        if bot.avatar != baseline.avatar && failNextPreviewAvatarSave {
            failNextPreviewAvatarSave = false
            if ProcessInfo.processInfo.arguments.contains("--preview-avatar-saving") {
                try await Task.sleep(for: .seconds(3))
            }
            throw SkiffError.invalidInput
        }
        #endif
        var next = bot
        next.absorbProfile(current, baseline: baseline)
        state.workspace.bots.upsert(next)
    }

    func saveSkills(_ state: AppState, botID: String, current: Set<String>, additions: Set<String>, removals: Set<String>) async throws {
        state.workspace.botDetails[botID, default: .init()].skills = current.union(additions).subtracting(removals)
    }

    func answerTask(_ state: AppState, task: String, fields: [String: Any]) async throws {
        guard let activity = fields["activity_id"] as? String,
              let c = state.conversations.firstIndex(where: { $0.pendingDecision(activity, kind: "item-decision")?.decisionTaskID == task }),
              let m = state.conversations[c].messages.firstIndex(where: { $0.id == activity }) else { throw SkiffError.invalidInput }
        state.conversations[c].messages[m].question_card?.decision = fields["decision"] as? String
        state.conversations[c].messages[m].card_status = fields["status"] as? String == "done" ? "confirmed" : "canceled"
        refreshAttention(state, state.conversations[c].id)
    }

    func retryNotification(_ state: AppState, notice: UserNotification) async throws {
        if notice.kind == "bot.delete", let bot = state.workspace.bots.first(where: { $0.id == notice.resource_id }) {
            if state.workspace.workers.contains(where: { $0.bot_id == bot.id && $0.active }) {
                var failed = notice; failed.attempts += 1; failed.updated_at = Conversation.now()
                state.applyNotification(failed)
            } else { completePreviewDeletion(state, bot, resolving: notice.id) }
        } else {
            var resolved = notice; resolved.status = "resolved"; state.applyNotification(resolved)
        }
    }

    func dismissNotification(_ state: AppState, notice: UserNotification) async throws {
        var dismissed = notice; dismissed.status = "dismissed"; state.applyNotification(dismissed)
    }

    func deleteBot(_ state: AppState, bot: Bot) async throws {
        if state.workspace.workers.contains(where: { $0.bot_id == bot.id && $0.active }) {
            var notice = UserNotification.preview(resourceID: bot.id, name: bot.name)
            notice.id = UUID().uuidString
            if let existing = state.pendingNotifications.first(where: { $0.resource_id == bot.id }) {
                notice.id = existing.id; notice.attempts = existing.attempts + 1
            }
            state.applyNotification(notice)
        } else {
            completePreviewDeletion(state, bot, resolving: state.pendingNotifications.first(where: { $0.resource_id == bot.id })?.id)
        }
    }

    func createProject(_ state: AppState, name: String, description: String, context: String, groupID: String?, relations: [MemberRelation]) async throws {
        previewProjectSequence += 1
        state.workspace.projects.append(.init(name: name, description: description, group_id: groupID, bot_ids: relations.map(\.bot_id), code: String(format: "P-%03d", previewProjectSequence), context_note: context, created_at: Conversation.now(), members: relations))
    }

    func createGroup(_ state: AppState, name: String, description: String, projects: [String], context: String, relations: [MemberRelation]) async throws {
        previewGroupSequence += 1
        let group = GroupRecord(name: name.isEmpty ? state.workspace.projects.filter { projects.contains($0.id) }.map(\.name).joined(separator: " / ") : name, description: description, project_ids: projects, code: String(format: "PG-%03d", previewGroupSequence), context_note: context, created_at: Conversation.now(), direct_bot_ids: relations.map(\.bot_id), members: relations)
        state.workspace.groups.append(group)
        for i in state.workspace.projects.indices where projects.contains(state.workspace.projects[i].id) { state.workspace.projects[i].group_id = group.id }
    }

    func saveGroup(_ state: AppState, group: GroupRecord, baseline: GroupRecord?, old: GroupRecord, relations: [MemberRelation]) async throws {
        state.workspace.groups.upsert(group)
    }

    func dissolveGroup(_ state: AppState, group: GroupRecord) async throws {
        state.workspace.groups.removeAll { $0.id == group.id }
        for i in state.workspace.projects.indices where state.workspace.projects[i].group_id == group.id { state.workspace.projects[i].group_id = nil }
    }

    func saveProject(_ state: AppState, project: Project, baseline: Project?, old: Project, relations: [MemberRelation]) async throws {
        var updated = project; updated.bot_ids = relations.map(\.bot_id)
        updated.active_tasks = old.active_tasks
        updated.tasks = old.tasks
        updated.node_relations = old.node_relations
        state.workspace.projects.upsert(updated)
    }

    func deleteProject(_ state: AppState, project: Project) async throws {
        guard state.workspace.activeTasks(for: state.workspace.projects.first { $0.id == project.id } ?? project).isEmpty else {
            throw SkiffError.http(409, "PROJECT_HAS_ACTIVE_TASKS")
        }
        var next = state.workspace
        next.projects.removeAll { $0.id == project.id }
        next.tasks?.removeAll { $0.project_id == project.id }
        next.projectTaskHistory.removeValue(forKey: project.id)
        state.workspace = next
        state.projectHistoryRevision += 1
    }

    // MARK: - Devices

    func deleteNode(_ state: AppState, node: Node) async throws {
        state.workspace.nodes.removeAll { $0.id == node.id }
        state.workspace.workers.removeAll { $0.node_id == node.id }
        if state.workspace.defaultUploadNodeID == node.id { state.workspace.defaultUploadNodeID = "" }
    }

    func checkClientUpdate(_ state: AppState, nodeID: String) async throws {}
    func renameNode(_ state: AppState, nodeID: String, index: Int, value: String) async throws {
        state.workspace.nodes[index].alias = value
    }

    func defaultWorker(_ state: AppState, nodeID: String, index: Int, value: String?) async throws {
        state.workspace.nodes[index].default_worker_engine = value
    }

    func manageCLI(_ state: AppState, nodeID: String, engine: String, action: String) async throws {
        guard let index = state.workspace.nodes.firstIndex(where: { $0.id == nodeID }),
              let row = state.workspace.nodes[index].agent_probes?.firstIndex(where: { $0.engine == engine }) else { throw SkiffError.invalidInput }
        var probe = state.workspace.nodes[index].agent_probes![row]
        probe.progress = nil
        if action == "uninstall" {
            probe.found = false; probe.available = false; probe.runnable = false; probe.version = nil; probe.status = "not_installed"
        } else if action != "cancel" {
            probe.found = true; probe.version = probe.latest_version ?? "1.0.0"; probe.status = probe.ready ? "ready" : "needs_login"
        }
        state.workspace.nodes[index].agent_probes?[row] = probe
    }
    func probe(_ state: AppState, node: Node) async throws -> [AgentProbe] {
        return AgentProbe.supportedEngines.map {
            node.probe($0) ?? .preview($0, found: false, available: false)
        }
    }

    func setAgent(_ state: AppState, nodeID: String, index: Int, existing: NodeAgent?, engine: String, enabled: Bool) async throws {
        var agent = existing ?? NodeAgent(engine: engine, name: AgentProbe.label(engine))
        agent.enabled = enabled; agent.ready = enabled
        var agents = state.workspace.nodes[index].registeredAgents
        agents.upsert(agent); state.workspace.nodes[index].agents = agents
        if enabled, !state.workspace.nodes[index].engines.contains(engine) {
            state.workspace.nodes[index].engines.append(engine)
        }
        state.clearInvalidDefaultWorker(index)
    }

    func credits(_ state: AppState, nodeID: String, agentID: String, agent: NodeAgent) async throws -> CodexResetCredits {
        let key = nodeID + ":" + agentID
        let now = Int64(Date().timeIntervalSince1970)
        let cards = previewResetCards[key] ?? (1...2).map { i in
            CodexResetCredit(id: "preview-card-\(i)", title: nil, description: nil, status: "available", reset_type: "codexRateLimits",
                             granted_at: now - Int64(i * 86400), expires_at: now + Int64((30 + i) * 86400))
        }
        previewResetCards[key] = cards
        return .init(available_count: cards.filter(\.available).count, credits: cards, quota: agent.quota)
    }

    func consumeCredit(_ state: AppState, nodeID: String, agentID: String, agent: NodeAgent, creditID: String?, idempotencyKey: String) async throws -> CodexResetResult {
        let key = nodeID + ":" + agentID
        let attempt = key + ":" + idempotencyKey
        if let previous = previewResetAttempts[attempt] { return previous }
        let summary = try await state.resetCredits(nodeID: nodeID, agentID: agentID)
        var cards = summary.credits ?? []
        let index = creditID.map { id in cards.firstIndex { $0.id == id } } ?? cards.firstIndex(where: \.available)
        let outcome: CodexResetOutcome
        var quota = agent.quota
        if let index, cards[index].status == "redeemed" { outcome = .alreadyRedeemed }
        else if index == nil || !cards[index!].available { outcome = .noCredit }
        else if let windows = quota?.windows, !windows.isEmpty, windows.allSatisfy({ $0.used_percent == 0 }) { outcome = .nothingToReset }
        else {
            outcome = .reset
            cards[index!].status = "redeemed"
            var windows = quota?.windows ?? [QuotaWindow(name: "5小时窗口"), QuotaWindow(name: "7天窗口")]
            for i in windows.indices { windows[i].used_percent = 0 }
            quota = AgentQuota(scope: nodeID == "cloud" ? "shared" : "user", windows: windows, updated_at: ISO8601DateFormatter().string(from: Date()))
            state.applyResetQuota(quota, nodeID: nodeID, agentID: agentID)
            previewResetCards[key] = cards
        }
        let result = CodexResetResult(outcome: outcome, available_count: cards.filter(\.available).count, credits: cards, quota: quota)
        previewResetAttempts[attempt] = result
        return result
    }

    func saveAgent(_ state: AppState, nodeID: String, index: Int, agent: NodeAgent, updated: NodeAgent) async throws {
        var list = state.workspace.nodes[index].registeredAgents
        list.upsert(updated); state.workspace.nodes[index].agents = list
    }

    func deleteAgent(_ state: AppState, nodeID: String, index: Int, agent: NodeAgent) async throws {
        state.workspace.nodes[index].agents?.removeAll { $0.id == agent.id }; state.clearInvalidDefaultWorker(index)
    }

    // MARK: - Skills

    func catalog(_ state: AppState) async throws {}

    func skillDetail(_ state: AppState, id: String) async throws {}

    func installSkill(_ state: AppState, item: RecommendedSkill) async throws -> Skill {
        return .init(name: item.name, description: item.description, scope: item.scope,
                      source_ref: "recommended:" + item.slug, source_type: "recommended", content: item.content,
                      referenceCount: item.referenceCount, references: item.references, recommendedSkillID: item.id,
                      tags: item.tags ?? [])
    }

    func saveSkill(_ state: AppState, skill: Skill, old: Skill?, content: String, source: String) async throws {
        var next = skill
        next.version = old.map { $0.version + 1 } ?? 1
        next.recommendedSkillID = old?.recommendedSkillID
        if let old, old.source_type == "recommended", source.isEmpty {
            next.source_ref = old.source_ref
            next.source_type = old.source_type
        } else {
            next.source_ref = source
            next.source_type = source.isEmpty ? "manual" : "external"
        }
        next.content = content
        state.workspace.skills.upsert(next)
        state.workspace.skillContent[next.id] = content
    }

    func reference(_ state: AppState, skill: Skill, path: String) async throws -> String {
        if let item = state.recommendedSkills.first(where: { $0.id == skill.recommendedSkillID }) {
            return "# " + state.preferences.text("参考指南", "Reference guide") + "\n\n" + item.description
        }
        return state.preferences.text("参考文件仅在联网后可查看。", "Reference files are available when connected.")
    }

    func deleteSkill(_ state: AppState, request: AppState.SkillDeletion) async throws -> Bool {
        return true
    }

    // MARK: - Message admission and queue

    func prepareDraft(_ state: AppState, conversation: String, bot: Bot) -> Bool {
        var row = Conversation(id: conversation, botID: bot.id)
        row.chatEngine = state.workspace.cloudSetup == nil ? "codex" : nil
        state.promoteNewChat(row, admittedMessage: false)
        return true
    }

    func send(_ state: AppState, bot: Bot, previous: Conversation, lazySession: Bool, userMessage: ChatMessage, reply: ReplyTarget?, agent: AgentChoice?, dispatch: Bool, interrupt: Bool, explicitQueue: Bool = false) async throws -> ChatResponse? {
        #if DEBUG
        if failNextPreviewSend {
            failNextPreviewSend = false
            throw SkiffError.http(409, "PAI_HOST_OFFLINE")
        }
        #endif
        let conversation = previous.id
        guard let index = state.conversations.firstIndex(where: { $0.id == conversation }) else { throw SkiffError.invalidInput }
        let message = userMessage.content
        let localFiles = userMessage.local_files ?? []
        let attachments = userMessage.attachments ?? []
        var userMessage = userMessage
        if let reply {
            userMessage.reply_kind = "message"
            userMessage.quote = reply.quote(in: previous)
            if reply.question, let i = previous.messages.firstIndex(where: { $0.id == reply.id }) {
                state.conversations[index].messages[i].card_status = "confirmed"
                state.conversations[index].needs_you = state.conversations[index].messages.contains(where: \.awaitingReply)
            }
        }
        state.conversations[index].chatEngine = state.workspace.cloudSetup == nil ? "codex" : nil
        state.conversations[index].chat_model = nil
        state.conversations[index].chat_thinking = nil
        state.conversations[index].last_message_at = Conversation.now()
        if state.conversations[index].title.isEmpty { state.conversations[index].title = String((message.isEmpty ? localFiles.first?.name ?? attachments.first?.filename ?? "" : message).prefix(24)) }
        userMessage.status = "queued"
        userMessage.awaiting_claim = false
        state.conversations[index].messages.append(userMessage)
        refreshRuntime(state, conversation)
        if dispatch && !previous.foregroundBusy && !interrupt {
            state.conversations[index].messages[state.conversations[index].messages.count - 1].status = "sent"
            appendPreviewRoute(state, previewRoute(state, bot: bot, nodeID: agent?.node), to: index)
        } else if interrupt {
            if dispatch { previewDispatches[userMessage.id] = .init(agent: agent) }
            stopPreviewTurn(state, sessionID: conversation, turn: previous.active_turn_id, advance: false)
            _ = beginPreviewTurn(state, sessionID: conversation, messageID: userMessage.id)
        } else {
            if dispatch { previewDispatches[userMessage.id] = .init(agent: agent) }
            if !previous.foregroundBusy {
                let task = advancePreviewQueue(state, sessionID: conversation)
                if !previewQueueScenario { await task?.value }
            }
        }
        return nil
    }

    func cancelQueued(_ state: AppState, sessionID: String, messageID: String) async throws {
        if let i = state.conversations.firstIndex(where: { $0.id == sessionID }),
           let message = state.conversations[i].messages.first(where: { $0.id == messageID && $0.status == "queued" }) {
            for attachment in message.attachments ?? [] { previewAttachmentBytes.removeValue(forKey: attachment.id) }
            state.conversations[i].messages.removeAll { $0.id == messageID }
            previewDispatches.removeValue(forKey: messageID)
            refreshRuntime(state, sessionID)
            updatePreviewStorage(state)
        }
    }

    func interrupt(_ state: AppState, sessionID: String, messageID: String, observedTurn: String?) async throws {
        stopPreviewTurn(state, sessionID: sessionID, turn: observedTurn, advance: false)
        _ = beginPreviewTurn(state, sessionID: sessionID, messageID: messageID)
    }

    private func refreshRuntime(_ state: AppState, _ id: String) {
        guard let i = state.conversations.firstIndex(where: { $0.id == id }),
              var activity = state.conversations[i].runtime_activity else { return }
        let row = state.conversations[i]
        activity.active_turn = row.foregroundBusy
        activity.queued_messages = row.messages.filter { $0.user && $0.status == "queued" }.count
        activity.running_workers = state.workspace.workers.filter { $0.session_id == id && $0.active }.count
        activity.running = activity.active_turn || activity.running_workers > 0 || activity.active_collaborations > 0 ||
            activity.pending_receipts > 0 || activity.queued_messages > 0
        state.conversations[i].runtime_activity = activity
        state.conversations[i].status = activity.running ? "running" : "idle"
    }

    func stopAll(_ state: AppState, sessionID: String) async throws {
        guard let i = state.conversations.firstIndex(where: { $0.id == sessionID }) else { return }
        stopPreviewTurn(state, sessionID: sessionID, turn: state.conversations[i].active_turn_id, advance: false)
        var row = state.conversations[i]
        for message in row.messages where message.user && message.status == "queued" {
            previewDispatches.removeValue(forKey: message.id)
            for file in message.attachments ?? [] { previewAttachmentBytes.removeValue(forKey: file.id) }
        }
        row.messages.removeAll { $0.user && $0.status == "queued" }
        updatePreviewStorage(state)
        state.conversations[i] = row
        for order in state.workspace.collaborations where order.affectsSession(sessionID) && order.active {
            try await cancelCollaboration(state, collaboration: order)
        }
        for worker in state.workspace.workers where worker.session_id == sessionID && worker.active {
            state.applyWorkerCancellation(workerID: worker.id, sessionID: sessionID)
        }
        row = state.conversations[i]
        row.runtime_activity = RuntimeActivity(running: false, active_turn: false, running_workers: 0,
                                               active_collaborations: 0, pending_receipts: 0, queued_messages: 0)
        row.status = "idle"
        state.conversations[i] = row
    }

    func stop(_ state: AppState, sessionID: String, turnID: String) async throws {
        stopPreviewTurn(state, sessionID: sessionID, turn: turnID, advance: true)
    }

    func retry(_ state: AppState, sessionID: String, messageID: String, c: Int, m: Int) async throws {
        if state.conversations[c].messages[m].replyFailed {
            state.conversations[c].messages.remove(at: m)
        } else {
            state.conversations[c].messages[m].status = "sent"; state.conversations[c].messages[m].error = nil
        }
        state.conversations[c].receive(state.preferences.text("重试成功", "Retry succeeded"), isVisible: state.activeConversation == sessionID)
    }

    private func updatePreviewStorage(_ state: AppState) {
        if let i = state.workspace.nodes.firstIndex(where: \.isCloud) {
            let added = previewAttachmentBytes.values.reduce(Int64(0)) { $0 + Int64($1.count) }
            let worker = previewCloudFiles.values.reduce(0, +)
            state.workspace.nodes[i].storage_used_bytes = 512_000_000 + added + worker
            if var usage = state.workspace.account?.cloud_storage {
                usage.bot_used_bytes = 120_000_000 + added
                usage.worker_used_bytes = 392_000_000 + worker
                usage.used_bytes = usage.bot_used_bytes + usage.worker_used_bytes
                usage.free_bytes = max(0, usage.quota_bytes - usage.used_bytes)
                state.workspace.account?.cloud_storage = usage
            }
        }
    }
    @discardableResult
    private func applyPreviewTaskMutation(_ state: AppState, taskID: String, newStatus: String?, title: String?, summary: String?,
                                          description: String? = nil, starting: Bool = false) throws -> Bool {
        let existing = state.workspace.projects.flatMap { $0.tasks ?? [] }.first(where: { $0.id == taskID })
            ?? state.workspace.tasks?.first(where: { $0.id == taskID })
            ?? state.workspace.projectTaskHistory.values.lazy.flatMap { $0 }.first(where: { $0.id == taskID })
        guard var task = existing else { throw SkiffError.http(404, "task not found") }
        if starting, !task.isPlanned, task.status != "doing" { throw SkiffError.http(409, "task cannot start") }
        guard task.isActive || newStatus == "doing" || newStatus == task.status else {
            throw SkiffError.http(409, "task already closed")
        }
        let now = Conversation.now()
        task.updated_at = now
        if let title { task.title = title }
        if let summary { task.summary = summary }
        if let description { task.description = description }
        if let newStatus {
            task.status = newStatus
            task.closed_at = task.isActive ? nil : now
        }
        let hasActiveWorkers = task.activities.contains { act in
            guard act.activity_type == "device_run" else { return false }
            if let worker = state.workspace.workers.first(where: { $0.id == act.id }) { return worker.active }
            return ["running", "queued", "waiting_user"].contains(act.status)
        }
        state.applyProjectTaskMutation(task)
        return hasActiveWorkers
    }
    private func completePreviewDeletion(_ state: AppState, _ bot: Bot, resolving notificationID: String?) {
        for i in state.workspace.projects.indices {
            state.workspace.projects[i].bot_ids.removeAll { $0 == bot.id }
            state.workspace.projects[i].members?.removeAll { $0.bot_id == bot.id }
        }
        for i in state.workspace.groups.indices {
            state.workspace.groups[i].members?.removeAll { $0.bot_id == bot.id }
            state.workspace.groups[i].direct_bot_ids?.removeAll { $0 == bot.id }
        }
        state.applyOperationToast(.init(kind: "bot.delete", title: "已删除「\(bot.name)」", title_en: "Deleted \(bot.name)",
                                  message: "派派及其附件已清理。", message_en: "The Pai and its attachments have been removed.",
                                  resource_type: "bot", resource_id: bot.id, resource_name: bot.name, resolved_notification_id: notificationID))
        syncPreviewRelations(state)
    }
    func syncPreviewRelations(_ state: AppState) {
        for i in state.workspace.groups.indices {
            let id = state.workspace.groups[i].id
            let children = state.workspace.projects.filter { $0.group_id == id }
            var all = state.workspace.groups[i].members?.filter { $0.direct != false } ?? []
            let direct = all.map(\.bot_id)
            for child in children {
                for var member in child.members ?? [] where !all.contains(where: { $0.id == member.id }) {
                    member.direct = false; member.relation_description = ""; all.append(member)
                }
            }
            state.workspace.groups[i].members = all; state.workspace.groups[i].direct_bot_ids = direct
            state.workspace.groups[i].bot_ids = all.map(\.bot_id); state.workspace.groups[i].project_ids = children.map(\.id)
        }
        for i in state.workspace.bots.indices {
            let id = state.workspace.bots[i].id
            var links: [ProjectRelation] = []
            for p in state.workspace.projects {
                if let relation = p.members?.first(where: { $0.bot_id == id }) {
                    links.append(.init(entity_id: p.id, kind: "project", project_id: p.id, code: p.code ?? "", name: p.name, relation_description: relation.relation_description))
                }
            }
            for g in state.workspace.groups {
                if let relation = g.members?.first(where: { $0.bot_id == id && $0.direct != false }) {
                    links.append(.init(entity_id: g.id, kind: "project_group", group_id: g.id, code: g.code ?? "", name: g.name, relation_description: relation.relation_description))
                }
            }
            state.workspace.bots[i].project_relations = links
        }
    }
    private func previewRoute(_ state: AppState, bot: Bot, nodeID: String?) -> ExecutionRoute {
        let nodes = state.workspace.nodes.filter(\.supportsAgents)
        #if DEBUG
        let cloudSelection = previewCloud?.catalog.exec
        #else
        let cloudSelection: CloudSelection? = nil
        #endif
        func target(_ node: Node) -> String? {
            if node.isCloud && state.workspace.cloudSetup != nil { return cloudSelection.map { $0.account_id == "oauth_google" ? "agy" : "pi" } }
            return node.readyWorkerEngine
        }
        func available(_ node: Node) -> [NodeAgent] {
            node.visibleAgents.filter { $0.ready && node.engines.contains($0.engine) }
        }
        let options = nodes.filter { node in node.online && available(node).contains { $0.engine == target(node) } }
            .map { ExecutionRoute.Option(id: $0.id, name: $0.displayName, online: $0.online, engines: available($0).map(\.engine)) }
        let selected = nodeID.flatMap { id in nodes.first { $0.id == id } }
            ?? (nodeID == nil ? (nodes.count == 1 ? nodes.first : nodes.first { $0.id == bot.last_node_id }) : nil)
        guard let node = selected else {
            return .init(status: "select_node", message: state.preferences.text("请选择本次设备。", "Select a device for this task."), options: options)
        }
        let engine = target(node)
        let candidates = available(node)
        let chosen = candidates.first { $0.engine == engine }
        let selection = node.isCloud ? cloudSelection : nil
        let status = !node.online ? "node_offline" : chosen == nil ? "agent_unavailable" : "ready"
        let message: String
        switch status {
        case "node_offline": message = state.preferences.text("设备离线。", "The device is offline.")
        case "agent_unavailable": message = state.preferences.text("目标设备的默认智能体暂不可用，请选择其他设备。", "The device’s default agent is unavailable. Choose another device.")
        default: message = state.preferences.text("已锁定设备，请确认提交。", "Device selected. Confirm to submit.")
        }
        return .init(status: status, node_id: node.id, node_name: node.displayName, engine: engine, message: message, options: options,
                     model: selection?.model ?? chosen?.model,
                     thinking: selection?.thinking ?? chosen?.thinking,
                     candidates: status == "agent_unavailable" ? candidates.map { .init(engine: $0.engine, name: $0.name) } : nil)
    }
    private func appendPreviewRoute(_ state: AppState, _ route: ExecutionRoute, to index: Int, taskID: String = UUID().uuidString) {
        var message = ChatMessage(user: false, content: route.message)
        message.execution_route = route
        message.execution_route?.task_id = taskID
        message.execution_route?.activity_id = message.id
        state.conversations[index].receive(message, preview: route.message, isVisible: state.activeConversation == state.conversations[index].id)
        state.conversations[index].needs_you = true
    }

    #if DEBUG
    private func previewGrowingReply(_ state: AppState, sessionID: String, botID: String, turn: String) -> Task<Void, Never> {
        Task { [weak state, weak self] in
            var body = "### Release notes"
            for token in 1...900 {
                do { try await Task.sleep(for: .milliseconds(80)) } catch { return }
                guard let state, let self, state.endpoint === self, state.chatConversation(sessionID)?.active_turn_id == turn else { return }
                if token % 12 == 1 { body += "\n\nThe next review checkpoint is ready. " }
                let text = body + String(repeating: "Check the notes. ", count: token % 12) + "\n\nStream tail \(token / 12)"
                let remaining = state.liveChatStreams.entries.values
                    .filter { $0.stream.session_id != sessionID && !$0.ended }.map(\.stream)
                state.liveChatStreams.restore(remaining + [.init(session_id: sessionID, bot_id: botID, turn_id: turn,
                                                                seq: token, text: text)], previous: state.liveChatStreams.entries)
            }
            if let state { self?.stopPreviewTurn(state, sessionID: sessionID, turn: turn, advance: false) }
        }
    }
    #endif

    @discardableResult
    func beginPreviewTurn(_ state: AppState, sessionID: String, messageID: String) -> Task<Void, Never>? {
        guard let i = state.conversations.firstIndex(where: { $0.id == sessionID }),
              let m = state.conversations[i].messages.firstIndex(where: { $0.id == messageID && $0.status == "queued" }) else { return nil }
        let turn = UUID().uuidString
        state.clearAvatarPulse(sessionID)
        state.conversations[i].active_turn_id = turn
        state.conversations[i].status = "running"
        state.conversations[i].messages[m].turn_id = turn
        state.conversations[i].messages[m].status = "sending"
        refreshRuntime(state, sessionID)
        #if DEBUG
        if sessionID == "preview-stream-resize" && state.storage.isIsolated && ProcessInfo.processInfo.arguments.contains("--preview-stream-resize") {
            let task = previewGrowingReply(state, sessionID: sessionID, botID: state.conversations[i].botID, turn: turn)
            previewChatTasks[sessionID] = task
            return task
        }
        #endif
        let request = String(state.conversations[i].messages[m].content.prefix(40))
        let delegation = state.workspace.secretary?.id == state.conversations[i].botID &&
            NewPaiDelegation.description(in: state.conversations[i].messages[m].content) != nil
        let text = delegation
            ? state.preferences.text("我来为这位新派派整理自我介绍。", "I’ll prepare an introduction for your new Pai.")
            : request.isEmpty
                ? state.preferences.text("正在查看附件。", "I'm reviewing the attachments.")
                : state.preferences.text("正在处理：**\(request)**。", "Working on **\(request)**.")
        let activeStreams = state.liveChatStreams.entries.filter { $0.key != sessionID && !$0.value.ended }.map { $0.value.stream }
        #if DEBUG
        let showThinking = ProcessInfo.processInfo.arguments.contains("--preview-thinking")
        #else
        let showThinking = false
        #endif
        if !showThinking {
            state.liveChatStreams.restore(activeStreams + [.init(session_id: sessionID, bot_id: state.conversations[i].botID, turn_id: turn, seq: 1, text: text)], previous: state.liveChatStreams.entries)
            state.setAvatarPulse(sessionID, turn: turn, mood: .idea, duration: .milliseconds(1200))
        }
        let wait: Duration = .seconds(previewQueueScenario ? 90 : (showThinking ? 20 : 2))
        let task = Task { [weak state, weak self] in
            if showThinking {
                do { try await Task.sleep(for: .seconds(6)) } catch { return }
                guard let state, let session = state.chatConversation(sessionID), session.active_turn_id == turn else { return }
                let others = state.liveChatStreams.entries.filter { $0.key != sessionID && !$0.value.ended }.map { $0.value.stream }
                state.liveChatStreams.restore(others + [.init(session_id: sessionID, bot_id: session.botID, turn_id: turn, seq: 1, text: text)],
                                             previous: state.liveChatStreams.entries)
            }
            do { try await Task.sleep(for: wait) } catch { return }
            guard let state, let self, state.endpoint === self, let i = state.conversations.firstIndex(where: { $0.id == sessionID && $0.active_turn_id == turn }) else { return }
            if let m = state.conversations[i].messages.firstIndex(where: { $0.id == messageID }) { state.conversations[i].messages[m].status = "sent" }
            state.liveChatStreams.retire(sessionID, turn: turn)
            state.conversations[i].active_turn_id = nil
            if let dispatch = self.previewDispatches.removeValue(forKey: messageID),
               let bot = state.workspace.bots.first(where: { $0.id == state.conversations[i].botID }) {
                self.appendPreviewRoute(state, self.previewRoute(state, bot: bot, nodeID: dispatch.agent?.node), to: i)
            } else {
                var reply = state.preferences.text("**离线预览**：这是本地演示回复。", "**Offline preview:** This is a local demo response.")
                if let ella = state.workspace.secretary, ella.id == state.conversations[i].botID,
                   let message = state.conversations[i].messages.first(where: { $0.id == messageID }),
                   let description = NewPaiDelegation.description(in: message.content) {
                    let member = Bot(name: String(description.prefix(16)), persona: description, kind: "project",
                                     summary: String(description.prefix(120)))
                    state.workspace.bots.append(member)
                    reply = state.preferences.text(
                        "已为你新建派派「\(member.name)」，并根据你的说明写好了自我介绍。你现在可以在派派列表中找到 TA。",
                        "I've created the Pai “\(member.name)” and written an introduction based on your description. You can now find them in your Pai list.")
                }
                state.conversations[i].receive(reply, isVisible: state.activeConversation == sessionID)
            }
            let last = state.conversations[i].messages.count - 1
            if state.storage.isIsolated && ProcessInfo.processInfo.arguments.contains("--preview-replies") {
                state.conversations[i].messages[last].reply_kind = "message"
            }
            state.conversations[i].messages[last].created_at = Conversation.now()
            state.conversations[i].messages[last].turn_id = turn
            state.conversations[i].messages[last].reply_to_message_id = messageID
            state.conversations[i].status = state.hasBackgroundWork(sessionID) ? "running" : "idle"
            state.setAvatarPulse(sessionID, turn: turn, mood: .complete, duration: .milliseconds(2500))
            self.previewChatTasks.removeValue(forKey: sessionID)
            self.advancePreviewQueue(state, sessionID: sessionID)
            self.refreshRuntime(state, sessionID)
        }
        previewChatTasks[sessionID] = task
        return task
    }

    @discardableResult
    private func advancePreviewQueue(_ state: AppState, sessionID: String) -> Task<Void, Never>? {
        guard let session = state.conversations.first(where: { $0.id == sessionID }), !session.foregroundBusy,
              let first = session.messages.first(where: { $0.status == "queued" }) else { return nil }
        return beginPreviewTurn(state, sessionID: sessionID, messageID: first.id)
    }

    private func stopPreviewTurn(_ state: AppState, sessionID: String, turn: String?, advance: Bool) {
        guard let turn, let i = state.conversations.firstIndex(where: { $0.id == sessionID && $0.active_turn_id == turn }) else { return }
        previewChatTasks.removeValue(forKey: sessionID)?.cancel()
        state.clearAvatarPulse(sessionID)
        let partial = state.liveChatStreams.entries[sessionID].flatMap { $0.stream.turn_id == turn ? $0.stream.text : nil }
        state.liveChatStreams.retire(sessionID, turn: turn)
        let user = state.conversations[i].messages.firstIndex(where: { $0.user && $0.turn_id == turn })
        if let user {
            state.conversations[i].messages[user].status = "sent"
            previewDispatches.removeValue(forKey: state.conversations[i].messages[user].id)
        }
        if let partial, !partial.isEmpty {
            var reply = ChatMessage(user: false, content: partial)
            reply.created_at = Conversation.now()
            reply.turn_id = turn; reply.interrupted = true
            if let user { reply.reply_to_message_id = state.conversations[i].messages[user].id }
            state.conversations[i].messages.append(reply)
        }
        state.conversations[i].active_turn_id = nil
        state.conversations[i].status = state.hasBackgroundWork(sessionID) ? "running" : "idle"
        if advance { advancePreviewQueue(state, sessionID: sessionID) }
        refreshRuntime(state, sessionID)
    }
}
