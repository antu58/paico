import SwiftUI

extension HandoffCard {
    static func previewDevice(_ id: String, task: String, status: String) -> Self {
        .init(id: id, kind: "request", created_at: Conversation.now(), created_seq: 1,
              from_kind: "pai", to_kind: "device", status: status, description: task, need_callback: true)
    }
}

private extension ChatMessage {
    mutating func previewDecision(_ task: String, title: String, description: String = "") {
        question_card = .init(kind: "item-decision", title: title, name: "", description: description, fields: [])
        question_card?.task_id = task
        question_card?.activity_id = id
        question_card?.version = 1
    }
}

extension AppState {
    func startPreview(includeWorkerDecisions: Bool = false, includeActiveWorkers: Bool = false, includeCollaborations: Bool = false, emptyPanels: Bool = false, includeChatQueue: Bool = false, includeProjectTasks: Bool = false, includeGlobalSearch: Bool = false, includeStage2: Bool = false, includeMemoryHint: Bool = false) async {
        guard storage.isIsolated else { return }
        await perform {
            try await auth.clear()
            resetWorkspace()
            let source = PreviewRepository()
            endpoint = source
            source.seed(self, includeWorkerDecisions: includeWorkerDecisions, includeActiveWorkers: includeActiveWorkers, includeCollaborations: includeCollaborations, emptyPanels: emptyPanels, includeChatQueue: includeChatQueue, includeProjectTasks: includeProjectTasks, includeGlobalSearch: includeGlobalSearch, includeStage2: includeStage2, includeMemoryHint: includeMemoryHint)
        }
    }

    func receivePreviewIM(botID: String, connectorID: String, externalChat: String, senderID: String, text: String) -> String? {
        guard preview, !externalChat.isEmpty, !text.isEmpty,
              let row = memberConnectors(botID).first(where: { $0.id == connectorID && $0.enabled && $0.configured && $0.kind != .webhook })
        else { return nil }
        let allowed = row.config.allowed_senders ?? []
        guard allowed.isEmpty || allowed.contains(senderID) else { return nil }
        let active = conversations.lastIndex {
            $0.botID == botID && $0.connector_id == connectorID && $0.external_chat_id == externalChat &&
                $0.closed_at == nil && Date.now.timeIntervalSince($0.lastMessageDate) < 12 * 3600
        }
        var chat = active.map { conversations[$0] } ?? Conversation(botID: botID, title: String(text.prefix(60)))
        chat.connector_kind = row.kind
        chat.connector_id = connectorID
        chat.external_chat_id = externalChat
        chat.messages.append(.init(user: true, content: text))
        chat.last_message_at = Conversation.now()
        chat.last_message_preview = text
        chat.unread_count = activeConversation != chat.id ? chat.unread_count + 1 : 0
        conversations.upsert(chat)
        return chat.id
    }
}

extension PreviewRepository {
    fileprivate func seed(_ state: AppState, includeWorkerDecisions: Bool, includeActiveWorkers: Bool, includeCollaborations: Bool, emptyPanels: Bool, includeChatQueue: Bool, includeProjectTasks: Bool, includeGlobalSearch: Bool, includeStage2: Bool, includeMemoryHint: Bool) {
        state.avatarPool = SoftAvatarCatalog.shared.assets
        previewIdentity = PreviewAccountAPI()
        #if DEBUG
        if ProcessInfo.processInfo.arguments.contains("--preview-no-phone") {
            previewIdentity = PreviewAccountAPI(hasPhone: false)
        }
        if ProcessInfo.processInfo.arguments.contains("--preview-dark") { state.preferences.appearance = .dark }
        if ProcessInfo.processInfo.arguments.contains("--preview-light") { state.preferences.appearance = .light }
        if ProcessInfo.processInfo.arguments.contains("--preview-notifications") || ProcessInfo.processInfo.arguments.contains("--preview-en") { state.preferences.language = .en }
        if ProcessInfo.processInfo.arguments.contains("--preview-zh") { state.preferences.language = .zh }
        #endif
        var initialWorkspace = Workspace.preview(chinese: state.preferences.chinese)
        #if DEBUG
        let cloudArgs = ProcessInfo.processInfo.arguments
        if cloudArgs.contains("--preview-managed-codex"), let i = initialWorkspace.nodes.firstIndex(where: { $0.id == "preview-mac" }) {
            initialWorkspace.nodes[i].agent_probes = [.init(managed: true, latest_version: "2.2.0", engine: "codex",
                                                            found: true, runnable: true, status: "update_available", version: "2.1.0")]
        }
        if cloudArgs.contains("--preview-avatar-layers") {
            for (index, id) in zip(initialWorkspace.bots.indices.dropFirst(), ["cloudlet", "scallop", "wisp"]) {
                initialWorkspace.bots[index].avatar = "mascot:" + id
            }
            initialWorkspace.bots.append(Bot(id: "preview-design", name: state.preferences.text("设计助手", "Designer"), avatar: "mascot:crescent"))
        }
        if cloudArgs.contains("--preview-profile") {
            let sample = IdentityPerson(id: "preview", name: "林峰", email: "linfeng@example.com", email_verified: true,
                                        phone: "138****8820", phone_verified: true)
            previewIdentity = PreviewAccountAPI(sample: sample)
            initialWorkspace.account?.name = sample.name
            initialWorkspace.account?.email = sample.email
            let bytes = UIGraphicsImageRenderer(size: CGSize(width: 100, height: 100)).pngData { context in
                UIColor.systemIndigo.setFill()
                context.fill(CGRect(x: 0, y: 0, width: 100, height: 100))
                ("林" as NSString).draw(at: CGPoint(x: 30, y: 21), withAttributes: [.font: UIFont.systemFont(ofSize: 40, weight: .semibold), .foregroundColor: UIColor.white])
            }
            let sha = UserAvatarCache.sha256Hex(bytes)
            previewUserAvatarBytes[sha] = bytes
            initialWorkspace.profile = UserProfile(user_id: sample.id, avatar_url: "/api/v1/users/preview/avatar/\(sha)", avatar_sha256: sha)
        }
        if cloudArgs.contains("--preview-space-10gb"), let index = initialWorkspace.nodes.firstIndex(where: \.isCloud),
           var usage = initialWorkspace.account?.cloud_storage {
            usage.quota_bytes = 10 * 1024 * 1024 * 1024
            usage.free_bytes = usage.quota_bytes - usage.used_bytes
            initialWorkspace.account?.cloud_storage = usage
            initialWorkspace.nodes[index].storage_quota_bytes = usage.quota_bytes
        }
        if cloudArgs.contains("--preview-upload-quota-full"), let index = initialWorkspace.nodes.firstIndex(where: \.isCloud) {
            initialWorkspace.nodes[index].storage_quota_bytes = initialWorkspace.nodes[index].storage_used_bytes
            if var usage = initialWorkspace.account?.cloud_storage {
                usage.quota_bytes = usage.used_bytes
                usage.free_bytes = 0
                initialWorkspace.account?.cloud_storage = usage
            }
        }
        if cloudArgs.contains("--preview-cloud-onboarding") { previewCloud = PreviewCloudClient(configured: false) }
        else if cloudArgs.contains("--preview-cloud-managed") || cloudArgs.contains("--preview-cloud-platform") { previewCloud = PreviewCloudClient() }
        initialWorkspace.cloudSetup = previewCloud?.setup
        if previewCloud == nil { previewCloud = PreviewCloudClient() }
        if cloudArgs.contains("--preview-no-cloud") { initialWorkspace.nodes.removeAll(where: \.isCloud) }
        if cloudArgs.contains("--preview-no-devices") {
            initialWorkspace.nodes.removeAll { !$0.isCloud }
        }
        #endif
        state.recommendedSkills = RecommendedSkill.preview(chinese: state.preferences.chinese)
        state.recommendedSkillsLoaded = true
        #if DEBUG
        if ProcessInfo.processInfo.arguments.contains("--preview-legacy-skills") {
            initialWorkspace.skills.append(.init(id: "preview-system", name: "project-bootstrap", builtin: true))
            initialWorkspace.botDetails["preview-bot", default: .init()].skills.insert("preview-system")
            initialWorkspace.skillContent["preview-system"] = "# Internal"
        }
        if ProcessInfo.processInfo.arguments.contains("--preview-empty-skills") {
            initialWorkspace.skills = initialWorkspace.skills.filter { !$0.isPersonal }
        }
        #endif
        initialWorkspace.hideSystemSkills()
        #if DEBUG
        previewDeviceTools = PreviewDeviceToolsClient(nodes: initialWorkspace.nodes)
        #endif
        state.workspace = initialWorkspace
        if ProcessInfo.processInfo.arguments.contains("--preview-notifications") { state.workspace.notifications = [.preview(name: state.preferences.text("开发助手", "Developer"))] }
        #if DEBUG
        if ProcessInfo.processInfo.arguments.contains("--preview-transfer-notification") {
            var notice = UserNotification.preview(resourceID: "preview-transfer", name: "report.pdf")
            notice.kind = "transfer.failed"; notice.resource_type = "transfer"
            notice.title = "文件传输失败"; notice.title_en = "File transfer failed"
            notice.message = "建立直连超时"; notice.message_en = "Direct connection timed out"
            notice.retry_action = ""; notice.retry_payload = [:]
            state.workspace.notifications = [notice]
        }
        #endif
        state.localNodeID = "preview-ios"
        if let index = state.workspace.nodes.firstIndex(where: { $0.id == state.localNodeID }) {
            state.workspace.nodes[index].name = UIDevice.current.userInterfaceIdiom == .pad ? "iPad Pro" : "iPhone"
        }
        state.transfers.configure(api: nil, nodeID: state.localNodeID, preview: true)
        if let bot = state.workspace.bots.first {
            var c = Conversation(botID: bot.id, title: state.preferences.text("产品计划", "Product roadmap"), needsYou: true)
            c.receive(state.preferences.text("请确认下一步计划；你可以在这里处理。", "Please confirm the next steps here."), isVisible: false)
            c.messages[0].previewDecision("preview-item", title: state.preferences.text("确认下一步计划", "Confirm next steps"))
            state.conversations = [c]
        }
        #if DEBUG
        if cloudArgs.contains("--preview-cloud-onboarding"), let ella = state.workspace.secretary {
            var welcome = Conversation(id: "preview-cloud-welcome", botID: ella.id,
                title: state.preferences.text("欢迎使用派派协作", "Welcome to PaiCo"))
            welcome.receive(state.preferences.text("你好，我是艾拉。", "Hi, I’m Ella."), isVisible: false)
            state.conversations.append(welcome)
        }
        #endif
        if let owner = state.workspace.secretary, let i = state.workspace.bots.firstIndex(where: { $0.id == owner.id }) {
            let alerts = Connector(id: "preview-alerts", bot_id: owner.id, kind: .webhook,
                name: state.preferences.text("发布提醒", "Release alerts"), enabled: true, configured: true, status: "configured",
                config: .init(inbound_enabled: true, outbound_enabled: false, adapter: "github",
                              inbound_url: "https://preview.example.test/api/v1/webhooks/inbound/preview", inbound_secret_hint: "••••7e52"))
            state.workspace.bots[i].connectors = [alerts]
            #if DEBUG
            if cloudArgs.contains("--preview-pai-info") {
                state.workspace.bots[i].memory_change = .init(at: Date.now.addingTimeInterval(-86400).ISO8601Format(), source: "chat")
                state.workspace.bots[i].summary = "你的默认派派与个人工作台总入口"
                state.workspace.bots[i].chat = .init(account_id: "oauth_google", model: "gemini-pro")
                if cloudArgs.contains("--preview-empty-skills") { state.workspace.bots[i].connectors = [] }
                for (index, name) in ["PaiCo", "MotoLife", "时光旅记", "照片分析"].enumerated() {
                    state.workspace.projects.append(.init(id: "info-\(index)", name: name, bot_ids: [owner.id],
                        code: "P-00\(index + 1)", members: [.init(bot_id: owner.id, relation_description: "默认派派，负责项目总入口统筹、任务拆解与跨派派协调")]))
                }
                if let index = state.workspace.bots.firstIndex(where: { $0.id == "preview-member" }) {
                    state.workspace.bots[index].name = "跨地区产品体验与无障碍设计协作助手"
                }
            }
            #endif
            if ProcessInfo.processInfo.arguments.contains("--preview-connectors") {
                var chat = Conversation(id: "preview-channel", botID: owner.id, title: state.preferences.text("发布确认", "Release check"))
                chat.connector_kind = .webhook
                chat.connector_id = alerts.id
                chat.receive(state.preferences.text("新版本已发布。", "The new release is live."), isVisible: true)
                state.conversations.append(chat)
                state.workspace.bots[i].connectors?[0].deliveries = [
                    .init(id: "preview-delivery", event_key: "release", session_id: chat.id, status: "succeeded",
                          signature_valid: true, is_sample: false, payload_preview: "", error_message: "", created_at: Conversation.now())
                ]
            }
        }
        // A scheduled conversation remains available even after it ages out of the sidebar.
        state.conversations.append(Conversation(id: "preview-schedule-session", botID: "preview-manager",
            title: state.preferences.text("项目进度汇报", "Project progress report"),
            lastMessageAt: ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(-48 * 3600))))
        #if DEBUG
        if includeProjectTasks || ProcessInfo.processInfo.arguments.contains("--preview-project-tasks") { seedPreviewProjectTasks(state) }
        if includeStage2 || ProcessInfo.processInfo.arguments.contains("--preview-stage2") { seedPreviewStage2(state) }
        if ProcessInfo.processInfo.arguments.contains("--preview-approvals"), let bot = state.workspace.bots.first {
            let title = state.preferences.text("检查构建", "Review build")
            var chat = Conversation(id: "approval-session", botID: bot.id, title: title, needsYou: true)
            chat.active_turn_id = "live"
            chat.status = "running"
            var task = ProjectTask(id: "personal", project_id: nil, bot_id: bot.id, session_id: chat.id,
                                   title: title, status: "doing", code: "T-010")
            for n in 1...2 {
                let summary = n == 1 ? state.preferences.text("Codex 请求执行命令", "Codex requests a command")
                                     : state.preferences.text("Codex 请求修改文件", "Codex requests file changes")
                var message = ChatMessage(id: "approval-\(n)", user: false, content: summary)
                message.turn_id = chat.active_turn_id
                var card = QuestionCard(kind: "agent-approval", title: state.preferences.text("权限申请", "Permission request"),
                                        name: "", description: summary, fields: [])
                card.task_id = task.id; card.activity_id = message.id; card.approval_id = "request-\(n)"
                card.operation = n == 1 ? "command" : "file"; card.target = "workspace"
                card.expires_at = Date.now.addingTimeInterval(150).ISO8601Format()
                message.question_card = card
                chat.messages.append(message)
                var activity = ProjectActivity(id: message.id, activity_type: "needs_you", status: "needs-you",
                    summary: summary, task_id: task.id, bot_id: bot.id, session_id: chat.id)
                activity.activity_id = message.id; activity.approval_id = card.approval_id
                activity.expires_at = card.expires_at; activity.decision_kind = card.kind
                task.activities.append(activity)
            }
            state.workspace.tasks = [task]
            state.conversations.append(chat)
        }
        if state.storage.isIsolated, ProcessInfo.processInfo.arguments.contains("--preview-replies"), let bot = state.workspace.bots.first {
            let p = state.preferences
            var row = Conversation(id: "replies", botID: bot.id, title: p.text("周末安排", "Weekend plans"), needsYou: true)
            func add(_ id: String, _ zh: String, _ en: String, user: Bool = false, question: Bool = false) {
                var m = ChatMessage(id: id, user: user, content: p.text(zh, en))
                m.created_at = Conversation.now()
                m.reply_kind = question ? "question" : "message"
                row.messages.append(m)
            }
            add("mine", "帮我整理周日的出行安排。", "Help me plan a Sunday outing.", user: true)
            add("pai", "**推荐路线**\n上午逛公园，下午看展。公园东门步行到美术馆约十五分钟，途中可以在湖边休息。",
                "**Sunday plan**\nTry the park in the morning and an exhibition after lunch. The gallery is a fifteen-minute walk from the east gate.")
            add("time", "周日几点出发？", "When do you want to leave?", question: true)
            if ProcessInfo.processInfo.arguments.contains("--preview-reply-history") {
                for i in 1...16 { add("plan-\(i)", "备选路线 \(i)", "Alternative route \(i)") }
            }
            add("place", "想看哪一类展览？", "What kind of exhibition do you prefer?", question: true)
            state.conversations = [row]
        }
        if state.storage.isIsolated && ProcessInfo.processInfo.arguments.contains("--preview-timeline") {
            seedTimeline(state)
        }
        if includeMemoryHint || ProcessInfo.processInfo.arguments.contains("--preview-memory-hint") { seedPreviewMemoryHints(state) }
        if includeGlobalSearch || ProcessInfo.processInfo.arguments.contains("--preview-global-search") { seedPreviewGlobalSearch(state) }
        if includeCollaborations || ProcessInfo.processInfo.arguments.contains("--preview-collaborations") { seedPreviewCollaborations(state) }
        if includeWorkerDecisions || ProcessInfo.processInfo.arguments.contains("--preview-worker-decisions") {
            seedPreviewWorkerDecisions(state)
        }
        if includeActiveWorkers || ProcessInfo.processInfo.arguments.contains("--preview-active-workers") {
            seedPreviewActiveWorkers(state)
        }
        if state.storage.isIsolated && ProcessInfo.processInfo.arguments.contains("--preview-stream-resize") {
            seedPreviewStreamResize(state)
        }
        if includeChatQueue || ProcessInfo.processInfo.arguments.contains("--preview-chat-queue") {
            previewQueueScenario = true
            if !state.conversations.contains(where: { $0.id == "preview-active-workers" }) { seedPreviewActiveWorkers(state) }
            let id = "preview-active-workers"
            if let i = state.conversations.firstIndex(where: { $0.id == id }) {
                var message = ChatMessage(user: true, content: state.preferences.text("请总结这些进展", "Summarize the progress"))
                message.status = "queued"
                state.conversations[i].messages.append(message)
                _ = beginPreviewTurn(state, sessionID: id, messageID: message.id)
            }
        }
        if state.storage.isIsolated && ProcessInfo.processInfo.arguments.contains("--preview-activities") {
            seedActivityControls(state)
        }
        if state.storage.isIsolated && ProcessInfo.processInfo.arguments.contains("--preview-activity-cards") {
            seedActivityCards(state)
        }
        if ProcessInfo.processInfo.arguments.contains("--preview-sidebar-b2-sparse") {
            let t = state.preferences.text
            state.workspace.bots = Array(state.workspace.bots.prefix(3))
            state.conversations = [
                .init(id: "pattern-hello", botID: "preview-bot", title: t("你好", "Hello")),
                .init(id: "pattern-review", botID: "preview-bot", title: t("确认交付方案", "Confirm delivery plan"), needsYou: true),
                .init(id: "pattern-progress", botID: "preview-bot", title: t("整理本周项目进度", "Weekly project update"), status: "running"),
                .init(id: "pattern-intro", botID: "preview-member", title: t("介绍一下你自己", "Introduce yourself"))
            ]
        }
        if ProcessInfo.processInfo.arguments.contains("--preview-sidebar-pattern-b") {
            let t = state.preferences.text
            let old = ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(-48 * 3600))
            state.conversations = [
                .init(id: "pattern-running", botID: "preview-bot", title: t("登录页视觉评审", "Login design review"), status: "running"),
                .init(id: "pattern-attention", botID: "preview-bot", title: t("确认交付方案", "Confirm delivery plan"), needsYou: true),
                .init(id: "pattern-unread", botID: "preview-bot", title: t("统一头像底色", "Shared avatar colors"), unread: 1),
                .init(id: "pattern-read", botID: "preview-bot", title: t("同步品牌名称", "Sync brand name")),
                .init(id: "pattern-manager-attention", botID: "preview-manager", title: t("确认客户名单", "Confirm client list"), needsYou: true),
                .init(id: "pattern-manager-read", botID: "preview-manager", title: t("双端发版里程碑核对", "Release milestones")),
                .init(id: "pattern-member-unread", botID: "preview-member", title: t("测试验收报告", "Test report"), unread: 1),
                .init(id: "pattern-old", botID: "preview-independent-manager", title: t("历史讨论", "Old discussion"), lastMessageAt: old)
            ]
        }
        if ProcessInfo.processInfo.arguments.contains("--preview-notifications") {
            let old = ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(-48 * 3600))
            state.conversations += [
                Conversation(id: "preview-recent", botID: "preview-bot", title: "Release notes"),
                Conversation(id: "preview-history", botID: "preview-bot", title: "Previous sprint", lastMessageAt: old),
                Conversation(id: "preview-other", botID: "preview-manager", title: "Delivery plan", status: ProcessInfo.processInfo.arguments.contains("--preview-running") ? "running" : "idle"),
                Conversation(id: "preview-other-unread", botID: "preview-manager", title: "Review", unread: 1)
            ]
            if ProcessInfo.processInfo.arguments.contains("--preview-session-switch"),
               let index = state.conversations.firstIndex(where: { $0.id == "preview-recent" }) {
                state.conversations[index].messages = [.init(user: true, content: state.preferences.text("请整理项目进度。", "Summarize the project progress."))]
                if ProcessInfo.processInfo.arguments.contains("--preview-attachment") {
                    let data = Data("Release notes".utf8)
                    let file = Attachment(id: "preview-file", filename: "Release notes.txt", mime_type: "text/plain",
                                          size_bytes: Int64(data.count), kind: "file", content_url: "")
                    previewAttachmentBytes[file.id] = data
                    state.conversations[index].messages[0].attachments = [file]
                }
                var historical = ChatMessage(id: "preview-old-switch", user: false, content: "Historical engine switch")
                historical.role = "system"
                historical.engine_switch = .init(from_engine: "codex", to_engine: "agy", to_model: "legacy")
                state.conversations[index].messages.append(historical)
                state.conversations[index].receive(state.preferences.text("已整理当前进度。", "The current progress is ready."), isVisible: true)
            }
            if ProcessInfo.processInfo.arguments.contains("--preview-running") {
                state.setDraftText("Status update", sessionID: "preview-recent")
            }
        }
        #endif
        if emptyPanels || ProcessInfo.processInfo.arguments.contains("--preview-empty-panels") {
            state.workspace.bots = Array(state.workspace.bots.prefix(1))
            state.workspace.projects = []
            state.workspace.groups = []
            state.workspace.skills = []
            state.workspace.nodes = []
            state.workspace.schedules = []
            state.workspace.botDetails = [:]
            state.recommendedSkills = []
            state.conversations = []
        }
        for index in state.conversations.indices where state.conversations[index].hasHistory {
            state.conversations[index].chatEngine = state.workspace.cloudSetup == nil ? "codex" : nil
        }
        state.ensureConversations()
        syncPreviewRelations(state)
    }
    #if DEBUG
    private func seedPreviewGlobalSearch(_ state: AppState) {
        let old = ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(-72 * 3600))
        let now = Conversation.now()
        let keyword = "😀 飞书 12小时 · Feishu release"
        func message(_ id: String, _ text: String, date: String, user: Bool = false) -> ChatMessage {
            var m = ChatMessage(id: id, user: user, content: text)
            m.created_at = date
            return m
        }
        var current = Conversation(id: "preview-search-current", botID: "preview-bot",
            title: state.preferences.text("飞书 12小时协作", "Feishu release coordination"), lastMessageAt: now)
        current.messages = [message("preview-search-current-message", keyword + state.preferences.text("：已确认新版本。", ": New version confirmed."), date: now, user: true)]
        current.last_message_preview = current.messages.last?.content
        var historic = Conversation(id: "preview-search-history", botID: "preview-member",
            title: state.preferences.text("飞书 12小时历史记录", "Feishu release history"), lastMessageAt: old)
        // Put the target outside both the first and last screenful, so a
        // successful acceptance jump proves actual scroll-to-message behavior.
        historic.messages = (1...14).map { i in
            message("preview-search-history-prefix-\(i)", state.preferences.text("前序记录 \(i)：这是一条历史记录。", "Earlier entry \(i): prior context."), date: old)
        }
        historic.messages.append(message("preview-search-history-message", keyword + state.preferences.text("：历史验收目标。", ": Historic acceptance target."), date: old))
        for i in 1...18 {
            historic.messages.append(message("preview-search-history-filler-\(i)",
                state.preferences.text("历史记录 \(i)：这是一条后续记录。", "Follow-up \(i): another historical entry."), date: old))
        }
        historic.last_message_preview = historic.messages.last?.content
        var closed = Conversation(id: "preview-search-closed", botID: "preview-manager",
            title: state.preferences.text("飞书 12小时发布确认", "Feishu release confirmation"), lastMessageAt: old)
        closed.connector_kind = .feishu
        closed.closed_at = old
        closed.messages = [message("preview-search-closed-message", keyword + state.preferences.text("：已关闭会话的确认。", ": Confirmation in a closed chat."), date: old)]
        closed.last_message_preview = closed.messages.last?.content
        state.conversations.append(contentsOf: [current, historic, closed])
        if let i = state.workspace.projects.firstIndex(where: { $0.id == "preview-project" }) {
            state.workspace.projects[i].context_note = "# " + keyword + state.preferences.text("：共享档案。", ": Shared project notes.")
        }
        if let i = state.workspace.groups.firstIndex(where: { $0.id == "preview-group" }) {
            state.workspace.groups[i].context_note = "# " + keyword + state.preferences.text("：项目组共享档案。", ": Shared group notes.")
            state.workspace.groups[i].updated_at = now
        }
    }

    private func seedPreviewProjectTasks(_ state: AppState) {
        guard let index = state.workspace.projects.firstIndex(where: { $0.id == "preview-independent" }),
              let bot = state.workspace.bots.first(where: { $0.id == "preview-independent-manager" }),
              let sender = state.workspace.bots.first(where: { $0.id == "preview-manager" }) else { return }
        let p = state.preferences
        let deviceName = state.workspace.nodes.first { $0.id == "preview-mac" }?.displayName ?? "Mac Studio"
        let running = ProjectActiveTask(worker_id: "feedback-themes", bot_id: bot.id, bot_name: bot.name, node_name: deviceName,
            session_id: "feedback-research", title: p.text("归纳访谈主题", "Group interview themes"),
            description: p.text("对照本周访谈，整理反复出现的需求。", "Find recurring requests in this week’s interviews."), status: "running", node_id: "preview-mac")
        let review = ProjectActiveTask(worker_id: "feedback-review", bot_id: bot.id, bot_name: bot.name, node_name: deviceName,
            session_id: "feedback-review-chat", title: p.text("确认回访名单", "Review the follow-up list"),
            description: p.text("选出下轮访谈要联系的客户。", "Choose customers for the next round of interviews."), status: "waiting_user", node_id: "preview-mac")
        let queued = ProjectActiveTask(worker_id: "feedback-brief", bot_id: bot.id, bot_name: bot.name, node_name: deviceName,
            session_id: nil, title: p.text("准备周报", "Prepare the weekly brief"),
            description: p.text("汇总本周反馈与后续行动。", "Summarize feedback and next steps."), status: "queued", node_id: "preview-mac")
        state.workspace.projects[index].active_tasks = [running, review, queued]
        var researchChat = Conversation(id: "feedback-research", botID: bot.id, title: running.title, status: "running")
        var researchRequest = ChatMessage(id: "feedback-request", user: true, content: running.description)
        researchRequest.task_card = .previewDevice(running.id, task: running.title, status: running.status)
        researchChat.messages = [researchRequest]
        state.workspace.workers.append(.init(id: running.id, bot_id: running.bot_id, task: running.title,
                                       status: running.status, node_id: running.node_id ?? "preview-mac", engine: "codex",
                                       log_summary: "", session_id: researchChat.id))
        var reviewChat = Conversation(id: "feedback-review-chat", botID: bot.id, title: review.title, needsYou: true)
        var confirmation = ChatMessage(id: "review-candidates", user: false, content: "")
        confirmation.question_card = .init(kind: "worker-decision", title: review.title, name: "", description: review.description,
            fields: [], worker_decision: .init(worker_id: review.id, question_id: "follow-up-list", kind: "decision",
                title: review.title, summary: review.description, options: [], allow_custom_input: true))
        confirmation.question_card?.task_id = "follow-up-list"
        confirmation.question_card?.activity_id = confirmation.id
        state.workspace.workers.append(.init(id: review.id, bot_id: bot.id, task: review.title, status: review.status,
            node_id: "preview-mac", engine: "codex", log_summary: "", session_id: reviewChat.id))
        var collaboration = ChatMessage(id: "feedback-collaboration", user: true, content: p.text("请把无障碍反馈纳入回访。", "Include accessibility feedback in the follow-up."))
        collaboration.source = MessageSource(kind: "collaboration", channel: "session", bot_name: sender.name)
        collaboration.status = "queued"
        var forwarded = ChatMessage(id: "feedback-forward", user: true, content: p.text("两位客户可以参加周四的访谈。", "Two customers can join Thursday’s interviews."))
        forwarded.source = MessageSource(kind: "forward", channel: "feishu")
        forwarded.status = "queued"
        reviewChat.messages = [confirmation, collaboration, forwarded]
        state.conversations += [researchChat, reviewChat]
    }

    private func seedPreviewStage2(_ state: AppState) {
        let p = state.preferences
        func t(_ zh: String, _ en: String) -> String { p.text(zh, en) }
        let at = Conversation.now()
        let botID = "preview-member"
        let botName = state.workspace.bots.first(where: { $0.id == botID })?.displayName(chinese: p.chinese) ?? t("开发助手", "Developer")
        let managerName = state.workspace.bots.first(where: { $0.id == "preview-manager" })?.displayName(chinese: p.chinese) ?? t("项目助手", "Project assistant")
        let researchName = state.workspace.bots.first(where: { $0.id == "preview-independent-manager" })?.displayName(chinese: p.chinese) ?? t("客户研究", "Customer research")
        let ellaName = state.workspace.bots.first(where: { $0.id == "preview-bot" })?.displayName(chinese: p.chinese) ?? t("艾拉", "Ella")
        let macNode = state.workspace.nodes.first(where: { $0.id == "preview-mac" })
        let macAlias = macNode?.displayName ?? "Studio Workspace"
        let macName = macNode?.name ?? "Mac Studio"
        let sharedSessionID = "session-workspace-stage2"
        let sharedTitle = t("发布与配置", "Release & configuration")
        previewProjectSequence = max(previewProjectSequence, 3)

        // Ensure extra personal skill for delete confirmation sample and mount preview-skill on multiple members.
        let reviewSkill = Skill(id: "skill-stage2-review", name: t("代码审查", "Code review"),
                                description: t("核查边界条件与回归测试。", "Review edge cases and regression tests."),
                                tags: [t("研发", "Engineering")])
        state.workspace.skills.upsert(reviewSkill)
        state.workspace.skillContent[reviewSkill.id] = "# " + reviewSkill.name + "\n- " + reviewSkill.description
        state.workspace.botDetails["preview-manager", default: .init()].skills.insert("preview-skill")
        if let idx = state.workspace.bots.firstIndex(where: { $0.id == "preview-manager" }) {
            var ids = state.workspace.bots[idx].skill_ids ?? []
            if !ids.contains("preview-skill") { ids.append("preview-skill") }
            state.workspace.bots[idx].skill_ids = ids
        }

        // Ensure preview-member participates in both preview-independent and preview-project.
        if let idx = state.workspace.projects.firstIndex(where: { $0.id == "preview-independent" }) {
            if !state.workspace.projects[idx].bot_ids.contains(botID) {
                state.workspace.projects[idx].bot_ids.append(botID)
            }
            var members = state.workspace.projects[idx].members ?? []
            if !members.contains(where: { $0.bot_id == botID }) {
                members.append(.init(bot_id: botID, relation_description: t("负责界面验收与发布", "Owns UI review and release")))
                state.workspace.projects[idx].members = members
            }
        }

        var runActivity = ProjectActivity(
            id: "worker-stage2-run", activity_type: "device_run", status: "running",
            summary: t("检查导航和响应式布局", "Review navigation and responsive layouts"),
            project_id: "preview-independent", task_id: "task-preview-release",
            bot_id: botID, session_id: sharedSessionID,
            node_id: "preview-mac", node_name: macName, node_alias: macAlias, updated_at: at
        )
        runActivity.message_id = "workspace-stage2-request"
        let collabActivity = ProjectActivity(
            id: "activity-stage2-review", activity_type: "collaboration", status: "running",
            summary: t("正在复核交付范围", "Reviewing release scope"),
            project_id: "preview-independent", task_id: "task-preview-release",
            bot_id: botID, session_id: sharedSessionID,
            target_bot_id: "preview-manager", target_bot_name: managerName, updated_at: at
        )
        var needsYouActivity = ProjectActivity(
            id: "workspace-stage2-update", activity_type: "needs_you", status: "needs-you",
            summary: "", project_id: "preview-independent", task_id: "task-preview-config",
            bot_id: botID, session_id: sharedSessionID, updated_at: at
        )

        needsYouActivity.activity_id = needsYouActivity.id
        needsYouActivity.decision_kind = "workspace-action"
        let independentTasks: [ProjectTask] = [
            ProjectTask(id: "task-preview-release", project_id: "preview-independent",
                        project_code: "P-003", project_name: state.workspace.projects.first(where: { $0.id == "preview-independent" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("发布前界面验收", "Release UI review"),
                        summary: t("已完成主要页面检查，正在验证深浅主题。", "Main screens reviewed; checking both themes."),
                        status: "doing", created_at: at, updated_at: at,
                        activities: [runActivity, collabActivity], code: "T-001"),
            ProjectTask(id: "task-preview-config", project_id: "preview-independent",
                        project_code: "P-003", project_name: state.workspace.projects.first(where: { $0.id == "preview-independent" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("更新共享文档技能", "Update shared writing skill"),
                        summary: t("等待主人确认技能变更。", "Waiting for approval of skill changes."),
                        status: "needs-you", created_at: at, updated_at: at,
                        activities: [needsYouActivity], code: "T-002"),
            ProjectTask(id: "task-preview-docs", project_id: "preview-independent",
                        project_code: "P-003", project_name: state.workspace.projects.first(where: { $0.id == "preview-independent" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("整理上线清单", "Prepare rollout checklist"),
                        summary: t("汇总界面验收结果。", "Collect UI review results."),
                        status: "todo", created_at: at, updated_at: at, code: "T-003"),
            ProjectTask(id: "task-preview-plan", project_id: "preview-independent", project_code: "P-003",
                        project_name: state.workspace.projects.first(where: { $0.id == "preview-independent" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("安排发布演练", "Plan release test"), status: "planned", created_at: at, updated_at: at, code: "T-006")
        ]

        // Same session creates a parallel task in another project (preview-project inside preview-group).
        let groupedTasks: [ProjectTask] = [
            ProjectTask(id: "task-preview-api", project_id: "preview-project",
                        project_code: "P-002", project_name: state.workspace.projects.first(where: { $0.id == "preview-project" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("核对任务接口", "Review task endpoints"),
                        summary: t("等待接口验收资料。", "Waiting for API acceptance notes."),
                        status: "blocked", created_at: at, updated_at: at, code: "T-004"),
            ProjectTask(id: "task-preview-notes", project_id: "preview-project", project_code: "P-002",
                        project_name: state.workspace.projects.first(where: { $0.id == "preview-project" })?.name,
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("准备变更说明", "Draft change notes"), status: "planned", created_at: at, updated_at: at, code: "T-007")
        ]

        let groupedUnlinked = ProjectActivity(
            id: "activity-stage2-unlinked", activity_type: "collaboration", status: "queued",
            summary: t("准备发布摘要", "Preparing release summary"),
            project_id: "preview-project", task_id: nil,
            bot_id: botID, session_id: sharedSessionID,
            target_bot_id: "preview-independent-manager", target_bot_name: researchName, updated_at: at
        )

        let historyTask = ProjectTask(
            id: "task-preview-history", project_id: "preview-independent",
            project_code: "P-003", project_name: state.workspace.projects.first(where: { $0.id == "preview-independent" })?.name,
            bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
            title: t("完成任务接口接入", "Connect task endpoints"),
            summary: t("接口和数据契约已验证。", "API and data contracts verified."),
            status: "done", created_at: at, updated_at: at, closed_at: at, code: "T-005"
        )
        state.workspace.projectTaskHistory["preview-independent"] = [historyTask]
        if state.storage.isIsolated && ProcessInfo.processInfo.arguments.contains("--preview-project-grid") {
            let samples = [
                (t("设计规范", "Design system"), t("同步组件与排版规则", "Align typography and components")),
                (t("发布日志", "Release notes"), ""),
                (t("移动端体验", "Mobile experience"), t("测试手机和平板布局", "Test phone and tablet layouts")),
                (t("团队知识库", "Team library"), t("维护共享文档", "Maintain shared documents")),
                (t("新手引导", "Onboarding"), t("梳理首次登录流程", "Review the first login"))
            ]
            for (index, sample) in samples.enumerated() {
                state.workspace.projects.append(Project(id: "grid-\(index)", name: sample.0, description: sample.1,
                    bot_ids: ["preview-manager", "preview-member"], code: "P-00\(index + 4)",
                    created_at: "2025-01-0\(6 - index)T12:00:00Z"))
            }
        }

        for i in state.workspace.projects.indices {
            if state.workspace.projects[i].id == "preview-independent" {
                state.workspace.projects[i].code = "P-003"
                state.workspace.projects[i].tasks = independentTasks
                state.workspace.projects[i].node_relations = [
                    ProjectNodeRelation(project_id: "preview-independent", node_id: "preview-mac",
                                        node_name: macAlias,
                                        relation_description: t("界面开发与发布前视觉验收", "UI development and pre-release visual review"))
                ]
            } else if state.workspace.projects[i].id == "preview-project" {
                state.workspace.projects[i].code = "P-002"
                state.workspace.projects[i].tasks = groupedTasks
                state.workspace.projects[i].node_relations = []
            } else {
                state.workspace.projects[i].tasks = []
                state.workspace.projects[i].node_relations = []
            }
        }
        state.workspace.tasks = independentTasks + groupedTasks
        if ProcessInfo.processInfo.arguments.contains("--preview-task-tabs") {
            state.workspace.tasks?.insert(ProjectTask(id: "personal", project_id: nil, title: "确认本周会议安排", status: "needs-you", code: "T-008"), at: 0)
        }

        // Running worker linked to task-preview-release (and running on preview-codex -> triggers 409 ACTIVE_WORKERS_EXIST for disable_device_agent!)
        let stage2Worker = Worker(task_id: runActivity.task_id, id: runActivity.id, bot_id: botID, task: independentTasks[0].title,
                                  status: "running", node_id: "preview-mac", engine: "codex",
                                  log_summary: runActivity.summary, session_id: sharedSessionID)
        state.workspace.workers.upsert(stage2Worker)

        let reviewCollab = BotCollaboration(
            id: collabActivity.id, kind: "ask", from_bot_id: botID, to_bot_id: "preview-manager",
            origin_session_id: sharedSessionID, target_session_id: "session-stage2-collab-review",
            title: t("复核交付范围", "Review release scope"), status: "running",
            progress_note: collabActivity.summary
        )
        let summaryCollab = BotCollaboration(
            id: groupedUnlinked.id, kind: "delegate", from_bot_id: botID, to_bot_id: "preview-independent-manager",
            origin_session_id: sharedSessionID, target_session_id: "session-stage2-collab-summary",
            title: groupedUnlinked.summary, status: "queued"
        )
        state.workspace.collaborations.upsert(reviewCollab)
        state.workspace.collaborations.upsert(summaryCollab)

        func makeWorkspaceCardMessage(id: String, action: String, targetID: String, label: String, members: [String]) -> ChatMessage {
            var message = ChatMessage(id: id, user: false, content: "")
            message.created_at = at
            message.question_card = QuestionCard(
                kind: "workspace-action", title: t("确认工作台配置", "Confirm workspace configuration"), name: "", description: "「\(label)」",
                fields: [],
                workspace_action: WorkspaceAction(proposal_id: id, action: action, target_id: targetID, affected_members: members)
            )
            message.question_card?.task_id = id == "workspace-stage2-update" ? "task-preview-config" : "task-" + id
            message.question_card?.activity_id = id
            return message
        }

        // 1) Shared session: update_skill confirmation card + running worker
        var sharedSession = Conversation(id: sharedSessionID, botID: botID, title: sharedTitle, status: "running", needsYou: true)
        var reqMsg = ChatMessage(id: "workspace-stage2-request", user: true,
                                 content: t("更新会议纪要技能并推进发布验收。", "Update the meeting notes skill and advance release review."))
        reqMsg.task_card = .previewDevice(runActivity.id, task: runActivity.summary, status: "running")
        let updateCard = makeWorkspaceCardMessage(
            id: "workspace-stage2-update", action: "update_skill", targetID: "preview-skill",
            label: state.workspace.skills.first(where: { $0.id == "preview-skill" })?.name ?? t("会议纪要", "Meeting notes"),
            members: [ellaName, managerName]
        )
        sharedSession.messages = [reqMsg, updateCard]

        // 2) Delete skill confirmation session
        var deleteSession = Conversation(id: "session-stage2-delete", botID: botID, title: t("技能清理", "Skill cleanup"), needsYou: true)
        deleteSession.messages = [
            ChatMessage(id: "workspace-stage2-delete-req", user: true, content: t("移除不再使用的代码审查技能。", "Remove the unused code review skill.")),
            makeWorkspaceCardMessage(id: "workspace-stage2-delete", action: "delete_skill", targetID: reviewSkill.id, label: reviewSkill.name, members: [])
        ]

        // 3) Disable device agent conflict session (409 ACTIVE_WORKERS_EXIST keeps card pending)
        var disableSession = Conversation(id: "session-stage2-disable", botID: botID, title: t("关停设备智能体", "Disable device agent"), needsYou: true)
        disableSession.messages = [
            ChatMessage(id: "workspace-stage2-disable-req", user: true, content: t("暂时停用 Mac Studio 上的 Codex。", "Temporarily disable Codex on Mac Studio.")),
            makeWorkspaceCardMessage(id: "workspace-stage2-disable", action: "disable_device_agent", targetID: "preview-codex", label: "\(macAlias)」「Codex", members: [managerName])
        ]

        // 4) Expired workspace action session (409 expired transitions card to terminal "已失效")
        var expiredSession = Conversation(id: "session-stage2-expired", botID: botID, title: t("已变化的配置确认", "Changed config request"), needsYou: true)
        expiredSession.messages = [
            ChatMessage(id: "workspace-stage2-expired-req", user: true, content: t("更新已移除的旧技能。", "Update the removed legacy skill.")),
            makeWorkspaceCardMessage(id: "workspace-stage2-expired", action: "update_skill", targetID: "skill-already-removed", label: t("旧发布模板", "Legacy release template"), members: [ellaName])
        ]

        state.conversations.upsert(sharedSession)
        state.conversations.upsert(deleteSession)
        state.conversations.upsert(disableSession)
        state.conversations.upsert(expiredSession)
    }

    #if DEBUG
    private func seedActivityCards(_ state: AppState) {
        let t = state.preferences.text
        let ella = Bot(id: "preview-bot", name: "艾拉", kind: "secretary", avatar: "ella")
        let dev = Bot(id: "preview-member", name: t("开发派派", "Dev Pai"), avatar: "dino")
        state.workspace.bots = [ella, dev]
        let now = Conversation.now()
        let title = t("复核发布说明", "Review release notes")
        let summary = """
        核对本周更新与发布记录，确认安装包版本一致。
        已复核桌面端和手机端的下载入口。
        两端均能在断网后继续查看历史记录。
        已补充升级步骤和兼容性说明。
        文案校对完成，可以安排发布。
        """
        let raw = "### 交接要点\n- **说明** [文档](file:///fixture)\n\n| 平台 | 状态 |\n|---|---|\n| 桌面 | 通过 |\n\n" + summary
        var send = HandoffCard(id: "peer", kind: "request", task_code: "T-137", task_id: "release", created_at: now,
                               created_seq: 1, from_name: ella.name, to_name: dev.name, from_kind: "pai", to_kind: "pai",
                               status: "running", description: raw, need_callback: true, title: title, from_bot_id: ella.id, to_bot_id: dev.id)
        var run = send
        run.id = "run"; run.to_kind = "device"; run.to_bot_id = nil; run.to_name = "MacBook Pro"
        run.title = "整理发布资料"; run.description = "整理本周发布记录，汇总安装包版本和下载入口。"
        var reply = run
        reply.id = "update"; reply.kind = "receipt"; reply.from_kind = "device"; reply.from_name = run.to_name
        reply.to_kind = "pai"; reply.to_bot_id = ella.id; reply.to_name = ella.name; reply.outcome = "done"
        reply.description = "发布资料已归档，版本和下载地址均已核对。"
        var original = Conversation(id: "outgoing", botID: ella.id, title: "发布准备")
        var received = Conversation(id: "incoming", botID: dev.id, title: title)
        func message(_ card: HandoffCard) -> ChatMessage {
            var row = ChatMessage(id: card.id, user: false, content: "")
            row.task_card = card
            return row
        }
        var peerReply = reply
        peerReply.id = "peer-update"; peerReply.from_name = dev.name; peerReply.from_bot_id = dev.id
        peerReply.from_kind = "pai"; peerReply.title = title; peerReply.outcome = "failed"
        peerReply.description = "没有访问权限"
        original.messages = [message(run), message(send), message(reply), message(peerReply)]
        send.id = "receive"
        received.messages = [message(send)]
        state.conversations = [original, received]
        var activity = ProjectActivity(id: send.id, activity_type: "collaboration", status: "running", summary: summary,
                                       bot_id: dev.id, session_id: received.id, target_bot_name: ella.name, updated_at: now)
        activity.message_id = send.id
        state.workspace.tasks = [ProjectTask(id: "release", project_id: nil, bot_id: dev.id, session_id: received.id,
                                             title: title, status: "doing", created_at: now, updated_at: now, activities: [activity], code: "T-137")]
    }

    private func seedActivityControls(_ state: AppState) {
        guard let bot = state.workspace.bots.first else { return }
        state.conversations = []
        seedPreviewWorkerDecisions(state)
        for (scene, title) in [("typing","梳理优先级"), ("reply","周报要点"), ("stream","本周总结"), ("queue","下周计划"), ("device","整理发布资料"), ("collab","复核发布说明"), ("multi","准备本周发布")] {
            let id = "controls-" + scene
            var chat = Conversation(id: id, botID: bot.id, title: title, status: "running", lastMessageAt: Conversation.now())
            var request = ChatMessage(id: "ask-" + scene, user: true, content: scene == "reply" ? "帮我梳理一下本周的工作重点。" : "请帮我" + title + "。")
            let reply = ["reply", "typing", "queue", "stream", "multi"].contains(scene)
            if reply { request.turn_id = id; chat.active_turn_id = id }
            if scene == "multi" {
                for index in 0..<12 {
                    chat.messages.append(ChatMessage(user: true, content: "第\(index + 1) 项的发布说明核对好了吗？"))
                    chat.messages.append(ChatMessage(user: false, content: "已核对更新记录和安装说明，移动端与桌面端的验收结果也已补进清单。"))
                }
            }
            chat.messages.append(request)
            if scene == "stream" {
                state.liveChatStreams.restore([LiveChatStream(session_id: id, bot_id: bot.id, turn_id: id, seq: 1,
                    text: "已整理好本周的工作重点。\n\n接下来会逐项核对**发布清单**。")], previous: [:])
            }
            if scene == "queue" || scene == "multi" {
                var queued = ChatMessage(id: "next", user: true, content: "再加上下一周的安排。")
                queued.status = "queued"
                chat.messages.append(queued)
            }
            if scene == "device" || scene == "multi" {
                let worker = SessionWorker(id: "work-" + id, status: "running", summary: "正在生成任务结果")
                var card = ChatMessage(id: worker.id, user: false, content: "")
                card.task_card = .previewDevice(worker.id, task: "整理发布资料", status: worker.status)
                chat.messages.append(card)
                state.workspace.workers.append(.init(id: worker.id, bot_id: bot.id, task: "整理发布资料", status: "running",
                    node_id: "preview-mac", engine: "codex", log_summary: "正在生成任务结果", session_id: id))
            }
            if scene == "collab" || scene == "multi" {
                let order = BotCollaboration(id: "order-" + id, kind: "delegate", from_bot_id: bot.id, to_bot_id: "preview-manager",
                    origin_session_id: id, target_session_id: "target-" + id, title: "复核发布说明", status: "running",
                    progress_note: "正在核对更新清单")
                state.workspace.collaborations.append(order)
                var card = ChatMessage(id: order.id, user: false, content: "")
                card.question_card = .init(kind: "bot-collaboration", title: "", name: "", description: "", fields: [])
                card.question_card?.collaboration = order
                chat.messages.append(card)
                state.conversations.append(Conversation(id: order.target_session_id, botID: order.to_bot_id, title: order.title))
            }
            state.conversations.append(chat)
        }
        state.setDraftText("按优先级排序", sessionID: "controls-typing")
    }
    #endif

    func seedTimeline(_ state: AppState) {
        guard let bot = state.workspace.bots.first else { return }
        let p = state.preferences
        var chat = Conversation(id: "preview-timeline", botID: bot.id,
                                title: p.text("任务进度", "Task progress"), status: "running", lastMessageAt: Conversation.now())
        var request = ChatMessage(id: "request", user: true, content: p.text("整理会议纪要和项目进展。", "Summarize the meeting and project progress."))
        request.turn_id = "dispatch"
        chat.messages = [request]
        for (status, task) in [("succeeded", p.text("整理会议纪要", "Meeting notes")),
                               ("running", p.text("汇总项目进展", "Project progress"))] {
            let id = "timeline-" + status
            var card = ChatMessage(id: id, user: false, content: "")
            card.activity_turn_id = request.turn_id
            card.task_card = .previewDevice(id, task: task, status: status)
            chat.messages.append(card)
            state.workspace.workers.append(.init(id: id, bot_id: bot.id, task: task, status: status,
                node_id: "preview-mac", engine: "codex", log_summary: "", session_id: chat.id))
        }
        var reply = ChatMessage(id: "summary", user: false, content: p.text("已交给设备分别整理。", "Both tasks are on the device."))
        reply.reply_to_message_id = request.id; reply.turn_id = request.turn_id
        chat.messages += [reply, ChatMessage(id: "receipt", user: false, content: p.text("会议纪要已整理好。", "The meeting notes are ready."))]
        let start = Calendar.current.date(bySettingHour: 16, minute: 16, second: 0, of: Date()) ?? Date()
        for (i, offset) in [0, 60, 180, 360, 409].enumerated() {
            chat.messages[i].created_at = start.addingTimeInterval(Double(offset)).ISO8601Format()
        }
        chat.active_turn_id = "follow-up"
        chat.runtime_activity = RuntimeActivity(running: true, active_turn: true, running_workers: 1,
                                                active_collaborations: 0, pending_receipts: 0, queued_messages: 0)
        state.conversations.upsert(chat)
    }

    private func seedPreviewMemoryHints(_ state: AppState) {
        let p = state.preferences
        guard let bot = state.workspace.bots.first else { return }
        let at = Conversation.now()
        var savingChat = Conversation(id: "preview-memory-saving", botID: bot.id,
                                      title: p.text("记忆保存中", "Memory saving"), lastMessageAt: at)
        savingChat.messages = [
            ChatMessage(id: "preview-memory-saving-user", user: true,
                        content: p.text("记住以后周报统一用简洁要点，每周五下午四点发给我。",
                                        "Remember to keep weekly reports in concise bullets and send them every Friday at 4 PM.")),
            ChatMessage(id: "preview-memory-saving-reply", user: false,
                        content: p.text("好的，我会按简洁要点整理周报，并在每周五下午四点发给你。",
                                        "Got it. I will format weekly reports as concise bullets and send them every Friday at 4 PM."))
        ]

        var savedChat = Conversation(id: "preview-memory-saved", botID: bot.id,
                                     title: p.text("记忆已保存", "Memory saved"), lastMessageAt: at)
        savedChat.messages = [
            ChatMessage(id: "preview-memory-saved-user", user: true,
                        content: p.text("另外把我的默认汇报风格改成先给结论再列要点。",
                                        "Also update my default summary style to lead with the conclusion followed by key bullets.")),
            ChatMessage(id: "preview-memory-saved-reply", user: false,
                        content: p.text("已了解，之后的汇报都会先给结论再列要点。",
                                        "Understood. Future summaries will start with the takeaway followed by concise bullets."))
        ]

        var idleChat = Conversation(id: "preview-memory-idle", botID: bot.id,
                                    title: p.text("常规对话", "General chat"), lastMessageAt: at)
        idleChat.messages = [
            ChatMessage(id: "preview-memory-idle-user", user: true,
                        content: p.text("帮我看下今天的日程安排。", "Check my schedule for today.")),
            ChatMessage(id: "preview-memory-idle-reply", user: false,
                        content: p.text("下午两点有产品评审，四点有发布同步。", "Product review at 2 PM and release sync at 4 PM."))
        ]

        state.conversations.upsert(savingChat)
        state.conversations.upsert(savedChat)
        state.conversations.upsert(idleChat)
        state.setMemorySaveHint(.saving, for: savingChat.id, autoClearAfter: nil)
        state.setMemorySaveHint(.saved(summary: p.text("新增：周报偏好；更正：汇报风格",
                                                 "Added: weekly report preference; Updated: summary style")),
                          for: savedChat.id, autoClearAfter: nil)
    }

    private func seedPreviewCollaborations(_ state: AppState) {
        guard let from = state.workspace.bots.first, let to = state.workspace.bots.first(where: { $0.id == "preview-manager" }) else { return }
        let p = state.preferences
        var origin = Conversation(id: "collab-origin", botID: from.id, title: p.text("发布准备", "Release preparation"), status: "running", needsYou: true)
        let tasks = [("queued","核对译文","Check translations"), ("running","校对变更说明","Review release notes"),
                     ("failed","查验导入结果","Check import"), ("canceled","整理旧草稿","Organize drafts"),
                     ("completed","核对发布日期","Verify release date"), ("waiting_user","确认交付格式","Choose delivery format")]
        for (status,zh,en) in tasks {
            let title = p.text(zh,en)
            let c = BotCollaboration(id: status, kind: "delegate", from_bot_id: from.id, to_bot_id: to.id,
                                     origin_session_id: origin.id, target_session_id: "target-" + status, title: title, status: status,
                                     progress_note: status == "running" ? p.text("正在检查第二章。","Reviewing chapter two.") : nil,
                                     result_summary: status == "completed" ? p.text("已核对日历，周五发布。","Calendar checked. Release is Friday.") : nil,
                                     error_message: status == "failed" ? p.text("缺少源文件。","Source file missing.") : nil,
                                     expect_reply: status == "queued" ? false : nil)
            state.workspace.collaborations.append(c)
            var message = ChatMessage(id: "message-" + status, user: false, content: "")
            var card = QuestionCard(kind: "bot-collaboration", title: "", name: "", description: "", fields: [])
            card.collaboration = c
            message.question_card = card
            origin.messages.append(message)
            var target = Conversation(id: c.target_session_id, botID: to.id, title: title,
                                      status: c.active ? "running" : "idle", needsYou: status == "waiting_user")
            target.source_bot_id = from.id
            target.collaboration_id = c.id
            target.messages.append(ChatMessage(user: true, content: title))
            if status == "waiting_user" {
                let decision = WorkerDecision(worker_id: "format-worker", question_id: "delivery-format", kind: "decision", title: title,
                                              summary: p.text("交付报告要用哪种格式？","Which format should the report use?"),
                                              options: [.init(id: "pdf", label: "PDF", style: "primary")])
                var question = ChatMessage(id: "delivery-question", user: false, content: "")
                question.question_card = .init(kind: "worker-decision", title: title, name: "", description: decision.summary,
                                               fields: [], worker_decision: decision)
                question.question_card?.task_id = "task-delivery"
                question.question_card?.activity_id = question.id
                target.messages.append(question)
            }
            state.conversations.append(target)
        }
        state.conversations.append(origin)
        if ProcessInfo.processInfo.arguments.contains("--preview-collaboration-draft") {
            state.setDraftText(p.text("进展怎么样？", "Any update?"), sessionID: "target-waiting_user")
        }
    }
    #endif
    private func seedPreviewWorkerDecisions(_ state: AppState) {
        let p = state.preferences
        guard let bot = state.workspace.bots.first else { return }
        let decisions: [WorkerDecision] = [
            .init(worker_id: "preview-worker-permission", question_id: "preview-permission", kind: "permission",
                  node_id: "preview-mac", node_name: state.workspace.nodes.first { $0.id == "preview-mac" }?.displayName,
                  title: p.text("需要访问项目文件", "Project file access needed"),
                  summary: p.text("此任务需要读取项目报告，请确认是否继续。", "This task needs to read the project report. Confirm whether to continue."),
                  guide: p.text("在来源设备上确认文件访问权限后，再继续任务。", "Confirm file access on the source device before continuing."),
                  blocked_path: "/Users/demo/Projects/report.md",
                  options: [.init(id: "continue", label: p.text("继续任务", "Continue"), style: "primary"),
                            .init(id: "cancel", label: p.text("取消任务", "Cancel task"), style: "danger")], allow_custom_input: true),
            .init(worker_id: "preview-worker-decision", question_id: "preview-decision", kind: "decision",
                  node_id: "preview-mac", node_name: state.workspace.nodes.first { $0.id == "preview-mac" }?.displayName,
                  title: p.text("选择报告格式", "Choose the report format"),
                  summary: p.text("你希望将本次分析整理为哪种格式？", "Which format should be used for this analysis?"),
                  options: [.init(id: "markdown", label: p.text("生成一份适合团队阅读的完整报告，按优先级列出每项进展和下周计划", "Create a full report with priorities and next steps"), style: "primary", recommended: true),
                            .init(id: "pdf", label: "PDF", style: "secondary")], allow_custom_input: true)
        ]
        for decision in decisions {
            let sessionID = decision.question_id
            var conversation = Conversation(id: sessionID, botID: bot.id, title: decision.title, needsYou: true, lastMessageAt: Conversation.now())
            var message = ChatMessage(id: sessionID + "-message", user: false, content: "")
            message.question_card = .init(kind: "worker-decision", title: decision.title, name: "", description: decision.summary,
                                          fields: [], worker_decision: decision)
            message.question_card?.task_id = "task-" + sessionID
            message.question_card?.activity_id = message.id
            let worker = SessionWorker(id: decision.worker_id, status: "waiting_user", summary: nil, error: nil, updated_at: Conversation.now())
            conversation.messages = [message]
            state.conversations.append(conversation)
            state.workspace.workers.append(.init(id: worker.id, bot_id: bot.id, task: decision.title, status: worker.status,
                                           node_id: decision.node_id ?? "", engine: "codex", log_summary: "", session_id: sessionID))
        }
    }
    private func seedPreviewActiveWorkers(_ state: AppState) {
        let p = state.preferences
        guard let bot = state.workspace.bots.first else { return }
        var conversation = Conversation(id: "preview-active-workers", botID: bot.id,
                                        title: p.text("任务进度", "Task progress"), status: "running")
        for (status, task) in [("queued", p.text("整理会议纪要", "Organize meeting notes")),
                               ("running", p.text("汇总项目进展", "Summarize project progress"))] {
            let id = "preview-worker-" + status
            var message = ChatMessage(user: false, content: "")
            message.task_card = .previewDevice(id, task: task, status: status)
            conversation.messages.append(message)
            state.workspace.workers.append(.init(id: id, bot_id: bot.id, task: task, status: status,
                                           node_id: "preview-mac", engine: "codex", log_summary: "", session_id: conversation.id))
        }
        conversation.runtime_activity = RuntimeActivity(running: true, active_turn: false, running_workers: 2,
            active_collaborations: 0, pending_receipts: 0, queued_messages: 0)
        conversation.messages.append(.init(user: false, content: p.text("我会跟进这两项任务的进展。", "I'll follow up on both tasks.")))
        if ProcessInfo.processInfo.arguments.contains("--preview-timestamps") {
            let first = ChatMessage(id: "request", user: true, content: p.text("请整理会议纪要。", "Organize the meeting notes."))
            let reply = ChatMessage(id: "reply", user: false, content: p.text("好的，我会列出待办事项。", "I’ll list the action items."))
            let next = ChatMessage(id: "follow-up", user: true, content: p.text("再汇总项目进展。", "Summarize project progress too."))
            conversation.messages[0].id = "notes"
            conversation.messages[1].id = "progress"
            conversation.messages[2].id = "summary"
            conversation.messages.insert(contentsOf: [first, reply, next], at: 0)
            conversation.source_bot_id = "preview-manager"
            state.conversations.append(.init(id: "timestamp-draft", botID: bot.id, title: p.text("待确认", "To confirm")))
            state.setDraftText(p.text("明天上午确认", "Confirm tomorrow"), sessionID: "timestamp-draft")
            state.conversations.append(.init(id: "timestamp-long", botID: bot.id,
                title: p.text("核对各团队本周交付时间与下周的评审安排", "Review delivery dates and next week’s schedule")))
            let now = Calendar.current.startOfDay(for: .now).addingTimeInterval(12 * 3600)
            for i in conversation.messages.indices {
                if conversation.messages[i].task_card == nil { conversation.messages[i].reply_kind = "message" }
                let date = Calendar.current.date(byAdding: i == 0 ? .year : .day, value: i < 2 ? -1 : 0, to: now) ?? now
                conversation.messages[i].created_at = date.addingTimeInterval(Double(i * 60 - 300)).ISO8601Format()
            }
        }
        state.conversations.append(conversation)
    }
    #if DEBUG
    private func seedPreviewStreamResize(_ state: AppState) {
        guard let bot = state.workspace.bots.first else { return }
        var session = Conversation(id: "preview-stream-resize", botID: bot.id, title: "Release review")
        for index in 1...24 {
            session.messages.append(.init(id: "request-\(index)", user: true, content: "Review the next milestone."))
            let content = """
            ### History checkpoint \(index)

            The release review tracks the long-form notes for each milestone. Check the revised interaction, contrast in both appearances, and whether the conversation can be read without leaving the current tab. Repeated checks deliberately wrap at different widths.

            1. Verify the complete release notes and the last request.
            2. Compare the keyboard and preview states.

            | Area | Review |
            | --- | --- |
            | Keyboard | Viewport |
            | Transcript | Readability |

            ```text
            Review the viewport after opening the software keyboard.
            Scroll upward to keep reading while the reply grows.
            ```
            """
            let sections = Array(repeating: content, count: 1 + index % 5)
            session.messages.append(.init(id: "resize-history-\(index)", user: false, content: sections.joined(separator: "\n\n")))
        }
        state.conversations.append(session)
    }
    #endif
}
