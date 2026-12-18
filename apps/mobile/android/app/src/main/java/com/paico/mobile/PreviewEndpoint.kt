package com.paico.mobile

import com.google.gson.JsonObject
import java.net.URLDecoder
import java.time.Instant
import java.time.ZoneId
import java.util.UUID
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** In-memory preview endpoint. It never contacts a gateway or executes a task. */
class PreviewEndpoint(private val english: Boolean, private val storageBaseline: Long = 120L * 1024 * 1024,
                      private val chatDelayMillis: Long = 4_000, cloudMode: CloudPreviewMode? = null,
                      expireNextLogin: Boolean = false, previewAgentCount: Int = CloudEngine.standard.size) : Endpoint {
    internal var beforeCloudSave: (suspend () -> Unit)? = null
    private val cloud = cloudMode?.let { PreviewCloud(it, expireNextLogin, previewAgentCount) }
    private fun t(zh: String, en: String) = if (english) en else zh
    private fun gib(value: Long) = value * 1024 * 1024 * 1024
    private fun resetIn(hours: Long, minutes: Long = 0) =
        Instant.now().plusSeconds(hours * 3600 + minutes * 60).toString()
    private val agents = mutableListOf(
        Node("cloud", t("派派引擎", "Pai Engine"), true, listOf("codex", "agy"), owned = true, default_worker_engine = "codex", storage_used_bytes = storageBaseline, storage_quota_bytes = gib(5),
            tools = listOf(DeviceTool.preview(DeviceTool.State.LoggedIn)),
            metrics = NodeMetrics(cpu_percent = 18.0, disk_used_bytes = gib(86), disk_total_bytes = gib(117), scope = "shared"),
            agents = listOf(NodeAgent("cloud-codex", "codex", "Codex", ready = true,
                quota = AgentQuota(scope = "shared", windows = listOf(QuotaWindow("7天窗口", 10.0, resetIn(120))))),
                NodeAgent("cloud-agy", "agy", "Agy", ready = true, quota = AgentQuota(scope = "shared", windows = listOf(
                    QuotaWindow("7天窗口", 11.0, resetIn(152), "Gemini Models"),
                    QuotaWindow("5小时窗口", 4.0, resetIn(3, 25), "Gemini Models"),
                    QuotaWindow("7天窗口", 0.0, resetIn(150), "Claude and GPT models"),
                    QuotaWindow("5小时窗口", 0.0, group = "Claude and GPT models"))))),
            agent_probes = listOf(chatCodexProbe(), AgentProbe("agy", true, true, models = listOf(
                ModelCapability("gemini-3", is_default = true, supported_thinking_levels = listOf("low", "high"), default_thinking = "high"),
                ModelCapability("claude-sonnet-4.6", supported_thinking_levels = listOf("medium", "high"), default_thinking = "medium")),
                default_model = "gemini-3", default_thinking = "high"))),
        Node("demo-mac", "Mac Studio", true, listOf("codex"), "desktop", true, true, true, true, owned = true, default_worker_engine = "codex",
            osVersion = "macOS 15.4", tools = listOf(DeviceTool.preview(DeviceTool.State.LoggedOut)),
            metrics = NodeMetrics(cpu_percent = 18.0, disk_used_bytes = gib(86), disk_total_bytes = gib(117), memory_used_bytes = gib(16), memory_total_bytes = gib(32), scope = "user"),
            agents = listOf(NodeAgent("codex", "codex", "Codex", ready = true, quota = AgentQuota(scope = "user", label = "Codex",
                    windows = listOf(QuotaWindow("5小时窗口", 22.0, resetIn(3)), QuotaWindow("7天窗口", 54.0, resetIn(113))))),
                NodeAgent("agy", "agy", "Agy · Research and Development Assistant for Cross-platform Product Engineering and Testing",
                    auth_status = "unauthenticated", quota = AgentQuota(scope = "user", windows = listOf(
                        QuotaWindow("7天窗口", 11.0, resetIn(152), "Gemini Models"),
                        QuotaWindow("5小时窗口", 4.0, resetIn(3, 25), "Gemini Models"),
                        QuotaWindow("7天窗口", 0.0, resetIn(150), "Claude and GPT models"),
                        QuotaWindow("5小时窗口", 0.0, group = "Claude and GPT models"))))),
            agent_probes = listOf(
                AgentProbe("codex", true, true, models = listOf(
                    ModelCapability("gpt-5.4", is_default = true, supported_thinking_levels = listOf("low", "medium", "high", "xhigh"), default_thinking = "medium"),
                    ModelCapability("gpt-5.4-mini", supported_thinking_levels = listOf("low", "medium"), default_thinking = "low")),
                    default_model = "gpt-5.4", default_thinking = "medium"),
                AgentProbe("agy", true, true, models = listOf(ModelCapability("gemini-3", is_default = true,
                    supported_thinking_levels = listOf("low", "high"), default_thinking = "high")), default_model = "gemini-3"),
                AgentProbe("claude", true, false, status = "unavailable"),
                AgentProbe("gemini", false, false, status = "not_installed"),
                AgentProbe("zcode", false, false, status = "not_installed")) + CloudEngine.standard.mapNotNull { engine ->
                engine.previewNativeModel?.let { model ->
                    AgentProbe(engine.wire, true, true, models = listOf(ModelCapability(model, is_default = true)), default_model = model)
                }
            }),
        Node("demo-no-cli", t("备用电脑", "Spare computer"), true, emptyList(), "desktop", supports_agents = true, owned = true,
            tools = listOf(DeviceTool.preview(DeviceTool.State.NotInstalled))),
        Node("demo-linux", "Linux", false, listOf("codex"), "server", true, true, true, owned = true,
            osVersion = "Ubuntu 24.04 LTS", tools = listOf(DeviceTool.preview(DeviceTool.State.NotInstalled)), metrics = NodeMetrics(cpu_percent = 85.0, gpu_percent = 42.0, gpu_name = "NVIDIA GPU",
                disk_used_bytes = gib(90), disk_total_bytes = gib(100), scope = "user"),
            agent_probes = listOf(AgentProbe("codex", true, true), AgentProbe("claude", true, false, status = "unavailable"))),
        Node("demo-ios", "iPhone 16 Pro Max · Personal Development Device", true, emptyList(), "ios", supports_file_transfer = true, owned = true, osVersion = "iOS 18.4", alias = "Personal iPhone"),
        Node("browser-preview", "Safari · iPad", true, emptyList(), "browser", owned = true, ephemeral = true, osVersion = "iPadOS · Safari"))
    private val data = mutableMapOf<String, MutableList<JsonObject>>()
    private val toolPreview = PreviewDeviceTools({ id -> agents.firstOrNull { it.node_id == id } }) { id, tools ->
        val index = agents.indexOfFirst { it.node_id == id }
        if (index >= 0) agents[index] = agents[index].copy(tools = tools)
    }
    internal val deviceToolsClient = object : DeviceToolsClient {
        override suspend fun request(route: DeviceToolsRoute, node: String): JsonObject = synchronized(this@PreviewEndpoint) {
            toolPreview.request(route, node)
        }
        override fun authorizePreview(session: String) = toolPreview.authorize(session)
    }
    private val resetCards = mutableMapOf<Pair<String, String>, List<CodexResetCredit>>()
    private val resetAttempts = mutableMapOf<Triple<String, String, String>, com.google.gson.JsonElement>()
    private fun resetCredits(node: String, agentId: String, method: String, operation: String?, input: JsonObject): com.google.gson.JsonElement = synchronized(this) {
        val index = agents.indexOfFirst { it.node_id == node }
        if (index < 0) throw ApiFailure(404)
        val n = agents[index]
        val agent = n.agents.firstOrNull { it.id == agentId && it.engine == "codex" && it.enabled } ?: throw ApiFailure(409, json("code" to "CODEX_RESET_UNAVAILABLE"))
        val key = node to agentId
        var cards = resetCards.getOrPut(key) {
            val now = Instant.now().epochSecond
            (1..2).map { CodexResetCredit("preview-card-$it", null, null, "available", "codexRateLimits", now - it * 86400, now + (30 + it) * 86400) }
        }
        var quota = agent.quota
        fun summary() = json("available_count" to cards.count { it.available }, "credits" to cards, "quota" to quota)
        if (method == "GET" && operation == null) return@synchronized summary()
        if (method != "POST" || operation != "consume") throw ApiFailure(405)
        val attempt = Triple(node, agentId, input.str("idempotency_key").ifBlank { UUID.randomUUID().toString() })
        resetAttempts[attempt]?.let { return@synchronized it }
        val selected = input.str("credit_id").takeIf { it.isNotBlank() }?.let { id -> cards.find { it.id == id } }
            ?: if (input.str("credit_id").isBlank()) cards.find { it.available } else null
        val outcome = when {
            selected?.status == "redeemed" -> "alreadyRedeemed"
            selected == null || !selected.available -> "noCredit"
            quota?.windows?.let { it.isNotEmpty() && it.all { w -> w.used_percent == 0.0 } } == true -> "nothingToReset"
            else -> {
                cards = cards.map { if (it.id == selected.id) it.copy(status = "redeemed") else it }
                resetCards[key] = cards
                quota = AgentQuota(scope = if (n.isCloud) "shared" else "user",
                    windows = (quota?.windows ?: listOf(QuotaWindow("5小时窗口", 0.0), QuotaWindow("7天窗口", 0.0))).map { it.copy(used_percent = 0.0) },
                    updated_at = Instant.now().toString())
                agents[index] = n.copy(agents = n.agents.map { if (it.id == agentId) it.copy(quota = quota) else it })
                "reset"
            }
        }
        summary().apply { addProperty("outcome", outcome); resetAttempts[attempt] = this }
    }
    private val mounts = mutableMapOf("bot-1" to mutableSetOf("skill-1"))
    private val content = mutableMapOf("skill-1" to "# Review\n" + t("检查边界、验证结果并汇报。", "Check scope, validate results and report."))
    private val recommended = listOf(
        recommendation("paico-design", t("派派协作设计规范", "PaiCo Design"),
            t("统一深浅主题、紧凑布局与跨端界面体验。", "Consistent themes, compact layouts and cross-platform UI craft."),
            listOf("references/DESIGN.md", "references/cross-platform-craft.md"), listOf("design"), listOf("设计", "UI", "通用")),
        recommendation("okf-generate", "OKF Generate",
            t("创建、维护和验证结构化项目知识库。", "Create, maintain and validate a structured project knowledge base."),
            listOf("references/schema.md"), listOf("developer"), listOf("文档", "开发", "通用")),
        recommendation("okf-consume", "OKF Consume",
            t("查询项目知识并追溯来源与可信度。", "Look up project knowledge with provenance and trust."),
            listOf("references/lookup.md"), listOf("general"), listOf("文档", "通用")),
        recommendation("okf-audit", "OKF Audit",
            t("核查文档与代码的一致性，清理过时信息。", "Check docs against code and remove stale information."),
            emptyList(), listOf("developer"), listOf("文档", "审查", "开发")),
        recommendation("ui-auto-test", t("UI 自动化测试", "UI Automation Testing"),
            t("隔离测试环境，自动回归并核对真实界面截图。", "Run isolated UI regressions and review real screenshots."),
            listOf("references/platform-playbooks.md"), listOf("qa"), listOf("测试", "自动化", "UI")),
        recommendation("flow-closure-audit", t("业务闭环审计", "Flow Closure Audit"),
            t("逐页验证跨端业务流程和反馈闭环。", "Verify end-to-end workflows and feedback across platforms."),
            emptyList(), listOf("qa"), listOf("测试", "审查", "通用"))
    )
    private fun recommendation(slug: String, name: String, description: String, files: List<String>, roles: List<String>, tags: List<String>) =
        RecommendedSkill(id = slug, slug = slug, name = name, description = description,
            tags = tags, recommendedRoles = roles, contentHash = "preview-$slug",
            referenceCount = files.size, references = files.map { SkillReference(it, previewReferenceContent(it).toByteArray().size.toLong(), "preview") },
            content = "# ${t("实践指南", "Practice guide")}\n\n" + t("先确认目标和范围，再验证结果并汇报。", "Confirm the goal and scope, then validate and report the results."))

    private fun previewReferenceContent(file: String) = when (file.substringAfterLast('/')) {
        "DESIGN.md" -> t("## 视觉规范\n\n核对目标、范围与实际结果，记录验证依据。", "## Visual guidelines\n\nCheck goals, scope, and actual results. Record verification evidence.")
        else -> t("核对目标、范围与实际结果，记录验证依据。", "Check goals, scope, and actual results. Record verification evidence.")
    }

    private fun installedRecommendation(id: String) = list("skills").firstOrNull {
        it.str("builtin") != "true" && it.str("recommended_skill_id") == id
    }

    private fun recommendationRow(recommendation: RecommendedSkill, detail: Boolean): JsonObject {
        val installed = installedRecommendation(recommendation.id)
        return gson.toJsonTree(recommendation.copy(installed = installed != null, installedSkillId = installed?.str("id"))).asJsonObject.apply {
            if (!detail) remove("content")
        }
    }
    private data class Relation(val description: String, val updatedAt: String = Instant.now().toString())
    private val relations = mutableMapOf<String, MutableMap<String, Relation>>()
    private val projectNodes = mutableMapOf<String, MutableMap<String, String>>()
    private val projectTasks = mutableListOf<ProjectTask>()
    private var taskCodeSequence = 10
    private val independentActivities = mutableListOf<ProjectActivity>()
    private val collaborations = mutableListOf<BotCollaboration>()
    private val taskWorkerMap = mutableMapOf<String, MutableSet<String>>()
    private data class StoredAttachment(val metadata: JsonObject, val bot: String, val session: String,
                                        val bytes: ByteArray, var messageId: String? = null)
    private val attachments = mutableMapOf<String, StoredAttachment>()
    private val uploadKeys = mutableMapOf<Pair<String, String>, String>()
    private var previewProfile = UserProfile(user_id = "preview")
    private val previewAvatars = mutableMapOf<String, ByteArray>()
    private var projectSequence = 3
    private var groupSequence = 1
    private fun old(hours: Long) = Instant.now().minusSeconds(hours * 3600).toString()
    private val scheduleLimits = ScheduleLimits()
    private fun nextDailyRun(): String {
        val now = Instant.now().atZone(ZoneId.of("Asia/Shanghai"))
        val today = now.toLocalDate().atTime(9, 0).atZone(now.zone)
        return (if (today.isAfter(now)) today else today.plusDays(1)).toInstant().toString()
    }
    private fun list(key: String) = data.getOrPut(key) { mutableListOf() }
    private fun seed(key: String, vararg rows: Any) { list(key).addAll(rows.map { gson.toJsonTree(it).asJsonObject }) }
    private fun member(id: String, name: String, summary: String, secretary: Boolean = false) =
        json("id" to id, "name" to name, "summary" to summary, "kind" to if (secretary) "secretary" else "project",
            "is_protected" to secretary, "role_kind" to if (secretary) "secretary" else "member",
            "project_id" to null, "group_id" to null, "avatar" to when (id) {
                "bot-1" -> "mascot:lion"
                "bot-2" -> "mascot:cat"
                "bot-3" -> "mascot:starling"
                else -> if (secretary) SoftAvatarCatalog.ELLA_ID else "mascot:cloudlet"
            })
    private fun project(id: String, code: String, name: String, description: String, group: String?, context: String, hours: Long) =
        json("id" to id, "code" to code, "name" to name, "description" to description, "group_id" to group,
            "context_note" to context, "created_at" to old(hours), "node_ids" to emptyList<String>())
    private fun group(id: String, code: String, name: String, description: String, context: String) =
        json("id" to id, "code" to code, "name" to name, "description" to description, "context_note" to context,
            "created_at" to old(12), "updated_at" to old(12))
    private fun relationCard(proposal: String, existing: JsonObject?, action: String = "link_existing",
                             name: String = "", description: String = "") = json(
        "kind" to "project-relation", "title" to t("确认项目关系", "Confirm project relationship"),
        "name" to (existing?.str("name") ?: name), "description" to description,
        "relation" to json("proposal_id" to proposal, "action" to action, "code" to existing?.str("code"),
            "existing_name" to existing?.str("name"), "name" to name, "relation_description" to description),
        "fields" to listOf(json("id" to "choice", "label" to t("项目关系", "Project relationship"), "mode" to "single",
            "options" to (when {
                action == "unlink" -> listOf("unlink" to t("解除关联", "Unlink"))
                existing != null -> listOf("link_existing" to t("关联已有项目", "Link existing project"),
                    "create_and_link" to t("新建并关联", "Create and link"))
                else -> listOf("create_and_link" to t("新建并关联", "Create and link"))
            } + ("skip" to t("暂不关联", "Skip"))).map { (id, label) -> json("id" to id, "label" to label) })))
    private var conversations = SessionBook()
    private val explicitShells = mutableSetOf<String>()
    private val intentFingerprints = mutableMapOf<Pair<String,String>, String>()
    private val lazyReceipts = mutableMapOf<Pair<String, String>, JsonObject>()
    private fun visibleSession(session: Conversation) = session.id !in explicitShells ||
        session.messages.isNotEmpty() || drafts(session.id).isNotEmpty() || session.lastMessageAt.isNotBlank()
    private fun visibleSessions() = conversations.sessions.filter(::visibleSession)
    private var uploadTarget = CLOUD_UPLOAD_TARGET
    private val cloudFiles = mutableMapOf<String, Long>()
    private val receivedFiles = mutableMapOf<String, MutableSet<String>>()
    init {
        seed("bots", member("secretary", "艾拉", t("协调工作与日程", "Coordinates work and schedules"), true),
            member("bot-1", t("项目协调员", "Project lead"), t("规划工作并检查交付", "Plans work and reviews delivery")),
            member("bot-2", t("开发助手", "Developer"), t("实现功能与修复问题", "Implements features and fixes issues")),
            member("bot-3", t("研究助手", "Researcher"), t("收集资料与分析信息", "Researches and analyzes information")))
        seed("projects", project("p-1", "P-003", t("派派协作", "PaiCo"), t("移动工作台", "Mobile workspace"), "g-1",
            "# " + t("共享约定", "Shared conventions") + "\n- " + t("提交前运行测试", "Run tests before committing") + "\n- 😀 搜索 Search 发布计划 · Release plan", 48),
            project("p-2", "P-001", t("文档", "Docs"), "", "g-1", "", 36),
            project("p-3", "P-002", t("独立项目", "Independent"), t("研究与实验", "Research and experiments"), null, "", 1))
        seed("project-groups", group("g-1", "PG-001", t("产品研发", "Product development"), t("协同开发", "Collaborative development"), "😀 搜索 Search · 共享档案 Shared archive"))
        relations["p-1"] = mutableMapOf("bot-1" to Relation(t("负责交付计划", "Owns delivery planning")),
            "bot-2" to Relation(t("实现移动端功能", "Implements mobile features")))
        relations["p-2"] = mutableMapOf("bot-1" to Relation(t("同步文档", "Maintains documentation")))
        relations["g-1"] = mutableMapOf("bot-1" to Relation(t("协调研发进展", "Coordinates development")))
        relations["p-3"] = mutableMapOf("bot-3" to Relation(t("研究与记录", "Research and notes")))
        seed("skills", Skill("skill-1", t("交付检查", "Review"), t("交付检查清单", "Delivery checklist")),
            Skill("skill-2", t("代码审查", "Code review"), t("审查变更边界与回归风险", "Review scope and regression risks")))
        content["skill-2"] = "# Code review\n" + t("核查改动边界、测试覆盖与潜在风险。", "Check change scope, tests, and risks.")
        mounts["bot-3"] = mutableSetOf("skill-1")
        projectNodes["p-1"] = mutableMapOf("demo-mac" to t("界面开发与发布前视觉验收", "UI development and pre-release visual review"))
        seed("items", WorkItem("i-1", t("确认移动端设计", "Confirm mobile design"), t("请确认是否进入开发阶段", "Approve the next development stage"), "needs-you", code = "T-008"),
            WorkItem("i-2", t("更新项目资料", "Update project notes"), t("整理当前进展", "Summarize progress"), "doing", code = "T-009"),
            WorkItem("i-3", t("归档发布资料", "Archive release notes"), status = "done", code = "T-010"))
        seed("workers", Worker("w-1", "bot-1", t("检查项目状态", "Inspect project status"), "succeeded", "demo-mac", "codex", t("已完成检查", "Review complete")))
        val activeWorkers = listOf(
            SessionWorker("w-running", "running", updated_at = old(1)),
            SessionWorker("w-queued", "queued", updated_at = old(1)))
        activeWorkers.forEach { worker ->
            seed("workers", Worker(worker.id, "bot-1", t("检查资料", "Review documents"), worker.status, "demo-mac", "codex"))
        }
        seed("connectors", json("id" to "c-1", "bot_id" to "bot-1", "name" to t("项目群", "Project group"),
            "kind" to "feishu", "enabled" to true, "configured" to true, "status" to "connected",
            "config" to json("app_id" to "cli_demo", "has_app_secret" to true, "allowed_senders" to emptyList<String>())),
            json("id" to "c-2", "bot_id" to "bot-1", "name" to t("发布通知", "Release alerts"),
                "kind" to "webhook", "enabled" to true, "configured" to true, "status" to "configured",
                "config" to json("inbound_enabled" to true, "outbound_enabled" to false, "public_id" to "wh_release",
                    "inbound_url" to "https://preview.skiff.test/api/v1/webhooks/inbound/wh_release", "inbound_secret_hint" to "••••9af2",
                    "adapter" to "github", "session_mode" to "reuse", "rate_limit_per_hour" to 60),
                "deliveries" to listOf(json("id" to "d-1", "session_id" to "s-4", "event_key" to "release",
                    "signature_valid" to true, "status" to "succeeded", "created_at" to old(1)))))
        seed("schedules",
            ScheduledTask("schedule-1", "preview", "secretary", t("艾拉", "Ella"),
                "bot-2", t("开发助手", "Developer"), "s-schedule-1",
                schedule_kind = "cron", cron_expr = "0 9 * * *", timezone = "Asia/Shanghai",
                content = t("整理每日项目进展", "Summarize daily project progress"), enabled = true, status = "active",
                next_run_at = nextDailyRun(), last_run_at = old(24), last_run_status = "succeeded",
                created_at = old(72), updated_at = old(1)),
            ScheduledTask("schedule-2", "preview", "bot-1", t("项目协调员", "Project lead"),
                "bot-3", t("研究助手", "Researcher"),
                schedule_kind = "interval", interval_seconds = 129600, timezone = "Asia/Shanghai",
                content = t("检查共享资料的更新", "Check for updates to shared documents"), status = "paused",
                last_run_at = old(12), last_run_status = "failed",
                last_error = t("模型暂不可用", "Model temporarily unavailable"), consecutive_failures = 3,
                created_at = old(96), updated_at = old(12)),
            ScheduledTask("schedule-3", "preview", "secretary", t("艾拉", "Ella"),
                "bot-1", t("项目协调员", "Project lead"),
                schedule_kind = "once", timezone = "Asia/Shanghai", run_at = old(48),
                content = t("汇总本周交付记录", "Summarize this week's deliveries"), status = "completed",
                last_run_at = old(48), last_run_status = "succeeded", created_at = old(96), updated_at = old(48)))
        val png = java.util.Base64.getDecoder().decode("iVBORw0KGgoAAAANSUhEUgAAACAAAAAYCAIAAAAUMWhjAAAASElEQVR4nGNQUrejKWIYRhaYOKZgotLuO+ShUQuoZoFfVAN5aJBZcO/xL+LRqAU0sWDop6KVW58Sg0ayBUM/kqljAY3Q0LcAADOfU6HrDV2+AAAAAElFTkSuQmCC")
        val image = storeAttachment("bot-1", "s-1", "design.png", "image/png", png)
        attachments.getValue(image.str("id")).messageId = "m-1"
        val relation = relationCard("proposal-preview", list("projects").first { it.str("id") == "p-3" }, name = t("新研究项目", "New research project"),
            description = t("提供工程支持", "Provides engineering support"))
        val sampleWorker = SessionWorker("w-preview", "succeeded", t("已检查全部共享资料。", "Shared documents reviewed."),
            updated_at = old(1))
        val terminalWorkers = listOf(sampleWorker,
            SessionWorker("w-preview-failed", "failed", error = t("设备连接中断。", "Device disconnected."), updated_at = old(1)),
            SessionWorker("w-preview-canceled", "canceled", updated_at = old(1)))
        val failedAttachment = storeAttachment("bot-3", "s-audit-failed", "meeting.txt", "text/plain",
            t("会议记录", "Meeting notes").toByteArray())
        attachments.getValue(failedAttachment.str("id")).messageId = "m-audit-failed"
        storeAttachment("bot-3", "s-audit-draft", "shared.txt", "text/plain", "Shared draft".toByteArray())
        val deletingDraft = storeAttachment("bot-3", "s-audit-draft", "deleting.txt", "text/plain", "Deleting".toByteArray())
        attachments.getValue(deletingDraft.str("id")).metadata.addProperty("deleting", true)
        conversations = SessionBook(listOf(
            Conversation("s-1", "bot-1", t("移动端规划", "Mobile planning"),
                listOf(Message.from(json("id" to "m-1", "role" to "user", "content" to t("设计草图", "Design draft"), "attachments" to listOf(image))),
                    Message("system", "Historical engine switch", id = "m-old-switch", engineSwitch = EngineSwitch("codex", "agy", "legacy")),
                    Message("assistant", t("准备好开始协作。", "Ready to collaborate."), id = "m-2"),
                    Message("assistant", "😀 搜索 Search · 近期发布计划 / Recent release plan", id = "m-search-recent")), lastMessageAt = old(1), connectorKind = "feishu", connectorId = "c-1", externalChatId = "chat-project"),
            Conversation("s-2", "bot-1", t("需求确认", "Requirements review"),
                listOf(Message.from(json("id" to "m-3", "role" to "assistant", "content" to t("需求已整理，请查看。", "Requirements ready for review."), "item_id" to "i-1"))),
                unreadCount = 1, hasUnread = true, needsYou = true, lastMessageAt = old(96)),
            Conversation("s-3", "bot-1", t("进行中的检查", "Review in progress"), listOf(
                Message("user", t("请检查调研资料。", "Review the research files."), id = "m-3-request", createdAt = old(2)),
                Message("assistant", t("好的，我会核对资料来源。", "I’ll check the sources."), id = "m-3-reply", createdAt = old(2)),
                Message("user", t("再整理参考文献。", "Index the references too."), id = "m-3-next", createdAt = old(1)),
                Message("assistant", "", id = "m-3-worker", createdAt = old(1),
                    worker_ids = activeWorkers.map { it.id }, workers = activeWorkers),
                Message("assistant", t("我会跟进资料检查的进展。", "I'll follow up on the document review."), id = "m-3-worker-reply", createdAt = old(1))),
                status = "running", lastMessageAt = old(1), worker_ids = activeWorkers.map { it.id },
                workers = activeWorkers),
            Conversation("s-4", "bot-1", t("归档设计", "Archived design"), listOf(Message("assistant", t("设计已归档。", "Design archived."), id = "m-4")),
                lastMessageAt = old(72), connectorKind = "webhook", connectorId = "c-2", closedAt = old(71)),
            Conversation("s-5", "bot-2", t("项目关系", "Project relationship"),
                listOf(Message.from(json("id" to "m-5", "role" to "assistant", "content" to t("请确认项目关联。", "Confirm project relationship."), "question_card" to relation))),
                needsYou = true, lastMessageAt = old(2)),
            Conversation("s-search-history", "bot-2", "😀 搜索 Search · 历史发布计划 / Archived release plan",
                (1..4).map { n -> Message("assistant", t("第 ${n} 条计划更新。", "Plan update ${n}."), id = "m-search-before-$n") } +
                    Message("user", "😀 搜索 Search · 72 小时前的发布计划 / Archived release plan", id = "m-search-history") +
                    (1..14).map { n -> Message("assistant", t("已确认历史计划第 ${n} 项。", "Archived plan item ${n} confirmed."), id = "m-search-after-$n") },
                lastMessageAt = old(72)),
            Conversation("s-search-feishu", "bot-2", "😀 搜索 Search · 飞书归档 / Feishu archive",
                listOf(Message("assistant", "😀 搜索 Search · 已关闭飞书会话 / Closed Feishu archive", id = "m-search-feishu")),
                lastMessageAt = old(76), connectorKind = "feishu", connectorId = "c-search-preview", closedAt = old(75)),
            Conversation("s-schedule-1", "bot-2", t("定时任务 · 每日进展", "Schedule · Daily progress"),
                listOf(Message("user", t("整理每日项目进展", "Summarize daily project progress"), id = "m-schedule-request"),
                    Message("assistant", t("今日进展：移动端设计已完成，正在实现功能。", "Daily progress: mobile design is complete and implementation is underway."),
                        id = "m-schedule-response")), lastMessageAt = old(25)),
            Conversation("s-audit-worker", "bot-3", t("资料检查", "Document review"),
                listOf(Message("assistant", t("检查完成。", "Review complete."), id = "m-audit-worker",
                    worker_ids = terminalWorkers.map { it.id }, workers = terminalWorkers)),
                lastMessageAt = old(2), worker_ids = terminalWorkers.map { it.id }, workers = terminalWorkers),
            Conversation("s-audit-failed", "bot-3", t("待重试消息", "Message to retry"),
                listOf(Message("user", t("整理会议记录", "Summarize meeting notes"), id = "m-audit-failed",
                    status = "failed", error = t("模型暂不可用，请重试。", "Model temporarily unavailable. Retry."),
                    attachments = listOf(failedAttachment.decode<Attachment>()))),
                lastMessageAt = old(3)),
            Conversation("s-audit-markdown", "bot-3", t("共享笔记", "Shared notes"),
                listOf(Message("assistant", t("# 会议记录\n**结论**：*确认*进度\n1. 检查资料\n2. 同步任务\n- 执行 `review`\n\n| 项目 | 状态 |\n| --- | --- |\n| 设计 | 完成 |\n\n```text\nreview complete\n```\n\n[查看文档](https://example.org/)",
                    "# Meeting notes\n**Result**: _confirmed_\n1. Review documents\n2. Sync tasks\n- Run `review`\n\n| Project | Status |\n| --- | --- |\n| Design | Done |\n\n```text\nreview complete\n```\n\n[Read docs](https://example.org/)"),
                    id = "m-audit-markdown")), lastMessageAt = old(4)),
            Conversation("s-audit-draft", "bot-3", t("未发附件", "Unsent attachments"), lastMessageAt = old(4)),
            Conversation("s-audit-group", "bot-3", t("创建项目组", "Create group"), listOf(
                Message("assistant", t("请确认建组。", "Confirm the group."), "m-audit-group",
                    question_card = QuestionCard("group-bootstrap", t("创建项目组", "Create group"),
                        t("协作组", "Collaboration group"), "", emptyList()))),
                needsYou = true, lastMessageAt = old(4))
        ))
        // Two independent, pending questions are available in the offline chat history.
        val permission = WorkerDecision("w-permission-preview", "q-permission-preview", "permission",
            t("需要访问项目目录", "Project folder access needed"),
            t("设备无法读取项目资料。请选择如何继续。", "The device cannot read project files. Choose how to continue."),
            "demo-mac", "Mac Studio", t("在 Mac Studio 上检查目录权限，然后选择重试。", "Check folder access on Mac Studio, then retry."),
            "/Users/demo/Projects/skiff", listOf(
                WorkerDecisionOption("retry", t("重试", "Retry"), "primary"),
                WorkerDecisionOption("cancel", t("取消任务", "Cancel task"), "danger")))
        val decision = WorkerDecision("w-decision-preview", "q-decision-preview", "decision",
            t("确认交付方式", "Choose delivery method"),
            t("资料检查已完成。请选择生成报告的方式。", "The review is complete. Choose how to deliver the report."),
            "demo-mac", "Mac Studio", options = listOf(
                WorkerDecisionOption("summary", t("生成适合团队阅读的摘要，按优先级列出本周进展、风险和下一步计划", "Create summary"), "primary", recommended = true),
                WorkerDecisionOption("full", t("完整报告", "Full report"), "secondary")), allow_custom_input = true)
        conversations = conversations.copy(sessions = conversations.sessions + listOf(permission, decision).map { question ->
            val worker = SessionWorker(question.worker_id, "waiting_user", updated_at = old(8))
            seed("workers", Worker(worker.id, "bot-3", question.title, worker.status, "demo-mac", "codex"))
            val sessionTitle = if (question.kind == "permission") t("目录访问", "Folder access") else t("报告交付", "Report delivery")
            Conversation("s-worker-${question.kind}", "bot-3", sessionTitle, listOf(
                Message("assistant", "", id = "m-${question.question_id}",
                    question_card = QuestionCard("worker-decision", question.title, "", "", emptyList(), worker_decision = question))),
                needsYou = true, lastMessageAt = old(8), worker_ids = listOf(worker.id), workers = listOf(worker))
        })
        if (cloudMode == CloudPreviewMode.Onboarding) {
            conversations = conversations.copy(sessions = conversations.sessions + Conversation(
                "preview-cloud-welcome", "secretary", t("欢迎使用派派协作", "Welcome to PaiCo"),
                listOf(Message("assistant", t("你好，我是艾拉。", "Hi, I’m Ella."), "preview-cloud-greeting")),
                lastMessageAt = old(0), unreadCount = 1, hasUnread = true))
        }
        val projectQuestion = WorkerDecision("w-project-review", "q-project-review", "decision",
            t("确认访谈摘要", "Approve interview notes"), t("请确认可引用的访谈记录。", "Review the notes for publication."),
            "demo-mac", "Mac Studio", options = listOf(WorkerDecisionOption("approve", t("确认", "Approve"), "primary")))
        val reviewWorker = SessionWorker(projectQuestion.worker_id, "waiting_user", updated_at = old(2))
        seed("workers", Worker(reviewWorker.id, "bot-3", projectQuestion.title, reviewWorker.status, "demo-mac", "codex"))
        val projectSession = Conversation("s-project-review", "bot-3", t("访谈记录", "Interview notes"), listOf(
            Message("assistant", "", "m-project-question", question_card = QuestionCard("worker-decision", projectQuestion.title,
                "", "", emptyList(), worker_decision = projectQuestion)),
            Message("user", t("请标出可公开引用的片段。", "Mark the excerpts we can publish."), "m-project-collab",
                status = "queued", source = MessageSource("collaboration", "session", t("项目协调员", "Project lead"),
                    "s-3", "bot-1", "p-3", reviewWorker.id, "collab-project-notes")),
            Message("user", t("第二位受访者已同意引用。", "The second participant approved the quote."), "m-project-forward",
                status = "queued", source = MessageSource("forward", "feishu", t("研究助手", "Researcher"),
                    bot_id = "bot-3", project_id = "p-3", worker_id = reviewWorker.id))),
            needsYou = true, lastMessageAt = old(24), worker_ids = listOf(reviewWorker.id), workers = listOf(reviewWorker))
        conversations = conversations.copy(sessions = conversations.sessions + projectSession)
        fun projectTask(worker: String, session: String, title: String, description: String, hours: Long) {
            list("workers").first { it.str("id") == worker }.apply {
                addProperty("project_id", "p-3"); addProperty("session_id", session)
                addProperty("title", title); addProperty("description", description); addProperty("created_at", old(hours))
            }
        }
        projectTask(reviewWorker.id, projectSession.id, projectQuestion.title, projectQuestion.summary, 1)
        projectTask("w-running", "s-3", t("核对调研资料", "Review research files"),
            t("检查引用及资料来源。", "Verify citations and sources."), 2)
        projectTask("w-queued", "s-3", t("整理参考文献", "Index references"),
            t("汇总文档中的参考资料。", "Collect references from the drafts."), 3)

        // Stage 2: durable project tasks spanning two projects in one session,
        // nested activities, independent activities, closed history task, and
        // workspace configuration confirmation cards.
        val stage2At = old(1)
        val stage2SessionId = "session-workspace-stage2"
        val stage2WorkerId = "w-stage2-run"
        val stage2Worker = SessionWorker(stage2WorkerId, "running",
            t("检查导航和响应式布局", "Review navigation and responsive layouts"), updated_at = stage2At)
        seed("workers", Worker(stage2WorkerId, "bot-1", t("发布前界面验收", "Release UI review"), "running", "demo-mac", "codex", stage2Worker.summary))
        list("workers").first { it.str("id") == stage2WorkerId }.addProperty("task_id", "task-preview-release")
        taskWorkerMap.getOrPut("task-preview-release") { mutableSetOf() }.add(stage2WorkerId)

        val stage2Collab = BotCollaboration(
            id = "collab-stage2-review", title = t("复核交付范围", "Review release scope"), status = "running",
            to_bot_id = "bot-2", origin_session_id = stage2SessionId, target_session_id = "s-schedule-1",
            progress_note = t("正在复核交付范围", "Reviewing release scope")
        )
        val stage2UnlinkedCollab = BotCollaboration(
            id = "collab-stage2-summary", title = t("准备发布摘要", "Preparing release summary"), status = "queued",
            to_bot_id = "bot-3", origin_session_id = stage2SessionId, target_session_id = "s-audit-markdown",
            progress_note = t("准备发布摘要", "Preparing release summary")
        )
        collaborations += listOf(stage2Collab, stage2UnlinkedCollab)

        val stage2RunActivity = ProjectActivity(
            id = stage2WorkerId, activity_type = "device_run", status = "running", message_id = "m-stage2-req",
            summary = t("检查导航和响应式布局", "Review navigation and responsive layouts"),
            project_id = "p-1", task_id = "task-preview-release", bot_id = "bot-1", session_id = stage2SessionId,
            node_id = "demo-mac", node_name = "Mac Studio", updated_at = stage2At
        )
        val stage2CollabActivity = ProjectActivity(
            id = stage2Collab.id, activity_type = "collaboration", status = "running",
            summary = t("正在复核交付范围", "Reviewing release scope"),
            project_id = "p-1", task_id = "task-preview-release", bot_id = "bot-1", session_id = stage2SessionId,
            target_bot_id = "bot-2", target_bot_name = t("开发助手", "Developer"), updated_at = stage2At
        )
        val stage2NeedsYouActivity = ProjectActivity(
            id = "m-wa-preview-update", activity_id = "m-wa-preview-update", decision_kind = "workspace-action", activity_type = "needs_you", status = "needs-you",
            project_id = "p-1", task_id = "task-preview-config", bot_id = "bot-1", session_id = stage2SessionId,
            updated_at = stage2At
        )
        projectTasks += listOf(
            ProjectTask(
                id = "task-preview-release", code = "T-001", project_id = "p-1", project_code = "P-003", project_name = t("派派协作", "PaiCo"),
                bot_id = "bot-1", bot_name = t("项目协调员", "Project lead"), session_id = stage2SessionId,
                session_title = t("工作台与配置", "Workspace & configuration"),
                title = t("发布前界面验收", "Release UI review"),
                summary = t("已完成主要页面检查，正在验证深浅主题。", "Main screens reviewed; checking both themes."),
                status = "doing", created_at = stage2At, updated_at = stage2At,
                activities = listOf(stage2RunActivity, stage2CollabActivity)
            ),
            ProjectTask(
                id = "task-preview-config", code = "T-002", project_id = "p-1", project_code = "P-003", project_name = t("派派协作", "PaiCo"),
                bot_id = "bot-1", bot_name = t("项目协调员", "Project lead"), session_id = stage2SessionId,
                session_title = t("工作台与配置", "Workspace & configuration"),
                title = t("更新共享文档技能", "Update shared writing skill"),
                summary = t("等待主人确认技能变更。", "Waiting for approval of skill changes."),
                status = "needs-you", created_at = stage2At, updated_at = stage2At,
                activities = listOf(stage2NeedsYouActivity)
            ),
            ProjectTask(
                id = "task-preview-docs", code = "T-003", project_id = "p-1", project_code = "P-003", project_name = t("派派协作", "PaiCo"),
                bot_id = "bot-1", bot_name = t("项目协调员", "Project lead"), session_id = stage2SessionId,
                session_title = t("工作台与配置", "Workspace & configuration"),
                title = t("整理上线清单", "Prepare rollout checklist"),
                summary = t("汇总界面验收结果。", "Collect UI review results."),
                status = "todo", created_at = stage2At, updated_at = stage2At
            ),
            ProjectTask(
                id = "task-preview-history", code = "T-005", project_id = "p-1", project_code = "P-003", project_name = t("派派协作", "PaiCo"),
                bot_id = "bot-1", bot_name = t("项目协调员", "Project lead"), session_id = stage2SessionId,
                session_title = t("工作台与配置", "Workspace & configuration"),
                title = t("完成任务接口接入", "Connect task endpoints"),
                summary = t("接口和数据契约已验证。", "API and data contracts verified."),
                status = "done", created_at = old(8), updated_at = old(6), closed_at = old(6)
            ),
            ProjectTask(
                id = "task-preview-api", code = "T-004", project_id = "p-3", project_code = "P-002", project_name = t("独立项目", "Independent"),
                bot_id = "bot-1", bot_name = t("项目协调员", "Project lead"), session_id = stage2SessionId,
                session_title = t("工作台与配置", "Workspace & configuration"),
                title = t("核对任务接口", "Review task endpoints"),
                summary = t("等待接口验收资料。", "Waiting for API acceptance notes."),
                status = "blocked", created_at = stage2At, updated_at = stage2At
            ),
            ProjectTask("task-preview-plan", "p-1", "P-003", t("派派协作", "PaiCo"),
                bot_id = "bot-1", bot_name = t("项目协调员", "Project lead"), session_id = stage2SessionId,
                session_title = t("工作台与配置", "Workspace & configuration"), title = t("安排发布演练", "Plan release test"),
                status = "planned", created_at = stage2At, updated_at = stage2At, code = "T-006"),
            ProjectTask("task-preview-notes", "p-3", "P-002", t("独立项目", "Independent"),
                bot_id = "bot-1", bot_name = t("项目协调员", "Project lead"), session_id = stage2SessionId,
                session_title = t("工作台与配置", "Workspace & configuration"), title = t("准备变更说明", "Draft change notes"),
                status = "planned", created_at = stage2At, updated_at = stage2At, code = "T-007")
        )
        independentActivities += listOf(
            ProjectActivity(
                id = "w-stage2-indep", activity_type = "device_run", status = "running",
                summary = t("梳理移动端导航结构", "Review mobile navigation layout"),
                project_id = "p-1", task_id = null, bot_id = "bot-1", session_id = "s-1",
                node_id = "cloud", node_name = t("派派引擎", "Pai Engine"), updated_at = stage2At
            ),
            ProjectActivity(
                id = stage2UnlinkedCollab.id, activity_type = "collaboration", status = "queued",
                summary = t("准备发布摘要", "Preparing release summary"),
                project_id = "p-3", task_id = null, bot_id = "bot-1", session_id = stage2SessionId,
                target_bot_id = "bot-3", target_bot_name = t("研究助手", "Researcher"), updated_at = stage2At
            )
        )
        fun workspaceActionMessage(proposalId: String, action: String, targetId: String, summary: String, members: List<String>) =
            Message("assistant", "", id = "m-$proposalId", question_card = QuestionCard(
                kind = "workspace-action", title = t("确认工作台配置", "Confirm workspace configuration"),
                name = "", description = summary, fields = emptyList(),
                task_id = if (proposalId == "wa-preview-update") "task-preview-config" else "task-$proposalId",
                workspace_action = WorkspaceAction(proposalId, action, targetId, members)
            ))
        val stage2Session = Conversation(
            id = stage2SessionId, botId = "bot-1", title = t("工作台与配置", "Workspace & configuration"),
            messages = listOf(
                Message("user", t("更新交付检查技能并同步任务状态。", "Update the review skill and sync task status."), id = "m-stage2-req"),
                workspaceActionMessage("wa-preview-update", "update_skill", "skill-1",
                    "「${t("交付检查", "Review")}」", listOf(t("项目协调员", "Project lead"), t("研究助手", "Researcher")))
            ),
            needsYou = true, lastMessageAt = stage2At, updatedAt = stage2At,
            worker_ids = listOf(stage2WorkerId), workers = listOf(stage2Worker)
        )
        val stage2DeleteSession = Conversation(
            id = "s-workspace-stage2-delete", botId = "bot-1", title = t("技能清理", "Skill cleanup"),
            messages = listOf(
                Message("user", t("移除不再使用的代码审查技能。", "Remove the unused code review skill."), id = "m-stage2-del-req"),
                workspaceActionMessage("wa-preview-delete", "delete_skill", "skill-2", "「${t("代码审查", "Code review")}」", emptyList())
            ),
            needsYou = true, lastMessageAt = old(2), updatedAt = old(2)
        )
        val stage2DisableSession = Conversation(
            id = "s-workspace-stage2-agent", botId = "bot-1", title = t("设备智能体调整", "Device agent adjustment"),
            messages = listOf(
                Message("user", t("暂停 Mac Studio 上的 Codex 智能体。", "Disable Codex on Mac Studio."), id = "m-stage2-agent-req"),
                workspaceActionMessage("wa-preview-disable", "disable_device_agent", "codex",
                    "「Mac Studio」「Codex」", listOf(t("项目协调员", "Project lead")))
            ),
            needsYou = true, lastMessageAt = old(3), updatedAt = old(3)
        )
        conversations = conversations.copy(sessions = conversations.sessions + listOf(stage2Session, stage2DeleteSession, stage2DisableSession))

        conversations = conversations.copy(sessions = conversations.sessions.map { session ->
            if (session.realMessages.isNotEmpty() || session.preview.isNotBlank()) session.copy(chatEngine = previewChatEngine) else session
        })
        refreshStorage()
    }
    private fun array(rows: Iterable<Any>) = gson.toJsonTree(rows.toList())
    private fun uploadEvent(type: String, resource: String) {
        chatEvent?.invoke(WorkspaceEvent((++eventSeq).toString(), type, "preview", json("operation" to "update"), resource))
    }
    internal fun receiveDeviceFile(node: Node, filename: String, size: Long): DeviceFileRef {
        val current = agents.find { it.node_id == node.node_id && it.isUploadComputer && it.online } ?: throw ApiFailure(409)
        require(validUploadName(filename) && size > 0)
        val paths = receivedFiles.getOrPut(node.node_id) { mutableSetOf() }
        val final = uniqueUploadName(filename) { "/Downloads/$it" in paths }
        val path = "/Downloads/$final"
        paths.add(path)
        return DeviceFileRef(current.node_id, current.displayName, final, path, size)
    }
    override suspend fun uploadCloudFile(bot: String, session: String, filename: String, bytes: ByteArray, clientId: String): JsonObject {
        if (conversations.sessions.none { it.id == session && it.botId == bot }) throw ApiFailure(404)
        if (!validUploadName(filename) || bytes.isEmpty()) throw ApiFailure(400)
        if (bytes.size > MAX_ATTACHMENT_BYTES) throw attachmentLimit("ATTACHMENT_TOO_LARGE")
        val cloudNode = agents.first { it.isCloud }
        if ((cloudNode.storage_used_bytes ?: 0) + bytes.size > (cloudNode.storage_quota_bytes ?: 0))
            throw attachmentLimit("CLOUD_STORAGE_QUOTA_EXCEEDED")
        val folder = "/uploads/$session/"
        val final = uniqueUploadName(filename) { folder + it in cloudFiles }
        cloudFiles[folder + final] = bytes.size.toLong()
        refreshStorage()
        uploadEvent("cloud_storage.updated", "workspace")
        return gson.toJsonTree(DeviceFileRef(CLOUD_UPLOAD_TARGET, "个人云空间", final, folder + final, bytes.size.toLong())).asJsonObject
    }
    private fun refreshStorage() {
        val index = agents.indexOfFirst { it.isCloud }
        agents[index] = agents[index].copy(storage_used_bytes = storageBaseline + attachments.values.sumOf { it.bytes.size.toLong() } + cloudFiles.values.sum())
    }
    private fun storeAttachment(bot: String, session: String, filename: String, mimeType: String, bytes: ByteArray): JsonObject {
        val id = UUID.randomUUID().toString()
        val raster = when {
            bytes.size >= 8 && bytes.take(8).map { it.toInt() and 255 } == listOf(137,80,78,71,13,10,26,10) -> "image/png"
            bytes.size >= 3 && bytes.take(3).map { it.toInt() and 255 } == listOf(255,216,255) -> "image/jpeg"
            bytes.size >= 6 && String(bytes, 0, 6, Charsets.US_ASCII) in setOf("GIF87a", "GIF89a") -> "image/gif"
            bytes.size >= 12 && String(bytes, 0, 4, Charsets.US_ASCII) == "RIFF" &&
                String(bytes, 8, 4, Charsets.US_ASCII) == "WEBP" -> "image/webp"
            else -> null
        }
        val metadata = json("id" to id, "filename" to filename.substringAfterLast('/').substringAfterLast('\\'),
            "mime_type" to (raster ?: mimeType.takeUnless { it.startsWith("image/") } ?: "application/octet-stream"),
            "kind" to if (raster != null) "image" else "file", "size_bytes" to bytes.size.toLong(),
            "content_url" to "/api/v1/attachments/$id/content")
        attachments[id] = StoredAttachment(metadata, bot, session, bytes.copyOf())
        return metadata.deepCopy()
    }
    override suspend fun uploadAttachment(botId: String, sessionId: String, filename: String, mimeType: String, bytes: ByteArray,
                                          clientUploadId: String): JsonObject {
        if (conversations.sessions.none { it.id == sessionId && it.botId == botId }) throw ApiFailure(404)
        uploadKeys[sessionId to clientUploadId]?.let { id -> attachments[id]?.let { prior ->
            if (!prior.bytes.contentEquals(bytes) || prior.metadata.str("filename") != filename) throw ApiFailure(409)
            return prior.metadata.deepCopy()
        } }
        if (bytes.isEmpty()) throw ApiFailure(400)
        if (bytes.size > 20 * 1024 * 1024) throw ApiFailure(413, json("code" to "ATTACHMENT_TOO_LARGE"))
        val used = storageBaseline + attachments.values.sumOf { it.bytes.size.toLong() }
        if (used + bytes.size > gib(5)) throw ApiFailure(413, json("code" to "CLOUD_STORAGE_QUOTA_EXCEEDED", "used_bytes" to used, "quota_bytes" to gib(5)))
        return storeAttachment(botId, sessionId, filename, mimeType, bytes).also {
            uploadKeys[sessionId to clientUploadId] = it.str("id")
            refreshStorage()
            changed(sessionId)
        }
    }
    private fun drafts(id: String) = attachments.values.filter { it.session == id && it.messageId == null }
        .map { it.metadata.deepCopy().decode<Attachment>() }
    private fun Message.previewBinding(): Message {
        if (question_card?.kind == "bot-collaboration") return this
        val task = decisionTaskId ?: "task-$id"
        return copy(question_card = question_card?.copy(task_id = task, activity_id = id),
            execution_route = execution_route?.copy(task_id = task, activity_id = id))
    }
    private fun Conversation.projectRuntime(): Conversation {
        val previous = runtimeActivity ?: return this
        val queued = messages.count { it.role == "user" && it.status == "queued" }
        val active = workers.count { it.active }
        val running = activeTurnId != null || active > 0 || queued > 0 || previous.active_collaborations > 0 || previous.pending_receipts > 0
        return copy(status = if (running) "running" else "idle", runtimeActivity = previous.copy(
            running = running, active_turn = activeTurnId != null, queued_messages = queued, running_workers = active))
    }
    private fun sessionWire(session: Conversation) = session.projectRuntime().copy(draft_attachments = drafts(session.id),
        messages = session.messages.map { it.previewBinding() }).wire()
    private val previewChatEngine get() = cloud?.catalog()?.setup?.chat?.engine ?: "codex"
    private fun chatCodexProbe() = AgentProbe("codex", true, true, models = listOf(
        ModelCapability("codex/standard", is_default = true,
            supported_thinking_levels = listOf("off", "low", "medium", "high"), default_thinking = "medium"),
        ModelCapability("codex/reasoning", supported_thinking_levels = listOf("medium", "high", "xhigh"),
            default_thinking = "high")), default_model = "codex/standard")
    private fun chatAgents(): List<AgentProbe> {
        val agy = AgentProbe("agy",true,true,models=listOf(
            ModelCapability("gemini-3",supported_thinking_levels=listOf("low","high"),default_thinking="high"),
            ModelCapability("claude-sonnet-4.6",supported_thinking_levels=listOf("medium","high"),default_thinking="medium")),default_model="gemini-3")
        return listOf(chatCodexProbe(), agy, AgentProbe("claude", true, false))
    }
    private fun pendingDecision(session: String, input: JsonObject, kind: String): Message =
        previewSession(session).messages.singleOrNull { row ->
            val card = row.previewBinding()
            card.decisionKind == kind && card.bound && card.isPendingCard && card.id == input.str("activity_id") &&
                card.decisionTaskId == input.str("task_id")
        }?.previewBinding() ?: throw ApiFailure(409)

    private fun needsAttention(session: String, messages: List<Message>) =
        messages.any { message -> message.isPendingCard && (message.item_id == null ||
            list("items").any { it.str("id") == message.item_id && it.str("status") in setOf("needs-you", "blocked") })
        } || collaborations.any { it.origin_session_id == session && it.expect_reply && it.status == "waiting_user" } ||
            list("workers").any { it.str("session_id") == session && it.str("status") == "waiting_user" }

    private fun settleCard(session: String, message: Message, status: String) {
        val taskId = requireNotNull(message.decisionTaskId)
        val chat = previewSession(session)
        val messages = chat.messages.map { row ->
            if (row.id == message.id) row.previewBinding().settleDecision(taskId, message.id, status) else row
        }
        updatePreviewSession(chat.copy(messages = messages, needsYou = needsAttention(session, messages)))
        val index = projectTasks.indexOfFirst { it.id == taskId }
        if (index >= 0) projectTasks[index] = projectTasks[index].let { task ->
            task.copy(activities = task.activities.map {
                if (it.session_id == session && it.activity_id == message.id) it.copy(status = status) else it
            })
        }
    }
    private fun cancelWorker(workerId: String): JsonObject {
        val worker = list("workers").firstOrNull { it.str("id") == workerId } ?: throw ApiFailure(404)
        if (!SessionWorker(workerId, worker.str("status")).active) throw ApiFailure(409)
        worker.addProperty("status", "canceled")
        val now = Instant.now().toString()
        val reply = t("任务已取消", "Task canceled")
        fun settleWorkers(workers: List<SessionWorker>) = workers.map {
            if (it.id == workerId) it.copy(status = "canceled", summary = "", error = "", updated_at = now) else it
        }
        conversations = conversations.copy(sessions = conversations.sessions.map { session ->
            if (workerId !in session.worker_ids && session.workers.none { it.id == workerId } &&
                session.messages.none { workerId in it.worker_ids || it.workers.any { row -> row.id == workerId } ||
                    it.question_card?.worker_decision?.worker_id == workerId }) return@map session
            val messages = session.messages.map { message ->
                message.copy(workers = settleWorkers(message.workers),
                    card_status = if (message.isPendingCard && message.question_card?.kind == "worker-decision" &&
                        message.question_card.worker_decision?.worker_id == workerId)
                        "canceled" else message.card_status)
            }
            val workers = settleWorkers(session.workers)
            val remaining = (workers + messages.flatMap { it.workers }).distinctBy { it.id }
            session.copy(workers = workers, messages = messages,
                status = if (remaining.any { it.canCancel } || messages.any { it.status == "sending" }) "running" else "idle",
                needsYou = remaining.any { it.status == "waiting_user" } || needsAttention(session.id, messages),
                unreadCount = session.unreadCount + 1, hasUnread = true,
                lastMessageAt = now, updatedAt = now, preview = reply)
        })
        projectTasks.indices.forEach { idx ->
            val task = projectTasks[idx]
            if (task.activities.any { it.activity_type == "device_run" && it.id == workerId }) {
                projectTasks[idx] = task.copy(activities = task.activities.filterNot { it.activity_type == "device_run" && it.id == workerId })
            }
        }
        independentActivities.removeAll { it.activity_type == "device_run" && it.id == workerId }
        return worker.deepCopy()
    }
    override suspend fun attachmentContent(path: String): ByteArray {
        val match = Regex("^/api/v1/attachments/([a-zA-Z0-9-]+)/content$").matchEntire(path) ?: throw ApiFailure(404)
        return attachments[match.groupValues[1]]?.bytes?.copyOf() ?: throw ApiFailure(404)
    }
    override suspend fun uploadUserAvatar(bytes: ByteArray, mimeType: String, filename: String): JsonObject {
        val cleanMime = mimeType.substringBefore(';').trim().lowercase()
        if (bytes.size > MAX_USER_AVATAR_UPLOAD_BYTES) throw ApiFailure(413, json("error" to "avatar input too large"))
        if (bytes.isEmpty() || cleanMime !in setOf("image/png", "image/jpeg", "image/webp") || !isValidRasterAvatarBytes(bytes)) {
            throw ApiFailure(400, json("error" to "invalid or oversized raster image"))
        }
        val hash = sha256(bytes.inputStream())
        return synchronized(this) {
            previewAvatars.clear()
            previewAvatars[hash] = bytes.copyOf()
            previewProfile = UserProfile(
                user_id = "preview",
                avatar_url = "/api/v1/users/preview/avatar/$hash",
                avatar_sha256 = hash,
                avatar_updated_at = Instant.now().toString()
            )
            gson.toJsonTree(previewProfile).asJsonObject
        }
    }
    override suspend fun userAvatarContent(path: String): ByteArray {
        val hash = Regex("/api/v1/users/preview/avatar/([a-f0-9]{64})").matchEntire(path)?.groupValues?.get(1) ?: throw ApiFailure(404)
        return synchronized(this) {
            if (previewProfile.avatar_sha256 != hash) throw ApiFailure(404)
            previewAvatars[hash]?.copyOf() ?: throw ApiFailure(404)
        }
    }
    private fun removeAttachments(predicate: (StoredAttachment) -> Boolean) {
        attachments.entries.removeAll { predicate(it.value) }
        refreshStorage()
    }
    private fun memberRows(id: String, group: Boolean): List<JsonObject> {
        val direct = relations[id].orEmpty()
        val indirect = if (group) list("projects").filter { it.str("group_id") == id }
            .flatMap { relations[it.str("id")].orEmpty().keys } else emptyList()
        return (direct.keys + indirect).distinct().mapNotNull { botId ->
            val member = list("bots").find { it.str("id") == botId } ?: return@mapNotNull null
            val link = direct[botId]
            json("bot_id" to botId, "name" to member.str("name"), "summary" to member.str("summary"),
                "relation_description" to link?.description.orEmpty(), "updated_at" to link?.updatedAt,
                "direct" to (link != null))
        }
    }
    private fun activeTasks(project: JsonObject) = list("workers")
        .filter { it.str("project_id") == project.str("id") && SessionWorker(it.str("id"), it.str("status")).active }
        .sortedByDescending { it.str("created_at") }.map { worker ->
            val session = conversations.sessions.find { it.id == worker.str("session_id") }
            val bot = list("bots").find { it.str("id") == worker.str("bot_id") }
            json("worker_id" to worker.str("id"), "title" to worker.str("title"), "description" to worker.str("description"),
                "status" to worker.str("status"), "bot_id" to worker.str("bot_id"), "bot_name" to bot?.str("name"),
                "node_id" to worker.str("node_id"), "node_name" to agents.find { it.node_id == worker.str("node_id") }?.displayName,
                "project_id" to project.str("id"), "project_name" to project.str("name"), "project_code" to project.str("code"),
                "session_id" to session?.id, "session_title" to session?.title, "created_at" to worker.str("created_at"),
                "updated_at" to worker.str("created_at"), "started_at" to worker.str("created_at").takeUnless { worker.str("status") == "queued" })
        }
    private fun hydrateActivity(a: ProjectActivity): ProjectActivity {
        val node = a.node_id?.let { id -> agents.find { it.node_id == id } }
        val targetBot = a.target_bot_id?.let { id -> list("bots").find { it.str("id") == id } }
        return a.copy(
            node_name = node?.name ?: a.node_name,
            node_alias = node?.alias?.ifBlank { null } ?: a.node_alias,
            target_bot_name = targetBot?.str("name") ?: a.target_bot_name
        )
    }
    private fun emitTaskChange(task: ProjectTask) {
        chatEvent?.invoke(WorkspaceEvent((++eventSeq).toString(), "task.updated", task.id,
            json("project_id" to task.project_id, "code" to task.code), "task"))
        if (task.project_id != null) chatEvent?.invoke(WorkspaceEvent((++eventSeq).toString(), "project.updated", task.project_id,
            json("project_id" to task.project_id), "project"))
    }

    private fun hydrateTask(task: ProjectTask): ProjectTask {
        val project = list("projects").find { it.str("id") == task.project_id }
        val bot = task.bot_id?.let { id -> list("bots").find { it.str("id") == id } }
        return task.copy(
            project_code = project?.str("code") ?: task.project_code,
            project_name = project?.str("name") ?: task.project_name,
            bot_name = bot?.str("name") ?: task.bot_name,
            activities = task.activities.map(::hydrateActivity)
        )
    }
    private fun projectNodeRelationRows(projectId: String): List<JsonObject> =
        projectNodes[projectId].orEmpty().entries.sortedBy { it.key }.mapNotNull { (nodeId, desc) ->
            val node = agents.find { it.node_id == nodeId } ?: return@mapNotNull null
            json("project_id" to projectId, "node_id" to nodeId, "node_name" to node.displayName, "relation_description" to desc)
        }
    private fun taskHasActiveWorkers(taskId: String): Boolean {
        val workerIds = taskWorkerMap[taskId].orEmpty()
        return list("workers").any { row ->
            (row.str("task_id") == taskId || row.str("id") in workerIds) &&
                SessionWorker(row.str("id"), row.str("status")).active
        }
    }
    private fun entityRow(row: JsonObject, isGroup: Boolean): JsonObject = row.deepCopy().apply {
        val id = str("id")
        val members = memberRows(id, isGroup)
        add("members", array(members))
        add("bot_ids", array(members.map { it.str("bot_id") }))
        if (isGroup) {
            add("direct_bot_ids", array(relations[id].orEmpty().keys))
            add("project_ids", array(list("projects").filter { it.str("group_id") == id }.map { it.str("id") }))
        } else {
            add("node_ids", array(emptyList<String>()))
            addProperty("archived_task_count", projectTasks.count { it.project_id == id && !it.active })
            add("active_tasks", array(activeTasks(row)))
            add("tasks", array(projectTasks.filter { it.project_id == id && it.active }.map(::hydrateTask)))
            add("activities", array(independentActivities.filter { it.project_id == id }.map(::hydrateActivity)))
            add("node_relations", array(projectNodeRelationRows(id)))
        }
    }
    private fun memberRow(row: JsonObject) = row.deepCopy().apply {
        val bot = str("id")
        add("skill_ids", array(mounts[bot].orEmpty()))
        add("connectors", array(list("connectors").filter { it.str("bot_id") == bot }))
        add("project_relations", array(listOf("projects", "project-groups").flatMap { kind -> list(kind).mapNotNull { p ->
            val relation = relations[p.str("id")]?.get(bot) ?: return@mapNotNull null
            json("entity_id" to p.str("id"), "kind" to if (kind == "projects") "project" else "project_group",
                "project_id" to p.str("id").takeIf { kind == "projects" }, "group_id" to p.str("id").takeIf { kind != "projects" },
                "code" to p.str("code"), "name" to p.str("name"), "relation_description" to relation.description, "updated_at" to relation.updatedAt)
        } }))
    }
    private fun updateRelations(id: String, input: JsonObject) {
        val direct = relations.getOrPut(id) { mutableMapOf() }
        val upsert = input.rows("member_relations")
        val requested = input.strings("bot_ids") + input.strings("link_bot_ids") + upsert.map { it.str("bot_id") }
        if (requested.any { bot -> list("bots").none { it.str("id") == bot } }) throw ApiFailure(404)
        if (upsert.any { it.str("relation_description").length > 1000 }) throw ApiFailure(400)
        if (input.has("bot_ids")) direct.keys.retainAll(input.strings("bot_ids").toSet())
        requested.forEach { direct.putIfAbsent(it, Relation("")) }
        upsert.forEach { direct[it.str("bot_id")] = Relation(it.str("relation_description")) }
        input.strings("unlink_bot_ids").forEach { direct.remove(it) }
    }
    private fun saveEntity(type: String, id: String, input: JsonObject, create: Boolean): JsonObject {
        val grouped = type == "project-groups"
        val selected = input.strings("project_ids").map { projectId ->
            list("projects").find { it.str("id") == projectId && it.str("group_id").isBlank() } ?: throw ApiFailure(400)
        }
        val existing = list(type).find { it.str("id") == id }
        if (!create && existing == null) throw ApiFailure(404)
        val name = input.str("name", existing?.str("name").orEmpty()).trim()
            .ifBlank { if (grouped && selected.isNotEmpty()) selected.joinToString(" + ") { it.str("name") }.take(80) else "" }
        if (name.isBlank() || name.length > 80 || input.str("context_note").toByteArray().size > 1024 * 1024) throw ApiFailure(400)
        if (!grouped && input.str("group_id").isNotBlank() && list("project-groups").none { it.str("id") == input.str("group_id") }) throw ApiFailure(404)
        val saved = existing ?: json("id" to UUID.randomUUID().toString(), "code" to
            (if (grouped) "PG-%03d".format(java.util.Locale.ROOT, ++groupSequence) else "P-%03d".format(java.util.Locale.ROOT, ++projectSequence)),
            "created_at" to Instant.now().toString(), "description" to "", "context_note" to "", "group_id" to null)
        updateRelations(saved.str("id"), input)
        saved.addProperty("name", name)
        listOf("description", "context_note").forEach { key -> if (input.has(key)) saved.addProperty(key, input.str(key)) }
        if (!grouped && input.has("group_id")) saved.add("group_id", input.get("group_id"))
        if (create) {
            list(type).add(saved)
            if (grouped) selected.forEach { it.addProperty("group_id", saved.str("id")) }
        }
        if (grouped) saved.addProperty("updated_at", Instant.now().toString())
        return entityRow(saved, grouped)
    }
    private fun previewRoute(botId: String, nodeId: String): ExecutionRoute {
        val bot = list("bots").first { it.str("id") == botId }
        val nodes = agents.filter { (it.isCloud || it.supports_agents) && !it.isTemporary && it.device_type !in setOf("ios", "android") }
        fun ready(n: Node) = n.detailAgents.filter { n.online && it.ready && it.engine in n.engines }
        fun target(n: Node): String? = if (n.isCloud && cloud != null) cloud.catalog().setup.exec?.engine else n.readyWorkerEngine
        val options = nodes.filter { n -> ready(n).any { it.engine == target(n) } }
            .map { RouteOption(it.node_id, it.displayName, it.online, ready(it).map(NodeAgent::engine)) }
        val node = (if (nodeId.isNotBlank()) nodes.firstOrNull { it.node_id == nodeId }
            else nodes.singleOrNull() ?: nodes.firstOrNull { it.node_id == bot.str("last_node_id") })
            ?: return ExecutionRoute("select_node", t("请选择本次设备。", "Choose the device."),
                options = options)
        val target = target(node)
        val selection = cloud?.catalog()?.setup?.exec?.takeIf { node.isCloud }
        val configured = node.agents.find { it.engine == target }
        val route = ExecutionRoute("ready", t("已选设备", "Selected device") + " ${node.displayName}",
            node.node_id, node.displayName, target, model = selection?.model ?: configured?.model, thinking = selection?.thinking ?: configured?.thinking)
        if (!node.online) return route.copy(status = "node_offline", message = t("设备不在线。", "The device is offline."),
            options = options)
        if (ready(node).none { it.engine == target }) return route.copy(status = "agent_unavailable",
            message = t("默认智能体暂不可用。", "The default agent is unavailable."),
            options = options)
        return route
    }
    private fun createPreviewPai(description: String): JsonObject {
        val created = member(UUID.randomUUID().toString(), description.take(40), description.take(120))
        val ids = SoftAvatarCatalog.preview().ids
        val used = list("bots").map { it.str("avatar") }.toSet()
        created.addProperty("avatar", ids.firstOrNull { it !in used } ?: ids[list("bots").size % ids.size])
        list("bots").add(created)
        chatEvent?.invoke(WorkspaceEvent((++eventSeq).toString(), "bot.updated", created.str("id"), json(), "bot"))
        return created
    }
    private fun newPaiDescription(botId: String, message: String): String? =
        list("bots").firstOrNull { it.str("id") == botId && (it.str("kind") == "secretary" || it.str("is_protected") == "true") }
            ?.let { NewPaiDelegation.description(message) }

    private fun createDelegatedPai(description: String): String {
        val created = createPreviewPai(description)
        created.addProperty("persona", description)
        val name = created.str("name")
        return t("已为你新建派派「$name」，并根据你的说明写好了自我介绍。你现在可以在派派列表中找到 TA。",
            "I've created the Pai “$name” and written an introduction based on your description. You can now find them in your Pai list.")
    }

    internal fun seedApprovals() {
        val title = t("检查构建", "Review build")
        val session = "approval-session"
        val messages = (1..2).map { n ->
            val id = "approval-$n"
            val summary = if (n == 1) t("Codex 请求执行命令", "Codex requests a command")
                          else t("Codex 请求修改文件", "Codex requests file changes")
            val expiry = Instant.now().plusSeconds(150).toString()
            val card = QuestionCard("agent-approval", t("权限申请", "Permission request"), "", summary, emptyList(),
                task_id = "personal", activity_id = id, approval_id = "request-$n", expires_at = expiry,
                operation = if (n == 1) "command" else "file", target = "workspace")
            Message("assistant", summary, id, card, turnId = "live")
        }
        val activities = messages.map {
            ProjectActivity(it.id, "needs_you", "needs-you", it.text, task_id = "personal", bot_id = "bot-1",
                session_id = session, activity_id = it.id, decision_kind = "agent-approval",
                approval_id = it.question_card?.approval_id, expires_at = it.question_card?.expires_at)
        }
        projectTasks.add(0, ProjectTask("personal", null, bot_id = "bot-1", session_id = session,
            title = title, status = "doing", activities = activities, code = "T-010"))
        conversations = conversations.copy(sessions = conversations.sessions + Conversation(session, "bot-1", title,
            messages, needsYou = true, status = "running", activeTurnId = "live"))
    }

    private fun snapshot() = json(
        "bots" to list("bots").map(::memberRow),
        "projects" to list("projects").map { entityRow(it, false) },
        "groups" to list("project-groups").map { entityRow(it, true) },
        "skills" to list("skills").map { row -> row.deepCopy().apply { addProperty("content", content[row.str("id")].orEmpty()) } },
        "nodes" to agents, "items" to list("items"), "workers" to list("workers"),
        "collaborations" to collaborations,
        "tasks" to projectTasks.filter { it.active }.map(::hydrateTask),
        "activities" to independentActivities.map(::hydrateActivity),
        "sessions" to visibleSessions().map(::sessionWire),
        "notifications" to list("notifications").filter { it.str("status") == "pending" },
        "schedules" to list("schedules"), "schedule_limits" to scheduleLimits,
        "profile" to previewProfile, "default_upload_node_id" to uploadTarget).apply {
        cloud?.let { add("cloud_setup", it.catalog().setup.wire()) }
    }
    private fun bootstrap(input: JsonObject, group: Boolean): JsonObject {
        val entity = saveEntity(if (group) "project-groups" else "projects", "", input.deepCopy().apply {
            if (!group && str("name").isBlank()) addProperty("name", str("description").take(80))
        }, true)
        val (next, session) = conversations.add("secretary")
        conversations = next
        val reply = t("【预览】创建成功：", "[Preview] Created: ") + entity.str("name")
        conversations = conversations.appendReply(session.id, reply, false)
        return json("bot_id" to "secretary", "session_id" to session.id,
            "text" to reply, (if (group) "group_id" else "project_id") to entity.str("id"))
    }
    // The offline UI uses the same independent message and turn identities as
    // the gateway. Unit-only fixtures can leave the live clock disconnected.
    private data class PreviewReply(val text: String, val card: JsonObject?, val waiter: CompletableDeferred<JsonObject>?)
    private data class PreviewTurn(val turnId: String, val userId: String, val partial: String, val job: Job)
    private var chatScope: CoroutineScope? = null
    private var chatEvent: ((WorkspaceEvent) -> Unit)? = null
    private val liveTurns = mutableMapOf<String, PreviewTurn>()
    private val queuedReplies = mutableMapOf(
        "m-project-forward" to PreviewReply(t("引用说明已更新。", "The quote notes are updated."), null, null),
        "m-project-collab" to PreviewReply(t("可公开引用的片段已标出。", "Publishable excerpts are marked."), null, null))
    private var eventSeq = 0L
    internal fun enableLiveChat(scope: CoroutineScope, listener: (WorkspaceEvent) -> Unit) {
        chatScope = scope
        chatEvent = listener
    }
    internal fun disableLiveChat() {
        liveTurns.values.forEach { it.job.cancel() }
        queuedReplies.values.forEach { it.waiter?.cancel() }
        liveTurns.clear()
        queuedReplies.clear()
        chatScope = null
        chatEvent = null
    }
    private fun previewSession(id: String) = conversations.sessions.firstOrNull { it.id == id } ?: throw ApiFailure(404)
    private fun updatePreviewSession(session: Conversation) {
        conversations = conversations.copy(sessions = conversations.sessions.map { if (it.id == session.id) session else it })
    }
    internal fun emitActivityText() {
        val id = "controls-stream"
        streamEvent(id, "snapshot", id, 1, "text" to "已整理好本周的工作重点。\n\n接下来会逐项核对**发布清单**。")
    }

    internal fun seedActivityControls() {
        val sessions = mutableListOf<Conversation>()
        for ((scene, title) in listOf("idle" to "检查清单", "typing" to "梳理优先级", "reply" to "周报要点", "stream" to "本周总结", "queue" to "下周计划", "device" to "整理发布资料", "collab" to "复核发布说明", "multi" to "准备本周发布")) {
            val id = "controls-$scene"
            val turn = id.takeIf { scene in listOf("reply", "typing", "stream", "queue", "multi") }
            val rows = mutableListOf(Message("user", if (scene == "reply") "帮我梳理一下本周的工作重点。" else "请帮我$title。", "ask-$scene", turnId = turn))
            if (scene == "multi") repeat(12) {
                rows.add(0, Message("assistant", "已核对更新记录和安装说明，移动端与桌面端的验收结果也已补进清单。", "answer-$it"))
                rows.add(0, Message("user", "第 ${12 - it} 项的发布说明核对好了吗？", "ask-$it"))
            }
            if (scene == "idle") rows += Message("assistant", "清单已经核对完毕。", "answer")
            if (scene == "queue" || scene == "multi") rows += Message("user", "再加上下一周的安排。", "next-$scene", status = "queued")
            val workers = mutableListOf<SessionWorker>()
            if (scene == "device" || scene == "multi") {
                val worker = SessionWorker("work-$id", "running", "正在生成任务结果")
                workers += worker
                seed("workers", Worker(worker.id, "secretary", "整理发布资料", "running", "demo-mac", "codex", worker.summary, session_id = id))
                rows += Message("assistant", "", worker.id, workers = listOf(worker))
            }
            val collab = scene == "collab" || scene == "multi"
            if (collab) {
                val order = BotCollaboration("order-$id", "复核发布说明", "running", "bot-2", id, "target-$id", "正在核对更新清单")
                collaborations += order
                rows += Message("assistant", "", order.id, QuestionCard("bot-collaboration", "", "", "", emptyList(), collaboration = order))
                sessions += Conversation(order.target_session_id, order.to_bot_id, title)
            }
            sessions += Conversation(id, "secretary", title, rows, status = if (scene == "idle") "idle" else "running", activeTurnId = turn,
                workers = workers, lastMessageAt = Instant.now().toString(),
                runtimeActivity = RuntimeActivity(true, turn != null, workers.size, if (collab) 1 else 0, 0, 0))
        }
        conversations = conversations.copy(sessions = sessions + conversations.sessions.filter { it.id == "s-worker-decision" })
    }

    internal fun seedTimeline(english: Boolean = this.english) {
        fun t(zh: String, en: String) = if (english) en else zh
        val id = "preview-timeline"
        val session = Conversation(id, "secretary", lastMessageAt = Instant.now().toString())
        val start = java.time.ZonedDateTime.now().withHour(16).withMinute(16).withSecond(0).withNano(0).toInstant()
        val workers = listOf(SessionWorker("timeline-succeeded", "succeeded"), SessionWorker("timeline-running", "running"))
        val titles = listOf(t("整理会议纪要", "Meeting notes"), t("汇总项目进展", "Project progress"))
        list("workers").removeAll { it.str("id").startsWith("timeline-") }
        workers.forEachIndexed { index, row ->
            seed("workers", Worker(row.id, session.botId, titles[index], row.status, "demo-mac", "codex", session_id = id))
        }
        val rows = listOf(
            Message("user", t("整理会议纪要和项目进展。", "Summarize the meeting and project progress."), "request", turnId = "dispatch"),
            Message("assistant", "", "notes", workers = listOf(workers[0]), activityTurnId = "dispatch"),
            Message("assistant", "", "progress", workers = listOf(workers[1]), activityTurnId = "dispatch"),
            Message("assistant", t("已交给设备分别整理。", "Both tasks are on the device."), "summary", turnId = "dispatch", replyToMessageId = "request"),
            Message("assistant", t("会议纪要已整理好。", "The meeting notes are ready."), "receipt")
        ).zip(listOf(0L, 60L, 180L, 360L, 409L)) { row, offset -> row.copy(createdAt = start.plusSeconds(offset).toString()) }
        val chat = session.copy(messages = rows, title = t("任务进度", "Task progress"), workers = workers,
            status = "running", activeTurnId = "follow-up", runtimeActivity = RuntimeActivity(true, true, 1, 0, 0, 0))
        conversations = conversations.copy(sessions = conversations.sessions.filterNot { it.id == id } + chat)
        changed(id)
    }

    private fun changed(id: String) {
        val activity = conversations.sessions.firstOrNull { it.id == id }?.projectRuntime()?.runtimeActivity
        chatEvent?.invoke(WorkspaceEvent((++eventSeq).toString(), "session.updated", id, json("runtime_activity" to activity), "session"))
    }
    /** Lightweight fixture hook for verifying transient memory save hints without affecting normal preview sessions. */
    internal fun emitMemorySaveStatus(
        sessionId: String,
        status: String,
        changed: Boolean = status == "saved",
        count: Int = 0,
        summary: String = ""
    ) {
        val botId = conversations.sessions.firstOrNull { it.id == sessionId }?.botId.orEmpty()
        chatEvent?.invoke(
            memorySaveStatusEvent(
                sessionId = sessionId,
                status = status,
                changed = changed,
                botId = botId,
                count = count,
                summary = summary,
                id = (++eventSeq).toString()
            )
        )
    }
    private fun streamEvent(id: String, type: String, turn: String, seq: Int, vararg payload: Pair<String, Any?>) {
        chatEvent?.invoke(WorkspaceEvent((++eventSeq).toString(), "chat.stream.$type", id,
            json("session_id" to id, "bot_id" to previewSession(id).botId, "turn_id" to turn, "seq" to seq, *payload), "session"))
    }
    private fun previewReceipt(id: String, messageId: String): JsonObject {
        val session = previewSession(id)
        val message = session.messages.single { it.id == messageId }
        return json("session_id" to id, "message_id" to message.id, "queued" to (message.status == "queued"),
            "session" to sessionWire(session), "message" to message.wire())
    }
    private fun startPreviewTurn(id: String, messageId: String) {
        val scope = requireNotNull(chatScope)
        val turn = UUID.randomUUID().toString()
        val session = previewSession(id)
        val input = session.messages.single { it.id == messageId }.text
        val partial = if (newPaiDescription(session.botId, input) != null) t("我来为这位新派派整理自我介绍。", "I’ll prepare an introduction for your new Pai.")
            else if (input.isBlank()) t("我先查看你提供的附件。", "I’ll review the attachments first.")
            else t("先整理「${input.take(40)}」的重点。", "I’ll start with the key points of “${input.take(40)}”.")
        updatePreviewSession(session.copy(
            activeTurnId = turn, status = "running", chatEngine = previewChatEngine, chat_model = "", chat_thinking = "",
            messages = session.messages.map { if (it.id == messageId) it.copy(status = "sending", turnId = turn) else it }))
        val job = scope.launch {
            delay(chatDelayMillis)
            if (liveTurns[id]?.turnId == turn) {
                finishPreviewTurn(id, turn, stopped = false)
                advancePreviewQueue(id)
            }
        }
        liveTurns[id] = PreviewTurn(turn, messageId, partial, job)
        streamEvent(id, "start", turn, 0)
        streamEvent(id, "delta", turn, 1, "delta" to partial)
        changed(id)
    }
    private fun finishPreviewTurn(id: String, turnId: String, stopped: Boolean): String {
        val live = liveTurns[id]?.takeIf { it.turnId == turnId } ?: return ""
        liveTurns.remove(id)
        if (stopped) live.job.cancel()
        val descriptor = queuedReplies.remove(live.userId) ?: return ""
        val session = previewSession(id)
        val delegation = session.messages.firstOrNull { it.id == live.userId }?.let { newPaiDescription(session.botId, it.text) }
        val reply = if (stopped) live.partial else delegation?.let(::createDelegatedPai) ?: descriptor.text
        val card = if (stopped) null else descriptor.card
        val assistant = Message.from(json("id" to UUID.randomUUID().toString(), "role" to "assistant", "content" to reply,
            "question_card" to card, "turn_id" to turnId, "interrupted" to stopped, "reply_to_message_id" to live.userId))
        val messages = session.messages.map { if (it.id == live.userId) it.copy(status = "sent") else it } + assistant
        val background = session.workerRows(list("workers").map { it.decode<Worker>() }.associateBy { it.id }).values.any { it.active }
        updatePreviewSession(session.copy(
            activeTurnId = null, status = if (background) "running" else "idle",
            messages = messages, preview = reply, lastMessageAt = Instant.now().toString(),
            unreadCount = session.unreadCount + 1, hasUnread = true, needsYou = session.needsYou || card != null))
        streamEvent(id, "end", turnId, 2, "status" to if (stopped) "canceled" else "completed", "message_id" to assistant.id)
        changed(id)
        if (stopped) descriptor.waiter?.completeExceptionally(ApiFailure(409, json("error" to "session was reset or deleted", "session_id" to id)))
        else descriptor.waiter?.complete(json("text" to reply, "session_id" to id, "message_id" to live.userId,
            "messages" to messages.filter { it.id == live.userId || it.id == assistant.id }.map { it.wire() }, "question_card" to card))
        return assistant.id
    }
    private fun advancePreviewQueue(id: String) {
        val session = previewSession(id)
        if (session.activeTurnId == null) session.messages.firstOrNull { it.status == "queued" }?.let { startPreviewTurn(id, it.id) }
    }
    private suspend fun enqueuePreviewChat(id: String, input: String, files: List<JsonObject>, reply: String,
                                           card: JsonObject?, interrupt: Boolean, lazyFirst: Boolean = false, clientId: String? = null,
                                           refs: List<JsonObject> = emptyList()): JsonObject {
        val session = previewSession(id)
        val user = Message.from(json("id" to UUID.randomUUID().toString(), "role" to "user", "content" to input,
            "attachments" to files, "local_files" to refs, "client_message_id" to clientId, "status" to "queued"))
        val immediate = !interrupt && session.activeTurnId == null && session.messages.none { it.status == "queued" }
        val waiter = if (immediate && !lazyFirst) CompletableDeferred<JsonObject>() else null
        queuedReplies[user.id] = PreviewReply(reply, card, waiter)
        files.forEach { attachments.getValue(it.str("id")).messageId = user.id }
        updatePreviewSession(session.copy(messages = session.messages + user,
            title = session.title.ifBlank { input.take(32).ifBlank { files.firstOrNull()?.str("filename").orEmpty() } },
            lastMessageAt = Instant.now().toString(), preview = input))
        if (lazyFirst) {
            // Capture the queued receipt before the dispatcher advances it.
            val receipt = previewReceipt(id, user.id)
            advancePreviewQueue(id)
            changed(id)
            return receipt
        }
        if (interrupt) {
            session.activeTurnId?.let { finishPreviewTurn(id, it, stopped = true) }
            startPreviewTurn(id, user.id)
        } else if (immediate) startPreviewTurn(id, user.id) else {
            advancePreviewQueue(id)
            changed(id)
        }
        return waiter?.await() ?: previewReceipt(id, user.id)
    }
    private fun appendTurn(session: String, message: String, reply: String, fileRows: List<JsonObject> = emptyList(),
                           card: JsonObject? = null, route: ExecutionRoute? = null, clientId: String? = null,
                           refs: List<JsonObject> = emptyList()) {
        val userId = UUID.randomUUID().toString()
        val assistantId = UUID.randomUUID().toString()
        val user = Message.from(json("id" to userId, "role" to "user", "content" to message, "client_message_id" to clientId, "attachments" to fileRows, "local_files" to refs))
        val assistant = Message.from(json("id" to assistantId, "role" to "assistant", "content" to reply,
            "question_card" to card, "execution_route" to route))
        fileRows.forEach { attachments.getValue(it.str("id")).messageId = userId }
        conversations = conversations.copy(sessions = conversations.sessions.map { s ->
            if (s.id != session) s else s.copy(messages = s.messages + user + assistant,
                title = s.title.ifBlank { message.take(32).ifBlank { fileRows.firstOrNull()?.str("filename").orEmpty() } },
                status = "idle", unreadCount = s.unreadCount + 1, hasUnread = true, needsYou = needsAttention(session, s.messages + assistant),
                lastMessageAt = Instant.now().toString(), preview = reply)
        })
    }
    /** Simulate an incoming IM message using the same connector/chat window as the provider. */
    internal fun receivePreviewIM(connectorId: String, chat: String, text: String): String {
        val connector = list("connectors").singleOrNull { it.str("id") == connectorId } ?: throw ApiFailure(404)
        if (!connector.str("enabled").toBoolean() || connector.str("kind") !in setOf("feishu", "wechat")) throw ApiFailure(403)
        val cutoff = Instant.now().minusSeconds(12 * 3600)
        val active = conversations.sessions.firstOrNull { it.connectorId == connectorId && it.externalChatId == chat &&
            it.closedAt.isEmpty() && it.latest.isAfter(cutoff) }
        val session = active ?: Conversation(botId = connector.str("bot_id"), title = text.take(60),
            connectorKind = connector.str("kind"), connectorId = connectorId, externalChatId = chat).also {
            conversations = conversations.copy(sessions = conversations.sessions + it)
        }
        appendTurn(session.id, text, t("已收到消息。", "Message received."))
        return session.id
    }

    private fun connectorRequest(bot: String, id: String, operation: String, method: String, input: JsonObject): com.google.gson.JsonElement {
        val rows = list("connectors")
        val previous = if (id.isEmpty()) null else rows.firstOrNull { it.str("bot_id") == bot && it.str("id") == id }
            ?: throw ApiFailure(404)
        if (method == "GET" && id.isEmpty()) return array(rows.filter { it.str("bot_id") == bot })
        if (method == "GET" && operation == "status") return requireNotNull(previous).deepCopy()
        if (method == "DELETE" && previous != null) {
            rows.remove(previous)
            return JsonObject()
        }
        if (operation == "test" && previous != null && method == "POST") {
            val ok = previous.str("configured").toBoolean()
            val at = Instant.now().toString()
            previous.addProperty("last_test_ok", ok)
            previous.addProperty("last_tested_at", at)
            previous.addProperty("last_test_error", if (ok) "" else "Configure the connector first")
            return json("ok" to ok, "tested_at" to at, "status" to previous.str("status"), "message" to previous.str("last_test_error"))
        }
        val row = previous?.deepCopy() ?: json("bot_id" to bot, "id" to UUID.randomUUID().toString(),
            "kind" to input.str("kind"), "enabled" to false)
        val config = row.obj("config") ?: JsonObject()
        var oneTime = ""
        if (operation == "rotate-secret" && method == "POST") {
            if (!config.str("inbound_enabled").toBoolean()) throw ApiFailure(400)
            oneTime = input.str("inbound_secret").ifEmpty { "whsec_preview_" + UUID.randomUUID() }
            if (!validWebhookSecret(oneTime)) throw ApiFailure(400)
        } else {
            if (operation.isNotEmpty() || method != (if (previous == null) "POST" else "PATCH")) throw ApiFailure(405)
            for (field in listOf("name", "enabled", "trust_mode")) input.get(field)?.let { row.add(field, it.deepCopy()) }
            if (row.str("name").isBlank() || row.str("kind") !in connectorKinds) throw ApiFailure(400)
            input.obj("config")?.entrySet()?.forEach { (key, value) ->
                when (key) {
                    "outbound_secret" -> config.addProperty("has_outbound_secret", value.asString.isNotEmpty())
                    "secret", "app_secret" -> if (value.asString.isNotBlank()) config.addProperty("has_$key", true)
                    else -> config.add(key, value.deepCopy())
                }
            }
            val hook = row.str("kind") == "webhook"
            val inbound = config.str("inbound_enabled").toBoolean()
            val outbound = config.str("outbound_enabled").toBoolean()
            val configured = when (row.str("kind")) {
                "feishu" -> config.str("app_id").isNotBlank() && config.str("has_app_secret").toBoolean()
                "wechat" -> config.str("bot_id").isNotBlank() && config.str("has_secret").toBoolean()
                else -> (inbound || outbound) && (!outbound || validTargetUrl(config.str("target_url"))) &&
                    (!inbound || config.str("rate_limit_per_hour", "60").toIntOrNull() in 1..300)
            }
            if ((hook || row.str("enabled").toBoolean()) && !configured) throw ApiFailure(400)
            if (inbound && config.str("public_id").isEmpty()) {
                val publicId = "wh_" + UUID.randomUUID()
                config.addProperty("public_id", publicId)
                config.addProperty("inbound_url", "https://preview.skiff.test/api/v1/webhooks/inbound/$publicId")
                oneTime = "whsec_preview_" + UUID.randomUUID()
            }
            row.addProperty("configured", configured)
            row.addProperty("status", when {
                !row.str("enabled").toBoolean() -> "disabled"
                hook -> "configured"
                else -> "connected"
            })
        }
        if (oneTime.isNotEmpty()) config.addProperty("inbound_secret_hint", "••••" + oneTime.takeLast(4))
        row.add("config", config)
        if (previous == null) rows.add(row) else rows[rows.indexOf(previous)] = row
        return row.deepCopy().apply { if (oneTime.isNotEmpty()) addProperty("inbound_secret", oneTime) }
    }

    private fun previewSearch(path: String): JsonObject {
        val params = mutableMapOf<String, String>()
        path.substringAfter('?', "").split('&').filter { it.isNotEmpty() }.forEach { pair ->
            val key = URLDecoder.decode(pair.substringBefore('='), "UTF-8")
            val value = URLDecoder.decode(pair.substringAfter('=', ""), "UTF-8")
            if (params.put(key, value) != null) throw ApiFailure(400)
        }
        val scope = SearchScope.entries.firstOrNull { it.wire == (params["scope"] ?: "all") } ?: throw ApiFailure(400)
        val options = SearchOptions(params["q"].orEmpty(), scope, params["bot_id"], params["connector_kind"],
            params["limit"]?.let { it.toIntOrNull() ?: throw ApiFailure(400) } ?: 20)
        if (!options.valid || options.limit !in 1..50 || options.connector?.let { it !in listOf("manual", "feishu", "wechat", "webhook") } == true) throw ApiFailure(400)
        val terms = options.terms.map(::searchFold)
        val phrase = searchFold(options.normalized)
        val members = list("bots").associateBy { it.str("id") }
        if (options.botId != null && options.botId !in members) throw ApiFailure(403)
        val sessions = visibleSessions().filter {
            it.botId in members && (options.botId == null || it.botId == options.botId) &&
                (options.connector == null || options.connector == it.connectorKind.ifBlank { "manual" })
        }
        data class Ranked(val rank: Int, val time: Instant, val id: String, val row: JsonObject)
        fun instant(value: String) = runCatching { Instant.parse(value) }.getOrDefault(Instant.EPOCH)
        fun highlighted(row: JsonObject, text: String, field: String, truncate: Boolean = true): JsonObject = row.apply {
            val (snippet, ranges) = searchExcerpt(text, terms, truncate)
            addProperty(field, snippet)
            add("highlights", gson.toJsonTree(ranges))
        }
        val messageRows = if (SearchScope.Messages !in scope.groups) emptyList() else sessions.flatMap { session ->
            session.messages.mapIndexedNotNull { index, message ->
                if (message.role == "system" || !searchMatches(message.text, terms)) return@mapIndexedNotNull null
                val time = instant(session.lastMessageAt).minusSeconds((session.messages.lastIndex - index).toLong())
                Ranked(if (phrase in searchFold(message.text)) 0 else 1, time, message.id,
                    highlighted(json("message_id" to message.id, "session_id" to session.id, "session_title" to session.title,
                        "bot_id" to session.botId, "bot_name" to members[session.botId]?.str("name"), "role" to message.role,
                        "connector_kind" to session.connectorKind.ifBlank { null }, "closed_at" to session.closedAt.ifBlank { null },
                        "created_at" to time.toString()), message.text, "snippet"))
            }
        }
        val sessionRows = if (SearchScope.Sessions !in scope.groups) emptyList() else sessions.mapNotNull { session ->
            if (!searchMatches(session.title, terms)) return@mapNotNull null
            val title = searchFold(session.title)
            val rank = if (title.startsWith(phrase)) 0 else if (phrase in title) 1 else 2
            val preview = session.preview.ifBlank { session.realMessages.lastOrNull()?.text.orEmpty() }
            val points = preview.codePoints().toArray()
            val textPreview = if (points.size > 160) String(points, 0, 159) + "…" else preview
            Ranked(rank, instant(session.lastMessageAt), session.id, highlighted(json(
                "session_id" to session.id, "bot_id" to session.botId, "bot_name" to members[session.botId]?.str("name"),
                "connector_kind" to session.connectorKind.ifBlank { null }, "closed_at" to session.closedAt.ifBlank { null },
                "last_message_preview" to textPreview, "last_message_at" to session.lastMessageAt), session.title, "title", false))
        }
        val projectRows = if (SearchScope.Projects !in scope.groups) emptyList() else listOf("projects", "project-groups").flatMap { collection ->
            val group = collection == "project-groups"
            list(collection).mapNotNull { entity ->
                val id = entity.str("id")
                val bot = options.botId
                if (bot != null && bot !in relations[id].orEmpty() &&
                    !(if (group) list("projects").any { it.str("group_id") == id && bot in relations[it.str("id")].orEmpty() }
                        else bot in relations[entity.str("group_id")].orEmpty())) return@mapNotNull null
                val taskMatch = if (group || !taskCodePattern.matches(phrase)) null else projectTasks.firstOrNull {
                    it.project_id == id && it.code.equals(phrase, true) && (bot == null || it.bot_id == bot)
                }
                if (taskMatch != null) {
                    return@mapNotNull Ranked(0, instant(taskMatch.updated_at), id,
                        highlighted(json("kind" to "project", "id" to id, "code" to entity.str("code"),
                            "name" to entity.str("name"), "description" to entity.str("description"),
                            "matched_field" to "task_code", "updated_at" to taskMatch.updated_at),
                            "${taskMatch.code} ${taskMatch.title}", "snippet"))
                }
                val fields = listOf("code", "name", "description", "context_note")
                val values = fields.map { entity.str(it) }
                if (!searchMatches(values.joinToString("\n"), terms)) return@mapNotNull null
                val exact = values.take(2).indexOfFirst { searchFold(it) == phrase }
                val field = if (exact >= 0) exact else values.indexOfFirst { value -> terms.any { it in searchFold(value) } }
                if (field < 0) return@mapNotNull null
                val time = if (group) entity.str("updated_at", entity.str("created_at")) else entity.str("created_at")
                Ranked(if (exact >= 0) 0 else maxOf(1, field), instant(time), id,
                    highlighted(json("kind" to if (group) "group" else "project", "id" to id, "code" to values[0],
                        "name" to values[1], "description" to values[2], "matched_field" to fields[field],
                        "updated_at" to time), values[field], "snippet"))
            }
        }
        val groups = mapOf("messages" to messageRows, "sessions" to sessionRows, "projects" to projectRows)
        return json("query" to options.normalized, "terms" to options.terms, "scope" to scope.wire,
            "counts" to groups.mapValues { it.value.size }, "has_more" to groups.mapValues { it.value.size > options.limit }).apply {
            groups.forEach { (key, rows) ->
                add(key, gson.toJsonTree(rows.sortedWith(compareBy<Ranked> { it.rank }.thenByDescending { it.time }.thenBy { it.id })
                    .take(options.limit).map { it.row }))
            }
        }
    }

    override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
        if (path == "/api/v1/cloud/preferences" && method == "PATCH") beforeCloudSave?.invoke()
        if (path.startsWith("/api/v1/cloud/")) return synchronized(this) {
            cloud?.request(path, method, body) ?: throw ApiFailure(404)
        }
        if (path.substringBefore('?') == "/api/v1/search" && method == "GET") return synchronized(this) { previewSearch(path) }
        if (path == "/api/v1/account/upload-target" && method == "PATCH") {
            val selected = body?.str("node_id").orEmpty()
            if (body?.keySet() != setOf("node_id") || selected.isBlank()) throw ApiFailure(400)
            if (selected != CLOUD_UPLOAD_TARGET && agents.none { it.node_id == selected && it.isUploadComputer }) throw ApiFailure(404)
            if (selected != uploadTarget) {
                uploadTarget = selected
                uploadEvent("profile.updated", "profile")
            }
            return json("default_upload_node_id" to uploadTarget)
        }
        if (path == "/api/v1/chat-resources") return json("agents" to chatAgents())
        if (path == "/api/me") return json("subject" to "preview", "user_id" to "preview",
            "cloud_storage" to agents.first { it.isCloud }.let {
                val used = it.storage_used_bytes ?: 0
                val worker = storageBaseline / 3 + cloudFiles.values.sum()
                val quota = it.storage_quota_bytes ?: gib(5)
                CloudUsage(quota,used-worker,worker,used,(quota-used).coerceAtLeast(0))
            })
        if (path == "/api/v1/nodes/register-device") {
            val node = Node.from((body ?: throw ApiFailure(400)).deepCopy().apply {
                addProperty("online", true); addProperty("owned", true)
                val previous = agents.find { it.node_id == str("node_id") }
                addProperty("created_at", previous?.created_at ?: Instant.now().toString())
                addProperty("alias", previous?.alias.orEmpty())
            })
            agents.removeAll { it.node_id == node.node_id }
            agents.add(node)
            return gson.toJsonTree(node)
        }
        if (path == "/api/v1/recommended-skills" && method == "GET")
            return array(recommended.map { recommendationRow(it, false) })
        if (path.startsWith("/api/v1/recommended-skills/")) {
            val rest = path.removePrefix("/api/v1/recommended-skills/")
            val item = recommended.firstOrNull { it.id == rest.substringBefore("/") } ?: throw ApiFailure(404)
            if (method == "GET" && rest == item.id) return recommendationRow(item, true)
            if (method == "POST" && rest == "${item.id}/install") {
                return synchronized(this) {
                    installedRecommendation(item.id)?.let { it.deepCopy().apply { remove("content") } } ?: run {
                        val skill = Skill(UUID.randomUUID().toString(), item.name, item.description, scope = item.scope,
                            source_ref = "recommended:${item.slug}", referenceCount = item.referenceCount,
                            references = item.references, recommendedSkillId = item.id, tags = item.tags)
                        content[skill.id] = item.content.orEmpty()
                        seed("skills", skill)
                        gson.toJsonTree(skill).asJsonObject.apply { remove("content") }
                    }
                }
            }
            throw ApiFailure(404)
        }
        if (path.substringBefore('?').matches(Regex("/api/v1/skills/[^/]+/references"))) {
            if (method != "GET") throw ApiFailure(405)
            val id = path.substringBefore('?').removePrefix("/api/v1/skills/").substringBefore('/')
            val row = list("skills").firstOrNull { it.str("id") == id && it.str("builtin") != "true" } ?: throw ApiFailure(404)
            val file = URLDecoder.decode(path.substringAfter("?path=", ""), "UTF-8")
            if (file.isBlank() || file.startsWith("/") || file.split('/').any { it in setOf(".", "..", "") }) throw ApiFailure(400)
            if (row.rows("references").none { it.str("path") == file }) throw ApiFailure(404)
            val bodyText = previewReferenceContent(file)
            return json("path" to file, "content" to bodyText, "size" to bodyText.toByteArray().size, "binary" to false)
        }
        if (path == "/api/v1/nodes" && method == "GET") return array(agents)
        if (path == "/api/v1/me/profile" && method == "PATCH") return synchronized(this) {
            val fields = body ?: JsonObject()
            if (fields.has("preferred_locale")) previewProfile = previewProfile.copy(preferred_locale = fields.str("preferred_locale").ifBlank { null })
            if (fields.has("preferred_timezone")) previewProfile = previewProfile.copy(preferred_timezone = fields.str("preferred_timezone").ifBlank { null })
            gson.toJsonTree(previewProfile)
        }
        if (path == "/api/v1/me/profile" && method == "GET") return synchronized(this) { gson.toJsonTree(previewProfile) }
        if (path == "/api/v1/me/avatar" && method == "DELETE") return synchronized(this) {
            previewAvatars.clear()
            previewProfile = UserProfile(user_id = "preview")
            gson.toJsonTree(previewProfile)
        }
        if (path == "/api/v1/workspace") return snapshot()
        if (path == "/api/v1/workspace/streams") return json("streams" to liveTurns.map { (id, live) ->
            json("session_id" to id, "bot_id" to previewSession(id).botId, "turn_id" to live.turnId, "seq" to 1, "text" to live.partial)
        })
        if (path == "/api/v1/bot-avatars") return array(SoftAvatarCatalog.preview().assets())
        if (path == "/api/v1/projects/bootstrap") return bootstrap(body ?: JsonObject(), false)
        if (path == "/api/v1/project-groups/bootstrap") return bootstrap(body ?: JsonObject(), true)
        if (path.startsWith("/api/v1/")) {
            val parts = path.removePrefix("/api/v1/").split("/")
            val id = parts.getOrNull(1).orEmpty(); val sub = parts.getOrNull(2).orEmpty()
            val input = body ?: JsonObject()
            if (parts[0] == "nodes" && sub == "probe-agents" && method == "POST") {
                val index = agents.indexOfFirst { it.node_id == id }
                if (index < 0) throw ApiFailure(404)
                val node = agents[index]
                if (!node.canManageExternalAgents() || !node.online) throw ApiFailure(409)
                val probes = externalAgents.map { (engine, _) ->
                    node.agent_probes.firstOrNull { it.engine == engine } ?: AgentProbe(engine, false, false, status = "not_installed")
                }
                agents[index] = node.copy(agent_probes = probes)
                return json("agent_probes" to probes)
            }
            if (parts[0] == "nodes" && sub == "agents" && parts.getOrNull(4) == "reset-credits") {
                return resetCredits(id, parts[3], method, parts.getOrNull(5), input)
            }
            if (parts[0] == "bots" && sub == "chat-defaults" && method == "PATCH")
                throw ApiFailure(409, json("code" to "CHAT_DEFAULTS_PLATFORM_MANAGED"))
            if (parts[0] == "bots" && sub == "sessions") {
                if (method == "POST") {
                    if (list("bots").none { it.str("id") == id }) throw ApiFailure(404)
                    val requested = input.str("session_id")
                    if (input.has("session_id") && !requested.matches(Regex("[0-9a-f]{32}"))) throw ApiFailure(400)
                    val sessionId = requested.ifBlank { newDraftSessionId() }
                    conversations.sessions.firstOrNull { it.id == sessionId }?.let {
                        if (it.botId != id || visibleSession(it)) throw ApiFailure(409)
                        return sessionWire(it)
                    }
                    val locked = Conversation(id = sessionId, botId = id, chatEngine = previewChatEngine)
                    explicitShells.add(sessionId)
                    conversations = conversations.copy(sessions = conversations.sessions + locked)
                    return locked.wire()
                }
                return json("items" to visibleSessions().filter { it.botId == id }.map(::sessionWire))
            }
            if (parts[0] == "bots" && sub == "chat") {
                val message = input.str("message")
                val lazyId = input.str("new_session_id")
                val clientId = input.str("client_message_id")
                val lazy = input.has("new_session_id")
                val ids = input.strings("attachment_ids")
                val refs = input.rows("local_files")
                if (refs.size > MAX_CHAT_DEVICE_FILES || ids.size > 5 || ids.distinct().size != ids.size ||
                    (ids.isEmpty() && refs.isEmpty() && message.isBlank()) ||
                    message.toByteArray().size > 32 * 1024) throw ApiFailure(400)
                if (lazy && (!lazyId.matches(Regex("[0-9a-f]{32}")) || clientId.isBlank() ||
                    clientId.toByteArray().size > 128 || input.str("session_id").isNotBlank() || ids.isNotEmpty()))
                    throw ApiFailure(400)
                val session = if (lazy) lazyId else input.str("session_id")
                if (lazy) {
                    if (list("bots").none { it.str("id") == id }) throw ApiFailure(404)
                    val prior = conversations.sessions.firstOrNull { it.id == session }
                    if (prior != null) {
                        if (prior.botId != id) throw ApiFailure(409)
                        return lazyReceipts[session to clientId]?.deepCopy() ?: throw ApiFailure(409)
                    }
                    val used = storageBaseline + attachments.values.sumOf { it.bytes.size.toLong() }
                    if (used + message.toByteArray().size > gib(5)) throw ApiFailure(413, json("code" to "CLOUD_STORAGE_QUOTA_EXCEEDED"))
                } else if (conversations.sessions.none { it.id == session && it.botId == id }) throw ApiFailure(404)
                val intent = session to clientId
                val signature = gson.toJson(listOf(message, input.str("execute"), input.str("delivery"), input.str("node_id"), ids, refs))
                if (!lazy && clientId.isNotEmpty() && intent in intentFingerprints) {
                    if (intentFingerprints[intent] != signature) throw ApiFailure(409)
                    val old = previewSession(session).messages.find { it.clientMessageId == clientId } ?: throw ApiFailure(409)
                    return previewReceipt(session,old.id)
                }
                val files = ids.map { attachmentId ->
                    attachments[attachmentId]?.takeIf { it.bot == id && it.session == session && it.messageId == null &&
                        it.metadata.str("deleting") != "true" } ?: throw ApiFailure(409)
                }
                if (files.filter { it.metadata.str("kind") == "image" }.sumOf { it.bytes.size.toLong() } > 40L * 1024 * 1024)
                    throw ApiFailure(413, json("code" to "CHAT_IMAGE_SIZE_EXCEEDED"))
                if (input.str("execute") == "true" && ids.isNotEmpty()) throw ApiFailure(400)
                if (lazy) {
                    explicitShells.add(session)
                    conversations = conversations.copy(sessions = conversations.sessions + Conversation(id = session, botId = id, chatEngine = previewChatEngine))
                }
                if (clientId.isNotEmpty()) intentFingerprints[intent] = signature
                if (input.str("execute") == "true") {
                    val route = previewRoute(id, input.str("node_id"))
                    appendTurn(session, message, route.message, route = route, clientId = clientId)
                    if (lazy) return previewReceipt(session, previewSession(session).messages.first().id).apply {
                        addProperty("queued", true)
                        lazyReceipts[session to clientId] = deepCopy()
                    }
                    return json("text" to route.message, "session_id" to session, "execution_route" to route)
                }
                val delegation = newPaiDescription(id, message)
                val propose = delegation == null && (message.contains("关联项目") || message.contains("link project", true))
                val card = if (propose) relationCard(UUID.randomUUID().toString(), list("projects").firstOrNull(),
                    name = t("新项目", "New project"), description = t("提供协作支持", "Provides collaboration support")) else null
                val response = if (delegation != null && chatScope == null) createDelegatedPai(delegation)
                    else card?.str("title") ?: t("【预览】已收到：", "[Preview] Received: ") +
                    message.ifBlank { (files.map { it.metadata.str("filename") } + refs.map { it.str("name") }).joinToString(", ") }
                if (chatScope != null) {
                    val result = enqueuePreviewChat(session, message, files.map { it.metadata }, response, card,
                        interrupt = input.str("delivery") == "interrupt" && !lazy, lazyFirst = lazy, clientId = clientId, refs = refs)
                    if (lazy) lazyReceipts[session to clientId] = result.deepCopy()
                    return result
                }
                appendTurn(session, message, response, files.map { it.metadata }, card = card, clientId = clientId, refs = refs)
                if (lazy) return previewReceipt(session, previewSession(session).messages.first().id).apply {
                    addProperty("queued", true)
                    lazyReceipts[session to clientId] = deepCopy()
                }
                return json("text" to response, "session_id" to session, "question_card" to card,
                    "attachments" to files.map { it.metadata }, "messages" to conversations.sessions.first { it.id == session }.messages.takeLast(2).map { it.wire() })
            }
            if (parts[0] == "sessions") {
                if (sub == "approvals" && method == "POST") {
                    val message = pendingDecision(id, input, "agent-approval")
                    if (message.question_card?.approval_id != parts.getOrNull(3) ||
                        message.approvalState(true, false) != ApprovalState.Pending) throw ApiFailure(409)
                    val status = when (input.str("decision")) {
                        "allow" -> "allowed"
                        "deny" -> "denied"
                        else -> throw ApiFailure(400)
                    }
                    settleCard(id, message, status)
                    return json("task_id" to message.decisionTaskId, "activity_id" to message.id,
                        "approval_id" to message.question_card?.approval_id, "status" to status)
                }
                if (sub == "stop" && method == "POST") {
                    val session = previewSession(id)
                    val turn = session.activeTurnId?.takeIf { input.str("turn_id").isBlank() || it == input.str("turn_id") }
                    val stoppedId = turn?.let { finishPreviewTurn(id, it, stopped = true) }.orEmpty()
                    val all = input.str("scope") == "all" && (input.str("turn_id").isBlank() || turn != null)
                    val queued = session.messages.filter { all && it.role == "user" && it.status == "queued" }
                    val workers = list("workers").filter { all && it.str("session_id") == id &&
                        SessionWorker(it.str("id"), it.str("status")).active }
                    if (all) {
                        workers.forEach { cancelWorker(it.str("id")) }
                        collaborations.replaceAll { if (it.active && it.affectsSession(id)) it.copy(status = "canceled") else it }
                        queued.forEach { row ->
                            queuedReplies.remove(row.id)
                            row.attachments.forEach { attachments.remove(it.id) }
                        }
                        refreshStorage()
                        val current = previewSession(id)
                        updatePreviewSession(current.copy(messages = current.messages.filterNot { it in queued },
                            activeTurnId = null, status = "idle", runtimeActivity = RuntimeActivity(false, false, 0, 0, 0, 0)))
                        changed(id)
                    } else if (turn != null) {
                        if (previewSession(id).activeTurnId == turn) {
                            updatePreviewSession(session.copy(activeTurnId = null))
                            changed(id)
                        }
                        advancePreviewQueue(id)
                    }
                    return json("session" to sessionWire(previewSession(id)), "stopped_turn_id" to turn.orEmpty(),
                        "interrupted_message_id" to stoppedId, "canceled_queued" to queued.size, "canceled_workers" to workers.size)
                }
                if (sub == "queue") {
                    val session = previewSession(id)
                    val messageId = parts.getOrNull(3).orEmpty()
                    val message = session.messages.find { it.id == messageId } ?: throw ApiFailure(404)
                    if (!message.canManageQueue) throw ApiFailure(409)
                    if (method == "DELETE") {
                        message.attachments.forEach { attachment -> attachments.remove(attachment.id) }
                        refreshStorage()
                        queuedReplies.remove(messageId)
                        updatePreviewSession(session.copy(messages = session.messages.filterNot { it.id == messageId }))
                        changed(id)
                        return json()
                    }
                    if (method == "POST" && parts.getOrNull(4) == "interrupt") {
                        session.activeTurnId?.let { finishPreviewTurn(id, it, stopped = true) }
                        startPreviewTurn(id, messageId)
                        return previewReceipt(id, messageId)
                    }
                }
                if (sub == "messages") return json("items" to (conversations.sessions.find { it.id == id } ?: throw ApiFailure(404)).messages.map { it.previewBinding().wire() },
                    "draft_attachments" to drafts(id))
                if (sub == "retry" && method == "POST") {
                    val session = conversations.sessions.find { it.id == id } ?: throw ApiFailure(404)
                    val message = session.messages.find { it.id == input.str("message_id") && (it.role == "user" || it.replyFailed) }
                        ?: throw ApiFailure(404)
                    if (message.status == "sent") return json("session_id" to id, "message_id" to message.id, "text" to session.preview)
                    if (!message.allowsRetry) throw ApiFailure(409)
                    conversations = conversations.messages(id, session.messages.filterNot { it.id == message.id && it.replyFailed }.map {
                        if (it.id == message.id) it.copy(status = "sent", error = "") else it
                    })
                    val reply = t("【预览】重试成功。", "[Preview] Retry succeeded.")
                    conversations = conversations.appendReply(id, reply, viewed = false)
                    return json("session_id" to id, "message_id" to message.id, "text" to reply)
                }
                if (sub == "workspace-action" && method == "POST") {
                    val proposalId = input.str("proposal_id")
                    val choice = input.str("choice")
                    if (choice !in setOf("confirm", "cancel")) throw ApiFailure(400, json("error" to "invalid confirmation choice"))
                    val message = pendingDecision(id, input, "workspace-action")
                    if (message.question_card?.workspace_action?.proposal_id != proposalId) throw ApiFailure(409)
                    val action = requireNotNull(message.question_card?.workspace_action)
                    val now = Instant.now().toString()
                    if (choice == "confirm") {
                        when (action.action) {
                            "update_skill", "delete_skill" -> {
                                val skill = list("skills").find { it.str("id") == action.target_id && it.str("builtin") != "true" }
                                if (skill == null) {
                                    settleCard(id, message, "expired")
                                    throw ApiFailure(409, json("status" to "expired", "error" to "workspace action expired"))
                                }
                                if (action.action == "delete_skill") {
                                    mounts.values.forEach { it.remove(action.target_id) }
                                    content.remove(action.target_id)
                                    list("skills").remove(skill)
                                } else {
                                    skill.addProperty("version", (skill.str("version", "1").toIntOrNull() ?: 1) + 1)
                                    content[action.target_id] = content[action.target_id].orEmpty() + "\n" + t("已按确认更新。", "Updated on confirmation.")
                                }
                            }
                            "disable_device_agent" -> {
                                val nodeIndex = agents.indexOfFirst { n ->
                                    n.agents.any { it.id == action.target_id || "${n.node_id}:${it.engine}" == action.target_id }
                                }
                                val node = agents.getOrNull(nodeIndex)
                                val agent = node?.agents?.firstOrNull { it.id == action.target_id || "${node.node_id}:${it.engine}" == action.target_id }
                                if (node == null || agent == null || !agent.enabled) {
                                    settleCard(id, message, "expired")
                                    throw ApiFailure(409, json("status" to "expired", "error" to "workspace action expired"))
                                }
                                val busyWorkers = list("workers").any { w ->
                                    w.str("node_id") == node.node_id && w.str("engine") == agent.engine &&
                                        SessionWorker(w.str("id"), w.str("status")).active
                                }
                                if (busyWorkers) throw ApiFailure(409, json("code" to "ACTIVE_WORKERS_EXIST", "error" to "ACTIVE_WORKERS_EXIST"))
                                agents[nodeIndex] = node.copy(agents = node.agents.map {
                                    if (it.id == agent.id) it.copy(enabled = false, ready = false) else it
                                })
                            }
                        }
                    }
                    val cardStatus = if (choice == "confirm") "confirmed" else "canceled"
                    val reply = if (choice == "confirm") t("已完成工作台配置变更。", "Workspace configuration updated.")
                        else t("已取消工作台配置变更。", "Workspace configuration change canceled.")
                    settleCard(id, message, cardStatus)
                    conversations = conversations.copy(sessions = conversations.sessions.map { s ->
                        if (s.id != id) s else s.copy(
                            lastMessageAt = now, updatedAt = now, preview = reply
                        )
                    })
                    chatEvent?.invoke(WorkspaceEvent((++eventSeq).toString(), "question.updated", id, json("session_id" to id), "session"))
                    return json("session_id" to id, "status" to cardStatus, "text" to reply)
                }
                if (sub == "worker-decision" && method == "POST") {
                    val message = pendingDecision(id, input, "worker-decision")
                    if (!message.pendingWorkerDecision || message.question_card?.worker_decision?.let {
                            it.worker_id == input.str("worker_id") && it.question_id == input.str("question_id")
                        } != true) throw ApiFailure(409)
                    val question = requireNotNull(message.question_card?.worker_decision)
                    val option = question.optionsWithCancellation(t("取消任务", "Cancel task"))
                        .find { it.id == input.str("option_id") }
                        ?: if (input.str("option_id").isEmpty() && question.kind == "decision" && question.allow_custom_input &&
                            input.str("custom_input").isNotBlank()) WorkerDecisionOption("", "") else throw ApiFailure(400)
                    if (!question.allow_custom_input && input.str("custom_input").isNotBlank()) throw ApiFailure(400)
                    if (option.isCancellation) {
                        cancelWorker(question.worker_id)
                        return json("session_id" to id, "card_status" to "canceled", "text" to t("任务已取消", "Task canceled"))
                    }
                    val cardStatus = "confirmed"
                    val workerStatus = "succeeded"
                    val reply = t("【预览】已确认：", "[Preview] Confirmed: ") + option.label
                    list("workers").firstOrNull { it.str("id") == question.worker_id }?.apply { addProperty("status", workerStatus) }
                    settleCard(id, message, cardStatus)
                    conversations = conversations.copy(sessions = conversations.sessions.map { s ->
                        if (s.id != id) s else s.copy(
                            messages = s.messages.map { if (it.id != message.id) it else it.copy(question_card = it.question_card?.copy(
                                worker_decision = question.copy(answer = WorkerAnswer(option.label, input.str("custom_input"))))) },
                            workers = s.workers.map { if (it.id == question.worker_id) it.copy(status = workerStatus, updated_at = Instant.now().toString()) else it },
                            lastMessageAt = Instant.now().toString(), preview = reply)
                    })
                    return json("session_id" to id, "card_status" to cardStatus, "text" to reply)
                }
                if (sub == "project-relation" && method == "POST") {
                    val session = conversations.sessions.find { it.id == id && it.needsYou } ?: throw ApiFailure(409)
                    val message = pendingDecision(id, input, "project-relation")
                    val card = message.wire().obj("question_card") ?: throw ApiFailure(409)
                    val relation = card.obj("relation") ?: throw ApiFailure(409)
                    if (relation.str("proposal_id") != input.str("proposal_id")) throw ApiFailure(409)
                    val choice = input.str("choice")
                    if (card.rows("fields").first().rows("options").none { it.str("id") == choice }) throw ApiFailure(400)
                    var entity = (list("projects") + list("project-groups")).find { it.str("code") == relation.str("code") }
                    when (choice) {
                        "create_and_link" -> entity = saveEntity("projects", "", json("name" to relation.str("name"),
                            "member_relations" to listOf(json("bot_id" to session.botId, "relation_description" to relation.str("relation_description")))), true)
                        "link_existing" -> updateRelations((entity ?: throw ApiFailure(409)).str("id"),
                            json("member_relations" to listOf(json("bot_id" to session.botId, "relation_description" to relation.str("relation_description")))))
                        "unlink" -> updateRelations((entity ?: throw ApiFailure(409)).str("id"), json("unlink_bot_ids" to listOf(session.botId)))
                        "skip" -> Unit
                    }
                    settleCard(id, message, if (choice == "skip") "canceled" else "confirmed")
                    val reply = t("项目关系已确认。", "Project relationship confirmed.")
                    appendTurn(id, card.rows("fields").first().rows("options").first { it.str("id") == choice }.str("label"), reply)
                    return json("session_id" to id, "text" to reply, "code" to entity?.str("code"), "entity_id" to entity?.str("id"))
                }
                if (sub == "group-question" && method == "POST") {
                    val message = pendingDecision(id, input, "group-bootstrap")
                    if (input.str("confirm") == "false" || input.str("cancel") == "true") {
                        settleCard(id, message, "canceled")
                        val reply = t("已取消建组。", "Group creation canceled.")
                        conversations = conversations.appendReply(id, reply, viewed = false)
                        return json("session_id" to id, "text" to reply, "canceled" to true)
                    }
                    val entity = saveEntity("project-groups", "", input, true)
                    settleCard(id, message, "confirmed")
                    conversations = conversations.appendReply(id, t("已创建项目组。", "Group created."), viewed = false)
                    return entity
                }
                if (sub == "execution") {
                    val session = conversations.sessions.find { it.id == id } ?: throw ApiFailure(404)
                    val message = pendingDecision(id, input, "execution-route")
                    val previous = requireNotNull(message.execution_route)
                    if (input.str("confirm") == "false" || input.str("cancel") == "true") {
                        settleCard(id, message, "canceled")
                        val reply = t("已取消本次执行。", "Execution canceled.")
                        conversations = conversations.appendReply(id, reply, viewed = false)
                        return json("session_id" to id, "text" to reply, "canceled" to true)
                    }
                    val node = input.str("node_id", previous.node_id.orEmpty())
                    val route = previewRoute(session.botId, node)
                    if (route.status != "ready") {
                        settleCard(id, message, "expired")
                        val next = Message("assistant", route.message, id = UUID.randomUUID().toString(),
                            execution_route = route.copy(task_id = message.decisionTaskId)).previewBinding()
                        val chat = previewSession(id)
                        updatePreviewSession(chat.copy(status = "idle", needsYou = true, messages = chat.messages + next))
                        throw ApiFailure(409, json("execution_route" to route, "error" to route.message))
                    }
                    list("bots").first { it.str("id") == session.botId }.apply {
                        addProperty("last_node_id", node); addProperty("last_engine", route.engine)
                    }
                    val timestamp = Instant.now().toString()
                    val title = session.messages.takeWhile { it.id != message.id }.lastOrNull { it.role == "user" }?.text.orEmpty().ifBlank { t("演示任务", "Demo task") }
                    val worker = SessionWorker(UUID.randomUUID().toString(), "succeeded", t("模拟执行", "Simulated run"), updated_at = timestamp)
                    seed("workers", Worker(worker.id, session.botId, title, worker.status, node, route.engine.orEmpty(), worker.summary))
                    list("workers").last().addProperty("session_id", id)
                    settleCard(id, message, "confirmed")
                    conversations = conversations.copy(sessions = conversations.sessions.map { s ->
                        if (s.id != id) s else s.copy(worker_ids = s.worker_ids + worker.id, workers = s.workers + worker,
                            status = "idle", hasUnread = true, unreadCount = s.unreadCount + 1,
                            lastMessageAt = timestamp, preview = title.take(160),
                            messages = s.messages + Message("assistant", "", id = UUID.randomUUID().toString(),
                                worker_ids = listOf(worker.id), workers = listOf(worker)))
                    })
                    return json("session_id" to id, "worker_id" to worker.id, "worker_ids" to listOf(worker.id), "text" to "")
                }
                if (method == "POST" && sub == "close") {
                    val old = conversations.sessions.firstOrNull { it.id == id } ?: throw ApiFailure(404)
                    val closed = old.copy(closedAt = old.closedAt.ifEmpty { Instant.now().toString() })
                    conversations = conversations.copy(sessions = conversations.sessions.map { if (it.id == id) closed else it })
                    return sessionWire(closed)
                }
                if (sub == "read") conversations = conversations.read(id)
                else if (sub == "state" && method == "PATCH") {
                    conversations = conversations.copy(sessions = conversations.sessions.map { s ->
                        if (s.id != id) s else s.copy(status = input.str("status", s.status),
                            needsYou = if (input.has("needs_you")) input.str("needs_you") == "true" else s.needsYou,
                            hasUnread = if (input.has("has_unread")) input.str("has_unread") == "true" else s.hasUnread,
                            unreadCount = if (input.has("has_unread") && input.str("has_unread") == "false") 0 else s.unreadCount,
                            title = input.str("title", s.title))
                    })
                }
                else if (method == "DELETE") {
                    if (conversations.sessions.any { s -> s.id == id && s.workers.any { it.status in setOf("queued", "running", "waiting_user") } })
                        throw ApiFailure(409, json("code" to "ACTIVE_WORKERS_EXIST"))
                    liveTurns.remove(id)?.job?.cancel()
                    previewSession(id).messages.forEach { message ->
                        queuedReplies.remove(message.id)?.waiter?.completeExceptionally(ApiFailure(409,
                            json("error" to "session was reset or deleted", "session_id" to id)))
                    }
                    conversations = conversations.remove(id)
                    removeAttachments { it.session == id }
                }
                return JsonObject()
            }
        }
        val parts = path.substringBefore('?').removePrefix("/api/v1/").split("/")
            .map { java.net.URLDecoder.decode(it, "UTF-8") }
        val type = parts[0]; val id = parts.getOrNull(1).orEmpty(); val sub = parts.getOrNull(2).orEmpty(); val child = parts.getOrNull(3).orEmpty()
        val input = body ?: JsonObject()
        val row = list(type).find { it.str("id") == id }
        val empty = JsonObject()
        if (type == "projects" && sub == "active-tasks" && method == "GET") {
            return json("active_tasks" to activeTasks(row ?: throw ApiFailure(404)))
        }
        if ((type == "tasks" && id.isEmpty() || type == "projects" && sub == "tasks") && method == "GET") {
            if (type == "projects" && row == null) throw ApiFailure(404)
            val query = path.substringAfter('?', "").split('&').filter { '=' in it }.associate {
                it.substringBefore('=') to URLDecoder.decode(it.substringAfter('='), "UTF-8")
            }
            val status = query["status"].orEmpty().ifEmpty { "active" }
            val filter = TaskFilter.entries.firstOrNull { it.wire == status }
            if (status !in setOf("active", "in_progress", "planned", "todo", "doing", "needs-you", "blocked", "done", "canceled", "all")) throw ApiFailure(400)
            val code = query["task_code"]?.takeIf { it.isNotEmpty() }
            val taskId = query["task_id"]?.takeIf { it.isNotEmpty() }
            if (code != null && !taskCodePattern.matches(code)) throw ApiFailure(400)
            if (code != null && taskId != null && projectTasks.none { it.id == taskId && it.code.equals(code, true) }) {
                throw ApiFailure(400)
            }
            val projectId = if (type == "projects") id else query["project_id"]
            val tasks = projectTasks.filter {
                (projectId == null || it.project_id == projectId) && when (status) {
                    "in_progress" -> it.inProgress
                    "active", "all" -> filter == null || filter.includes(it)
                    else -> it.status == status
                } &&
                    (code == null || it.code.equals(code, true)) && (taskId == null || it.id == taskId)
            }.sortedWith(compareByDescending<ProjectTask> { it.updated_at }.thenBy { it.id }).map(::hydrateTask)
            val activities = if (code != null || taskId != null || filter == TaskFilter.Planned) emptyList() else
                independentActivities.filter { projectId == null || it.project_id == projectId }.map(::hydrateActivity)
            return json("tasks" to tasks, "activities" to activities)
        }
        if ((type == "projects" && sub == "tasks" || type == "tasks" && id.isBlank()) && method == "POST") {
            if (type == "projects" && row == null) throw ApiFailure(404)
            val title = input.str("title").trim()
            val description = input.str("description").trim()
            val status = input.str("status", "planned")
            if (title.isBlank() || title.codePointCount(0, title.length) > 120 ||
                description.codePointCount(0, description.length) > 8000 || status !in setOf("planned", "todo", "doing")) throw ApiFailure(400)
            val now = Instant.now().toString()
            val task = ProjectTask(UUID.randomUUID().toString(), id.ifBlank { null }, row?.str("code"), row?.str("name"),
                title = title, description = description, status = status, created_at = now, updated_at = now,
                code = "T-" + (++taskCodeSequence).toString().padStart(3, '0'))
            projectTasks.add(0, task)
            emitTaskChange(task)
            return gson.toJsonTree(task)
        }
        if (type == "projects" && sub == "nodes") {
            if (row == null) throw ApiFailure(404)
            if (method == "GET") return array(projectNodeRelationRows(id))
            if (method == "PATCH") {
                if (child.isBlank() || child.startsWith("browser-")) throw ApiFailure(400, json("error" to "invalid device"))
                val node = agents.find { it.node_id == child && it.owned == true && !it.isTemporary } ?: throw ApiFailure(404, json("error" to "device not found"))
                val desc = input.str("relation_description").trim()
                if (!validNodePurpose(desc) || listOf("sk-", "Bearer ", "ghp_", "-----BEGIN").any { desc.contains(it) }) {
                    throw ApiFailure(400, json("error" to "invalid relation_description"))
                }
                projectNodes.getOrPut(id) { mutableMapOf() }[child] = desc
                chatEvent?.invoke(WorkspaceEvent((++eventSeq).toString(), "project.updated", id, json("project_id" to id), "project"))
                return json("project_id" to id, "node_id" to child, "node_name" to node.displayName, "relation_description" to desc)
            }
            throw ApiFailure(410, json("error" to "PROJECT_NODES_REMOVED"))
        }
        if (type == "tasks") {
            val idx = projectTasks.indexOfFirst { it.id == id || taskCodePattern.matches(id) && it.code.equals(id, true) }
            if (idx < 0) throw ApiFailure(404, json("error" to "task not found"))
            val current = projectTasks[idx]
            val now = Instant.now().toString()
            if (method == "POST" && sub == "start" && current.status !in setOf("planned", "doing")) throw ApiFailure(409)
            if (method == "POST" && sub in setOf("reopen", "start")) {
                val summary = if (input.has("summary")) input.str("summary").trim() else current.summary
                if (summary.codePointCount(0, summary.length) > 4000) {
                    throw ApiFailure(400, json("error" to "invalid task summary"))
                }
                val updated = if (current.status == "doing" && current.summary == summary) current else current.copy(
                    status = "doing", summary = summary, updated_at = now, closed_at = null
                )
                if (updated != current) {
                    projectTasks.removeAt(idx)
                    projectTasks.add(0, updated)
                    emitTaskChange(updated)
                }
                return gson.toJsonTree(hydrateTask(updated)).asJsonObject.apply {
                    addProperty("has_active_workers", taskHasActiveWorkers(updated.id))
                }
            }
            if (method == "POST" && sub in setOf("complete", "cancel")) {
                val targetStatus = if (sub != "cancel") "done" else "canceled"
                if (!current.active && current.status != targetStatus) throw ApiFailure(409, json("error" to "task already closed"))
                val updated = current.copy(
                    status = targetStatus,
                    summary = if (input.has("summary")) input.str("summary").trim() else current.summary,
                    updated_at = now,
                    closed_at = current.closed_at ?: now,
                    activities = current.activities.filterNot { it.activity_type == "needs_you" }
                )
                projectTasks[idx] = updated
                emitTaskChange(updated)
                return gson.toJsonTree(hydrateTask(updated)).asJsonObject.apply {
                    addProperty("has_active_workers", taskHasActiveWorkers(updated.id))
                }
            }
            if (method == "PATCH" && sub.isBlank()) {
                val nextTitle = if (input.has("title")) input.str("title").trim() else current.title
                val nextSummary = if (input.has("summary")) input.str("summary").trim() else current.summary
                val nextDesc = if (input.has("description")) input.str("description").trim() else current.description
                val status = input.str("status", current.status)
                if (nextTitle.isBlank() || nextTitle.codePointCount(0, nextTitle.length) > 120 ||
                    nextSummary.codePointCount(0, nextSummary.length) > 4000 || nextDesc.codePointCount(0, nextDesc.length) > 8000 ||
                    input.has("status") && status !in setOf("planned", "todo", "doing", "needs-you", "done", "canceled")) throw ApiFailure(400)
                val closed = status in setOf("done", "canceled")
                if (!current.active && closed && status != current.status) throw ApiFailure(409)
                val project = if (input.has("project_id")) input.str("project_id").ifBlank { null } else current.project_id
                if (project != null && list("projects").none { it.str("id") == project }) throw ApiFailure(404)
                val updated = current.copy(title = nextTitle, summary = nextSummary, description = nextDesc, status = status,
                    project_id = project, project_code = null, project_name = null,
                    closed_at = if (closed) current.closed_at ?: now else null, updated_at = now)
                projectTasks[idx] = updated
                emitTaskChange(updated)
                return gson.toJsonTree(hydrateTask(updated)).asJsonObject.apply {
                    addProperty("has_active_workers", taskHasActiveWorkers(updated.id))
                }
            }
            throw ApiFailure(405)
        }
        if (type == "collaborations" && sub == "cancel" && method == "POST") {
            val index = collaborations.indexOfFirst { it.id == id }
            if (index < 0) throw ApiFailure(404)
            val order = collaborations[index]
            collaborations[index] = order.copy(status = "canceled")
            changed(order.origin_session_id)
            return json()
        }
        if (type == "workers" && sub == "cancel" && method == "POST") return cancelWorker(id)
        if (type == "bots" && sub == "connectors") {
            if (row == null) throw ApiFailure(404)
            return connectorRequest(id, child, parts.getOrNull(4).orEmpty(), method, input)
        }
        if (type == "schedules") {
            if (method == "GET" && id.isBlank()) return json("schedules" to list(type), "limits" to scheduleLimits)
            val schedule = row ?: throw ApiFailure(404)
            val task = ScheduledTask.from(schedule)
            fun nextRun() = when (task.schedule_kind) {
                "cron" -> nextDailyRun()
                "interval" -> Instant.now().plusSeconds(task.interval_seconds).toString()
                else -> task.run_at
            }
            fun now() = Instant.now().toString()
            when {
                method == "PATCH" && sub.isBlank() -> {
                    val enabled = input.str("enabled") == "true"
                    if (task.completed && enabled) throw ApiFailure(400, json("code" to "SCHEDULE_TIME_IN_PAST"))
                    schedule.addProperty("enabled", enabled)
                    schedule.addProperty("status", if (enabled) "active" else if (task.completed) "completed" else "paused")
                    schedule.addProperty("next_run_at", if (enabled) nextRun() else null)
                    if (enabled) {
                        schedule.addProperty("consecutive_failures", 0)
                        schedule.addProperty("last_error", "")
                    }
                    schedule.addProperty("updated_at", now())
                    return schedule.deepCopy()
                }
                method == "POST" && sub == "run" -> {
                    if (task.running) throw ApiFailure(409, json("code" to "SCHEDULE_ALREADY_RUNNING"))
                    val session = task.session_id?.takeIf { key -> conversations.sessions.any { it.id == key && it.botId == task.executor_bot_id } }
                        ?: conversations.add(task.executor_bot_id).let { (next, created) ->
                            conversations = next
                            created.id
                        }
                    appendTurn(session, task.content, t("【预览】任务已执行。", "[Preview] Task completed."))
                    val enabled = task.schedule_kind != "once" && (task.enabled || task.consecutive_failures >= 3)
                    schedule.addProperty("session_id", session)
                    schedule.addProperty("enabled", enabled)
                    schedule.addProperty("status", if (task.schedule_kind == "once") "completed" else if (enabled) "active" else "paused")
                    schedule.addProperty("next_run_at", if (enabled) nextRun() else null)
                    schedule.addProperty("last_run_at", now())
                    schedule.addProperty("last_run_status", "succeeded")
                    schedule.addProperty("last_error", "")
                    schedule.addProperty("consecutive_failures", 0)
                    schedule.addProperty("updated_at", now())
                    return json("status" to "accepted", "schedule_id" to id)
                }
                method == "DELETE" && sub.isBlank() -> {
                    list(type).remove(schedule)
                    return empty
                }
                else -> throw ApiFailure(405)
            }
        }
        if (type == "notifications") {
            if (method == "GET") {
                val pending = list(type).filter { it.str("status") == "pending" }
                return json("notifications" to if (path.contains("status=all")) list(type) else pending, "pending_count" to pending.size)
            }
            val notice = row ?: throw ApiFailure(404)
            if (sub == "dismiss") {
                notice.addProperty("status", "dismissed")
                notice.addProperty("updated_at", Instant.now().toString())
                return notice.deepCopy()
            }
            if (sub == "retry") {
                request("/api/v1/bots/${notice.str("resource_id")}?async=1", "DELETE", null)
                return json("status" to "accepted", "notification_id" to id)
            }
        }
        if (type == "bots" && method == "DELETE" && sub.isBlank() && path.contains("?async=1")) {
            val bot = row ?: throw ApiFailure(404)
            try {
                request("/api/v1/bots/$id", "DELETE", null)
                list("notifications").filter { it.str("resource_id") == id && it.str("status") == "pending" }.forEach {
                    it.addProperty("status", "resolved")
                    it.addProperty("updated_at", Instant.now().toString())
                }
            } catch (e: ApiFailure) {
                if (bot.str("kind") == "secretary") throw e
                val existing = list("notifications").find { it.str("resource_id") == id && it.str("status") == "pending" }
                val notice = existing ?: json("id" to UUID.randomUUID().toString(), "created_at" to Instant.now().toString())
                    .also { list("notifications").add(it) }
                notice.addProperty("kind", "bot.delete")
                notice.addProperty("title", "删除派派「${bot.str("name")}」失败")
                notice.addProperty("title_en", "Could not delete Pai ${bot.str("name")}")
                notice.addProperty("message", "仍有任务正在执行，请等待完成或停止后再重试。")
                notice.addProperty("message_en", "Tasks are still running. Wait for them to finish or stop them before retrying.")
                notice.addProperty("error_code", "ACTIVE_WORKERS_EXIST")
                notice.addProperty("resource_type", "bot")
                notice.addProperty("resource_id", id)
                notice.addProperty("resource_name", bot.str("name"))
                notice.addProperty("retry_action", "bot.delete")
                notice.add("retry_payload", json("bot_id" to id))
                notice.addProperty("status", "pending")
                notice.addProperty("attempts", (notice.str("attempts").toIntOrNull() ?: 0) + 1)
                notice.addProperty("updated_at", Instant.now().toString())
            }
            return json("status" to "accepted", "bot_id" to id, "bot_name" to bot.str("name"))
        }
        if (type == "nodes" && sub.isBlank() && method == "DELETE") {
            if (id == "cloud") throw ApiFailure(409, json("code" to "CLOUD_NODE_PROTECTED"))
            if (agents.any { it.node_id == id && it.isTemporary }) throw ApiFailure(409)
            if (!agents.removeAll { it.node_id == id }) throw ApiFailure(404)
            if (uploadTarget == id) {
                uploadTarget = CLOUD_UPLOAD_TARGET
                uploadEvent("profile.updated", "profile")
            }
            list("bots").filter { it.str("last_node_id") == id }.forEach { bot ->
                bot.add("last_node_id", com.google.gson.JsonNull.INSTANCE)
                bot.add("last_engine", com.google.gson.JsonNull.INSTANCE)
            }
            return empty
        }
        if (type == "nodes" && sub.isBlank() && method == "PATCH") {
            val index = agents.indexOfFirst { it.node_id == id }
            if (index < 0) throw ApiFailure(404)
            val n = agents[index]
            if (!n.canRename) throw ApiFailure(400)
            val alias = if (input.has("alias")) {
                val value = input.get("alias").takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isString }?.asString
                    ?: throw ApiFailure(400)
                if (!validNodeAlias(value)) throw ApiFailure(400)
                value.trim()
            } else n.alias
            val target = if (input.has("default_worker_engine")) {
                input.str("default_worker_engine").ifBlank { null }.also {
                    if (it != null && n.defaultWorkerCandidates.none { agent -> agent.engine == it }) throw ApiFailure(400)
                }
            } else n.default_worker_engine
            agents[index] = n.copy(default_worker_engine = target, alias = alias)
            return gson.toJsonTree(agents[index])
        }
        if (type == "bots" && sub == "skills") {
            val ids = mounts.getOrPut(id) { mutableSetOf() }
            if (method == "GET") return array(list("skills").filter { it.str("id") in ids })
            if (method == "POST") ids.add(input.str("skill_id")) else ids.remove(child)
            return empty
        }
        if (type == "attachments" && method == "DELETE") {
            val file = attachments[id] ?: throw ApiFailure(404)
            if (file.messageId != null) throw ApiFailure(409)
            removeAttachments { it === file }
            changed(file.session)
            return empty
        }
        if (type in setOf("projects", "project-groups") && sub.isBlank() && method in setOf("POST", "PATCH"))
            return saveEntity(type, id, input, method == "POST")
        if (type == "nodes" && sub == "agents") {
            val index = agents.indexOfFirst { it.node_id == id }
            if (index < 0) throw ApiFailure(404)
            val n = agents[index]
            val old = n.agents.find { if (method == "POST") it.engine == input.str("engine") else it.id == child }
            if (method != "POST" && old == null) throw ApiFailure(404)
            if (n.isCloud && (method != "PATCH" || input.keySet().any { it !in setOf("model", "thinking") }))
                throw ApiFailure(409, json("code" to "CLOUD_AGENT_PROTECTED"))
            val updated = when {
                n.isCloud && old != null -> {
                    val catalog = agentCatalog(n, old)
                    val model = input.str("model", old.model.orEmpty())
                    val thinking = input.str("thinking", old.thinking.orEmpty())
                    if (model.isNotBlank() && model !in catalog?.ids.orEmpty()) throw ApiFailure(400)
                    if (thinking.isNotBlank() && thinking !in supportedThinking(catalog, effectiveModel(catalog, model), true).map { it.first })
                        throw ApiFailure(400)
                    old.copy(model = model, thinking = thinking)
                }
                method == "DELETE" -> null
                else -> {
                    val engine = input.str("engine", old?.engine.orEmpty())
                    val enabled = input.str("enabled", (old?.enabled ?: true).toString()) == "true"
                    NodeAgent(old?.id ?: child.ifBlank { UUID.randomUUID().toString() },
                        engine = engine, name = input.str("name", old?.name ?: externalAgents.firstOrNull { it.first == engine }?.second.orEmpty()),
                        command = input.str("command", old?.command.orEmpty()), enabled = enabled,
                        ready = enabled && n.online && (n.agentAvailability(engine) == AgentAvailability.Available || engine in n.engines),
                        auth_status = old?.auth_status ?: "not_required",
                        quota = old?.quota?.takeIf { enabled && old.engine == engine },
                        model = input.str("model", old?.model.orEmpty()), thinking = input.str("thinking", old?.thinking.orEmpty()))
                }
            }
            val rows = n.agents.filterNot { it.id == old?.id } + listOfNotNull(updated)
            agents[index] = n.copy(agents = rows, engines = rows.filter { it.enabled && it.ready }.map { it.engine }.distinct(), default_worker_engine = n.default_worker_engine
                ?.takeIf { target -> rows.any { it.engine == target && it.enabled } })
            return updated?.let { gson.toJsonTree(it) } ?: empty
        }
        if (type == "skills" && sub == "versions") return json("content" to content[id].orEmpty())
        if (method == "GET") {
            fun exposed(value: JsonObject) = when (type) {
                "bots" -> memberRow(value)
                "projects", "project-groups" -> entityRow(value, type == "project-groups")
                else -> value
            }
            return if (id.isBlank()) array(list(type).map(::exposed)) else exposed(row ?: throw ApiFailure(404))
        }
        if (method == "DELETE") {
            if (type == "skills") {
                val refs = list("bots").filter { id in mounts[it.str("id")].orEmpty() }
                if (refs.isNotEmpty() && !path.contains("?confirm=true")) throw ApiFailure(409, json("bots" to refs))
                mounts.values.forEach { it.remove(id) }
                content.remove(id)
            }
            if (type == "bots") {
                if (row?.str("kind") == "secretary") throw ApiFailure(409, json("code" to "SECRETARY_PROTECTED"))
                if (row == null) throw ApiFailure(404)
                if (conversations.sessions.any { session -> session.botId == id &&
                        session.workers.any { it.status in setOf("queued", "running", "waiting_user") } })
                    throw ApiFailure(409, json("code" to "ACTIVE_WORKERS_EXIST"))
                conversations = SessionBook(conversations.sessions.filterNot { it.botId == id })
                removeAttachments { it.bot == id }
                relations.values.forEach { it.remove(id) }
                mounts.remove(id)
                list("connectors").removeAll { it.str("bot_id") == id }
            }
            if (type == "projects") {
                if (projectTasks.any { it.project_id == id && it.active }) {
                    throw ApiFailure(409, json("error" to "PROJECT_HAS_ACTIVE_TASKS"))
                }
                projectTasks.removeAll { it.project_id == id }
                independentActivities.removeAll { it.project_id == id }
            }
            if (type in setOf("projects", "project-groups")) relations.remove(id)
            if (type == "project-groups") list("projects").filter { it.str("group_id") == id }.forEach { it.add("group_id", com.google.gson.JsonNull.INSTANCE) }
            list(type).remove(row)
            if (type == "items") conversations.sessions.filter { chat ->
                chat.messages.any { it.item_id == id }
            }.forEach { chat ->
                updatePreviewSession(chat.copy(needsYou = needsAttention(chat.id, chat.messages)))
            }
            return empty
        }
        if (type == "bots" && method == "POST") {
            val description = input.str("description").trim()
            if (description.isBlank()) throw ApiFailure(400)
            val created = createPreviewPai(description)
            return memberRow(created)
        }
        val saved = if (method == "POST") json("id" to UUID.randomUUID().toString()) else row ?: throw ApiFailure(404)
        val itemDecision = if (type == "items" && saved.str("status") in setOf("needs-you", "blocked")) {
            val chat = conversations.sessions.singleOrNull { session ->
                session.messages.any { it.item_id == id && it.id == input.str("activity_id") }
            } ?: throw ApiFailure(409)
            chat.id to pendingDecision(chat.id, input, "item")
        } else null
        val normalizedAvatar = if (type == "bots" && input.has("avatar")) {
            val catalog = SoftAvatarCatalog.preview()
            val raw = input.str("avatar")
            if (raw == SoftAvatarCatalog.ELLA_ID) {
                if (saved.str("kind") != "secretary") throw ApiFailure(400)
            } else if (raw !in catalog.ids && raw !in catalog.legacy) throw ApiFailure(400)
            catalog.normalize(raw)
        } else null
        input.entrySet().forEach { (key, value) ->
            if (key != "app_secret" && !(type == "skills" && key == "recommended_skill_id") &&
                (type != "bots" || key in setOf("name", "summary", "avatar"))) saved.add(key, value)
        }
        normalizedAvatar?.let { saved.addProperty("avatar", it) }
        if (type == "skills") {
            if (input.has("content") || input.has("source_ref")) {
                content[saved.str("id")] = input.str("content").ifBlank { t("预览模式不会抓取外部链接。", "Preview does not fetch external links.") }
                saved.addProperty("version", if (method == "POST") 1 else (saved.str("version", "1").toInt() + 1))
                if (input.has("content") && !saved.str("source_ref").startsWith("recommended:")) saved.addProperty("source_ref", "")
            }
        }
        if (itemDecision != null && saved.str("status") !in setOf("needs-you", "blocked")) {
            settleCard(itemDecision.first, itemDecision.second, "confirmed")
        }
        if (method == "POST") list(type).add(saved)
        return if (type == "bots") memberRow(saved) else saved.deepCopy()
    }
}
