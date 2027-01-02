import SwiftUI

extension HandoffCard {
    static func previewDevice(_ id: String, task: String, status: String) -> Self {
        .init(id: id, kind: "request", created_at: Conversation.now(), created_seq: 1,
              from_kind: "pai", to_kind: "device", status: status, description: task, need_callback: true, title: task)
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
    func previewLoginExpired(nodeID: String, engine: String) -> Bool {
        #if DEBUG
        let args = ProcessInfo.processInfo.arguments
        guard preview, storage.isIsolated, args.contains("--ui-testing-fresh") else { return false }
        if args.contains("--preview-login-expired") { return true }
        if args.contains("--preview-login-success"),
           let i = workspace.nodes.firstIndex(where: { $0.id == nodeID }),
           let j = workspace.nodes[i].agent_probes?.firstIndex(where: { $0.engine == engine }) {
            workspace.nodes[i].agent_probes?[j].status = "ready"
        }
        #endif
        return false
    }

    func startPreview(includeWorkerDecisions: Bool = false, includeActiveWorkers: Bool = false, includeCollaborations: Bool = false, emptyPanels: Bool = false, includeChatQueue: Bool = false, includeFeedback: Bool = false, includeGlobalSearch: Bool = false, includeStage2: Bool = false) async {
        guard storage.isIsolated else { return }
        await perform {
            try await auth.clear()
            resetWorkspace()
            let source = PreviewRepository()
            endpoint = source
            source.seed(self, includeWorkerDecisions: includeWorkerDecisions, includeActiveWorkers: includeActiveWorkers, includeCollaborations: includeCollaborations, emptyPanels: emptyPanels, includeChatQueue: includeChatQueue, includeFeedback: includeFeedback, includeGlobalSearch: includeGlobalSearch, includeStage2: includeStage2)
            bindMedia()
        }
    }

    func previewMain(_ bot: String) -> Conversation {
        if let main = mainSession(bot) { return main }
        var main = Conversation(id: "preview-main-" + bot, botID: bot)
        main.user_id = workspace.account?.user_id
        main.is_main = true
        return main
    }

    func previewTopicPage(_ bot: String, status: String, offset: Int, limit: Int) -> TopicPage {
        var rows = conversations.filter {
            $0.botID == bot && $0.is_main != true && $0.connector_id == nil && $0.closed_at == nil &&
            ($0.topic_status ?? "active") == status
        }.sorted { $0.lastMessageDate > $1.lastMessageDate }
        for i in rows.indices {
            rows[i].is_main = false
            rows[i].user_id = workspace.account?.user_id
            rows[i].topic_status = status
        }
        return TopicPage(main_session: previewMain(bot), items: Array(rows.dropFirst(offset).prefix(limit)), has_more: rows.count > offset + limit)
    }

    func previewDestination(_ bot: String, _ id: String) -> Conversation? {
        previewTopicPage(bot, status: "active", offset: 0, limit: .max).items.first { $0.id == id }
    }

    func retireDestination(_ row: Conversation) {
        var connectors = memberConnectors(row.botID)
        for index in connectors.indices where connectors[index].default_topic_id == row.id {
            connectors[index].default_topic_id = ""
            connectors[index].topic_unavailable = true
        }
        replaceConnectors(connectors, for: row.botID)
    }

    func receivePreviewIM(botID: String, connectorID: String, externalChat: String, senderID: String, text: String) -> String? {
        guard preview, !externalChat.isEmpty, !text.isEmpty,
              let row = memberConnectors(botID).first(where: { $0.id == connectorID && $0.enabled && $0.configured && $0.kind != .webhook })
        else { return nil }
        let allowed = row.config.allowed_senders ?? []
        guard allowed.isEmpty || allowed.contains(senderID) else { return nil }
        var chat = previewDestination(botID, row.default_topic_id ?? "") ?? previewMain(botID)
        var incoming = ChatMessage(user: true, content: text)
        incoming.source = .init(kind: "admission", channel: row.kind.rawValue)
        chat.messages.append(incoming)
        chat.last_message_at = Conversation.now()
        chat.last_message_preview = text
        chat.unread_count = activeConversation != chat.id ? chat.unread_count + 1 : 0
        conversations.upsert(chat)
        return chat.id
    }
}

extension PreviewRepository {
    fileprivate func seed(_ state: AppState, includeWorkerDecisions: Bool, includeActiveWorkers: Bool, includeCollaborations: Bool, emptyPanels: Bool, includeChatQueue: Bool, includeFeedback: Bool, includeGlobalSearch: Bool, includeStage2: Bool) {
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
        let previewArgs = ProcessInfo.processInfo.arguments
        if previewArgs.contains("--preview-managed-codex"), let i = initialWorkspace.nodes.firstIndex(where: { $0.id == "preview-mac" }) {
            initialWorkspace.nodes[i].agent_probes = [.init(managed: true, latest_version: "2.2.0", engine: "codex",
                                                            found: true, runnable: true, status: "update_available", version: "2.1.0")]
            if previewArgs.contains("--preview-managed-claude") {
                initialWorkspace.nodes[i].agent_probes?.append(.init(managed: true, engine: "claude", found: true, runnable: false, status: "needs_login"))
            }
        }
        if previewArgs.contains("--preview-avatar-layers") {
            for (index, id) in zip(initialWorkspace.bots.indices.dropFirst(), ["cloudlet", "scallop", "wisp"]) {
                initialWorkspace.bots[index].avatar = "mascot:" + id
            }
            initialWorkspace.bots.append(Bot(id: "preview-design", name: state.preferences.text("设计助手", "Designer"), avatar: "mascot:crescent"))
        }
        if previewArgs.contains("--preview-profile") {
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
        if previewArgs.contains("--preview-no-devices") {
            initialWorkspace.nodes.removeAll()
        }
        #endif
        state.recommendedSkills = RecommendedSkill.preview(chinese: state.preferences.chinese)
        state.recommendedSkillsLoaded = true
        #if DEBUG
        if ProcessInfo.processInfo.arguments.contains("--preview-legacy-skills") {
            initialWorkspace.skills.append(.init(id: "preview-system", name: "internal-sample", builtin: true))
            initialWorkspace.botDetails["preview-bot", default: .init()].skills.insert("preview-system")
            initialWorkspace.skillContent["preview-system"] = "# Internal"
        }
        if ProcessInfo.processInfo.arguments.contains("--preview-empty-skills") {
            initialWorkspace.skills = initialWorkspace.skills.filter { !$0.isPersonal }
        }
        #endif
        for index in initialWorkspace.bots.indices {
            initialWorkspace.bots[index].host_node_id = initialWorkspace.bots[index].id == "preview-independent-manager" ? "preview-server" : "preview-mac"
        }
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
        if let owner = state.workspace.secretary, let i = state.workspace.bots.firstIndex(where: { $0.id == owner.id }) {
            let alerts = Connector(id: "preview-alerts", bot_id: owner.id, kind: .webhook,
                name: state.preferences.text("发布提醒", "Release alerts"), enabled: true, configured: true, status: "configured",
                config: .init(inbound_enabled: true, outbound_enabled: false, adapter: "github",
                              inbound_url: "https://preview.example.test/api/v1/webhooks/inbound/preview", inbound_secret_hint: "••••7e52"))
            state.workspace.bots[i].connectors = [alerts]
            #if DEBUG
            if previewArgs.contains("--preview-pai-info") {
                state.workspace.bots[i].summary = "你的默认派派与个人工作台总入口"
                if previewArgs.contains("--preview-empty-skills") { state.workspace.bots[i].connectors = [] }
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
            title: state.preferences.text("工作进度汇报", "Progress report"),
            lastMessageAt: ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(-48 * 3600))))
        #if DEBUG
        if includeFeedback || ProcessInfo.processInfo.arguments.contains("--preview-feedback") { seedFeedback(state) }
        if includeStage2 || ProcessInfo.processInfo.arguments.contains("--preview-stage2") { seedPreviewStage2(state) }
        if ProcessInfo.processInfo.arguments.contains("--preview-approvals"), let bot = state.workspace.bots.first {
            let title = state.preferences.text("检查构建", "Review build")
            var chat = Conversation(id: "approval-session", botID: bot.id, title: title, needsYou: true)
            chat.active_turn_id = "live"
            chat.status = "running"
            var task = WorkspaceTask(id: "personal", bot_id: bot.id, session_id: chat.id,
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
                var activity = TaskActivity(id: message.id, activity_type: "needs_you", status: "needs-you",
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
        if includeGlobalSearch || ProcessInfo.processInfo.arguments.contains("--preview-global-search") { seedPreviewGlobalSearch(state) }
        if includeCollaborations || ProcessInfo.processInfo.arguments.contains("--preview-collaborations") { seedPreviewCollaborations(state) }
        if includeWorkerDecisions || ProcessInfo.processInfo.arguments.contains("--preview-worker-decisions") {
            seedPreviewWorkerDecisions(state)
        }
        if includeActiveWorkers || ProcessInfo.processInfo.arguments.contains("--preview-active-workers") {
            seedPreviewActiveWorkers(state)
        }
        if state.storage.isIsolated, let reply = ProcessInfo.processInfo.environment["PREVIEW_CHAT_REPLY"] {
            var chat = state.previewMain("preview-bot")
            if previewArgs.contains("--preview-message-tasks") {
                let now = Conversation.now()
                var run = TaskActivity(id: "sample-run", activity_type: "device_run", status: "failed",
                                       bot_id: chat.botID, session_id: chat.id, node_name: "工作站", updated_at: now)
                run.channel_status = .disconnected
                state.workspace.tasks = [
                    WorkspaceTask(id: "sample-short", bot_id: chat.botID, session_id: chat.id,
                                  title: "核对页码", status: "todo", created_at: now, code: "T-031"),
                    WorkspaceTask(id: "sample-long", bot_id: chat.botID, session_id: chat.id,
                                  title: "校对春季图册的封面、目录与内页样张，确认印刷前最后一轮修订",
                                  description: (1...18).map { "第\($0)页　核对图注、页边距和跨页插画的位置。" }.joined(separator: "\n\n"),
                                  status: "doing", created_at: now, activities: [run], code: "T-032")
                ]
            }
            if let source = ProcessInfo.processInfo.environment["PREVIEW_CHAT_USER"] {
                let eight = "周一\n校对说明\n整理截图\n更新清单\n\n周二\n复现问题\n核对结果"
                var failed = ChatMessage(id: "nine", user: true, content: eight + "\n确认交付 🧭")
                failed.attachments = [Attachment(id: "file", filename: "Notes.txt", mime_type: "text/plain",
                                                 size_bytes: 32, kind: "file", content_url: "")]
                failed.status = "failed"
                var mine = ChatMessage(id: "mine", user: true, content: source)
                mine.reply_kind = "message"
                chat.messages = [ChatMessage(id: "eight", user: true, content: eight), failed, mine, ChatMessage(user: false, content: reply)]
                let now = Conversation.now()
                for i in chat.messages.indices { chat.messages[i].created_at = now }
            } else {
                chat.messages = [ChatMessage(user: true, content: "请核对 `CODE_1020` 的交付记录。"),
                                 ChatMessage(user: false, content: reply)]
            }
            if previewArgs.contains("--preview-message-tasks") {
                let history = (1...18).map { ChatMessage(user: false, content: "已校对第\($0)组样张。") }
                chat.messages = history + chat.messages + [
                    ChatMessage(user: true, content: "还有几张需要复核？"),
                    ChatMessage(user: false, content: "还剩封面和目录。")
                ]
            }
            state.conversations.upsert(chat)
            if previewArgs.contains("--preview-message-tasks") { state.setDraftText("草稿保留", sessionID: chat.id) }
        }
        if state.storage.isIsolated, let raw = ProcessInfo.processInfo.environment["PREVIEW_CHAT_MESSAGES"],
           let rows = try? JSONDecoder().decode([TranscriptRow].self, from: Data(raw.utf8)) {
            var chat = state.previewMain("preview-bot")
            chat.messages = rows.compactMap(\.message)
            state.conversations.upsert(chat)
        }
        if state.storage.isIsolated && previewArgs.contains("--preview-long-table") {
            var chat = state.previewMain("preview-bot")
            let rows = (1...12).map { index in
                let note = index == 3 ? "切换到窄屏后仍可横向滚动查看全部内容，并保留原始列顺序。" : "核对第 \(index) 项更新"
                return "| T-\(String(format: "%03d", index)) | \(index == 3 ? "待确认" : "通过") | 全端 | \(note) | 12 月 |"
            }
            chat.messages = [ChatMessage(user: false, content: (["| 编号 | 判定 | 涉及端 | 说明 | 计划 |", "| --- | --- | --- | --- | --- |"] + rows).joined(separator: "\n"))]
            state.conversations.upsert(chat)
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
            let stamp = Conversation.now()
            state.workspace.bots = Array(state.workspace.bots.prefix(3))
            state.conversations = [
                .init(id: "pattern-hello", botID: "preview-bot", title: t("你好", "Hello"), lastMessageAt: stamp),
                .init(id: "pattern-review", botID: "preview-bot", title: t("确认交付方案", "Confirm delivery plan"), needsYou: true, lastMessageAt: stamp),
                .init(id: "pattern-progress", botID: "preview-bot", title: t("整理本周工作进度", "Weekly update"), status: "running", lastMessageAt: stamp),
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
        if ProcessInfo.processInfo.arguments.contains("--preview-session-cache") {
            var main = state.previewMain("preview-bot")
            main.messages = try! JSONDecoder().decode([ChatMessage].self, from: Data(#"""
            [{"id":"draft","role":"user","content":"按这份设计，帮我做一个活动页。","status":"sent","attachments":[
              {"id":"photo","kind":"image","mime_type":"image/png","size_bytes":93216,"filename":"海报草图.png","cleared":true},
              {"id":"pdf","kind":"file","mime_type":"application/pdf","size_bytes":2621440,"filename":"春季发布会主视觉提案与渠道物料尺寸说明（校对版）.pdf","content_url":"/api/v1/attachments/pdf/content"}]},
             {"id":"web","role":"assistant","content":"活动页已经做好了，手机上也能预览。","status":"sent",
              "resource_card":{"id":"web","schema":1,"rev":2,"title":"活动页","kind":"artifact","status":"cleared",
              "versions":[{"version":1,"name":"活动页.html","mime_type":"text/html","size_bytes":1234}]}},
             {"id":"script","role":"assistant","content":"生成页面用的脚本也放在这里。","status":"sent",
              "resource_card":{"id":"script","schema":1,"rev":2,"title":"脚本","kind":"files",
              "items":[{"id":"code","name":"build-page.py","mime_type":"text/plain","size_bytes":28,"node_id":"pc","device_name":"电脑","status":"cleared"}]}}]
            """#.utf8))
            let sample = UIGraphicsImageRenderer(size: CGSize(width: 320, height: 144)).pngData { context in
                UIColor.systemIndigo.setFill()
                context.fill(CGRect(x: 0, y: 0, width: 320, height: 144))
                ("早春 · 沿河散步" as NSString).draw(at: CGPoint(x: 28, y: 52),
                    withAttributes: [.font: UIFont.systemFont(ofSize: 25, weight: .medium), .foregroundColor: UIColor.white])
            }
            previewAttachmentBytes["before"] = sample
            var picture = ChatMessage(user: true, content: "看看这张海报。")
            picture.position = 7
            picture.attachments = [Attachment(id: "before", filename: "早春.png", mime_type: "image/png", size_bytes: Int64(sample.count),
                                                kind: "image", content_url: "/api/v1/attachments/before/content")]
            main.revision = 7
            main.messages.append(picture)
            state.conversations.upsert(main)
            if let i = state.conversations.firstIndex(where: { $0.id == "pattern-read" }) {
                state.conversations[i].messages = main.messages
            }
        }
        if ProcessInfo.processInfo.arguments.contains("--preview-topic-navigation") {
            for (offset, i) in state.conversations.indices.enumerated() {
                state.conversations[i].user_id = initialWorkspace.account?.user_id
                state.conversations[i].last_message_at = ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(-Double(offset) * 60))
            }
            if let i = state.conversations.firstIndex(where: { $0.id == "pattern-read" }) {
                state.conversations[i].title = state.preferences.text("同步本周各端品牌名称、入口调整和验收结论", "Review weekly branding updates and release acceptance notes")
            }
            if let i = state.conversations.firstIndex(where: { $0.id == "pattern-unread" }) {
                let item = state.preferences.text("评审记录", "Review notes")
                state.conversations[i].messages = [.init(user: false, content: (1...60).map { "- \(item) \($0)" }.joined(separator: "\n"))]
            }
            state.setDraftText("Draft", sessionID: "pattern-unread")
            state.setDraftText("Draft", sessionID: "pattern-manager-read")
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
                state.conversations[index].messages = [.init(user: true, content: state.preferences.text("请整理工作进度。", "Summarize the progress."))]
                if ProcessInfo.processInfo.arguments.contains("--preview-attachment") {
                    let data = Data("Release notes".utf8)
                    let file = Attachment(id: "preview-file", filename: "Release notes.txt", mime_type: "text/plain",
                                          size_bytes: Int64(data.count), kind: "file", content_url: "")
                    previewAttachmentBytes[file.id] = data
                    state.conversations[index].messages[0].attachments = [file]
                }
                if ProcessInfo.processInfo.arguments.contains("--preview-images") {
                    let images = [UIColor.systemTeal, .systemOrange, .systemIndigo, .systemGreen].enumerated().map { offset, color in
                        let n = offset + 1
                        let size = n == 2 ? CGSize(width: 88, height: 320) : CGSize(width: 320, height: 88)
                        let data = UIGraphicsImageRenderer(size: size).pngData { context in
                            color.setFill()
                            context.fill(CGRect(origin: .zero, size: size))
                        }
                        let id = "photo-\(n)"
                        previewAttachmentBytes[id] = data
                        return Attachment(id: id, filename: id + ".png", mime_type: "image/png",
                                          size_bytes: Int64(data.count), kind: "image", content_url: "/api/v1/attachments/\(id)/content")
                    }
                    state.conversations[index].messages[0].attachments = [images[0]]
                    var pair = ChatMessage(user: true, content: "Pair")
                    pair.attachments = Array(images[1...2])
                    var reply = ChatMessage(user: false, content: "Reply image")
                    if ProcessInfo.processInfo.arguments.contains("--preview-markdown-image") {
                        reply.content = "Before ![QA sample](/api/v1/attachments/photo-3/content) after"
                    } else { reply.attachments = [images[3]] }
                    state.conversations[index].messages += [pair, reply]
                    previewChatTasks["preview-recent"] = Task { [weak state] in
                        for await _ in NotificationCenter.default.notifications(named: UIApplication.willEnterForegroundNotification) {
                            guard let state, let row = state.conversations.firstIndex(where: { $0.id == "preview-recent" }) else { return }
                            state.conversations[row].messages[1].content = "Updated pair"
                            return
                        }
                    }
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
        if state.storage.isIsolated && ProcessInfo.processInfo.arguments.contains("--preview-empty-workspace") {
            state.workspace = Workspace(account: state.workspace.account)
            state.conversations = []
        } else if emptyPanels || ProcessInfo.processInfo.arguments.contains("--preview-empty-panels") {
            state.workspace.bots = Array(state.workspace.bots.prefix(1))
            state.workspace.skills = []
            state.workspace.nodes = []
            state.workspace.schedules = []
            state.workspace.botDetails = [:]
            state.recommendedSkills = []
            state.conversations = []
        }
        for index in state.conversations.indices where state.conversations[index].hasHistory {
            state.conversations[index].chatEngine = "codex"
        }
        state.ensureConversations()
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
        history += [
            WorkspaceTask(id: "preview-search-task", bot_id: closed.botID, session_id: closed.id,
                          title: closed.title, description: keyword, status: "done", updated_at: now, code: "T-009"),
            WorkspaceTask(id: "preview-canceled", title: keyword, status: "canceled", updated_at: old, code: "T-10001")
        ]
    }

    private func seedFeedback(_ state: AppState) {
        guard let bot = state.workspace.bots.first(where: { $0.id == "preview-independent-manager" }),
              let sender = state.workspace.bots.first(where: { $0.id == "preview-manager" }) else { return }
        let p = state.preferences
        let running = Worker(id: "feedback-themes", bot_id: bot.id, task: p.text("归纳访谈主题", "Group interview themes"),
                             status: "running", node_id: "preview-mac", engine: "codex", log_summary: "", session_id: "feedback-research")
        var researchChat = Conversation(id: "feedback-research", botID: bot.id, title: running.task, status: "running")
        var researchRequest = ChatMessage(id: "feedback-request", user: true, content: running.task)
        researchRequest.task_card = .previewDevice(running.id, task: running.task, status: running.status)
        researchChat.messages = [researchRequest]
        state.workspace.workers.append(running)
        let review = (id: "feedback-review", title: p.text("确认回访名单", "Review the follow-up list"),
                      description: p.text("选出下轮访谈要联系的客户。", "Choose customers for the next round of interviews."), status: "waiting_user")
        var reviewChat = Conversation(id: "feedback-review-chat", botID: bot.id, title: review.title, needsYou: true)
        var confirmation = ChatMessage(id: "review-candidates", user: false, content: "")
        confirmation.question_card = .init(kind: "worker-decision", title: review.title, name: "", description: review.description,
            fields: [], worker_decision: .init(worker_id: review.id, question_id: "follow-up-list", kind: "decision",
                title: review.title, summary: review.description, options: [], allow_custom_input: true))
        confirmation.question_card?.task_id = "follow-up-list"
        confirmation.question_card?.activity_id = confirmation.id
        state.workspace.tasks.append(.init(id: "follow-up-list", bot_id: bot.id, session_id: reviewChat.id,
                                           title: review.title, status: "needs-you", code: "T-010"))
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
        let managerName = state.workspace.bots.first(where: { $0.id == "preview-manager" })?.displayName(chinese: p.chinese) ?? t("交付助手", "Delivery assistant")
        let ellaName = state.workspace.bots.first(where: { $0.id == "preview-bot" })?.displayName(chinese: p.chinese) ?? t("艾拉", "Ella")
        let macNode = state.workspace.nodes.first(where: { $0.id == "preview-mac" })
        let macAlias = macNode?.displayName ?? "Studio Workspace"
        let macName = macNode?.name ?? "Mac Studio"
        let sharedSessionID = "session-workspace-stage2"
        let sharedTitle = t("发布与配置", "Release & configuration")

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

        var runActivity = TaskActivity(
            id: "worker-stage2-run", activity_type: "device_run", status: "running",
            summary: t("检查导航和响应式布局", "Review navigation and responsive layouts"),
            task_id: "task-preview-release",
            bot_id: botID, session_id: sharedSessionID,
            node_id: "preview-mac", node_name: macName, node_alias: macAlias, updated_at: at
        )
        runActivity.message_id = "workspace-stage2-request"
        runActivity.action_title = runActivity.summary
        let collabActivity = TaskActivity(
            id: "activity-stage2-review", activity_type: "collaboration", status: "running",
            summary: t("正在复核交付范围", "Reviewing release scope"),
            task_id: "task-preview-release",
            bot_id: botID, session_id: sharedSessionID,
            target_bot_id: "preview-manager", target_bot_name: managerName, updated_at: at
        )
        var needsYouActivity = TaskActivity(
            id: "workspace-stage2-update", activity_type: "needs_you", status: "needs-you",
            summary: "", task_id: "task-preview-config",
            bot_id: botID, session_id: sharedSessionID, updated_at: at
        )

        needsYouActivity.activity_id = needsYouActivity.id
        needsYouActivity.decision_kind = "workspace-action"
        let tasks: [WorkspaceTask] = [
            WorkspaceTask(id: "task-preview-release",
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("发布前界面验收", "Release UI review"),
                        summary: t("已完成主要页面检查，正在验证深浅主题。", "Main screens reviewed; checking both themes."),
                        status: "doing", created_at: at, updated_at: at,
                        activities: [runActivity, collabActivity], code: "T-001"),
            WorkspaceTask(id: "task-preview-config",
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("更新共享文档技能", "Update shared writing skill"),
                        summary: t("等待主人确认技能变更。", "Waiting for approval of skill changes."),
                        status: "needs-you", created_at: at, updated_at: at,
                        activities: [needsYouActivity], code: "T-002"),
            WorkspaceTask(id: "task-preview-docs",
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("整理上线清单", "Prepare rollout checklist"),
                        summary: t("汇总界面验收结果。", "Collect UI review results."),
                        status: "todo", created_at: at, updated_at: at, code: "T-003"),
            WorkspaceTask(id: "task-preview-plan",
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("安排发布演练", "Plan release test"), status: "planned", created_at: at, updated_at: at, code: "T-006"),
            WorkspaceTask(id: "task-preview-api",
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("核对任务接口", "Review task endpoints"),
                        summary: t("等待接口验收资料。", "Waiting for API acceptance notes."),
                        status: "blocked", created_at: at, updated_at: at, code: "T-004"),
            WorkspaceTask(id: "task-preview-notes",
                        bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
                        title: t("准备变更说明", "Draft change notes"), status: "planned", created_at: at, updated_at: at, code: "T-007")
        ]

        let historyTask = WorkspaceTask(
            id: "task-preview-history",
            bot_id: botID, bot_name: botName, session_id: sharedSessionID, session_title: sharedTitle,
            title: t("完成任务接口接入", "Connect task endpoints"),
            summary: t("接口和数据契约已验证。", "API and data contracts verified."),
            status: "done", created_at: at, updated_at: at, closed_at: at, code: "T-005"
        )
        history.append(historyTask)
        state.workspace.tasks = tasks
        if ProcessInfo.processInfo.arguments.contains("--preview-task-tabs") {
            state.workspace.tasks[0].title = t("复核 Android 端新建派派流程，检查手机和平板上的登录、模型选择、权限提示、失败重试与深浅色布局，并整理验收结果。", "Review Android onboarding, model selection, permissions, retries and themes on phones and tablets.")
            state.workspace.tasks.insert(WorkspaceTask(id: "personal", title: "确认本周会议安排", status: "needs-you", code: "T-008"), at: 0)
        }

        // Running worker linked to task-preview-release (and running on preview-codex -> triggers 409 ACTIVE_WORKERS_EXIST for disable_device_agent!)
        let stage2Worker = Worker(task_id: runActivity.task_id, id: runActivity.id, bot_id: botID, task: tasks[0].title,
                                  status: "running", node_id: "preview-mac", engine: "codex",
                                  log_summary: runActivity.summary, session_id: sharedSessionID,
                                  started_at: Date.now.addingTimeInterval(-83).ISO8601Format())
        state.workspace.workers.upsert(stage2Worker)

        let reviewCollab = BotCollaboration(
            id: collabActivity.id, kind: "ask", from_bot_id: botID, to_bot_id: "preview-manager",
            origin_session_id: sharedSessionID, target_session_id: "session-stage2-collab-review",
            title: t("复核交付范围", "Review release scope"), status: "running",
            progress_note: collabActivity.summary
        )
        let summaryCollab = BotCollaboration(
            id: "activity-stage2-unlinked", kind: "delegate", from_bot_id: botID, to_bot_id: "preview-independent-manager",
            origin_session_id: sharedSessionID, target_session_id: "session-stage2-collab-summary",
            title: t("准备发布摘要", "Preparing release summary"), status: "queued"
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
        reqMsg.task_card?.activity_id = runActivity.id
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
        let ella = Bot(id: "preview-bot", name: "艾拉", kind: .secretary, avatar: SoftAvatarCatalog.ellaID)
        let dev = Bot(id: "preview-member", name: t("开发派派", "Dev Pai"), avatar: "mascot:dino")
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
        run.id = "run"; run.activity_id = run.id; run.to_kind = "device"; run.to_bot_id = nil; run.to_name = "MacBook Pro"
        run.title = t("整理本周发布资料，复核各端安装包版本和更新说明并汇总测试结果", "Review release notes, compare desktop and mobile builds and summarize test results")
        run.description = t("正在核对更新记录，检查各端发布说明。", "Checking the release history and comparing versions.")
        var reply = run
        reply.id = "update"; reply.activity_id = "receipt"; reply.kind = "receipt"; reply.from_kind = "device"; reply.from_name = run.to_name
        reply.to_kind = "pai"; reply.to_bot_id = ella.id; reply.to_name = ella.name; reply.outcome = "done"
        reply.receipt_source = "reply"
        reply.reply_to_message_id = run.id
        reply.task_id = "past"
        reply.task_code = "T-138"
        history.append(WorkspaceTask(id: "past", bot_id: ella.id, title: "校对下载地址", status: "done",
                                     created_at: now, updated_at: now, activities: [TaskActivity(id: "receipt", activity_type: "receipt", status: "done", summary: "已归档", updated_at: now)], code: "T-138"))
        reply.description = "发布资料已归档，版本和下载地址均已核对。"
        var original = Conversation(id: "outgoing", botID: ella.id, title: "发布准备")
        var received = Conversation(id: "incoming", botID: dev.id, title: title)
        func message(_ card: HandoffCard) -> ChatMessage {
            var row = ChatMessage(id: card.id, user: false, content: "")
            row.task_card = card
            return row
        }
        var peerReply = reply
        run.model = "gpt-6.3-astra"; run.thinking = "max"
        reply.model = run.model; reply.thinking = run.thinking
        peerReply.id = "peer-update"; peerReply.activity_id = nil; peerReply.from_name = dev.name; peerReply.from_bot_id = dev.id
        peerReply.from_kind = "pai"; peerReply.title = title; peerReply.outcome = "failed"
        peerReply.reply_to_message_id = send.id
        peerReply.description = "没有访问权限"
        original.messages = [message(run), message(send), message(reply), message(peerReply)]
        send.id = "receive"
        send.activity_id = send.id
        send.attachments = [.init(kind: "file", ref: "alias", display_name: "draft.png", size: 128, managed_copy: true)]
        received.messages = [message(send)]
        state.conversations = [original, received]
        state.workspace.workers = [.init(id: run.id, bot_id: ella.id, task: run.title ?? "", status: run.status,
                                         node_id: "preview-mac", engine: "codex", log_summary: run.description, session_id: original.id)]
        var activity = TaskActivity(id: send.id, activity_type: "collaboration", status: "running", summary: summary,
                                       bot_id: dev.id, session_id: received.id, target_bot_name: ella.name, updated_at: now)
        activity.message_id = send.id
        activity.action_title = title
        state.workspace.tasks = [WorkspaceTask(id: "release", bot_id: dev.id, session_id: received.id,
                                             title: title, status: "doing", created_at: now, updated_at: now, activities: [activity, TaskActivity(id: run.id, activity_type: "device_run", status: run.status, summary: run.description, updated_at: now)], code: "T-137")]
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
                if scene == "multi" {
                    for i in 2...4 {
                        queued.id = "queued-\(i)"
                        queued.content = "补充第\(i)项说明"
                        chat.messages.append(queued)
                    }
                }
            }
            if scene == "device" || scene == "multi" {
                let worker = SessionWorker(id: "work-" + id, status: "running", summary: "正在生成任务结果")
                var card = ChatMessage(id: worker.id, user: false, content: "")
                card.task_card = .previewDevice(worker.id, task: "整理发布资料", status: worker.status)
                chat.messages.append(card)
                state.workspace.workers.append(.init(id: worker.id, bot_id: bot.id, task: "整理发布资料", status: "running",
                    node_id: "preview-mac", engine: "codex", log_summary: "正在生成任务结果", session_id: id,
                    started_at: Date.now.addingTimeInterval(-83).ISO8601Format()))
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
        var request = ChatMessage(id: "request", user: true, content: p.text("整理会议纪要和工作进展。", "Summarize the meeting and progress."))
        request.turn_id = "dispatch"
        chat.messages = [request]
        for (status, task) in [("succeeded", p.text("整理会议纪要", "Meeting notes")),
                               ("running", p.text("汇总工作进展", "Progress"))] {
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
                  title: p.text("需要访问工作文件", "File access needed"),
                  summary: p.text("此任务需要读取工作报告，请确认是否继续。", "This task needs to read the report. Confirm whether to continue."),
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
        if let server = state.workspace.nodes.firstIndex(where: { $0.id == "preview-server" }) {
            state.workspace.nodes[server].online = true
        }
        var conversation = Conversation(id: "preview-active-workers", botID: bot.id,
                                        title: p.text("任务进度", "Task progress"), status: "running")
        for (status, task) in [("queued", p.text("整理会议纪要", "Organize meeting notes")),
                               ("running", p.text("汇总工作进展", "Summarize progress"))] {
            let id = "preview-worker-" + status
            var message = ChatMessage(user: false, content: "")
            let node = status == "queued" ? "preview-server" : "preview-mac"
            let body = ProcessInfo.processInfo.environment["PREVIEW_WORKER_BODY"] ?? task
            message.task_card = .previewDevice(id, task: body, status: status)
            message.task_card?.to_name = state.workspace.nodes.first { $0.id == node }?.displayName
            conversation.messages.append(message)
            state.workspace.workers.append(.init(id: id, bot_id: bot.id, task: body, status: status,
                node_id: node, engine: "codex", log_summary: "", session_id: conversation.id,
                started_at: status == "running" ? Date.now.addingTimeInterval(-88).ISO8601Format() : nil))
        }
        conversation.runtime_activity = RuntimeActivity(running: true, active_turn: false, running_workers: 2,
            active_collaborations: 0, pending_receipts: 0, queued_messages: 0)
        conversation.messages.append(.init(user: false, content: p.text("我会跟进这两项任务的进展。", "I'll follow up on both tasks.")))
        if ProcessInfo.processInfo.arguments.contains("--preview-timestamps") {
            let first = ChatMessage(id: "request", user: true, content: p.text("请整理会议纪要。", "Organize the meeting notes."))
            let reply = ChatMessage(id: "reply", user: false, content: p.text("好的，我会列出待办事项。", "I’ll list the action items."))
            let next = ChatMessage(id: "follow-up", user: true, content: p.text("再汇总工作进展。", "Summarize progress too."))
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
        let main = ProcessInfo.processInfo.arguments.contains("--preview-resize-main")
        var session = main ? state.previewMain(bot.id) : Conversation(id: "preview-stream-resize", botID: bot.id, title: "Release review")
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
        if ProcessInfo.processInfo.arguments.contains("--preview-stream-images") {
            let size = CGSize(width: 240, height: 320)
            for index in 1...3 {
                var request = ChatMessage(user: true, content: "Review image set \(index)")
                request.attachments = (1...2).map { number in
                    let id = "review-\(index)-\(number)"
                    let data = UIGraphicsImageRenderer(size: size).pngData { context in
                        (number == 1 ? UIColor.systemTeal : .systemIndigo).setFill()
                        context.fill(CGRect(origin: .zero, size: size))
                    }
                    previewAttachmentBytes[id] = data
                    return Attachment(id: id, filename: id + ".png", mime_type: "image/png",
                                      size_bytes: Int64(data.count), kind: "image", content_url: "")
                }
                session.messages.append(request)
            }
        }
        state.conversations.upsert(session)
    }
    #endif
}
