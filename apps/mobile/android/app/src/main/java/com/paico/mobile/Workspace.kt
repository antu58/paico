package com.paico.mobile

import com.google.gson.JsonObject
import com.google.gson.JsonArray
import com.google.gson.annotations.SerializedName
import java.time.Instant
import java.util.UUID

data class Account(val subject: String, val user_id: String, val email: String = "")
internal fun JsonObject.paiKind() = str("kind").also { require(it == "member" || it == "secretary") }
data class Bot(val id: String, val name: String, val persona: String = "",
               val skills: Set<String> = emptySet(), val kind: String = "member",
               val role_type: String = "general",
               val avatar: String = "", val avatar_file_id: String = "", val avatar_filename: String = "",
               val last_engine: String? = null, val last_node_id: String? = null,
               val summary: String = "",
               val connectors: List<Connector> = emptyList(), val chat_engine:String = "", val chat_model:String = "", val chat_thinking:String = "", val deletingAt:String = "", val host_node_id: String = "") {
    val avatarId get() = if (protected && avatar.isBlank()) SoftAvatarCatalog.ELLA_ID else avatar
    val protected get() = kind == "secretary"
    fun displayName(english: Boolean): String =
        if (protected && name in setOf("艾拉", "小秘书")) {
            if (english) "Ella" else "艾拉"
        } else name
    companion object {
        fun from(row: JsonObject) = Bot(
            id = row.str("id"), name = row.str("name"), persona = row.str("persona"),
            kind = row.paiKind(), role_type = row.str("role_type", "general"),
            skills = row.strings("skill_ids").toSet(),
            avatar = row.str("avatar"), avatar_file_id = row.str("avatar_file_id"), avatar_filename = row.str("avatar_filename"),
            last_engine = row.str("last_engine").ifBlank { null }, last_node_id = row.str("last_node_id").ifBlank { null },
            summary = row.str("summary"),
            chat_engine = row.str("chat_engine"), chat_model = row.str("chat_model"), chat_thinking = row.str("chat_thinking"),
            connectors = row.rows("connectors").map(Connector::from), deletingAt = row.str("deleting_at"), host_node_id = row.str("host_node_id"))
    }
}
data class NodeAgent(val id: String = "", val engine: String = "", val name: String = "",
                     val enabled: Boolean = true, val auth_status: String = "not_required",
                     val ready: Boolean = false, val quota: AgentQuota? = null,
                     val model: String? = null, val thinking: String? = null, val reason: String? = null) {
    companion object {
        fun from(row: JsonObject): NodeAgent {
            // Optional telemetry must never invalidate the existing Agent record.
            val fields = row.deepCopy().apply { remove("quota") }
            return fields.decode<NodeAgent>().copy(quota = row.obj("quota")?.let(AgentQuota::from))
        }
    }
}
data class Agent(val node: String, val engine: String, val label: String, val online: Boolean) {
    val key get() = "$node:$engine"
}
data class ModelCapability(val id: String, val name: String = id, val is_default: Boolean = false,
                           val supported_thinking_levels: List<String> = emptyList(), val default_thinking: String = "") {
    companion object {
        fun from(row: JsonObject) = ModelCapability(row.str("id"), row.str("name", row.str("id")),
            row.str("is_default") == "true", row.strings("supported_thinking_levels"), row.str("default_thinking"))
    }
}
data class CLIProgress(val action: String, val bytes: Long = 0, val total: Long = 0, val error: String = "")
data class AgentProbe(val engine: String, val found: Boolean, val runnable: Boolean, val reason: String = "",
                      val available: Boolean = runnable, val status: String = "", val version: String = "",
                      val models: List<ModelCapability> = emptyList(), val default_model: String = "", val default_thinking: String = "",
                      val managed: Boolean = false, val latest_version: String = "", val progress: CLIProgress? = null) {
    val running get() = progress != null && progress.error.isEmpty()
    val ready get() = status == "ready" || status == "update_available"
    val updatable get() = status == "update_required" || status == "update_available"
    val primaryAction get() = when {
        running -> if (progress?.action == "uninstall" || progress?.action == "logout") null else "cancel"
        ready -> "toggle"
        status == "needs_login" -> "login"
        updatable -> "update"
        reason == "checking" || reason == "unsupported" -> null
        else -> "install"
    }
    internal val state get() = when (status) {
        "available" -> AgentAvailability.Available
        "unavailable" -> AgentAvailability.Unavailable
        "not_installed" -> AgentAvailability.NotInstalled
        else -> when {
            available -> AgentAvailability.Available
            found -> AgentAvailability.Unavailable
            else -> AgentAvailability.NotInstalled
        }
    }
    companion object {
        fun from(row: JsonObject) = AgentProbe(row.str("engine"), row.str("found") == "true",
            row.str("runnable") == "true", row.str("reason"),
            row.str("available", row.str("runnable")) == "true", row.str("status"), row.str("version"),
            row.rows("models").map(ModelCapability::from), row.str("default_model"), row.str("default_thinking"),
            row.str("managed") == "true", row.str("latest_version"), row.obj("progress")?.let {
                CLIProgress(it.str("action"), it.str("bytes").toLongOrNull() ?: 0, it.str("total").toLongOrNull() ?: 0, it.str("error"))
            })
    }
}
internal enum class AgentAvailability { Available, Unavailable, NotInstalled }
internal val externalAgents = listOf(
    "codex" to "Codex", "claude" to "Claude Code", "gemini" to "Gemini CLI", "agy" to "Agy",
    "zcode" to "ZCode", "copilot" to "GitHub Copilot CLI", "cursor" to "Cursor CLI", "kimi" to "Kimi Code CLI",
    "pi-agent" to "Pi Agent", "opencode" to "OpenCode", "qwen" to "Qwen Code"
)
internal fun Node.agentAvailability(engine: String) = agent_probes.firstOrNull { it.engine == engine }?.state ?: AgentAvailability.NotInstalled
internal fun Node.canManageExternalAgents(): Boolean =
    !isCloud && !isTemporary && owned != false && supports_agents && device_type in setOf("desktop", "server")
internal fun Node.externalAgent(engine: String) = externalRegistrations.firstOrNull { it.engine == engine }
internal fun Node.canSetExternalAgent(engine: String, enabled: Boolean): Boolean =
    canManageExternalAgents() && externalAgents.any { it.first == engine } &&
        if (enabled) online && agentAvailability(engine) == AgentAvailability.Available
        else externalAgent(engine)?.let { it.enabled && it.id.isNotBlank() } == true
/** An explicitly selected Agent remains the target even after a live registry refresh removes it. */
internal fun selectedAgent(agents: List<Agent>, key: String): Agent? {
    if (key.isBlank()) return null
    agents.firstOrNull { it.key == key }?.let { return it }
    val node = key.substringBefore(':')
    val engine = key.substringAfter(':', "")
    return if (node.isNotBlank() && engine.isNotBlank()) Agent(node, engine, "$node / $engine", false) else null
}
data class NodeUpdate(val compatibility: String, val self_update: Boolean = false, val result: String? = null, val client_version: String? = null)

data class Node(val node_id: String, val name: String, val online: Boolean, val engines: List<String>,
                val device_type: String = if (node_id == "cloud") "cloud" else "server",
                val supports_agents: Boolean = engines.isNotEmpty(),
                val supports_file_transfer: Boolean = false, val supports_terminal: Boolean = false,
                val supports_remote_desktop: Boolean = false,
                val mcp_capabilities: List<com.google.gson.JsonElement> = emptyList(), val owned: Boolean? = null,
                val agents: List<NodeAgent> = emptyList(),
                val created_at: String = "",
                val metrics: NodeMetrics? = null,
                val kind: String = if (node_id == "cloud" || device_type == "cloud") "cloud" else "device",
                val default_worker_engine: String? = null, val ephemeral: Boolean = false,
                val agent_probes: List<AgentProbe> = emptyList(),
                @SerializedName("os_version") val osVersion: String? = null,
                val alias: String = "", val tools: List<DeviceTool> = emptyList(),
                val node_update: NodeUpdate? = null, val update_status: String? = null,
                val worker_selection_required: Boolean = false,
                val accepting_work: Boolean? = null) {
    val canSetDeviceWork get() = isPhysical && owned == true && (device_type == "desktop" || device_type == "server")
    val workPaused get() = canSetDeviceWork && accepting_work == false
    val showsDeviceTools get() = owned == true && !isTemporary && device_type in setOf("cloud", "desktop", "server")
    val displayName get() = alias.trim().ifBlank { name }
    val canRename get() = owned == true && !isTemporary
    val isCloud get() = kind == "cloud" || device_type == "cloud" || node_id == "cloud"
    val isPhysical get() = !isCloud && !isTemporary && !node_id.startsWith("browser-") && owned != false
    val isTemporary get() = ephemeral || device_type == "browser"
    val visible get() = !isTemporary || online
    val canTransfer get() = !workPaused && !isTemporary && !isCloud && owned == true && online && supports_file_transfer
    val canTerminal get() = !workPaused && !isTemporary && owned == true && online && supports_terminal
    val canDesktop get() = !workPaused && !isTemporary && owned == true && online && supports_remote_desktop
    val externalRegistrations get() = agents.filter { agent -> externalAgents.any { it.first == agent.engine } }
    val detailCLIs get() = agent_probes.filter { it.managed && (it.running || it.found && externalAgent(it.engine)?.enabled != false) }
    val detailAgents get() = externalRegistrations.filter { it.enabled }
    val defaultWorkerCandidates get() = detailAgents
    val readyWorkerEngine get(): String? {
        val ready = detailAgents.filter { it.ready && it.engine in engines }
        if (default_worker_engine != null) return default_worker_engine.takeIf { id -> ready.any { it.engine == id } }
        return if (worker_selection_required) null else ready.singleOrNull()?.engine
    }
    companion object {
        fun from(row: JsonObject): Node {
            val id = row.str("node_id")
            val engines = row.get("engines")?.takeIf { it.isJsonArray }?.asJsonArray?.map { it.asString }.orEmpty()
            return Node(id, row.str("name"), row.str("online") == "true", engines,
                row.str("device_type", if (id == "cloud") "cloud" else "server"),
                row.str("supports_agents", engines.isNotEmpty().toString()) == "true",
                row.str("supports_file_transfer") == "true", row.str("supports_terminal") == "true",
                row.str("supports_remote_desktop") == "true",
                row.get("mcp_capabilities")?.takeIf { it.isJsonArray }?.asJsonArray?.toList().orEmpty(),
                row.str("owned").toBooleanStrictOrNull(), row.rows("agents").map(NodeAgent::from), row.str("created_at"),
                row.obj("metrics")?.let(NodeMetrics::from),
                row.str("kind", if (id == "cloud" || row.str("device_type") == "cloud") "cloud" else "device"),
                row.str("default_worker_engine").ifBlank { null }, row.str("ephemeral") == "true",
                row.rows("agent_probes").map(AgentProbe::from),
                row.get("os_version")?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isString }
                    ?.asString?.trim()?.takeIf { it.isNotEmpty() }, row.str("alias"), row.deviceTools().orEmpty(),
                row.obj("node_update")?.decode<NodeUpdate>(), row.str("update_status").ifBlank { null },
                row.str("worker_selection_required") == "true",
                row.str("accepting_work").toBooleanStrictOrNull())
        }
    }
}

internal fun validNodeAlias(value: String) =
    value.none { it.isISOControl() || it == '\u2028' || it == '\u2029' } &&
        value.trim().let { it.codePointCount(0, it.length) <= 60 }

data class TaskActivity(val id: String, val activity_type: String, val status: String, val summary: String = "",
                           val task_id: String? = null, val bot_id: String? = null,
                           val session_id: String? = null, val node_id: String? = null, val node_name: String? = null,
                           val node_alias: String? = null, val target_bot_id: String? = null,
                           val target_bot_name: String? = null, val updated_at: String = "",
                           val message_id: String? = null, val action_title: String? = null,
                           val activity_id: String? = null, val decision_kind: String? = null,
                           val approval_id: String? = null, val expires_at: String? = null,
                           val revision: Long? = null, val decision_id: String? = null,
                           val task_epoch: Long? = null, val reply_to_card_id: String? = null,
                           val source_bot_id: String? = null, val source_bot_name: String? = null,
                           val receipt_source: String? = null, val channel_status: String? = null,
                           val created_at: String = "", val created_seq: Long = 0) {
    fun current(task: Task) = task_epoch == null || task_epoch == task.epoch
    fun reviewable(task: Task) = task.active && current(task) && activity_type == "needs_you" && status == "needs-you" &&
        (expires_at == null || runCatching { Instant.parse(expires_at).isAfter(Instant.now()) }.getOrDefault(false)) &&
        !bot_id.isNullOrBlank() && !session_id.isNullOrBlank() && id != task.id
    companion object {
        fun from(row: JsonObject) = TaskActivity(
            id = row.str("id"), activity_type = row.str("activity_type"), status = row.str("status"),
            task_epoch = row.str("task_epoch").toLongOrNull(), reply_to_card_id = row.str("reply_to_card_id").ifBlank { null },
            source_bot_id = row.str("source_bot_id").ifBlank { null }, source_bot_name = row.str("source_bot_name").ifBlank { null },
            receipt_source = row.str("receipt_source").ifBlank { null }, channel_status = row.str("channel_status").ifBlank { null },
            created_at = row.str("created_at"), created_seq = row.str("created_seq").toLongOrNull() ?: 0,
            summary = row.str("summary"),
            task_id = row.str("task_id").ifBlank { null }, bot_id = row.str("bot_id").ifBlank { null },
            session_id = row.str("session_id").ifBlank { null }, node_id = row.str("node_id").ifBlank { null },
            node_name = row.str("node_name").ifBlank { null }, node_alias = row.str("node_alias").ifBlank { null },
            target_bot_id = row.str("target_bot_id").ifBlank { null },
            target_bot_name = row.str("target_bot_name").ifBlank { null }, updated_at = row.str("updated_at"),
            message_id = row.str("message_id").ifBlank { null }, action_title = row.str("action_title").ifBlank { null },
            activity_id = row.str("activity_id").ifBlank { null }, decision_kind = row.str("decision_kind").ifBlank { null },
            revision = row.str("revision").toLongOrNull(), decision_id = row.str("decision_id").ifBlank { null },
            approval_id = row.str("approval_id").ifBlank { null }, expires_at = row.str("expires_at").ifBlank { null }
        )
    }
}
data class Task(val id: String,
                       val bot_id: String? = null, val bot_name: String = "", val session_id: String? = null,
                       val session_title: String = "", val title: String, val description: String = "",
                       val summary: String = "", val status: String = "todo", val created_at: String = "",
                       val updated_at: String = "", val closed_at: String? = null,
                       val activities: List<TaskActivity> = emptyList(), val code: String = "", val version: Long? = null,
                       val epoch: Long = 1, val schedule_id: String? = null, val done_means: String = "",
                       val completion_note: String = "", val cancel_reason: String = "", val last_activity_at: String = "") {
    val terminalNote get() = when (status) {
        "done" -> completion_note
        "canceled" -> cancel_reason
        else -> ""
    }.trim().takeIf { it.isNotEmpty() && it != summary.trim() }
    fun handoffActivity(cardId: String): TaskActivity? = activities.singleOrNull { it.id == cardId }?.takeIf {
        cardId.isNotBlank() && (it.activity_id ?: it.id) == cardId && (it.task_id ?: id) == id &&
            it.activity_type in listOf("device_run", "collaboration", "receipt")
    }
    val reviews get() = activities.filter { it.reviewable(this) }
    val group get() = when {
        activities.any { it.reviewable(this) } -> "needs-you"
        status == "blocked" || status == "needs-you" -> "doing"
        else -> status
    }
    val planned get() = status == "planned"
    val inProgress get() = status in setOf("doing", "needs-you", "blocked")
    fun matches(query: String) = code.contains(query.trim(), ignoreCase = true) ||
        title.contains(query.trim(), ignoreCase = true)
    val active get() = status != "done" && status != "canceled"
    companion object {
        fun from(row: JsonObject) = Task(
            id = row.str("id"), bot_id = row.str("bot_id").ifBlank { null },
            bot_name = row.str("bot_name"), session_id = row.str("session_id").ifBlank { null },
            session_title = row.str("session_title"), title = row.str("title"), description = row.str("description"),
            summary = row.str("summary"), status = row.str("status", "todo"), created_at = row.str("created_at"),
            updated_at = row.str("updated_at"), closed_at = row.str("closed_at").ifBlank { null },
            activities = row.rows("activities").map(TaskActivity::from), code = row.str("code"),
            version = row.str("version").toLongOrNull(), epoch = row.str("epoch").toLongOrNull() ?: 1,
            schedule_id = row.str("schedule_id").ifBlank { null }, done_means = row.str("done_means"),
            completion_note = row.str("completion_note"), cancel_reason = row.str("cancel_reason"), last_activity_at = row.str("last_activity_at")
        )
    }
}
internal val taskCodePattern = Regex("[Tt]-[0-9]+")
internal enum class TaskFilter(val wire: String, val zh: String, val en: String) {
    Open("active", "未完成", "Open"),
    NeedsYou("needs-you", "待你处理", "Needs You"),
    Doing("doing", "进行中", "In Progress"),
    Todo("todo", "待办", "Todo"),
    Planned("planned", "待规划", "Backlog"),
    Done("done", "已完成", "Done"),
    Canceled("canceled", "已取消", "Canceled");
    fun includes(task: Task) = when (this) {
        Open -> task.active
        else -> task.group == wire
    }
    companion object {
        val activeGroups = listOf(NeedsYou, Doing, Todo, Planned)
    }
}

internal fun List<Task>.planQueue() = filter { TaskFilter.Planned.includes(it) }.sortedWith(
    compareBy<Task> { runCatching { java.time.Instant.parse(it.created_at) }.getOrDefault(java.time.Instant.MIN) }
        .thenBy { it.id }
)

data class TaskProjection(val tasks: List<Task> = emptyList()) {
    companion object {
        fun from(row: JsonObject) = TaskProjection(
            row.rows("tasks").map(Task::from)
        )
    }
}
data class TaskMutationResult(val task: Task, val hasActiveWorkers: Boolean) {
    companion object {
        fun from(row: JsonObject) = TaskMutationResult(Task.from(row), row.str("has_active_workers") == "true")
    }
}

internal val taskOrder = compareByDescending<Task> { runCatching { java.time.Instant.parse(it.updated_at) }.getOrNull() }.thenBy { it.id }

internal fun Workspace.withTask(task: Task) = copy(tasks =
    (tasks.filterNot { it.id == task.id } + listOfNotNull(task.takeIf { it.active })).sortedWith(taskOrder))

data class AvatarAsset(val id: String, val file_id: String = "", val filename: String = "", val exclusive_to: String? = null)
data class Skill(val id: String, val name: String, val description: String = "", val version: Int = 1, val scope: String = "both",
                 val source_ref: String = "", val content: String = "", val builtin: Boolean = false,
                 @com.google.gson.annotations.SerializedName("reference_count") val referenceCount: Int = 0,
                 val references: List<SkillReference> = emptyList(),
                 @SerializedName("recommended_skill_id") val recommendedSkillId: String? = null,
                 val tags: List<String> = emptyList()) {
    fun matches(query: String) = matchesSkillSearch(query, name, description, tags)
    companion object {
        fun from(row: JsonObject): Skill {
            val references = row.rows("references").map(SkillReference::from)
            return Skill(row.str("id", row.str("skill_id")), row.str("name"), row.str("description"),
                row.str("version").toIntOrNull() ?: 1, row.str("scope", "both"), row.str("source_ref"),
                row.str("content"), row.str("builtin") == "true",
                row.str("reference_count", row.str("referenceCount")).toIntOrNull() ?: references.size, references,
                row.str("recommended_skill_id").ifBlank { null }, row.strings("tags"))
        }
    }
}
data class Worker(val id: String, val bot_id: String, val task: String, val status: String, val node_id: String,
                  val engine: String, val log_summary: String = "", val model: String? = null, val thinking: String? = null,
                  val session_id: String? = null, val task_id: String? = null, val updated_at: String? = null, val user_id: String? = null,
                  val stop_id: String? = null, val started_at: String? = null) {
    val active get() = status == "queued" || status == "running" || status == "waiting_user"
}
data class Connector(val id: String, val name: String, val kind: String, val enabled: Boolean,
                     val configured: Boolean, val status: String, val config: JsonObject,
                     val last_tested_at: String?, val last_test_ok: Boolean?, val last_test_error: String?,
                     val deliveries: List<BotWebhookDelivery>, val trust_mode: String = "require_approval", val bound_sender: String = "",
                     val default_topic_id: String = "", val topic_unavailable: Boolean = false) {
    companion object {
        fun from(row: JsonObject) = Connector(row.str("id"), row.str("name"), row.str("kind"),
            row.str("enabled").toBoolean(), row.str("configured").toBoolean(), row.str("status"),
            row.obj("config") ?: JsonObject(), row.str("last_tested_at").ifBlank { null },
            row.str("last_test_ok").toBooleanStrictOrNull(), row.str("last_test_error").ifBlank { null },
            row.rows("deliveries").map(BotWebhookDelivery::from),
            row.str("trust_mode").takeIf { it in listOf("bot_judged","full_trust") } ?: "require_approval", row.str("bound_sender"),
            row.str("default_topic_id"), row.str("topic_unavailable").toBoolean())
    }
}

internal val connectorKinds = listOf("feishu", "wechat", "webhook")

data class Workspace(val account: Account? = null, val bots: List<Bot> = emptyList(), val nodes: List<Node> = emptyList(),
                     val skills: List<Skill> = emptyList(),
                     val workers: List<Worker> = emptyList(),
                     val sessions: List<Conversation> = emptyList(), val notifications: List<UserNotification> = emptyList(),
                     val schedules: List<ScheduledTask> = emptyList(), val scheduleLimits: ScheduleLimits = ScheduleLimits(),
                     val cursor: String? = null, val sessionChanges: Set<String>? = null,
                     val collaborations: List<BotCollaboration> = emptyList(),
                     val tasks: List<Task> = emptyList(),
                     val profile: UserProfile? = null,
                     val canvasEnabled: Boolean = false) {
    val userSkills get() = skills.filterNot { it.builtin }
    val scheduleSnapshot get() = ScheduleSnapshot(schedules, scheduleLimits)
    val workNodes get() = nodes.filterNot { it.isTemporary }
    val agents get() = workNodes.flatMap { n -> n.agents.map { Agent(n.node_id, it.engine, "${n.displayName} / ${it.name}", n.online && it.ready) } }
    val secretary get() = bots.firstOrNull { it.protected && it.deletingAt.isBlank() }
    fun canDeleteNode(node: Node) = !node.isCloud && !node.isTemporary && node.owned == true
}

data class QuestionOption(val id: String, val label: String, val recommended: Boolean = false, val reason: String? = null,
                          val online: Boolean? = null, val agent_count: Int? = null)
data class QuestionField(val id: String, val label: String, val mode: String, val options: List<QuestionOption>,
                         val default: List<String> = emptyList(), val custom_input: Boolean = false)
data class WorkerDecisionOption(val id: String, val label: String, val style: String? = null,
    val description: String? = null, val recommended: Boolean = false) {
    // Match the server's cancellation contract rather than the translated label.
    val isCancellation get() = id.lowercase().let {
        it == "cancel" || it == "reject" || (style == "danger" &&
            listOf("cancel", "reject", "deny").any(it::contains))
    }
}
data class WorkerAnswer(val option_label: String, val custom_input: String)
data class WorkerDecision(val worker_id: String, val question_id: String, val kind: String,
                          val title: String, val summary: String, val node_id: String? = null,
                          val node_name: String? = null, val guide: String? = null, val blocked_path: String? = null,
                          val options: List<WorkerDecisionOption> = emptyList(), val allow_custom_input: Boolean = false,
                          val answer: WorkerAnswer? = null, val live: Boolean = false) {
    companion object {
        fun from(row: JsonObject) = WorkerDecision(row.str("worker_id"), row.str("question_id"), row.str("kind"),
            row.str("title"), row.str("summary"), row.str("node_id").ifBlank { null }, row.str("node_name").ifBlank { null },
            row.str("guide").ifBlank { null }, row.str("blocked_path").ifBlank { null },
            row.rows("options").map { WorkerDecisionOption(it.str("id"), it.str("label"), it.str("style").ifBlank { null },
                it.str("description").ifBlank { null }, it.str("recommended") == "true") },
            row.str("allow_custom_input") == "true", row.obj("answer")?.let { WorkerAnswer(it.str("option_label"), it.str("custom_input")) },
            row.str("live_request").isNotBlank())
    }
    val actionable get() = worker_id.isNotBlank() && question_id.isNotBlank() && kind in setOf("permission", "decision")
    fun optionsWithCancellation(cancelLabel: String): List<WorkerDecisionOption> {
        val valid = options.filter { it.id.isNotBlank() }
        return if (valid.any { it.isCancellation }) valid else valid + WorkerDecisionOption("cancel", cancelLabel, "danger")
    }
    fun submission(optionId: String, customInput: String = "") = json("worker_id" to worker_id,
        "question_id" to question_id, "option_id" to optionId).apply {
        require(actionable && (optionsWithCancellation("").any { it.id == optionId } ||
            (optionId.isEmpty() && kind == "decision" && allow_custom_input && customInput.isNotBlank())))
        if (allow_custom_input && customInput.isNotBlank()) addProperty("custom_input", customInput.trim())
    }
}
data class BotCollaboration(val id: String, val title: String, val status: String, val to_bot_id: String,
                            val origin_session_id: String, val target_session_id: String,
                            val progress_note: String = "", val result_summary: String = "", val error_message: String = "",
                            val expect_reply: Boolean = true, val task_id: String? = null, val from_bot_id: String = "",
                            val activity_id: String? = null) {
    val active get() = status in setOf("queued", "running", "waiting_user")
    fun affectsSession(id: String) = target_session_id == id || (origin_session_id == id && expect_reply)
    companion object {
        fun from(row: JsonObject) = BotCollaboration(row.str("id"), row.str("title"), row.str("status"), row.str("to_bot_id"),
            row.str("origin_session_id"), row.str("target_session_id"), row.str("progress_note"), row.str("result_summary"), row.str("error_message"),
            row.get("expect_reply")?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isBoolean }?.asBoolean ?: true, row.str("task_id").ifBlank { null }, row.str("from_bot_id"),
            row.str("activity_id").ifBlank { null })
    }
}
private fun JsonObject.plain(key: String) = get(key)?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isString }?.asString.orEmpty()
private val invisible = Regex("""[\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}]""")
private fun String.visible() = isNotBlank() && !invisible.containsMatchIn(this)
data class WorkspaceAction(val proposal_id: String, val action: String, val target_id: String,
                           val affected_members: List<String> = emptyList(), val node_name: String = "",
                           val paths: List<String> = emptyList(), val reason: String = "") {
    companion object {
        fun from(row: JsonObject) = WorkspaceAction(
            row.plain("proposal_id"), row.plain("action"), row.plain("target_id"), row.strings("affected_members"),
            row.plain("node_name"), row["paths"]?.takeIf { it.isJsonArray }?.asJsonArray?.map {
                // Never drop an invalid element and leave an apparently complete request.
                if (it.isJsonPrimitive && it.asJsonPrimitive.isString) it.asString else ""
            }.orEmpty(), row.plain("reason")
        )
    }
}
data class QuestionCard(val kind: String, val title: String, val name: String, val description: String,
                        val fields: List<QuestionField>,
                        val worker_decision: WorkerDecision? = null, val collaboration: BotCollaboration? = null,
                        val workspace_action: WorkspaceAction? = null,
                        val task_id: String? = null, val activity_id: String? = null, val approval_id: String? = null,
                        val expires_at: String? = null, val operation: String? = null, val target: String? = null,
                        val version: Long? = null, val decision: String = "",
                        val target_kind: String = "", val target_id: String = "", val revision: Long? = null,
                        val decision_id: String? = null, val device: String = "", val bot_id: String? = null,
                        val receipt_failed: Boolean = false) {
    val validAction: Boolean get() {
        val a = workspace_action ?: return false
        if (kind != "workspace-action" || !a.proposal_id.visible() || !a.target_id.visible()) return false
        return a.action in setOf("trigger_update", "disable_device_agent", "update_skill", "delete_skill") &&
            target_kind.isEmpty() && (target_id.isEmpty() || target_id == a.target_id) &&
            a.paths.isEmpty() && a.node_name.isEmpty() && a.reason.isEmpty()
    }
    val deadline get() = expires_at?.let { runCatching { Instant.parse(it).also { date -> date.toEpochMilli() } }.getOrNull() }
    companion object {
        fun from(row: JsonObject): QuestionCard {
            if (row.str("kind") != "workspace-action" &&
                (row.str("target_kind") == "working-folder-grant" || row["workspace_action"]?.isJsonNull == false))
                return QuestionCard("workspace-action", "", "", "", emptyList())
            return QuestionCard(row.str("kind"), row.str("title"), row.str("name"), row.str("description"),
                row.rows("fields").map { field ->
                    QuestionField(field.str("id"), field.str("label"), field.str("mode"), field.rows("options").map { it.decode<QuestionOption>() },
                        field.strings("default"), field.str("custom_input") == "true")
                },
                row.obj("worker_decision")?.takeIf { row.str("kind") == "worker-decision" }?.let(WorkerDecision::from),
                row.obj("collaboration")?.takeIf { row.str("kind") == "bot-collaboration" }?.let(BotCollaboration::from),
                row.obj("workspace_action")?.takeIf { row.str("kind") == "workspace-action" && it.str("proposal_id").isNotBlank() }?.let(WorkspaceAction::from),
                row.plain("task_id").ifBlank { null }, row.plain("activity_id").ifBlank { null }, row.str("approval_id").ifBlank { null },
                row.str("expires_at").ifBlank { null }, row.str("operation").ifBlank { null }, row.str("target").ifBlank { null },
                row["version"]?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isNumber }?.asString?.toLongOrNull(), row.str("decision"),
                row.plain("target_kind"), row.plain("target_id"),
                row["revision"]?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isNumber }?.asString?.toLongOrNull(),
                row["decision_id"]?.takeUnless { it.isJsonNull }?.let { row.plain("decision_id") },
                row.plain("device"), row.plain("bot_id").ifBlank { null }, row.str("receipt_failed") == "true")
        }
    }
}
data class RouteOption(val id: String, val name: String, val online: Boolean, val engines: List<String>, val recommended: Boolean = false)
data class RouteCandidate(val engine: String, val name: String)
data class ExecutionRoute(val status: String, val message: String, val node_id: String? = null, val node_name: String? = null,
                          val engine: String? = null, val options: List<RouteOption>? = null,
                          val model: String? = null, val thinking: String? = null, val candidates: List<RouteCandidate>? = null,
                          val task_id: String? = null, val activity_id: String? = null)
data class AgentModelCatalog(val ids: List<String>, val defaultModel: String?, val models: List<ModelCapability>,
                             val defaultThinking: String)
data class ExecutionConfirmation(val node: String, val engine: String? = null, val model: String? = null,
                                 val thinking: String? = null, val localPath: String? = null) {
    fun payload() = json("confirm" to true, "node_id" to node).apply {
        localPath?.takeIf(String::isNotBlank)?.let { addProperty("local_path", it) }
    }
}
data class Attachment(val id: String, val filename: String, val mime_type: String,
                      val size_bytes: Long, val kind: String, val content_url: String?, val deleting: Boolean = false,
                      val cleared: Boolean = false)
data class SessionWorker(val id: String, val status: String, val summary: String = "",
                         val error: String = "", val updated_at: String = "", val task_id: String? = null,
                         val node_id: String? = null, val stop_id: String? = null, val started_at: String? = null) {
    val canCancel get() = status == "queued" || status == "running"
    val active get() = canCancel || status == "waiting_user"
}
data class MessageSource(val kind: String, val channel: String = "", val bot_name: String = "",
                         val session_id: String? = null, val bot_id: String? = null,
                         val worker_id: String? = null, val collaboration_id: String? = null) {
    companion object {
        fun from(row: JsonObject) = MessageSource(row.str("kind"), row.str("channel"), row.str("bot_name"),
            row.str("session_id").ifBlank { null }, row.str("bot_id").ifBlank { null },
            row.str("worker_id").ifBlank { null }, row.str("collaboration_id").ifBlank { null })
    }
    fun label(english: Boolean): String? {
        val name = when (kind) {
            "collaboration" -> bot_name.ifBlank { if (english) "another Pai" else "其他派派" }
            "forward", "admission" -> when (channel) {
                "feishu" -> if (english) "Feishu" else "飞书"
                "wechat" -> if (english) "WeCom" else "企业微信"
                "webhook" -> "Webhook"
                "session" -> if (english) "another chat" else "其他会话"
                else -> return null
            }
            else -> return null
        }
        return when {
            english -> "From $name"
            kind == "collaboration" || channel == "webhook" -> "来自 $name"
            else -> "来自$name"
        }
    }
}
data class EngineSwitch(val from_engine: String, val to_engine: String, val to_model: String = "")
enum class ApprovalState { Pending, Offline, Submitting, Invalid, Expired, Allowed, Denied }

data class HandoffFile(val kind: String, val ref: String, val display_name: String, val size: Long, val task_id: String?, val managed_copy: Boolean = false)
data class ReportPage(val text: String, val next_offset: Long, val report_chars: Long)
data class HandoffPeer(val session_id: String, val message_id: String)

class HandoffLine(source: String?, peer: String, title: String?, english: Boolean) {
    val incoming = source != "out"
    val system = source == "dispatch" || source == null || source == "unknown"
    val verb = when {
        system && source != "dispatch" -> if (english) "Received" else "收到"
        incoming -> if (english) "From" else "来自"
        else -> if (english) "To" else "发给"
    }
    val name = when {
        source == "dispatch" -> if (english) "Dispatch" else "调度系统"
        system -> if (english) "Feedback" else "反馈"
        else -> peer
    }
    val subject = listOfNotNull(peer.takeIf { system }, markdownSummary(title.orEmpty()).takeIf { it.isNotEmpty() }).joinToString(" · ")
    val label get() = "$verb $name" + if (subject.isEmpty()) "" else " · $subject"
}

data class HandoffCard(
    val id: String, val kind: String, val task_code: String?, val task_id: String?,
    val from_name: String?, val to_name: String?, val from_kind: String, val to_kind: String,
    val reply_to_message_id: String?, val description: String, val result_summary: String?,
    val created_at: String, val created_seq: Long, val outcome: String?, val phase: String?, val status: String,
    val progress_note: String?, val attachments: List<HandoffFile>?, val need_callback: Boolean,
    val reason: String? = null, val output_report_id: String? = null,
    val title: String? = null, val from_bot_id: String? = null, val to_bot_id: String? = null,
    val model: String? = null, val thinking: String? = null, val receipt_source: String? = null,
    val peer: HandoffPeer? = null, val elapsed_ms: Long? = null, val activity_id: String? = null
) {
    fun incoming(current: String?, name: String? = null) =
        if (receipt) from_kind == "device" || current == null || from_bot_id != current
        else to_kind == "pai" && (to_bot_id?.let { it == current } ?: (name != null && name == to_name))

    fun line(name: String, english: Boolean, incoming: Boolean = receipt) =
        HandoffLine(if (!incoming) "out" else if (receipt) receipt_source else "in", name, title, english)

    fun executionLabel(english: Boolean): String? {
        val name = model?.takeIf { it.isNotBlank() } ?: return null
        val level = thinking?.takeIf { it.isNotBlank() }?.let { thinkingLabel(it, english) }
        return listOfNotNull(name, level).joinToString(" · ")
    }
    val receipt get() = kind == "receipt"
    val isReference get() = if (receipt) from_kind == "device" || from_kind == "pai"
        else kind == "request" && from_kind == "pai" && (to_kind == "device" || to_kind == "pai") &&
            (status == "canceled" || (!need_callback && status in listOf("done", "failed")))
    val referenceBody get() = if (receipt) description else result_summary.orEmpty()

    val active get() = !receipt && status in listOf("running", "pending")
}

internal fun handoffText(source: String?, name: String, title: String?, english: Boolean): String {
    val action = when (source) {
        "out" -> if (english) "→ Request to $name" else "→ 向 $name 发起请求"
        "in" -> if (english) "← Request from $name" else "← 收到 $name 的请求"
        "reply" -> if (english) "← Reply from $name" else "← 收到 $name 的回执"
        "dispatch" -> if (english) "← Dispatch feedback · $name" else "← 收到调度反馈 · $name"
        else -> if (english) "← Feedback · $name" else "← 收到反馈 · $name"
    }
    val subject = markdownSummary(title.orEmpty())
    return if (subject.isBlank()) action else "$action · $subject"
}

data class MessageQuote(val message_id: String, val role: String? = null, val content: String? = null, val answered: Boolean = false)

data class Message(val role: String, val text: String, val id: String = "", val question_card: QuestionCard? = null,
                   val execution_route: ExecutionRoute? = null,
                   val attachments: List<Attachment> = emptyList(),
                   val card_status: String? = null, val status: String = "sent", val error: String = "",
                   val attachment_count: Int = attachments.size, val turnId: String? = null, val replyToMessageId: String? = null,
                   val interrupted: Boolean = false, val source: MessageSource? = null, val engineSwitch: EngineSwitch? = null, val clientMessageId: String? = null,
                   val localFiles: List<DeviceFileRef> = emptyList(), val createdAt: String = "", val activityTurnId: String? = null, val retryable: Boolean? = null, val task_card: HandoffCard? = null,
                   val resource: MessageResource? = null,
                   val replyKind: String? = null, val quote: MessageQuote? = null, val awaitingClaim: Boolean? = null,
                   val canvasAck: JsonArray? = null, val canvasEligible: Boolean = false, val memoryUpdate: MemoryUpdate? = null,
                   val topicCard: TopicCard? = null, val summarizedMessages: Long? = null,
                   val position: Long? = null, val thinkingMillis: Long? = null, val toolSteps: List<ToolStep>? = null,
                   val resourceLinks: List<MessageResource> = emptyList(), val fullTextLength: Int? = null) {
    fun completes(turn: String, owner: String? = null, messageId: String? = null) =
        topicCard is TopicCard.Split && activityTurnId == turn ||
        role == "assistant" && task_card == null && !isApproval && question_card?.kind != "bot-collaboration" &&
            question_card?.kind != "workspace-action" && activityTurnId == null &&
            (turnId == turn || (owner != null && replyToMessageId == owner) || id == messageId)
    val isPaiProposal get() = question_card?.kind == "pai-create" || question_card?.kind == "pai-delete"
    val isApproval get() = question_card?.kind == "agent-approval"
    val decisionTaskId get() = question_card?.task_id ?: execution_route?.task_id
    val activityId get() = question_card?.activity_id ?: execution_route?.activity_id
    val bound get() = !decisionTaskId.isNullOrBlank() && id.isNotBlank() && activityId == id
    val decisionKind get() = when {
        question_card?.kind == "workspace-action" -> "workspace-action"
        execution_route != null -> "execution-route"
        else -> question_card?.kind
    }
    fun decisionFields(kind: String, fields: JsonObject): JsonObject {
        require(bound && isPendingCard && decisionKind == kind)
        return fields.deepCopy().apply {
            addProperty("task_id", decisionTaskId)
            addProperty("activity_id", activityId)
        }
    }
    fun approvalState(online: Boolean, submitting: Boolean, now: Instant = Instant.now()): ApprovalState {
        when (card_status) {
            "allowed" -> return ApprovalState.Allowed
            "denied" -> return ApprovalState.Denied
            "expired" -> return ApprovalState.Expired
            null -> Unit
            else -> return ApprovalState.Invalid
        }
        if (!isApproval || !bound || question_card?.approval_id.isNullOrBlank()) return ApprovalState.Invalid
        val deadline = question_card?.deadline ?: return ApprovalState.Invalid
        return when {
            now >= deadline -> ApprovalState.Expired
            submitting -> ApprovalState.Submitting
            !online -> ApprovalState.Offline
            else -> ApprovalState.Pending
        }
    }
    val managedByCollaboration get() = source?.kind == "collaboration"
    val canManageQueue get() = role == "user" && status == "queued" && awaitingClaim != true && !managedByCollaboration
    val replyFailed get() = role == "assistant" && status == "failed"
    val canRetryDelivery get() = role == "user" && status == "failed" && !managedByCollaboration && retryable != false
    val canRetryReply get() = replyFailed && retryable != false && !managedByCollaboration
    val allowsRetry get() = canRetryDelivery || canRetryReply
    val isPendingCard get() = when (decisionKind) {
        "worker-decision", "workspace-action" -> card_status == null || card_status == "pending"
        "pai-create", "pai-delete", "agent-approval", "execution-route", "item-decision" -> card_status == null
        else -> false
    }
    internal fun settleDecision(task: String, activity: String, status: String): Message {
        if (!bound || !isPendingCard || task != decisionTaskId || activity != activityId) return this
        val terminal = if (isApproval) setOf("allowed", "denied", "expired") else setOf("confirmed", "canceled", "expired")
        return if (status in terminal || decisionKind == "pai-delete" && status == "missing") copy(card_status = status) else this
    }
    val pendingWorkspaceAction get() = isPendingCard && bound && role == "assistant" && execution_route == null &&
        question_card?.validAction == true
    val pendingWorkerDecision get() = isPendingCard && question_card?.kind == "worker-decision" && question_card.worker_decision?.actionable == true
    fun wire() = json("id" to id, "role" to role, "content" to text, "reply_kind" to replyKind, "quote" to quote, "created_at" to createdAt, "question_card" to question_card, "task_card" to task_card, "resource_card" to resource?.wire(),
        "execution_route" to execution_route, "attachments" to attachments,
        "card_status" to card_status, "status" to status, "error" to error,
        "attachment_count" to attachment_count, "position" to position, "thinking_ms" to thinkingMillis, "full_text_length" to fullTextLength,
        "turn_id" to turnId, "reply_to_message_id" to replyToMessageId, "activity_turn_id" to activityTurnId, "retryable" to retryable, "awaiting_claim" to awaitingClaim, "client_message_id" to clientMessageId, "interrupted" to interrupted, "source" to source, "engine_switch" to engineSwitch, "memory_update" to memoryUpdate, "local_files" to localFiles).apply {
            summarizedMessages?.let { add("context_compaction", json("summarized_messages" to it)) }
            toolSteps?.let { add("tool_steps", gson.toJsonTree(it)) }
            if (resourceLinks.isNotEmpty()) add("resource_links", gson.toJsonTree(resourceLinks.map { it.wire() }))
            when (val card = topicCard) {
                is TopicCard.Context -> add("topic_context", json("source_session_id" to card.source, "proposal_id" to card.proposal, "context_summary" to card.summary))
                is TopicCard.Split -> add("topic_split", json("proposal_id" to card.proposal, "status" to card.status, "title" to card.title,
                    "context_summary" to card.summary, "session_id" to card.sessionId))
                is TopicCard.Directed -> add("topic_message", json("source_session_id" to card.source, "source_bot_id" to card.bot, "ask" to card.ask, "conclusion" to card.conclusion))
                null -> Unit
            }
        }
    companion object {
        fun from(row: JsonObject) = Message(row.str("role"), row.str("content"), row.str("id"),
            row.obj("question_card")?.let(QuestionCard::from), row.obj("execution_route")?.decode<ExecutionRoute>(),
            row.rows("attachments").map { it.decode<Attachment>() },
            row["card_status"]?.takeUnless { it.isJsonNull }?.let { row.str("card_status", "invalid").ifEmpty { null } }, row.str("status", "sent"), row.str("error"),
            row.str("attachment_count").toIntOrNull() ?: row.rows("attachments").size,
            row.str("turn_id").ifBlank { null }, row.str("reply_to_message_id").ifBlank { null },
            row.str("interrupted") == "true", row.obj("source")?.let(MessageSource::from), row.obj("engine_switch")?.decode<EngineSwitch>(),row.str("client_message_id").ifBlank { null }, row.rows("local_files").map(DeviceFileRef::from),
            row.str("created_at"), row.str("activity_turn_id").ifBlank { null }, row.str("retryable").toBooleanStrictOrNull(), row.obj("task_card")?.decode<HandoffCard>(),
            if (row.str("role") == "assistant") row.obj("resource_card")?.let { MessageResource.parse(it, row.str("id")) } else null,
            row.str("reply_kind").ifBlank { null }, row.obj("quote")?.let {
                MessageQuote(it.str("message_id"), it.str("role").ifBlank { null }, it.str("content").ifBlank { null }, it.str("answered") == "true")
            }, row.str("awaiting_claim").toBooleanStrictOrNull(),
            row.get("canvas_ack")?.takeIf { it.isJsonArray && it.asJsonArray.size() in 1..3 }?.asJsonArray,
            (row.obj("resource_card") != null || row.has("resource_links")) && canvasRow(row), topicCard = TopicCard.from(row),
            position = row.str("position").toLongOrNull()?.takeIf { it > 0 },
            thinkingMillis = row.str("thinking_ms").toLongOrNull()?.takeIf { it >= 0 },
            fullTextLength = row.str("full_text_length").toIntOrNull()?.takeIf { it > 0 },
            resourceLinks = if (row.str("role") == "assistant" && row.str("status") == "sent") row.get("resource_links")
                ?.takeIf { it.isJsonArray }?.asJsonArray?.mapNotNull { value ->
                    val link = value.takeIf { it.isJsonObject }?.asJsonObject ?: return@mapNotNull null
                    MessageResource.parse(link, link.str("id"))?.takeIf { it.kind != "transfer" }
                }.orEmpty()
            else emptyList())
    }
}

internal fun List<Message>.persistedTurn(turn: String, messageId: String? = null): Boolean {
    val owner = firstOrNull { it.role == "user" && it.turnId == turn }
    return owner?.status == "failed" || any { it.completes(turn, owner?.id, messageId) }
}

// A direct send on an idle chat is persisted as queued before its turn is claimed.
internal val Conversation.waitingQueue: List<Message>
    get() {
        val rows = messages.filter { it.role == "user" && it.status == "queued" && it.awaitingClaim != true }
        val head = rows.firstOrNull() ?: return rows
        return if (head.awaitingClaim == null && head.source == null && !head.clientMessageId.isNullOrBlank()) rows.drop(1) else rows
    }

internal fun chatTimeline(messages: List<Message>, live: Message?): List<Message> {
    val visible = messages.uniqueMessages().filterNot {
        it.role == "system" && (it.engineSwitch != null || !it.hasSystemPill && it.toolSteps == null && it.text.isBlank())
    }
    if (visible.all { it.position != null }) {
        val ordered = visible.sortedBy { it.position }
        return if (live?.turnId != null && !ordered.persistedTurn(live.turnId)) ordered + live else ordered
    }
    // Legacy rows have no server position. Reconstruct their turn boundaries once.
    val rows = visible.groupBy {
        runCatching { Instant.parse(it.createdAt).truncatedTo(java.time.temporal.ChronoUnit.MICROS) }.getOrDefault(Instant.EPOCH)
    }.toSortedMap().values.flatMapTo(mutableListOf()) { batch ->
        if (batch.size > 1 && batch.any { it.hasSystemPill }) batch.sortedBy { it.id } else batch
    }
    val users = mutableMapOf<String, Int>()
    val turns = mutableMapOf<String, Int>()
    val nextUser = mutableMapOf<Int, Int>()
    var previous: Int? = null
    rows.forEachIndexed { index, row ->
        if (row.role == "user") {
            users[row.id] = index
            row.turnId?.let { turns[it] = index }
            previous?.let { nextUser[it] = index }
            previous = index
        }
    }
    if (live != null && live.turnId?.let { rows.persistedTurn(it) } != true) rows.add(live)

    // Only infer untagged legacy cards inside a crossed explicit reply boundary.
    val before = mutableMapOf<Int, MutableList<Message>>()
    val moved = mutableSetOf<Int>()
    var legacyOwner: Int? = null
    for (index in rows.indices.reversed()) {
        val row = rows[index]
        if (row.role != "assistant" && row.toolSteps == null) continue
        val turn = row.activityTurnId ?: row.turnId
        val owner = when {
            row.replyToMessageId != null -> users[row.replyToMessageId].also { legacyOwner = it }
            turn != null -> turns[turn].also { if (row === live && it != null) legacyOwner = it }
            row.task_card?.kind == "request" || row.question_card?.kind == "bot-collaboration" -> legacyOwner
            else -> null
        }
        val boundary = nextUser[owner] ?: continue
        if (index < boundary) continue
        before.getOrPut(boundary) { mutableListOf() }.add(row)
        moved.add(index)
    }
    if (moved.isEmpty()) return rows
    return buildList {
        rows.forEachIndexed { index, row ->
            if (index !in moved) {
                before[index]?.let { addAll(it.asReversed()) }
                add(row)
            }
        }
    }
}

internal fun Conversation.workerRows(workspaceWorkers: Map<String, Worker>): Map<String, SessionWorker> {
    val linked = messages.mapNotNull { it.task_card?.id ?: it.question_card?.worker_decision?.worker_id }.toSet()
    return workspaceWorkers.filterValues { it.session_id == id || it.session_id == null && it.id in linked }
        .mapValues { (_, w) -> SessionWorker(w.id, w.status, w.log_summary, task_id = w.task_id,
            node_id = w.node_id, stop_id = w.stop_id, started_at = w.started_at) }
}

private fun List<Message>.uniqueMessages(): List<Message> {
    val ids = mutableMapOf<String, Int>()
    val keys = mutableSetOf<String>()
    return buildList {
        for (row in this@uniqueMessages) {
            val index = ids[row.id]
            if (index != null) {
                if (row.resource != null && get(index).role == "assistant") set(index, row.mergeResource(get(index)))
                continue
            }
            if (row.role == "user" && !row.clientMessageId.isNullOrBlank() && !keys.add(row.clientMessageId)) continue
            if (row.id.isNotBlank()) ids[row.id] = size
            add(row)
        }
    }
}
internal fun JsonObject.obj(key: String) = get(key)?.takeIf { it.isJsonObject }?.asJsonObject
internal fun JsonObject.strings(key: String) = get(key)?.takeIf { it.isJsonArray }?.asJsonArray?.map { it.asString }.orEmpty()
data class RuntimeActivity(
    val running: Boolean, val active_turn: Boolean, val running_workers: Int,
    val active_collaborations: Int, val pending_receipts: Int, val queued_messages: Int
) {
    fun label(english: Boolean) = buildList {
        if (active_turn) add(if (english) "Pai is replying" else "派派回复中")
        if (running_workers > 0) add(if (english) "$running_workers device task${if (running_workers == 1) "" else "s"} active"
            else "$running_workers 个设备任务运行中")
        if (active_collaborations > 0) add(if (english) "Collaborating" else "协作处理中")
        if (pending_receipts > 0) add(if (english) "Results pending" else "等待结果")
        if (queued_messages > 0) add(if (english) "Messages queued" else "消息排队中")
    }.joinToString(" · ")
}

data class MessageWindow(val messages: List<Message>, val before: String, val after: String)

data class Conversation(val id: String = UUID.randomUUID().toString(), val botId: String,
                        val title: String = "", val messages: List<Message> = emptyList(),
                        val status: String = "idle", val unreadCount: Int = 0, val needsYou: Boolean = false,
                        val lastMessageAt: String = "", val updatedAt: String = Instant.now().toString(), val preview: String = "",
                        val draft_attachments: List<Attachment> = emptyList(), val activeTurnId: String? = null, val chatEngine: String? = null, val chat_model:String = "", val chat_thinking:String = "",
                        val sourceBotId: String? = null, val collaborationId: String? = null, val handoffPreview: Boolean = false,
                        val connectorKind: String = "", val closedAt: String = "",
                        val connectorId: String = "", val externalChatId: String = "", val deletingAt: String = "",
                        val runtimeActivity: RuntimeActivity? = null,
                        val beforeCursor: String? = null, val userId: String = "",
                        val isMain: Boolean? = null, val topicStatus: String? = null,
                        val revision: Long? = null, val turnRevision: Long? = null, val window: MessageWindow? = null,
                        val createdAt: String = "", val historyClearedThrough: Long = 0, val historyPending: Boolean = false) {
    fun sameHistory(other: Conversation) = id == other.id && botId == other.botId &&
        (createdAt.isBlank() || other.createdAt.isBlank() || createdAt == other.createdAt) &&
        historyClearedThrough == other.historyClearedThrough
    val visibleMessages get() = window?.messages ?: messages
    val earlierCursor get() = window?.before ?: beforeCursor
    fun message(id: String) = messages.firstOrNull { it.id == id } ?: window?.messages?.firstOrNull { it.id == id }

    internal fun extendHistory(page: Repository.History, newer: Boolean): Conversation {
        val known = visibleMessages.mapTo(mutableSetOf()) { it.id }
        val extra = page.messages.filterNot { it.id in known }
        val items = if (newer) visibleMessages + extra else extra + visibleMessages
        if (window == null) return copy(messages = items, beforeCursor = page.before)
        return copy(window = if (newer) window.copy(messages = items, after = page.after)
            else window.copy(messages = items, before = page.before))
    }
    fun updateCards(change: (Message) -> Message) = copy(messages = messages.map(change),
        window = window?.copy(messages = window.messages.map(change)))
    fun olderThan(old: Conversation?) = old != null && old.id == id && old.botId == botId &&
        (createdAt.isBlank() || old.createdAt.isBlank() || createdAt == old.createdAt) &&
        (historyClearedThrough < old.historyClearedThrough || old.revision != null && (revision ?: -1) < old.revision)
    internal fun olderReceiptThan(old: Conversation): Boolean {
        if (old.revision != null || revision != null) return olderThan(old)
        return runCatching { Instant.parse(old.updatedAt) > Instant.parse(updatedAt) }.getOrDefault(false)
    }
    val realMessages get() = messages.filter { it.role != "system" }
    val unread get() = unreadCount > 0
    val needsCloseConfirmation get() = status == "running" || unread || needsYou
    val needsDeleteConfirmation get() = needsCloseConfirmation || !activeTurnId.isNullOrBlank() ||
        messages.isNotEmpty() || preview.isNotEmpty() || draft_attachments.isNotEmpty()
    val hasAttachments get() = draft_attachments.isNotEmpty() || messages.any { it.attachments.isNotEmpty() || it.attachment_count > 0 }
    fun pendingConfirmation(message: Message): Boolean = message.isPendingCard &&
        (message.isApproval || message.execution_route != null || message.question_card?.kind == "item-decision" || message.isPaiProposal)
    val priority get() = when { needsYou -> 1; unread -> 2; status == "running" -> 3; else -> 4 }
    @Transient val latest = if (lastMessageAt.isBlank()) Instant.MIN else runCatching { Instant.parse(lastMessageAt) }.getOrDefault(Instant.MIN)
    fun wire() = json("id" to id, "bot_id" to botId, "title" to title, "status" to status,
        "user_id" to userId, "is_main" to isMain, "topic_status" to topicStatus,
        "revision" to revision, "turn_revision" to turnRevision, "created_at" to createdAt, "history_cleared_through" to historyClearedThrough,
        "unread_count" to unreadCount, "needs_you" to needsYou, "last_message_at" to lastMessageAt,
        "updated_at" to updatedAt, "next_before_cursor" to beforeCursor, "last_message_preview" to preview, "handoff_preview" to handoffPreview, "messages" to messages.map { message ->
            message.wire().apply { if (message.hasSystemPill || message.toolSteps != null || message.position != null) addProperty("session_id", id) }
        },
        "draft_attachments" to draft_attachments, "active_turn_id" to activeTurnId, "chat_engine" to chatEngine, "chat_model" to chat_model, "chat_thinking" to chat_thinking,
        "source_bot_id" to sourceBotId, "collaboration_id" to collaborationId, "connector_kind" to connectorKind, "closed_at" to closedAt,
        "connector_id" to connectorId, "external_chat_id" to externalChatId, "runtime_activity" to runtimeActivity)
    companion object {
        fun from(row: JsonObject) = Conversation(
            id = row.str("id"), botId = row.str("bot_id"), title = row.str("title"), userId = row.str("user_id"),
            isMain = row["is_main"]?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isBoolean }?.asBoolean,
            topicStatus = row.str("topic_status").ifBlank { null },
            revision = row.str("revision").toLongOrNull()?.takeIf { it > 0 },
            historyPending = row.str("history_pending") == "true", createdAt = row.str("created_at"),
            historyClearedThrough = row.str("history_cleared_through").toLongOrNull() ?: 0,
            turnRevision = row.str("turn_revision").toLongOrNull()?.takeIf { it >= 0 },
            beforeCursor = row.str("next_before_cursor").takeIf { row.has("next_before_cursor") && !row.get("next_before_cursor").isJsonNull }, messages = row.sessionMessages("messages", row.str("id")).uniqueMessages(),
            status = row.str("status", "idle"), unreadCount = row.str("unread_count").toIntOrNull() ?: 0,
            needsYou = row.str("needs_you") == "true", lastMessageAt = row.str("last_message_at"),
            updatedAt = row.str("updated_at"), preview = row.str("last_message_preview"), handoffPreview = row.str("handoff_preview") == "true",
            draft_attachments = row.rows("draft_attachments").map { it.decode<Attachment>() },
            chat_model = row.str("chat_model"), chat_thinking = row.str("chat_thinking"),
            activeTurnId = row.str("active_turn_id").ifBlank { null }, chatEngine = row.str("chat_engine").ifBlank { null },
            sourceBotId = row.str("source_bot_id").ifBlank { null }, collaborationId = row.str("collaboration_id").ifBlank { null },
            connectorKind = row.str("connector_kind"), closedAt = row.str("closed_at"),
            connectorId = row.str("connector_id"), externalChatId = row.str("external_chat_id"), deletingAt = row.str("deleting_at"),
            runtimeActivity = row.obj("runtime_activity")?.decode<RuntimeActivity>())
    }
}
internal val conversationOrder = compareBy<Conversation> { it.priority }
    .thenByDescending { it.needsYou && it.unread }.thenByDescending { it.latest }.thenBy { it.id }
fun visibleConversations(
    sessions: List<Conversation>, draftIds: Set<String> = emptySet(), reservedDrafts: Int = 0
): List<Conversation> {
    val (priority, history) = sessions.sortedWith(conversationOrder).distinctBy { it.id }.partition {
        it.priority < 4 || it.id in draftIds || it.draft_attachments.isNotEmpty()
    }
    return priority + history.take((4 - priority.size - reservedDrafts).coerceAtLeast(0))
}
fun defaultConversation(sessions: List<Conversation>): Conversation? = visibleConversations(sessions).firstOrNull()
/** Local reducer for authoritative session snapshots and offline preview. */
data class SessionBook(val sessions: List<Conversation> = emptyList()) {
    fun add(botId: String): Pair<SessionBook, Conversation> {
        val next = Conversation(botId = botId)
        return copy(sessions = sessions + next) to next
    }
    fun append(id: String, input: String, response: String, viewed: Boolean = true): SessionBook =
        copy(sessions = sessions.map { s -> if (s.id == id) s.copy(
            title = s.title.ifBlank { input.take(32) },
            messages = s.messages + Message("user", input) + Message("assistant", response),
            lastMessageAt = Instant.now().toString(), preview = response,
            unreadCount = if (viewed) 0 else s.unreadCount + 1, status = "idle") else s })
    fun read(id: String) = copy(sessions = sessions.map { if (it.id == id) it.copy(unreadCount = 0) else it })
    fun appendReply(id: String, response: String, viewed: Boolean, status: String = "idle") =
        copy(sessions = sessions.map { s -> if (s.id == id) s.copy(messages = s.messages + Message("assistant", response),
            lastMessageAt = Instant.now().toString(), preview = response, status = status,
            unreadCount = if (viewed) 0 else s.unreadCount + 1) else s })
    fun status(id: String, value: String) = copy(sessions = sessions.map { if (it.id == id) it.copy(status = value) else it })
    fun remove(id: String) = copy(sessions = sessions.filterNot { it.id == id })
    fun messages(id: String, entries: List<Message>) = copy(sessions = sessions.map { if (it.id == id) it.copy(messages = entries) else it })

}

data class Selection(val bot: String = "", val conversation: String = "") {
    fun reconcile(workspace: Workspace, book: SessionBook): Selection {
        val next = bot.takeIf { id -> workspace.bots.any { it.id == id } } ?: workspace.secretary?.id ?: workspace.bots.firstOrNull()?.id.orEmpty()
        if (bot == next && conversation.isBlank()) return this
        return Selection(next, conversation.takeIf { id -> book.sessions.any { it.id == id && it.botId == next } }
            ?: defaultConversation(book.sessions.filter { it.botId == next })?.id.orEmpty())
    }
}

internal inline fun <reified T> JsonObject.decode(): T = gson.fromJson(this, T::class.java)
class SkillReferences(val names: List<String>) : Exception()
/** Omitted domains remain unchanged; a present empty collection is authoritative. */
internal fun mergeWorkspace(previous: Workspace, snapshot: JsonObject, full: Boolean = false): Workspace {
    if (snapshot.has("tasks")) require(snapshot.get("tasks").isJsonArray)
    val owner = snapshot.obj("profile")?.str("user_id")
    require(previous.account == null || owner.isNullOrBlank() || owner == previous.account.user_id)
    fun has(name: String) = snapshot.has(name) && snapshot.get(name).isJsonArray
    val (internalSkills, userSkills) = snapshot.rows("skills").partition { it.str("builtin") == "true" }
    val internalSkillIds = internalSkills.map { it.str("id", it.str("skill_id")) }.toSet()
    val skills = if (has("skills")) userSkills.map(Skill::from) else previous.skills
    val bots = (if (has("bots")) snapshot.rows("bots").map(Bot::from) else previous.bots).map {
        if (has("skills")) it.copy(skills = it.skills - internalSkillIds) else it
    }
    val sessions = if (!has("sessions")) previous.sessions else {
        val known = previous.sessions.associateBy { it.id }
        val rows = snapshot.rows("sessions").map { data ->
            val row = Conversation.from(data)
            val old = known[row.id]
            if (row.olderThan(old)) return@map requireNotNull(old)
            if (old == null || !row.sameHistory(old) || !data.has("changed_message_ids")) return@map row.mergeTopicState(old).mergeResources(old)
            val changed = data.strings("changed_message_ids").toSet()
            val updates = row.messages.filter { it.id in changed }.associateBy { it.id }
            val remaining = updates.toMutableMap()
            fun edited(message: Message): Message? {
                if (message.id !in changed) return message
                remaining.remove(message.id)
                val update = updates[message.id]
                return if (message.status == "sent" && update?.status == "queued") message else update
            }
            val window = if (changed.isEmpty()) old.window else old.window?.let { it.copy(messages = it.messages.mapNotNull(::edited)) }
            val merged = if (changed.isEmpty()) old.messages else old.messages.mapNotNull(::edited) + remaining.values
            row.copy(messages = merged, beforeCursor = old.beforeCursor, window = window).mergeTopicState(old).mergeResources(old)
        }
        if (!has("session_ids")) rows else {
            val ids = snapshot.strings("session_ids").toSet() + rows.map { it.id }
            (previous.sessions.filterNot { it.id in ids } + rows)
                .sortedWith(compareByDescending<Conversation> { it.latest }.thenBy { it.id })
        }
    }
    val profile = if (snapshot.has("profile")) snapshot.obj("profile")?.let(UserProfile::from) else if (full) null else previous.profile
    return previous.copy(cursor = snapshot.str("cursor").ifBlank { null },
        canvasEnabled = snapshot.obj("capabilities")?.get("canvas")?.toString() == "1",
        sessionChanges = if (full) null else if (!has("sessions")) emptySet() else if (has("session_ids"))
            snapshot.strings("session_ids").toSet() + snapshot.rows("sessions").map { it.str("id") } else null,
        bots = bots, skills = skills, sessions = sessions,
        collaborations = if (has("collaborations")) snapshot.rows("collaborations").map(BotCollaboration::from) else previous.collaborations,
        nodes = if (has("nodes")) snapshot.rows("nodes").map(Node::from).filter { it.visible } else previous.nodes,
        tasks = if (has("tasks")) snapshot.rows("tasks").map(Task::from).filter { it.active } else previous.tasks,
        workers = if (has("workers")) snapshot.rows("workers").map { it.decode<Worker>() } else previous.workers,
        notifications = if (has("notifications")) snapshot.rows("notifications").map(UserNotification::from) else previous.notifications,
        schedules = if (has("schedules")) snapshot.rows("schedules").map { row ->
            val task = ScheduledTask.from(row)
            if (row.str("timezone").isBlank() && profile != null) task.copy(timezone = profile.scheduleZone) else task
        } else previous.schedules,
        scheduleLimits = if (snapshot.has("schedule_limits")) ScheduleLimits.from(snapshot.obj("schedule_limits")) else previous.scheduleLimits,
        profile = profile)
}

internal fun systemZone(): String? = runCatching {
    java.time.ZoneId.systemDefault().id.takeIf { it in java.time.ZoneId.getAvailableZoneIds() }
}.getOrNull()

class Repository(
    private val endpoint: Endpoint, private val email: String, private val device: AndroidDevice? = null,
    private val isForeground: () -> Boolean = { true }
) {
    internal suspend fun tokenUsage(days: Int, zone: String? = systemZone()) =
        objectAt("/me/token-usage?days=$days" + (zone?.let { "&tz=${enc(it)}" } ?: "")).decode<TokenUsage>()
    internal val mcp = McpApi(endpoint)
    internal val paiDraft = PaiDraft()
    internal val canvas = (endpoint as? AuthClient)?.canvasClient()
    internal val resources = (endpoint as? AuthClient)?.resourceClient() ?: endpoint as? ResourceClient
    private suspend fun request(part: String, method: String = "GET", body: JsonObject? = null) =
        retryMobileRead(method, part.startsWith("/sessions/") && part.endsWith("/read"), isForeground) {
            endpoint.request("/api/v1" + part, method, body)
        }
    private suspend fun objectAt(part: String, method: String = "GET", body: JsonObject? = null) =
        request(part, method, body).asJsonObject
    internal suspend fun deviceToolsClient(): DeviceToolsClient = when (val source = endpoint) {
        is PreviewEndpoint -> source.deviceToolsClient
        is AuthClient -> source.deviceToolsClient()
        else -> throw DeviceToolsException(DeviceToolFailure.Unavailable)
    }

    private suspend fun rows(part: String) = request(part).asJsonArray.map { it.asJsonObject }
    internal suspend fun search(options: SearchOptions) = SearchResponse.from(objectAt(options.path()))
    internal suspend fun searchMember(id: String): Bot {
        val row = objectAt("/bots/${enc(id)}")
        if (row.str("deleting_at").isNotBlank() || row.str("deleted_at").isNotBlank()) throw ApiFailure(404)
        return Bot.from(row)
    }
    internal suspend fun memberSessions(id: String) =
        objectAt("/bots/${enc(id)}/sessions").rows("items").filter { it.str("deleting_at").isBlank() }.map(Conversation::from)
    internal var hostClient: ((Account) -> HostClient)? = null
    internal suspend fun identity() = retryMobileRead("GET", false, isForeground) { endpoint.request("/api/me") }
        .asJsonObject.decode<Account>().copy(email = email).also {
            if (it.subject.isBlank() || it.user_id.isBlank()) throw SessionExpired()
        }
    private var registered = false
    suspend fun load(previous: Workspace? = null, refreshNodes: Boolean = false,
                     sessionIds: Set<String> = emptySet(), refreshIdentity: Boolean = true,
                     forcedDomains: Set<String> = emptySet(), refreshProfile: Boolean = false, canCommit: () -> Boolean = { true }): Workspace {
        val identity = if (!refreshIdentity && previous?.account != null) previous.account
            else identity()
        suspend fun register() {
            if (registered || device == null) return
            request("/nodes/register-device", "POST", device.payload(identity.subject))
            registered = true
        }
        val old = previous?.takeIf { it.account?.user_id == identity.user_id && it.account.subject == identity.subject }
        hostClient?.let { factory ->
            return factory(identity).load(identity, old, refreshNodes, refreshProfile, forcedDomains, sessionIds, ::register, canCommit)
        }
        register()
        if (!old?.cursor.isNullOrBlank()) {
            val domains = buildSet {
                if (refreshNodes) add("nodes")
                addAll(forcedDomains)
                if (refreshProfile) add("profile")
            }
            val path = buildString {
                append("/workspace/delta?since=").append(enc(old!!.cursor!!)).append("&message_limit=48")
                if (domains.isNotEmpty()) append("&domains=").append(domains.joinToString(","))
                if (sessionIds.isNotEmpty()) append("&session_ids=").append(sessionIds.sorted().joinToString(",") { enc(it) })
            }
            val delta = try { objectAt(path) }
                catch (e: ApiFailure) { if (e.status == 404) null else throw e }
            if (delta != null && delta.str("resync_required") != "true") {
                require(delta.str("cursor").isNotBlank()) { "Missing workspace cursor" }
                return mergeWorkspace(old!!.copy(account = identity), delta)
            }
        }
        val snapshot = objectAt("/workspace?message_limit=48")
        val known = if (snapshot.has("sessions")) old?.sessions.orEmpty() else emptyList()
        return mergeWorkspace(Workspace(account = identity, sessions = known, tasks = old?.tasks.orEmpty()), snapshot, full = true)
    }
    internal suspend fun activeChatStreams(): List<LiveChatStream> =
        try { objectAt("/workspace/streams").rows("streams").mapNotNull(LiveChatStream::from) }
        catch (e: ApiFailure) { if (e.status == 404) emptyList() else throw e }

    private fun connectorPath(botId: String, id: String = "") =
        "/bots/${enc(botId)}/connectors" + if (id.isEmpty()) "" else "/${enc(id)}"
    suspend fun connectors(bot: String) = rows(connectorPath(bot)).map(Connector::from)
    suspend fun saveConnector(bot: String, id: String, body: JsonObject) =
        objectAt(connectorPath(bot, id), if (id.isBlank()) "POST" else "PATCH", body)
    suspend fun connectorStatus(bot: String, id: String) = objectAt(connectorPath(bot, id) + "/status")
    suspend fun testConnector(bot: String, id: String) = objectAt(connectorPath(bot, id) + "/test", "POST", json())
    suspend fun rotateConnectorSecret(bot: String, id: String, secret: String) =
        objectAt(connectorPath(bot, id) + "/rotate-secret", "POST",
            json().apply { if (secret.isNotEmpty()) addProperty("inbound_secret", secret) })
    suspend fun deleteConnector(bot: String, id: String) { request(connectorPath(bot, id), "DELETE") }
    suspend fun closeConversation(id: String) = Conversation.from(objectAt("/sessions/${enc(id)}/close", "POST", json()))

    suspend fun schedules() = ScheduleSnapshot.from(objectAt("/schedules"))
    suspend fun toggleSchedule(id: String, enabled: Boolean) =
        ScheduledTask.from(objectAt("/schedules/${enc(id)}", "PATCH", json("enabled" to enabled)))
    suspend fun runSchedule(id: String) {
        objectAt("/schedules/${enc(id)}/run", "POST")
    }
    suspend fun deleteSchedule(id: String) {
        request("/schedules/${enc(id)}", "DELETE")
    }
    suspend fun paiDecision(sessionId: String, message: Message, decision: String): String {
        require(sessionId.isNotBlank() && message.question_card?.revision == 1L && message.execution_route == null)
        val kind = requireNotNull(message.question_card).kind
        require(message.isPaiProposal && (decision in setOf("confirm", "cancel") || kind == "pai-create" && decision == "preview"))
        val result = objectAt("/sessions/${enc(sessionId)}/$kind", "POST",
            message.decisionFields(kind, json("expected_revision" to 1, "decision" to decision)))
        return result.str("persona")
    }

    suspend fun answerApproval(sessionId: String, message: Message, decision: String): String {
        require(sessionId.isNotBlank() && decision in setOf("allow", "deny"))
        require(message.approvalState(true, false) == ApprovalState.Pending)
        val approval = requireNotNull(message.question_card?.approval_id)
        val result = try {
            objectAt("/sessions/${enc(sessionId)}/approvals/${enc(approval)}", "POST",
                message.decisionFields("agent-approval", json("decision" to decision)))
        } catch (e: ApiFailure) {
            if (e.status != 409) throw e
            // Never replay a decision. Resolve only this original card, even during a live turn.
            return conversationMessages(sessionId).firstOrNull {
                it.id == message.id && it.decisionTaskId == message.decisionTaskId && it.question_card?.approval_id == approval
            }?.card_status?.takeIf { it in setOf("allowed", "denied", "expired") } ?: throw e
        }
        require(result.str("task_id") == message.decisionTaskId && result.str("activity_id") == message.id &&
            result.str("approval_id") == approval && result.str("status") in setOf("allowed", "denied"))
        return result.str("status")
    }
    suspend fun cancelExecution(id: String, message: Message) =
        objectAt("/sessions/${enc(id)}/execution", "POST", message.decisionFields("execution-route", json("confirm" to false)))
    suspend fun submitWorkerDecision(sessionId: String, message: Message, optionId: String, customInput: String = "") {
        val decision = requireNotNull(message.question_card?.worker_decision)
        require(message.pendingWorkerDecision)
        request("/sessions/${enc(sessionId)}/worker-decision", "POST", message.decisionFields("worker-decision", decision.submission(optionId, customInput)))
    }
    suspend fun answerWorkspaceAction(sessionId: String, message: Message, choice: String): JsonObject {
        val proposalId = requireNotNull(message.question_card?.workspace_action?.proposal_id)
        require(sessionId.isNotBlank() && message.pendingWorkspaceAction && choice in setOf("confirm", "cancel"))
        val fields = message.decisionFields("workspace-action", json("proposal_id" to proposalId, "choice" to choice))
        return objectAt("/sessions/${enc(sessionId)}/workspace-action", "POST", fields)
    }
    suspend fun cancelCollaboration(id: String) { request("/collaborations/${enc(id)}/cancel", "POST", json()) }
    suspend fun cancelWorkers(sessionId: String, activities: List<String>) =
        objectAt("/sessions/${enc(sessionId)}/workers/cancel", "POST", json("activities" to activities)).get("canceled_workers").asInt
    /** A conflict containing a new route is a new question, not a failed dispatch to retry automatically. */
    suspend fun confirmExecution(id: String, message: Message, confirmation: ExecutionConfirmation): ExecutionRoute? {
        try {
            objectAt("/sessions/${enc(id)}/execution", "POST", message.decisionFields("execution-route", confirmation.payload()))
            return null
        } catch (e: ApiFailure) {
            if (e.status == 409) e.body.obj("execution_route")?.let { return it.decode<ExecutionRoute>() }
            throw e
        }
    }
    private fun resetCreditsPath(node: String, agent: String) = "/nodes/${enc(node)}/agents/${enc(agent)}/reset-credits"
    suspend fun resetCredits(node: String, agent: String): CodexResetCredits =
        CodexResetCredits.from(endpoint.request("/api/v1" + resetCreditsPath(node, agent)).asJsonObject)
    suspend fun consumeResetCredit(node: String, agent: String, creditId: String?, idempotencyKey: String): CodexResetResult =
        CodexResetResult.from(objectAt(resetCreditsPath(node, agent) + "/consume", "POST",
            json("credit_id" to creditId, "idempotency_key" to idempotencyKey)))
    suspend fun setDefaultWorker(node: Node, engine: String?) {
        require(node.isPhysical && node.supports_agents && node.owned == true)
        val selected = engine?.ifBlank { null }
        require(selected == null || node.defaultWorkerCandidates.any { it.engine == selected })
        objectAt("/nodes/${enc(node.node_id)}", "PATCH", json("default_worker_engine" to selected))
    }
    suspend fun updateClient(node: Node) {
        require(node.canUpdateClient)
        val result = objectAt("/nodes/${enc(node.node_id)}/update", "POST", json())
        check(result.str("node_id") == node.node_id && result.str("status") == "checking")
    }
    suspend fun setDeviceWork(node: Node, enabled: Boolean) {
        require(node.canSetDeviceWork)
        val result = objectAt("/nodes/${enc(node.node_id)}/accepting-work", "PUT", json("accepting_work" to enabled))
        check(result.str("node_id") == node.node_id && result.get("accepting_work").asBoolean == enabled)
    }
    suspend fun renameNode(node: Node, alias: String): String {
        require(node.canRename && validNodeAlias(alias))
        return objectAt("/nodes/${enc(node.node_id)}", "PATCH", json("alias" to alias.trim())).str("alias")
    }
    suspend fun avatars() = rows("/bot-avatars").map { it.decode<AvatarAsset>() }
    internal suspend fun syncZone(account: String, zone: String, current: () -> Boolean): UserProfile? {
        if (account.isBlank() || zone !in java.time.ZoneId.getAvailableZoneIds() || !current()) return null
        val profile = userProfile()
        if (profile.user_id != account || !current()) return null
        if (profile.preferred_timezone == zone) return profile
        return updateRegion("preferred_timezone", zone).takeIf { it.user_id == account }
    }
    suspend fun updateRegion(field: String, value: String?): UserProfile {
        require(field == "preferred_locale" || field == "preferred_timezone")
        return UserProfile.from(objectAt("/me/profile", "PATCH", json(field to value)))
    }
    suspend fun userProfile(): UserProfile = UserProfile.from(objectAt("/me/profile"))
    suspend fun uploadUserAvatar(bytes: ByteArray, mimeType: String, filename: String = "avatar.png"): UserProfile =
        UserProfile.from(endpoint.uploadUserAvatar(bytes, mimeType, filename))
    suspend fun deleteUserAvatar(): UserProfile = UserProfile.from(objectAt("/me/avatar", "DELETE"))
    suspend fun userAvatarContent(userId: String, sha256: String, url: String): ByteArray {
        require(isValidUserAvatarPath(url, userId, sha256))
        return endpoint.userAvatarContent(url)
    }
    suspend fun saveAgent(node: String, agent: NodeAgent) {
        require(node != "cloud")
        save("nodes/${enc(node)}/agents", agent.id, json("model" to agent.model.orEmpty().trim(),
            "thinking" to agent.thinking.orEmpty(), "name" to agent.name, "engine" to agent.engine,
            "enabled" to agent.enabled))
    }
    suspend fun configureAgent(node: Node, agent: NodeAgent, model: String, thinking: String) {
        require(node.isPhysical && agent.id.isNotBlank() && validAgentSelection(agentCatalog(node, agent), model, thinking))
        save("nodes/${enc(node.node_id)}/agents", agent.id, json("model" to model, "thinking" to thinking))
    }
    suspend fun manageCLI(node: Node, engine: String, action: String) {
        require(node.canManageExternalAgents() && node.online && node.agent_probes.any { it.managed && it.engine == engine })
        objectAt("/nodes/${enc(node.node_id)}/cli/${enc(engine)}", "POST", json("action" to action))
    }
    suspend fun probeAgents(node: Node): List<AgentProbe> {
        require(node.canManageExternalAgents() && node.online)
        val result = objectAt("/nodes/${enc(node.node_id)}/probe-agents", "POST")
        require(result.get("agent_probes")?.isJsonArray == true)
        return result.rows("agent_probes").map(AgentProbe::from)
    }
    suspend fun toggleAgent(node: Node, engine: String, enabled: Boolean) {
        require(node.canSetExternalAgent(engine, enabled))
        val collection = "nodes/${enc(node.node_id)}/agents"
        if (enabled) save(collection, "", json("engine" to engine, "enabled" to true))
        else {
            val agent = checkNotNull(node.externalAgent(engine))
            save(collection, agent.id, json("enabled" to false))
        }
    }
    suspend fun deleteAgent(node: String, agent: NodeAgent) {
        require(node != "cloud" && externalAgents.any { it.first == agent.engine })
        delete("nodes/${enc(node)}/agents", agent.id)
    }
    suspend fun deleteNode(id: String) { require(id.isNotBlank()); delete("nodes", id) }
    fun target(collection: String, id: String) = "/$collection" + if (id.isBlank()) "" else "/${enc(id)}"
    suspend fun save(collection: String, id: String, payload: JsonObject): JsonObject =
        objectAt(target(collection, id), if (id.isBlank()) "POST" else "PATCH", payload)
    suspend fun delete(collection: String, id: String) { request(target(collection, id), "DELETE") }
    internal suspend fun createMember(host: String): String {
        val result = objectAt("/bots", "POST", paiDraft.request(host))
        val id = result.str("id")
        require((id.matches(hostRecordId) || endpoint is PreviewEndpoint && id.isNotBlank()) &&
            result.str("setup_status") in setOf("initializing", "ready", "failed") &&
            result.str("host_node_id", host) == host)
        paiDraft.reset()
        return id
    }

    internal suspend fun retrySetup(id: String) {
        require(id.matches(hostRecordId))
        request("/bots/$id/retry-setup", "POST")
    }
    suspend fun saveBot(bot: Bot, before: Bot?): String {
        require(bot.id.isNotBlank())
        val payload = JsonObject()
        if (bot.name != before?.name) payload.addProperty("name", bot.name)
        if (bot.summary != before?.summary) payload.addProperty("summary", bot.summary)
        if (bot.avatar != before?.avatar) payload.addProperty("avatar", bot.avatar)
        return if (payload.size() == 0) bot.id else save("bots", bot.id, payload).str("id", bot.id)
    }
    suspend fun addBotSkill(id: String, skill: String) {
        request("/bots/${enc(id)}/skills", "POST", json("skill_id" to skill))
    }
    suspend fun removeBotSkill(id: String, skill: String) {
        request("/bots/${enc(id)}/skills/${enc(skill)}", "DELETE")
    }
    suspend fun deleteBot(bot: Bot) {
        require(bot.id.isNotBlank())
        delete("bots", bot.id)
    }
    suspend fun deleteBotAsync(bot: Bot) {
        require(endpoint is PreviewEndpoint && bot.id.isNotBlank())
        val reply = objectAt("/bots/${enc(bot.id)}?async=1", "DELETE")
        check(reply.str("status") == "accepted")
    }
    suspend fun retryNotification(id: String) {
        check(objectAt("/notifications/${enc(id)}/retry", "POST").str("status") == "accepted")
    }
    suspend fun dismissNotification(id: String) =
        UserNotification.from(objectAt("/notifications/${enc(id)}/dismiss", "POST"))
    suspend fun tasks(status: String = "active", taskCode: String? = null,
                      taskId: String? = null): TaskProjection {
        val query = listOfNotNull("status" to status, taskCode?.let { "task_code" to it }, taskId?.let { "task_id" to it })
        return TaskProjection.from(objectAt("/tasks" + query.joinToString("&", "?") { (key, value) -> "$key=${enc(value)}" }))
    }
    suspend fun taskCards(id: String, before: Long, cardId: String? = null) =
        objectAt("/tasks?task_id=${enc(id)}&before_card=$before" + (cardId?.let { "&card_id=${enc(it)}" } ?: "")).rows("cards").map { it.decode<HandoffCard>() }
    suspend fun taskReport(task: String, id: String, offset: Long) =
        objectAt("/tasks?task_id=${enc(task)}&report_id=${enc(id)}&offset=$offset").decode<ReportPage>()
    suspend fun createTask(title: String, description: String = "", status: String = "planned",
                                  requestId: String = UUID.randomUUID().toString()): Task {
        val input = json("title" to title.trim(), "status" to status, "client_request_id" to requestId)
        if (description.isNotBlank()) input.addProperty("description", description.trim())
        return Task.from(objectAt("/tasks", "POST", input))
    }
    private fun JsonObject.withTaskVersion(version: Long?) = apply {
        if (version != null) addProperty("expected_version", version)
    }
    suspend fun startTask(taskId: String, version: Long? = null): TaskMutationResult =
        TaskMutationResult.from(objectAt("/tasks/${enc(taskId)}/start", "POST", json().withTaskVersion(version)))
    suspend fun completeTask(taskId: String, version: Long? = null): TaskMutationResult =
        TaskMutationResult.from(objectAt("/tasks/${enc(taskId)}", "PATCH", json("status" to "done").withTaskVersion(version)))
    suspend fun cancelTask(taskId: String, version: Long? = null): TaskMutationResult =
        TaskMutationResult.from(objectAt("/tasks/${enc(taskId)}", "PATCH", json("status" to "canceled").withTaskVersion(version)))
    suspend fun reopenTask(taskId: String, summary: String? = null, version: Long? = null): TaskMutationResult =
        TaskMutationResult.from(objectAt("/tasks/${enc(taskId)}/reopen", "POST",
            (if (summary == null) json() else json("summary" to summary)).withTaskVersion(version)))
    suspend fun patchTask(taskId: String, title: String? = null, summary: String? = null,
                          description: String? = null, status: String? = null, version: Long? = null): TaskMutationResult {
        val fields = JsonObject().withTaskVersion(version)
        mapOf("title" to title?.trim(), "summary" to summary?.trim(),
            "description" to description?.trim(), "status" to status).forEach { (key, value) ->
            if (value != null) fields.addProperty(key, value)
        }
        return TaskMutationResult.from(objectAt("/tasks/${enc(taskId)}", "PATCH", fields))
    }
    suspend fun uploadAttachment(botId: String, sessionId: String, hostId: String, filename: String, mimeType: String, bytes: ByteArray, clientUploadId: String = UUID.randomUUID().toString()) =
        endpoint.uploadAttachment(botId, sessionId, hostId, filename, mimeType, bytes, clientUploadId).decode<Attachment>()
    suspend fun deleteAttachment(id: String) = delete("attachments", id)
    private fun contentPath(attachment: Attachment): String {
        require(!attachment.deleting && !attachment.cleared)
        return requireNotNull(attachment.content_url).also { require(it == "/api/v1/attachments/${enc(attachment.id)}/content") }
    }
    suspend fun attachmentContent(attachment: Attachment): ByteArray {
        val path = contentPath(attachment)
        if (attachment.kind != "image" || attachment.size_bytes <= 2 shl 20) return endpoint.attachmentContent(path)
        require(attachment.size_bytes <= MAX_ATTACHMENT_BYTES)
        val image = ByteArray(attachment.size_bytes.toInt())
        for (start in image.indices step (1 shl 20)) {
            val end = minOf(start + (1 shl 20), image.size)
            val part = endpoint.attachmentRange(path, attachment.size_bytes, start.toLong() until end.toLong())
            require(part.size == end - start)
            part.copyInto(image, start)
        }
        return image
    }
    internal suspend fun attachmentRange(attachment: Attachment, range: LongRange): ByteArray {
        require(range.first >= 0 && range.last in range.first until attachment.size_bytes && range.last - range.first < (1 shl 20))
        return endpoint.attachmentRange(contentPath(attachment), attachment.size_bytes, range)
    }
    suspend fun recommendedSkills() = rows("/recommended-skills").map(RecommendedSkill::from)
    suspend fun recommendedSkill(id: String) = RecommendedSkill.from(objectAt("/recommended-skills/${enc(id)}"))
    suspend fun installRecommendedSkill(id: String) =
        Skill.from(objectAt("/recommended-skills/${enc(id)}/install", "POST", json())).also {
            require(it.id.isNotBlank() && !it.builtin)
        }

    suspend fun skillReferenceContent(id: String, path: String) =
        SkillReferenceContent.from(objectAt("/skills/${enc(id)}/references?path=${enc(path)}"))

    suspend fun saveSkill(skill: Skill, before: Skill?): String {
        val payload = json("name" to skill.name, "description" to skill.description, "scope" to skill.scope, "tags" to skill.tags)
        if (skill.source_ref.isNotBlank() && skill.source_ref != before?.source_ref) payload.addProperty("source_ref", skill.source_ref)
        else if (before == null || skill.content != before.content || skill.source_ref != before.source_ref)
            payload.addProperty("content", skill.content)
        val saved = save("skills", skill.id, payload)
        return saved.str("id", saved.str("skill_id"))
    }
    /** Ask server first, never send confirm=true until a user actually confirms. */
    suspend fun deleteSkill(id: String, confirmed: Boolean = false) {
        try { request("/skills/${enc(id)}" + if (confirmed) "?confirm=true" else "", "DELETE") }
        catch (e: ApiFailure) {
            if (!confirmed && e.status == 409 && e.body.has("bots"))
                throw SkillReferences(e.body.rows("bots").map { it.str("name", it.str("id")) })
            throw e
        }
    }
    suspend fun answerTask(message: Message, status: String, decision: String) {
        val fields = json("status" to status, "decision" to decision, "expected_version" to requireNotNull(message.question_card?.version))
        save("tasks", requireNotNull(message.decisionTaskId), message.decisionFields("item-decision", fields))
    }
    suspend fun createConversation(bot: String, sessionId: String = newDraftSessionId()): Conversation {
        require(sessionId.matches(Regex("[0-9a-f]{32}")))
        val row = objectAt("/bots/${enc(bot)}/sessions", "POST", json("session_id" to sessionId))
        return Conversation.from(row.obj("session") ?: row).also { require(it.id == sessionId && it.botId == bot) }
    }
    // An older server can ignore client_message_id and return a normal page.
    internal suspend fun findAdmission(turn: LocalSend): JsonObject? {
        val path = "/sessions/${enc(turn.id)}/messages?"
        var query = "client_message_id=${enc(turn.key)}"
        val seen = mutableSetOf<String>()
        repeat(3) {
            val page = objectAt(path + query)
            val items = page.rows("items")
            if (turn.canvas != null && (items.size != 1 || page.has("session_id") && page.str("session_id") != turn.id)) return null
            items.firstOrNull {
                it.str("session_id", turn.id) == turn.id && it.str("id").isNotBlank() &&
                    it.str("role") == "user" && it.str("client_message_id") == turn.key &&
                    it.obj("quote")?.str("message_id") == turn.reply?.id
            }?.let { return it }
            if (turn.canvas != null) return null
            val cursor = page.str("next_before_cursor")
            if (cursor.isBlank() || !seen.add(cursor)) return null
            query = "message_limit=30&before_cursor=${enc(cursor)}"
        }
        return null
    }

    data class History(val messages: List<Message>, val drafts: List<Attachment>, val before: String, val after: String)
    suspend fun conversationHistory(id: String, before: String = "", through: String? = null, after: String = ""): History {
        val query = when {
            through != null -> "&message_id=" + enc(through)
            before.isNotEmpty() -> "&before_cursor=" + enc(before)
            after.isNotEmpty() -> "&after_cursor=" + enc(after)
            else -> ""
        }
        val page = objectAt("/sessions/" + enc(id) + "/messages?message_limit=48" + query)
        val rows = page.sessionMessages("items", id).uniqueMessages()
        if (through != null && rows.none { it.id == through && it.engineSwitch == null }) throw ApiFailure(404)
        val drafts = page.rows("draft_attachments").map { it.decode<Attachment>() }
        return History(rows, drafts, page.str("next_before_cursor"), page.str("next_after_cursor"))
    }
    suspend fun conversationMessages(id: String): List<Message> = conversationHistory(id).messages
    suspend fun retryMessage(sessionId: String, messageId: String) =
        objectAt("/sessions/${enc(sessionId)}/retry", "POST", json("message_id" to messageId))
    suspend fun markRead(id: String, through: Long? = null): Conversation? {
        val path = "/sessions/" + enc(id) + "/read"
        if (through == null) {
            request(path, "POST", json())
            return null
        }
        return Conversation.from(objectAt("$path?through_revision=$through", "POST", json()))
    }
    internal val topicBots = (endpoint as? AuthClient)?.topicBots() ?: endpoint
    internal val sessionEndpoint = (endpoint as? AuthClient)?.titleEndpoint() ?: endpoint
    internal suspend fun generateChatSessionTitle(id: String): String =
        sessionEndpoint.request("/api/v1/sessions/${enc(id)}/title/generate", "POST", json()).asJsonObject.getAsJsonPrimitive("title")
            .also { require(it.isString) }.asString

    internal suspend fun updateChatSession(id: String, title: String) =
        Conversation.from(sessionEndpoint.request("/api/v1/sessions/${enc(id)}/state", "PATCH", json("title" to title)).asJsonObject)

    suspend fun resetConversationState(id: String, status: String? = null, needsYou: Boolean? = null) {
        val payload = JsonObject().apply {
            status?.let { addProperty("status", it) }
            needsYou?.let { addProperty("needs_you", it) }
        }
        request("/sessions/${enc(id)}/state", "PATCH", payload)
    }
    internal suspend fun messageFullText(session: String, message: String) =
        objectAt("/sessions/${enc(session)}/messages/${enc(message)}/full-text").str("content").also { require(it.isNotEmpty()) }
    internal suspend fun historyVersion(id: String) = objectAt("/sessions/${enc(id)}/history").str("version").also { require(it.isNotBlank()) }
    internal suspend fun clearSessionHistory(id: String, version: String) =
        objectAt("/sessions/${enc(id)}/history?version=${enc(version)}", "DELETE").str("history_cleared_through").toLong().also { require(it > 0) }
    suspend fun deleteConversation(id: String) { request("/sessions/${enc(id)}", "DELETE") }
    suspend fun chat(bot: String, message: String, conversation: String, execute: Boolean = false, agent: Agent? = null, attachmentIds: List<String> = emptyList()): String =
        chatDelivery(bot, message, conversation, execute, agent, attachmentIds).str("text")

    internal suspend fun chatDelivery(bot: String, message: String, conversation: String, execute: Boolean = false,
                                      agent: Agent? = null, attachmentIds: List<String> = emptyList(),
                                      interrupt: Boolean = false, newSessionId: String? = null,
                                      clientMessageId: String? = newDraftSessionId(),
                                      localFiles: List<DeviceFileRef> = emptyList(), reply: ReplyTarget? = null, explicitQueue: Boolean = false,
                                      canvas: List<CanvasEdit> = emptyList(), observedTurn: String? = null): JsonObject {
        require(!execute || (attachmentIds.isEmpty() && localFiles.isEmpty()))
        require(localFiles.size <= MAX_CHAT_DEVICE_FILES)
        require(newSessionId == null || (conversation.isBlank() && attachmentIds.isEmpty() &&
            newSessionId.matches(Regex("[0-9a-f]{32}")) && !clientMessageId.isNullOrBlank() &&
            clientMessageId.toByteArray(Charsets.UTF_8).size <= 128))
        val payload = json("message" to message, "delivery" to if (interrupt) "interrupt" else "queue")
        if (interrupt && newSessionId == null && !observedTurn.isNullOrBlank()) payload.addProperty("turn_id", observedTurn)
        if (canvas.isNotEmpty()) {
            require(!execute && agent == null && reply == null && newSessionId == null && canvas.all { it.key.session == conversation })
            payload.add("canvas_states", gson.toJsonTree(canvas.map { it.wire() }))
        }
        if (explicitQueue) payload.addProperty("explicit_queue", true)
        if (reply != null) {
            require(!execute && conversation.isNotBlank() && !clientMessageId.isNullOrBlank() && reply.valid)
            payload.addProperty("quoted_message_id", reply.id)
        } else payload.addProperty("execute", execute)
        if (reply?.question == true) {
            require(message.isNotBlank() && !interrupt && agent == null && attachmentIds.isEmpty() && localFiles.isEmpty())
            reply.version?.let { payload.addProperty("expected_version", it) }
        } else payload.add("attachment_ids", gson.toJsonTree(attachmentIds))
        if (localFiles.isNotEmpty()) payload.add("local_files", gson.toJsonTree(localFiles.distinctBy(DeviceFileRef::key)))
        payload.addProperty("client_message_id", clientMessageId ?: newDraftSessionId())
        if (newSessionId != null) {
            payload.addProperty("new_session_id", newSessionId)
        } else payload.addProperty("session_id", conversation)
        agent?.let { payload.addProperty("node_id", it.node) }
        return objectAt("/bots/${enc(bot)}/chat", "POST", payload)
    }
    internal suspend fun cancelQueuedMessage(sessionId: String, messageId: String) {
        sessionEndpoint.request("/api/v1/sessions/${enc(sessionId)}/queue/${enc(messageId)}", "DELETE")
    }
    internal suspend fun withdrawQueuedText(session: Conversation, id: String, current: () -> Conversation?): String? {
        val message = session.waitingQueue.firstOrNull { it.id == id && it.canManageQueue } ?: return null
        fun original() = current()?.takeIf { it.sameHistory(session) && it.deletingAt.isEmpty() }
        // The full-text resource is retired by DELETE. Never restore a preview.
        val text = message.fullTextLength?.let { length ->
            val full = messageFullText(session.id, id)
            check(full.codePointCount(0, full.length) == length)
            full
        } ?: message.text
        if (original()?.message(id)?.canManageQueue != true) return null
        cancelQueuedMessage(session.id, id)
        return text.takeIf { original() != null }
    }

    internal suspend fun interruptQueuedMessage(sessionId: String, messageId: String, observedTurn: String? = null) =
        objectAt("/sessions/${enc(sessionId)}/queue/${enc(messageId)}/interrupt", "POST",
            observedTurn?.takeIf { it.isNotBlank() }?.let { json("turn_id" to it) })
    internal suspend fun stopAll(sessionId: String): Conversation =
        Conversation.from(objectAt("/sessions/${enc(sessionId)}/stop", "POST", json("scope" to "all")).getAsJsonObject("session"))
    internal suspend fun stopChat(sessionId: String, turnId: String) =
        objectAt("/sessions/${enc(sessionId)}/stop", "POST", json("turn_id" to turnId))
}
