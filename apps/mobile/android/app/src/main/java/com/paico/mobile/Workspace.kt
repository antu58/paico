package com.paico.mobile

import com.google.gson.JsonObject
import com.google.gson.annotations.SerializedName
import java.time.Instant
import java.util.UUID

data class CloudUsage(val quota_bytes:Long, val bot_used_bytes:Long, val worker_used_bytes:Long, val used_bytes:Long, val free_bytes:Long) {
    fun widths(width:Float, minimum:Float):List<Float> {
        val values = listOf(bot_used_bytes,worker_used_bytes,free_bytes).map { it.coerceAtLeast(0) }
        val sum = values.sumOf { it.toDouble() }
        if (sum == 0.0) return listOf(0f,0f,0f)
        val count = values.count { it > 0 }
        val floor = minOf(minimum,width / count)
        return values.map { if (it == 0L) 0f else floor + ((width - count * floor) * it / sum).toFloat() }
    }
}
data class Account(val subject: String, val user_id: String, val email: String = "", val cloud_storage: CloudUsage? = null)
data class MemoryChange(val at: String, val source: String) {
    fun label(english: Boolean): String? {
        val time = messageTime(at, today = java.time.LocalDate.now(), english = english, compact = true) ?: return null
        val origin = when (source) {
            "chat" -> if (english) "Saved in chat" else "对话保存"
            "upkeep" -> if (english) "Auto-organized" else "自动整理"
            else -> return null
        }
        return if (english) "Memory: $time · $origin" else "记忆更新：$time · $origin"
    }
}
data class Bot(val id: String, val name: String, val persona: String = "",
               val memory: String = "", val skills: Set<String> = emptySet(), val kind: String = "project",
               val role_type: String = "general",
               val avatar: String = "", val avatar_file_id: String = "", val avatar_filename: String = "",
               val last_engine: String? = null, val last_node_id: String? = null,
               val summary: String = "", val project_relations: List<ProjectRelation> = emptyList(),
               val connectors: List<Connector> = emptyList(), val chat_engine:String = "", val chat_model:String = "", val chat_thinking:String = "", val deletingAt:String = "", val chat: CloudSelection? = null,
               val memory_change: MemoryChange? = null) {
    val avatarId get() = if (protected && avatar.isBlank()) SoftAvatarCatalog.ELLA_ID else avatar
    val protected get() = kind == "secretary"
    fun displayName(english: Boolean): String =
        if (protected && name in setOf("艾拉", "小秘书")) {
            if (english) "Ella" else "艾拉"
        } else name
    companion object {
        fun from(row: JsonObject) = Bot(
            id = row.str("id"), name = row.str("name"), persona = row.str("persona"),
            kind = row.str("kind", "project"), role_type = row.str("role_type", "general"),
            memory_change = row.obj("memory_change")?.let { MemoryChange(it.str("at"), it.str("source")) },
            memory = row.str("memory"), skills = row.strings("skill_ids").toSet(),
            avatar = row.str("avatar"), avatar_file_id = row.str("avatar_file_id"), avatar_filename = row.str("avatar_filename"),
            last_engine = row.str("last_engine").ifBlank { null }, last_node_id = row.str("last_node_id").ifBlank { null },
            summary = row.str("summary"), project_relations = row.rows("project_relations").map(ProjectRelation::from),
            chat_engine = row.str("chat_engine"), chat_model = row.str("chat_model"), chat_thinking = row.str("chat_thinking"), chat = row.obj("chat")?.let(CloudSelection::from),
            connectors = row.rows("connectors").map(Connector::from), deletingAt = row.str("deleting_at"))
    }
}
data class NodeAgent(val id: String = "", val engine: String = "", val name: String = "", val command: String = "",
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
        running -> if (progress?.action == "uninstall") null else "cancel"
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
internal val externalAgents = CloudEngine.standard.map { it.wire to it.title }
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
data class NodeUpdate(val compatibility: String, val self_update: Boolean = false, val result: String? = null)

data class Node(val node_id: String, val name: String, val online: Boolean, val engines: List<String>,
                val device_type: String = if (node_id == "cloud") "cloud" else "server",
                val supports_agents: Boolean = engines.isNotEmpty(),
                val supports_file_transfer: Boolean = false, val supports_terminal: Boolean = false,
                val supports_remote_desktop: Boolean = false,
                val mcp_capabilities: List<com.google.gson.JsonElement> = emptyList(), val owned: Boolean? = null,
                val agents: List<NodeAgent> = emptyList(),
                val created_at: String = "",
                val storage_used_bytes: Long? = null, val storage_quota_bytes: Long? = null,
                val metrics: NodeMetrics? = null,
                val kind: String = if (node_id == "cloud" || device_type == "cloud") "cloud" else "device",
                val default_worker_engine: String? = null, val ephemeral: Boolean = false,
                val agent_probes: List<AgentProbe> = emptyList(),
                @SerializedName("os_version") val osVersion: String? = null,
                val alias: String = "", val tools: List<DeviceTool> = emptyList(),
                val node_update: NodeUpdate? = null, val auto_update: Boolean = false, val update_status: String? = null) {
    val showsDeviceTools get() = owned == true && !isTemporary && device_type in setOf("cloud", "desktop", "server")
    val displayName get() = alias.trim().ifBlank { name }
    val canRename get() = owned == true && !isTemporary
    val isCloud get() = kind == "cloud" || device_type == "cloud" || node_id == "cloud"
    val isPhysical get() = !isCloud && !isTemporary && !node_id.startsWith("browser-") && owned != false
    val isTemporary get() = ephemeral || device_type == "browser"
    val visible get() = !isTemporary || online
    val canTransfer get() = !isTemporary && !isCloud && owned == true && online && supports_file_transfer
    val canTerminal get() = !isTemporary && owned == true && online && supports_terminal
    val canDesktop get() = !isTemporary && owned == true && online && supports_remote_desktop
    val externalRegistrations get() = agents.filter { agent -> externalAgents.any { it.first == agent.engine } }
    val detailAgents get() = externalRegistrations.filter { it.enabled }
    val defaultWorkerCandidates get() = detailAgents
    val readyWorkerEngine get(): String? {
        val ready = engines.filter { engine -> externalAgents.any { it.first == engine } }
        return default_worker_engine?.takeIf { it in ready } ?: ready.singleOrNull()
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
                row.str("storage_used_bytes").toLongOrNull()?.takeIf { it >= 0 },
                row.str("storage_quota_bytes").toLongOrNull()?.takeIf { it >= 0 },
                row.obj("metrics")?.let(NodeMetrics::from),
                row.str("kind", if (id == "cloud" || row.str("device_type") == "cloud") "cloud" else "device"),
                row.str("default_worker_engine").ifBlank { null }, row.str("ephemeral") == "true",
                row.rows("agent_probes").map(AgentProbe::from),
                row.get("os_version")?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isString }
                    ?.asString?.trim()?.takeIf { it.isNotEmpty() }, row.str("alias"), row.deviceTools().orEmpty(),
                row.obj("node_update")?.decode<NodeUpdate>(), row.str("auto_update") == "true", row.str("update_status").ifBlank { null })
        }
    }
}

internal fun validNodeAlias(value: String) =
    value.none { it.isISOControl() || it == '\u2028' || it == '\u2029' } &&
        value.trim().let { it.codePointCount(0, it.length) <= 60 }

data class ProjectRelation(val entity_id: String, val kind: String, val project_id: String? = null,
                           val group_id: String? = null, val code: String = "", val name: String = "",
                           val relation_description: String = "", val updated_at: String? = null) {
    companion object {
        fun from(row: JsonObject) = ProjectRelation(row.str("entity_id"), row.str("kind"),
            row.str("project_id").ifBlank { null }, row.str("group_id").ifBlank { null },
            row.str("code"), row.str("name"), row.str("relation_description"), row.str("updated_at").ifBlank { null })
    }
}
data class ProjectMember(val bot_id: String, val name: String = "", val summary: String = "",
                         val relation_description: String = "", val updated_at: String? = null, val direct: Boolean = true) {
    fun payload() = json("bot_id" to bot_id, "relation_description" to relation_description)
    companion object {
        fun from(row: JsonObject) = ProjectMember(row.str("bot_id"), row.str("name"), row.str("summary"),
            row.str("relation_description"), row.str("updated_at").ifBlank { null }, row.str("direct", "true") == "true")
    }
}
data class ProjectActiveTask(val worker_id: String, val title: String, val description: String,
                             val status: String, val bot_id: String, val bot_name: String,
                             val node_name: String, val session_id: String?, val node_id: String? = null) {
    companion object {
        fun from(row: JsonObject) = ProjectActiveTask(row.str("worker_id"), row.str("title"), row.str("description"),
            row.str("status"), row.str("bot_id"), row.str("bot_name"), row.str("node_name"),
            row.str("session_id").takeIf { it.isNotBlank() }, row.str("node_id").ifBlank { null })
    }
}
data class ProjectNodeRelation(val project_id: String, val node_id: String, val node_name: String = "",
                               val relation_description: String = "") {
    companion object {
        fun from(row: JsonObject) = ProjectNodeRelation(
            row.str("project_id"), row.str("node_id"), row.str("node_name"), row.str("relation_description")
        )
    }
}
internal fun validNodePurpose(value: String): Boolean =
    value.none { it.isISOControl() || it == '\u2028' || it == '\u2029' } &&
        value.codePointCount(0, value.length) <= 200

data class ProjectActivity(val id: String, val activity_type: String, val status: String, val summary: String = "",
                           val project_id: String? = null, val task_id: String? = null, val bot_id: String? = null,
                           val session_id: String? = null, val node_id: String? = null, val node_name: String? = null,
                           val node_alias: String? = null, val target_bot_id: String? = null,
                           val target_bot_name: String? = null, val updated_at: String = "",
                           val message_id: String? = null, val action_title: String? = null,
                           val activity_id: String? = null, val decision_kind: String? = null,
                           val approval_id: String? = null, val expires_at: String? = null) {
    companion object {
        fun from(row: JsonObject) = ProjectActivity(
            id = row.str("id"), activity_type = row.str("activity_type"), status = row.str("status"),
            summary = row.str("summary"), project_id = row.str("project_id").ifBlank { null },
            task_id = row.str("task_id").ifBlank { null }, bot_id = row.str("bot_id").ifBlank { null },
            session_id = row.str("session_id").ifBlank { null }, node_id = row.str("node_id").ifBlank { null },
            node_name = row.str("node_name").ifBlank { null }, node_alias = row.str("node_alias").ifBlank { null },
            target_bot_id = row.str("target_bot_id").ifBlank { null },
            target_bot_name = row.str("target_bot_name").ifBlank { null }, updated_at = row.str("updated_at"),
            message_id = row.str("message_id").ifBlank { null }, action_title = row.str("action_title").ifBlank { null },
            activity_id = row.str("activity_id").ifBlank { null }, decision_kind = row.str("decision_kind").ifBlank { null },
            approval_id = row.str("approval_id").ifBlank { null }, expires_at = row.str("expires_at").ifBlank { null }
        )
    }
}
data class ProjectTask(val id: String, val project_id: String?, val project_code: String? = null, val project_name: String? = null,
                       val bot_id: String? = null, val bot_name: String = "", val session_id: String? = null,
                       val session_title: String = "", val title: String, val description: String = "",
                       val summary: String = "", val status: String = "todo", val created_at: String = "",
                       val updated_at: String = "", val closed_at: String? = null,
                       val activities: List<ProjectActivity> = emptyList(), val code: String = "", val version: Long? = null) {
    val planned get() = status == "planned"
    val inProgress get() = status in setOf("doing", "needs-you", "blocked")
    fun matches(query: String) = code.contains(query.trim(), ignoreCase = true) ||
        title.contains(query.trim(), ignoreCase = true)
    val active get() = status != "done" && status != "canceled"
    companion object {
        fun from(row: JsonObject) = ProjectTask(
            id = row.str("id"), project_id = row.str("project_id").ifBlank { null }, project_code = row.str("project_code").ifBlank { null },
            project_name = row.str("project_name").ifBlank { null }, bot_id = row.str("bot_id").ifBlank { null },
            bot_name = row.str("bot_name"), session_id = row.str("session_id").ifBlank { null },
            session_title = row.str("session_title"), title = row.str("title"), description = row.str("description"),
            summary = row.str("summary"), status = row.str("status", "todo"), created_at = row.str("created_at"),
            updated_at = row.str("updated_at"), closed_at = row.str("closed_at").ifBlank { null },
            activities = row.rows("activities").map(ProjectActivity::from), code = row.str("code"),
            version = row.str("version").toLongOrNull()
        )
    }
}
internal val taskCodePattern = Regex("[Tt]-[0-9]+")
internal data class ProjectTaskJump(val projectId: String, val taskId: String, val past: Boolean, val sequence: Long)
internal enum class TaskFilter(val wire: String, val zh: String, val en: String) {
    Open("active", "未完成", "Open"),
    NeedsYou("needs-you", "待你处理", "Needs You"),
    Doing("doing", "进行中", "In Progress"),
    Todo("todo", "待办", "Todo"),
    Planned("planned", "待规划", "Backlog"),
    Done("done", "已完成", "Done"),
    Canceled("canceled", "已取消", "Canceled");
    fun includes(task: ProjectTask) = when (this) {
        Open -> task.active
        NeedsYou -> task.status == wire || task.status == "blocked"
        else -> task.status == wire
    }
    companion object {
        val activeGroups = listOf(NeedsYou, Doing, Todo, Planned)
    }
}

internal fun List<ProjectTask>.planQueue() = filter { it.planned }.sortedWith(
    compareBy<ProjectTask> { runCatching { java.time.Instant.parse(it.created_at) }.getOrDefault(java.time.Instant.MIN) }
        .thenBy { it.id }
)

data class TaskProjection(val tasks: List<ProjectTask> = emptyList()) {
    companion object {
        fun from(row: JsonObject) = TaskProjection(
            row.rows("tasks").map(ProjectTask::from)
        )
    }
}
data class TaskMutationResult(val task: ProjectTask, val hasActiveWorkers: Boolean) {
    companion object {
        fun from(row: JsonObject) = TaskMutationResult(ProjectTask.from(row), row.str("has_active_workers") == "true")
    }
}

/** Apply one authoritative task row without replacing either independent activity projection. */
internal fun Workspace.withProjectTask(task: ProjectTask): Workspace {
    fun upsert(tasks: List<ProjectTask>) = (tasks.filterNot { it.id == task.id } + listOfNotNull(task.takeIf { it.active }))
        .sortedWith(compareByDescending<ProjectTask> { it.updated_at }.thenBy { it.id })
    return copy(
        tasks = upsert(activeTaskRows),
        projects = projects.map { project ->
            if (project.id == task.project_id) project.copy(tasks = upsert(project.resolvedActiveTasks(this)))
            else if (project.tasks?.any { it.id == task.id } == true) project.copy(tasks = project.tasks.filterNot { it.id == task.id })
            else project
        }
    )
}

/** Past tasks are loaded separately; suppress any row now present in the active projection. */
internal fun visiblePastProjectTasks(history: List<ProjectTask>, active: List<ProjectTask>): List<ProjectTask> {
    val activeIds = active.map { it.id }.toSet()
    return history.filter { !it.active && it.id !in activeIds }
}

data class Project(val id: String, val name: String, val description: String = "", val group_id: String? = null,
                   val bot_ids: List<String> = emptyList(),
                   val code: String = "", val created_at: String = "", val context_note: String = "",
                   val members: List<ProjectMember> = emptyList(), val active_tasks: List<ProjectActiveTask> = emptyList(),
                   val tasks: List<ProjectTask>? = null,
                   val node_relations: List<ProjectNodeRelation> = emptyList(), val archived_task_count: Int = 0) {
    fun hasStructuredTasks(workspace: Workspace): Boolean =
        tasks != null || workspace.tasks != null
    fun resolvedActiveTasks(workspace: Workspace): List<ProjectTask> =
        workspace.activeTaskRows.filter { it.project_id == id }
    companion object {
        fun from(row: JsonObject) = Project(row.str("id"), row.str("name"), row.str("description"),
            row.str("group_id").ifBlank { null }, row.strings("bot_ids"),
            row.str("code"), row.str("created_at"), row.str("context_note"), row.rows("members").map(ProjectMember::from),
            row.rows("active_tasks").map(ProjectActiveTask::from),
            if (row.has("tasks") && row.get("tasks").isJsonArray) row.rows("tasks").map(ProjectTask::from) else null,
            row.rows("node_relations").map(ProjectNodeRelation::from), row.str("archived_task_count").toIntOrNull() ?: 0)
    }
}
data class Group(val id: String, val name: String, val description: String = "",
                 val project_ids: List<String> = emptyList(), val code: String = "", val created_at: String = "",
                 val context_note: String = "", val bot_ids: List<String> = emptyList(),
                 val direct_bot_ids: List<String> = emptyList(), val members: List<ProjectMember> = emptyList()) {
    companion object {
        fun from(row: JsonObject) = Group(row.str("id"), row.str("name"), row.str("description"),
            row.strings("project_ids"), row.str("code"), row.str("created_at"), row.str("context_note"),
            row.strings("bot_ids"), row.strings("direct_bot_ids"), row.rows("members").map(ProjectMember::from))
    }
}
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
                  val session_id: String? = null, val task_id: String? = null) {
    val active get() = status == "queued" || status == "running" || status == "waiting_user"
}
data class Connector(val id: String, val name: String, val kind: String, val enabled: Boolean,
                     val configured: Boolean, val status: String, val config: JsonObject,
                     val last_tested_at: String?, val last_test_ok: Boolean?, val last_test_error: String?,
                     val deliveries: List<BotWebhookDelivery>, val trust_mode: String = "require_approval", val bound_sender: String = "") {
    companion object {
        fun from(row: JsonObject) = Connector(row.str("id"), row.str("name"), row.str("kind"),
            row.str("enabled").toBoolean(), row.str("configured").toBoolean(), row.str("status"),
            row.obj("config") ?: JsonObject(), row.str("last_tested_at").ifBlank { null },
            row.str("last_test_ok").toBooleanStrictOrNull(), row.str("last_test_error").ifBlank { null },
            row.rows("deliveries").map(BotWebhookDelivery::from),
            row.str("trust_mode").takeIf { it in listOf("bot_judged","full_trust") } ?: "require_approval", row.str("bound_sender"))
    }
}

internal val connectorKinds = listOf("feishu", "wechat", "webhook")

data class Workspace(val account: Account? = null, val bots: List<Bot> = emptyList(), val nodes: List<Node> = emptyList(),
                     val projects: List<Project> = emptyList(),
                     val groups: List<Group> = emptyList(), val skills: List<Skill> = emptyList(),
                     val workers: List<Worker> = emptyList(),
                     val sessions: List<Conversation> = emptyList(), val notifications: List<UserNotification> = emptyList(),
                     val schedules: List<ScheduledTask> = emptyList(), val scheduleLimits: ScheduleLimits = ScheduleLimits(),
                     val cursor: String? = null, val sessionChanges: Set<String>? = null,
                     val collaborations: List<BotCollaboration> = emptyList(),
                     val tasks: List<ProjectTask>? = null,
                     val profile: UserProfile? = null, val cloudSetup: CloudSetup? = null,
                     val defaultUploadNodeId: String = CLOUD_UPLOAD_TARGET) {
    val userSkills get() = skills.filterNot { it.builtin }
    val scheduleSnapshot get() = ScheduleSnapshot(schedules, scheduleLimits)
    val workNodes get() = nodes.filterNot { it.isTemporary }
    val agents get() = workNodes.flatMap { n -> n.agents.map { Agent(n.node_id, it.engine, "${n.displayName} / ${it.name}", n.online && it.ready) } }
    val secretary get() = bots.firstOrNull { it.protected && it.deletingAt.isBlank() }
    val activeTaskRows get() = (tasks.orEmpty() + projects.flatMap { it.tasks.orEmpty() }).distinctBy { it.id }.filter { it.active }
    val personalTasks get() = activeTaskRows.filter { it.project_id == null }
    val standaloneProjects get() = projects.filter { it.group_id.isNullOrBlank() }
    fun skillReferences(id: String) = bots.filter { id in it.skills }.map { it.name }
    fun canDeleteNode(node: Node) = !node.isCloud && !node.isTemporary && node.owned == true
}

data class QuestionOption(val id: String, val label: String, val recommended: Boolean = false, val reason: String? = null,
                          val online: Boolean? = null, val agent_count: Int? = null)
data class QuestionField(val id: String, val label: String, val mode: String, val options: List<QuestionOption>,
                         val default: List<String> = emptyList(), val custom_input: Boolean = false)
data class ProjectRelationProposal(val proposal_id: String, val action: String, val code: String = "",
    val existing_name: String = "", val name: String = "", val description: String = "",
    val context_note: String = "", val relation_description: String = "") {
    companion object {
        fun from(row: JsonObject) = ProjectRelationProposal(row.str("proposal_id"), row.str("action"), row.str("code"),
            row.str("existing_name"), row.str("name"), row.str("description"), row.str("context_note"), row.str("relation_description"))
    }
}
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
                          val answer: WorkerAnswer? = null) {
    companion object {
        fun from(row: JsonObject) = WorkerDecision(row.str("worker_id"), row.str("question_id"), row.str("kind"),
            row.str("title"), row.str("summary"), row.str("node_id").ifBlank { null }, row.str("node_name").ifBlank { null },
            row.str("guide").ifBlank { null }, row.str("blocked_path").ifBlank { null },
            row.rows("options").map { WorkerDecisionOption(it.str("id"), it.str("label"), it.str("style").ifBlank { null },
                it.str("description").ifBlank { null }, it.str("recommended") == "true") },
            row.str("allow_custom_input") == "true", row.obj("answer")?.let { WorkerAnswer(it.str("option_label"), it.str("custom_input")) })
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
                            val expect_reply: Boolean = true, val task_id: String? = null) {
    val active get() = status in setOf("queued", "running", "waiting_user")
    fun affectsSession(id: String) = target_session_id == id || (origin_session_id == id && expect_reply)
    companion object {
        fun from(row: JsonObject) = BotCollaboration(row.str("id"), row.str("title"), row.str("status"), row.str("to_bot_id"),
            row.str("origin_session_id"), row.str("target_session_id"), row.str("progress_note"), row.str("result_summary"), row.str("error_message"),
            row.get("expect_reply")?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isBoolean }?.asBoolean ?: true, row.str("task_id").ifBlank { null })
    }
}
data class WorkspaceAction(val proposal_id: String, val action: String, val target_id: String,
                           val affected_members: List<String> = emptyList()) {
    companion object {
        fun from(row: JsonObject) = WorkspaceAction(
            row.str("proposal_id"), row.str("action"), row.str("target_id"), row.strings("affected_members")
        )
    }
}
data class QuestionCard(val kind: String, val title: String, val name: String, val description: String,
                        val fields: List<QuestionField>, val relation: ProjectRelationProposal? = null,
                        val worker_decision: WorkerDecision? = null, val collaboration: BotCollaboration? = null,
                        val workspace_action: WorkspaceAction? = null,
                        val task_id: String? = null, val activity_id: String? = null, val approval_id: String? = null,
                        val expires_at: String? = null, val operation: String? = null, val target: String? = null,
                        val version: Long? = null, val decision: String = "") {
    val deadline get() = expires_at?.let { runCatching { Instant.parse(it) }.getOrNull() }
    companion object {
        fun from(row: JsonObject) = QuestionCard(row.str("kind"), row.str("title"), row.str("name"), row.str("description"),
            row.rows("fields").map { field ->
                QuestionField(field.str("id"), field.str("label"), field.str("mode"), field.rows("options").map { it.decode<QuestionOption>() },
                    field.strings("default"), field.str("custom_input") == "true")
            }, row.obj("relation")?.takeIf { row.str("kind") == "project-relation" }?.let(ProjectRelationProposal::from),
            row.obj("worker_decision")?.takeIf { row.str("kind") == "worker-decision" }?.let(WorkerDecision::from),
            row.obj("collaboration")?.takeIf { row.str("kind") == "bot-collaboration" }?.let(BotCollaboration::from),
            row.obj("workspace_action")?.takeIf { row.str("kind") == "workspace-action" && it.str("proposal_id").isNotBlank() }?.let(WorkspaceAction::from),
            row.str("task_id").ifBlank { null }, row.str("activity_id").ifBlank { null }, row.str("approval_id").ifBlank { null },
            row.str("expires_at").ifBlank { null }, row.str("operation").ifBlank { null }, row.str("target").ifBlank { null },
            row["version"]?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isNumber }?.asString?.toLongOrNull(), row.str("decision"))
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
                      val size_bytes: Long, val kind: String, val content_url: String, val deleting: Boolean = false)
data class SessionWorker(val id: String, val status: String, val summary: String = "",
                         val error: String = "", val updated_at: String = "", val task_id: String? = null) {
    val canCancel get() = status == "queued" || status == "running"
    val active get() = canCancel || status == "waiting_user"
}
data class MessageSource(val kind: String, val channel: String = "", val bot_name: String = "",
                         val session_id: String? = null, val bot_id: String? = null, val project_id: String? = null,
                         val worker_id: String? = null, val collaboration_id: String? = null) {
    companion object {
        fun from(row: JsonObject) = MessageSource(row.str("kind"), row.str("channel"), row.str("bot_name"),
            row.str("session_id").ifBlank { null }, row.str("bot_id").ifBlank { null }, row.str("project_id").ifBlank { null },
            row.str("worker_id").ifBlank { null }, row.str("collaboration_id").ifBlank { null })
    }
    fun label(english: Boolean): String? {
        val name = when (kind) {
            "collaboration" -> bot_name.ifBlank { if (english) "another Pai" else "其他派派" }
            "forward" -> when (channel) {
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

data class HandoffFile(val kind: String, val ref: String, val display_name: String, val size: Long, val task_id: String?)
data class ReportPage(val text: String, val next_offset: Long, val report_chars: Long)
data class HandoffCard(
    val id: String, val kind: String, val task_code: String?, val task_id: String?,
    val from_name: String?, val to_name: String?, val from_kind: String, val to_kind: String,
    val reply_to_message_id: String?, val description: String, val result_summary: String?,
    val created_at: String, val created_seq: Long, val outcome: String?, val phase: String?, val status: String,
    val progress_note: String?, val attachments: List<HandoffFile>?, val need_callback: Boolean,
    val reason: String? = null, val output_report_id: String? = null,
    val title: String? = null, val from_bot_id: String? = null, val to_bot_id: String? = null
) {
    val receipt get() = kind == "receipt"
    val isReference get() = if (receipt) from_kind == "device" || from_kind == "pai"
        else kind == "request" && from_kind == "pai" && (to_kind == "device" || to_kind == "pai") &&
            (status == "canceled" || (!need_callback && status in listOf("done", "failed")))
    val referenceBody get() = if (receipt) description else result_summary.orEmpty()

    fun referenceHint(english: Boolean): String {
        if (displayStatus !in listOf("failed", "canceled", "cancelled")) {
            if (!receipt) return if (english) "Results available" else "结果已返回"
            return if (english) "Results sent to Pai for review" else "资料已交给派派整理"
        }
        val line = (reason ?: referenceBody).lineSequence().first().trim()
        if (line.lowercase() !in listOf("failed", "canceled", "cancelled") &&
            line.matches(Regex("""[\p{L}\p{N}][\p{L}\p{N} ，。！？：、,.!?:;-]{0,71}"""))) return line
        if (displayStatus == "failed") return if (english) "Work could not be completed" else "未能完成任务"
        return if (english) "Work stopped" else "执行已停止"
    }
    val active get() = !receipt && status in listOf("running", "pending")
    val displayStatus get() = when (val value = outcome ?: phase ?: status) {
        "done" -> "succeeded"
        "pending" -> "queued"
        else -> value
    }
}

data class SecretExportCard(val items: List<Item>, val note: String? = null) {
    data class Item(val id: String, val handle: String)
}

data class MessageQuote(val message_id: String, val role: String? = null, val content: String? = null)

data class Message(val role: String, val text: String, val id: String = "", val question_card: QuestionCard? = null,
                   val execution_route: ExecutionRoute? = null, val created_project_id: String? = null, val created_group_id: String? = null,
                   val attachments: List<Attachment> = emptyList(),
                   val card_status: String? = null, val status: String = "sent", val error: String = "",
                   val attachment_count: Int = attachments.size, val turnId: String? = null, val replyToMessageId: String? = null,
                   val interrupted: Boolean = false, val source: MessageSource? = null, val engineSwitch: EngineSwitch? = null, val clientMessageId: String? = null,
                   val localFiles: List<DeviceFileRef> = emptyList(), val createdAt: String = "", val activityTurnId: String? = null, val retryable: Boolean? = null, val task_card: HandoffCard? = null,
                   val secret_export_card: SecretExportCard? = null, val resource: MessageResource? = null,
                   val replyKind: String? = null, val quote: MessageQuote? = null, val awaitingClaim: Boolean? = null) {
    fun completes(turn: String, owner: String? = null, messageId: String? = null) =
        role == "assistant" && task_card == null && !isApproval && question_card?.kind != "bot-collaboration" && activityTurnId == null &&
            (turnId == turn || (owner != null && replyToMessageId == owner) || id == messageId)
    val isApproval get() = question_card?.kind == "agent-approval"
    val decisionTaskId get() = question_card?.task_id ?: execution_route?.task_id
    val activityId get() = question_card?.activity_id ?: execution_route?.activity_id
    val bound get() = !decisionTaskId.isNullOrBlank() && id.isNotBlank() && activityId == id
    val decisionKind get() = when {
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
    val isPendingCard get() = question_card?.kind != "bot-collaboration" &&
        (card_status == null || (card_status == "pending" && (question_card?.kind == "worker-decision" || question_card?.kind == "workspace-action"))) &&
        (execution_route != null || question_card != null)
    internal fun settleDecision(task: String, activity: String, status: String): Message {
        if (!bound || !isPendingCard || task != decisionTaskId || activity != activityId) return this
        val terminal = if (isApproval) setOf("allowed", "denied", "expired") else setOf("confirmed", "canceled", "expired")
        return if (status in terminal) copy(card_status = status) else this
    }
    val pendingWorkspaceAction get() = isPendingCard && question_card?.kind == "workspace-action" && question_card.workspace_action != null
    val pendingWorkerDecision get() = isPendingCard && question_card?.kind == "worker-decision" && question_card.worker_decision?.actionable == true
    fun wire() = json("id" to id, "role" to role, "content" to text, "reply_kind" to replyKind, "quote" to quote, "created_at" to createdAt, "question_card" to question_card, "task_card" to task_card, "secret_export_card" to secret_export_card, "resource_card" to resource?.wire(),
        "execution_route" to execution_route, "created_project_id" to created_project_id, "created_group_id" to created_group_id, "attachments" to attachments,
        "card_status" to card_status, "status" to status, "error" to error,
        "attachment_count" to attachment_count,
        "turn_id" to turnId, "reply_to_message_id" to replyToMessageId, "activity_turn_id" to activityTurnId, "retryable" to retryable, "awaiting_claim" to awaitingClaim, "client_message_id" to clientMessageId, "interrupted" to interrupted, "source" to source, "engine_switch" to engineSwitch, "local_files" to localFiles)
    companion object {
        fun from(row: JsonObject) = Message(row.str("role"), row.str("content"), row.str("id"),
            row.obj("question_card")?.let(QuestionCard::from), row.obj("execution_route")?.decode<ExecutionRoute>(),
            row.str("created_project_id").ifBlank { null }, row.str("created_group_id").ifBlank { null },
            row.rows("attachments").map { it.decode<Attachment>() },
            row.str("card_status").ifBlank { null }, row.str("status", "sent"), row.str("error"),
            row.str("attachment_count").toIntOrNull() ?: row.rows("attachments").size,
            row.str("turn_id").ifBlank { null }, row.str("reply_to_message_id").ifBlank { null },
            row.str("interrupted") == "true", row.obj("source")?.let(MessageSource::from), row.obj("engine_switch")?.decode<EngineSwitch>(),row.str("client_message_id").ifBlank { null }, row.rows("local_files").map(DeviceFileRef::from),
            row.str("created_at"), row.str("activity_turn_id").ifBlank { null }, row.str("retryable").toBooleanStrictOrNull(), row.obj("task_card")?.decode<HandoffCard>(),
            row.obj("secret_export_card")?.decode<SecretExportCard>(),
            if (row.str("role") == "assistant") row.obj("resource_card")?.let { MessageResource.parse(it, row.str("id")) } else null,
            row.str("reply_kind").ifBlank { null }, row.obj("quote")?.let {
                MessageQuote(it.str("message_id"), it.str("role").ifBlank { null }, it.str("content").ifBlank { null })
            }, row.str("awaiting_claim").toBooleanStrictOrNull())
    }
}

internal fun List<Message>.persistedTurn(turn: String, messageId: String? = null): Boolean {
    val owner = firstOrNull { it.role == "user" && it.turnId == turn }
    return owner?.status == "failed" || any { it.completes(turn, owner?.id, messageId) }
}

/** Keep stable chronology except where a turn crossed the next queued user. */
// A direct send on an idle chat is persisted as queued before its turn is claimed.
internal val Conversation.waitingQueue: List<Message>
    get() {
        val rows = messages.filter { it.role == "user" && it.status == "queued" && it.awaitingClaim != true }
        val head = rows.firstOrNull() ?: return rows
        return if (head.awaitingClaim == null && head.source == null && !head.clientMessageId.isNullOrBlank()) rows.drop(1) else rows
    }

internal fun chatTimeline(messages: List<Message>, live: Message?): List<Message> {
    val rows = messages.uniqueMessages().filterNot { it.role == "system" && it.engineSwitch != null }
        .map { it to runCatching { Instant.parse(it.createdAt).truncatedTo(java.time.temporal.ChronoUnit.MICROS) }.getOrDefault(Instant.EPOCH) }
        .sortedBy { it.second }.mapTo(mutableListOf()) { it.first }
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
        if (row.role != "assistant") continue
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
        .mapValues { (_, w) -> SessionWorker(w.id, w.status, w.log_summary, task_id = w.task_id) }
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

data class Conversation(val id: String = UUID.randomUUID().toString(), val botId: String,
                        val title: String = "", val messages: List<Message> = emptyList(),
                        val status: String = "idle", val unreadCount: Int = 0, val needsYou: Boolean = false,
                        val lastMessageAt: String = "", val updatedAt: String = Instant.now().toString(), val preview: String = "",
                        val draft_attachments: List<Attachment> = emptyList(), val activeTurnId: String? = null, val chatEngine: String? = null, val chat_model:String = "", val chat_thinking:String = "",
                        val sourceBotId: String? = null, val collaborationId: String? = null,
                        val connectorKind: String = "", val closedAt: String = "",
                        val connectorId: String = "", val externalChatId: String = "", val deletingAt: String = "",
                        val runtimeActivity: RuntimeActivity? = null, val chat: CloudSelection? = null,
                        val beforeCursor: String? = null) {
    val realMessages get() = messages.filter { it.role != "system" }
    val unread get() = unreadCount > 0
    val needsCloseConfirmation get() = status == "running" || unread || needsYou
    val needsDeleteConfirmation get() = needsCloseConfirmation || !activeTurnId.isNullOrBlank() ||
        messages.isNotEmpty() || preview.isNotEmpty() || draft_attachments.isNotEmpty()
    val hasAttachments get() = draft_attachments.isNotEmpty() || messages.any { it.attachments.isNotEmpty() || it.attachment_count > 0 }
    fun pendingConfirmation(message: Message): Boolean = message.isPendingCard &&
        (message.isApproval || message.execution_route != null || message.question_card?.kind in setOf("project-relation", "item-decision"))
    val priority get() = when { needsYou -> 1; unread -> 2; status == "running" -> 3; else -> 4 }
    @Transient val latest = if (lastMessageAt.isBlank()) Instant.MIN else runCatching { Instant.parse(lastMessageAt) }.getOrDefault(Instant.MIN)
    fun wire() = json("id" to id, "bot_id" to botId, "title" to title, "status" to status,
        "unread_count" to unreadCount, "needs_you" to needsYou, "last_message_at" to lastMessageAt,
        "updated_at" to updatedAt, "next_before_cursor" to beforeCursor, "last_message_preview" to preview, "messages" to messages.map { it.wire() },
        "draft_attachments" to draft_attachments, "active_turn_id" to activeTurnId, "chat_engine" to chatEngine, "chat_model" to chat_model, "chat_thinking" to chat_thinking, "chat" to chat?.wire(),
        "source_bot_id" to sourceBotId, "collaboration_id" to collaborationId, "connector_kind" to connectorKind, "closed_at" to closedAt,
        "connector_id" to connectorId, "external_chat_id" to externalChatId, "runtime_activity" to runtimeActivity)
    companion object {
        fun from(row: JsonObject) = Conversation(
            id = row.str("id"), botId = row.str("bot_id"), title = row.str("title"),
            beforeCursor = row.str("next_before_cursor").takeIf { row.has("next_before_cursor") && !row.get("next_before_cursor").isJsonNull }, messages = row.rows("messages").map(Message::from).uniqueMessages(),
            status = row.str("status", "idle"), unreadCount = row.str("unread_count").toIntOrNull() ?: 0,
            needsYou = row.str("needs_you") == "true", lastMessageAt = row.str("last_message_at"),
            updatedAt = row.str("updated_at"), preview = row.str("last_message_preview"),
            draft_attachments = row.rows("draft_attachments").map { it.decode<Attachment>() },
            chat_model = row.str("chat_model"), chat_thinking = row.str("chat_thinking"), chat = row.obj("chat")?.let(CloudSelection::from),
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
            if (old == null || !data.has("changed_message_ids")) row.mergeResources(old)
            else {
                val changed = data.strings("changed_message_ids").toSet()
                val updates = row.messages.associateBy { it.id }.toMutableMap()
                val merged = if (changed.isEmpty()) old.messages else old.messages.mapNotNull { message ->
                    if (message.id !in changed) message else {
                        val update = updates.remove(message.id)
                        if (message.status == "sent" && update?.status == "queued") message else update
                    }
                } + updates.values
                row.copy(messages = merged, beforeCursor = old.beforeCursor).mergeResources(old)
            }
        }
        if (!has("session_ids")) rows else {
            val ids = snapshot.strings("session_ids").toSet() + rows.map { it.id }
            (previous.sessions.filterNot { it.id in ids } + rows)
                .sortedWith(compareByDescending<Conversation> { it.latest }.thenBy { it.id })
        }
    }
    val profile = if (snapshot.has("profile")) snapshot.obj("profile")?.let(UserProfile::from) else if (full) null else previous.profile
    return previous.copy(cursor = snapshot.str("cursor").ifBlank { null },
        sessionChanges = if (full) null else if (!has("sessions")) emptySet() else if (has("session_ids"))
            snapshot.strings("session_ids").toSet() + snapshot.rows("sessions").map { it.str("id") } else null,
        bots = bots, skills = skills, sessions = sessions,
        collaborations = if (has("collaborations")) snapshot.rows("collaborations").map(BotCollaboration::from) else previous.collaborations,
        nodes = if (has("nodes")) snapshot.rows("nodes").map(Node::from).filter { it.visible } else previous.nodes,
        projects = if (has("projects")) snapshot.rows("projects").map(Project::from) else previous.projects,
        tasks = if (has("tasks")) snapshot.rows("tasks").map(ProjectTask::from) else previous.tasks,
        groups = if (has("groups")) snapshot.rows("groups").map(Group::from) else previous.groups,
        workers = if (has("workers")) snapshot.rows("workers").map { it.decode<Worker>() } else previous.workers,
        notifications = if (has("notifications")) snapshot.rows("notifications").map(UserNotification::from) else previous.notifications,
        schedules = if (has("schedules")) snapshot.rows("schedules").map { row ->
            val task = ScheduledTask.from(row)
            if (row.str("timezone").isBlank() && profile != null) task.copy(timezone = profile.scheduleZone) else task
        } else previous.schedules,
        scheduleLimits = if (snapshot.has("schedule_limits")) ScheduleLimits.from(snapshot.obj("schedule_limits")) else previous.scheduleLimits,
        cloudSetup = if (snapshot.has("cloud_setup")) snapshot.obj("cloud_setup")?.let(CloudSetup::from)
            else if (full) null else previous.cloudSetup,
        profile = profile,
        defaultUploadNodeId = projectedUploadTarget(snapshot, previous.defaultUploadNodeId, full))
}

class Repository(
    private val endpoint: Endpoint, private val email: String, private val device: AndroidDevice? = null,
    private val isForeground: () -> Boolean = { true }
) {
    internal suspend fun tokenUsage(days: Int, zone: String = java.util.TimeZone.getDefault().id) =
        objectAt("/me/token-usage?days=$days&tz=${enc(zone)}").decode<TokenUsage>()
    internal val mcp = McpApi(endpoint)
    internal val resources = (endpoint as? AuthClient)?.resourceClient() ?: endpoint as? ResourceClient
    private suspend fun request(part: String, method: String = "GET", body: JsonObject? = null) =
        retryMobileRead(method, part.startsWith("/sessions/") && part.endsWith("/read"), isForeground) {
            endpoint.request("/api/v1" + part, method, body)
        }
    private suspend fun objectAt(part: String, method: String = "GET", body: JsonObject? = null) =
        request(part, method, body).asJsonObject
    private suspend fun cloudObject(path: String, method: String = "GET", body: JsonObject? = null): JsonObject =
        try { endpoint.request("/api/v1$path", method, body).asJsonObject }
        catch (e: SessionExpired) { throw e }
        catch (e: ApiFailure) {
            if (e.status == 401 && method == "GET") throw SessionExpired()
            if (e.status == 404 && path.startsWith("/cloud/agents/login/")) throw CloudFailure(CloudCode.LoginMissing)
            throw CloudFailure(CloudCode.from(e) ?: CloudCode.Unavailable)
        }

    internal suspend fun deviceToolsClient(): DeviceToolsClient = when (val source = endpoint) {
        is PreviewEndpoint -> source.deviceToolsClient
        is AuthClient -> source.deviceToolsClient()
        else -> throw DeviceToolsException(DeviceToolFailure.Unavailable)
    }

    internal suspend fun cloudAgents() = CloudCatalog.from(cloudObject("/cloud/agents"))
    internal suspend fun cloudModels(id: String, refresh: Boolean = false): List<CloudModel> {
        val result = cloudObject("/cloud/agents?account_id=" + enc(id) + if (refresh) "&refresh=1" else "")
        if (result.str("id") != id) throw CloudFailure(CloudCode.InvalidSelection)
        return result.rows("models").map { CloudModel(it.str("id"), it.strings("thinking")) }
    }
    internal suspend fun discoverModels(account: CloudAccount?, baseUrl: String, secret: String): List<String> {
        require(account?.status != "disabled")
        require(secret.isNotEmpty() || account?.provider == "openai-completions" && account.base_url == baseUrl)
        val body = json("provider" to "openai-completions", "base_url" to baseUrl)
        if (account != null) {
            body.addProperty("account_id", account.id)
            body.addProperty("revision", account.revision)
        }
        if (secret.isNotEmpty()) body.addProperty("api_key", secret)
        return cloudObject("/cloud/agents/discover", "POST", body).rows("models").map { it.str("id") }.filter { it.isNotBlank() }
    }
    internal suspend fun startCloudLogin(id: String, method: String) =
        CloudLoginSession.from(cloudObject("/cloud/agents/${enc(id)}/login/start", "POST", json("method" to method)))
    private fun cloudLoginPath(id: String): String {
        if (!cloudSessionId.matches(id)) throw CloudFailure(CloudCode.LoginMissing)
        return "/cloud/agents/login/$id"
    }
    internal suspend fun cloudLogin(id: String) = CloudLoginSession.from(cloudObject(cloudLoginPath(id)))
    internal suspend fun submitCloudCallback(id: String, callback: String): CloudLoginSession {
        if (!CloudLoginSession.validCallback(callback)) throw CloudFailure(CloudCode.InvalidCallback)
        return CloudLoginSession.from(cloudObject(cloudLoginPath(id) + "/callback", "POST", json("callback" to callback)))
    }
    internal suspend fun cancelCloudLogin(id: String) =
        CloudLoginSession.from(cloudObject(cloudLoginPath(id) + "/cancel", "POST"))
    internal suspend fun saveCloud(value: CloudSelection?, bot: String? = null, session: String? = null, exec: Boolean = false) {
        val path = when {
            session != null -> "/sessions/${enc(session)}/state"
            bot != null -> "/bots/${enc(bot)}"
            else -> "/cloud/preferences"
        }
        cloudObject(path, "PATCH", json((if (exec) "exec" else "chat") to value?.wire()))
    }
    internal suspend fun saveKey(id: String?, fields: JsonObject) =
        if (id == null) cloudObject("/cloud/agents", "POST", fields)
        else cloudObject("/cloud/agents/${enc(id)}", "PATCH", fields)
    internal suspend fun testKey(id: String) = cloudObject("/cloud/agents/${enc(id)}/test", "POST")
    internal suspend fun removeCloudAgent(id: String, confirm: String?) =
        cloudObject("/cloud/agents/${enc(id)}" + if (confirm != null) "?confirm=${enc(confirm)}" else "", "DELETE")

    private suspend fun rows(part: String) = request(part).asJsonArray.map { it.asJsonObject }
    internal suspend fun search(options: SearchOptions) = SearchResponse.from(objectAt(options.path()))
    internal suspend fun searchMember(id: String): Bot {
        val row = objectAt("/bots/${enc(id)}")
        if (row.str("deleting_at").isNotBlank() || row.str("deleted_at").isNotBlank()) throw ApiFailure(404)
        return Bot.from(row)
    }
    internal suspend fun memberSessions(id: String) =
        objectAt("/bots/${enc(id)}/sessions").rows("items").filter { it.str("deleting_at").isBlank() }.map(Conversation::from)
    internal suspend fun projectDetail(id: String) = Project.from(objectAt("/projects/${enc(id)}"))
    internal suspend fun groupDetail(id: String) = Group.from(objectAt("/project-groups/${enc(id)}"))
    private var registered = false
    suspend fun load(previous: Workspace? = null, refreshNodes: Boolean = false,
                     sessionIds: Set<String> = emptySet(), refreshIdentity: Boolean = true,
                     refreshProjects: Boolean = false, refreshProfile: Boolean = false, refreshCloud: Boolean = false): Workspace {
        val identity = if (!refreshIdentity && previous?.account != null) previous.account
            else retryMobileRead("GET", false, isForeground) { endpoint.request("/api/me") }
                .asJsonObject.decode<Account>().copy(email = email)
        if (!registered) device?.let {
            request("/nodes/register-device", "POST", it.payload(identity.subject))
            registered = true
        }
        val old = previous?.takeIf { it.account?.user_id == identity.user_id && it.account.subject == identity.subject }
        if (!old?.cursor.isNullOrBlank()) {
            val domains = buildList {
                if (refreshNodes) add("nodes")
                if (refreshCloud) add("cloud_setup")
                if (refreshProjects) add("projects")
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
        return mergeWorkspace(Workspace(account = identity, sessions = known), snapshot, full = true)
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
        require(message.pendingWorkspaceAction && proposalId.isNotBlank() && choice in setOf("confirm", "cancel"))
        return objectAt("/sessions/${enc(sessionId)}/workspace-action", "POST",
            message.decisionFields("workspace-action", json("proposal_id" to proposalId, "choice" to choice)))
    }
    suspend fun cancelCollaboration(id: String) { request("/collaborations/${enc(id)}/cancel", "POST", json()) }
    suspend fun cancelWorker(workerId: String) {
        request("/workers/${enc(workerId)}/cancel", "POST")
    }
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
    internal suspend fun chatResources() = CloudCatalog.from(cloudObject("/chat-resources"))
    private fun resetCreditsPath(node: String, agent: String) = "/nodes/${enc(node)}/agents/${enc(agent)}/reset-credits"
    suspend fun resetCredits(node: String, agent: String): CodexResetCredits =
        CodexResetCredits.from(objectAt(resetCreditsPath(node, agent)))
    suspend fun consumeResetCredit(node: String, agent: String, creditId: String?, idempotencyKey: String): CodexResetResult =
        CodexResetResult.from(objectAt(resetCreditsPath(node, agent) + "/consume", "POST",
            json("credit_id" to creditId, "idempotency_key" to idempotencyKey)))
    suspend fun setDefaultWorker(node: Node, engine: String?) {
        require(node.supports_agents && node.owned == true)
        val selected = engine?.ifBlank { null }
        require(selected == null || node.defaultWorkerCandidates.any { it.engine == selected })
        objectAt("/nodes/${enc(node.node_id)}", "PATCH", json("default_worker_engine" to selected))
    }
    suspend fun setAutoUpdate(node: Node, enabled: Boolean) {
        require(node.owned == true && node.node_update?.self_update == true)
        objectAt("/nodes/${enc(node.node_id)}", "PATCH", json("auto_update" to enabled))
    }
    suspend fun renameNode(node: Node, alias: String): String {
        require(node.canRename && validNodeAlias(alias))
        return objectAt("/nodes/${enc(node.node_id)}", "PATCH", json("alias" to alias.trim())).str("alias")
    }
    suspend fun avatars() = rows("/bot-avatars").map { it.decode<AvatarAsset>() }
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
        val payload = json("model" to agent.model.orEmpty().trim(), "thinking" to agent.thinking.orEmpty())
        if (node == "cloud") {
            require(agent.id.isNotBlank())
        } else {
            payload.addProperty("name", agent.name)
            payload.addProperty("engine", agent.engine)
            payload.addProperty("command", agent.command)
            payload.addProperty("enabled", agent.enabled)
        }
        save("nodes/${enc(node)}/agents", agent.id, payload)
    }
    suspend fun configureAgent(node: Node, agent: NodeAgent, model: String, thinking: String) {
        require(agent.id.isNotBlank() && validAgentSelection(agentCatalog(node, agent), model, thinking))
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
    suspend fun createMember(description: String): Bot =
        Bot.from(objectAt("/bots", "POST", json("description" to description)))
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
        require(!bot.protected)
        delete("bots", bot.id)
    }
    suspend fun deleteBotAsync(bot: Bot) {
        require(!bot.protected)
        val reply = objectAt("/bots/${enc(bot.id)}?async=1", "DELETE")
        check(reply.str("status") == "accepted")
    }
    suspend fun retryNotification(id: String) {
        check(objectAt("/notifications/${enc(id)}/retry", "POST").str("status") == "accepted")
    }
    suspend fun dismissNotification(id: String) =
        UserNotification.from(objectAt("/notifications/${enc(id)}/dismiss", "POST"))
    suspend fun projectActiveTasks(projectId: String) =
        objectAt("/projects/${enc(projectId)}/active-tasks").rows("active_tasks").map(ProjectActiveTask::from)
    suspend fun tasks(projectId: String? = null, status: String = "active", taskCode: String? = null,
                      taskId: String? = null): TaskProjection {
        val query = listOfNotNull("status" to status, projectId?.let { "project_id" to it }, taskCode?.let { "task_code" to it }, taskId?.let { "task_id" to it })
        return TaskProjection.from(objectAt("/tasks" + query.joinToString("&", "?") { (key, value) -> "$key=${enc(value)}" }))
    }
    suspend fun taskCards(id: String, before: Long, cardId: String? = null) =
        objectAt("/tasks?task_id=${enc(id)}&before_card=$before" + (cardId?.let { "&card_id=${enc(it)}" } ?: "")).rows("cards").map { it.decode<HandoffCard>() }
    suspend fun taskReport(task: String, id: String, offset: Long) =
        objectAt("/tasks?task_id=${enc(task)}&report_id=${enc(id)}&offset=$offset").decode<ReportPage>()
    suspend fun projectTasks(projectId: String, status: String = "all") = tasks(projectId, status)
    suspend fun createProjectTask(projectId: String?, title: String, description: String = "", status: String = "planned",
                                  requestId: String = UUID.randomUUID().toString()): ProjectTask {
        val input = json("title" to title.trim(), "status" to status, "client_request_id" to requestId)
        if (description.isNotBlank()) input.addProperty("description", description.trim())
        if (projectId != null) input.addProperty("project_id", projectId)
        return ProjectTask.from(objectAt("/tasks", "POST", input))
    }
    private fun JsonObject.withTaskVersion(version: Long?) = apply {
        if (version != null) addProperty("expected_version", version)
    }
    suspend fun linkTask(taskId: String, projectId: String?, version: Long? = null): TaskMutationResult {
        require(projectId == null || projectId.isNotBlank())
        return TaskMutationResult.from(objectAt("/tasks/${enc(taskId)}", "PATCH", json("project_id" to projectId).withTaskVersion(version)))
    }
    suspend fun startTask(taskId: String, version: Long? = null): TaskMutationResult =
        TaskMutationResult.from(objectAt("/tasks/${enc(taskId)}/start", "POST", json().withTaskVersion(version)))
    suspend fun completeTask(taskId: String, version: Long? = null): TaskMutationResult =
        TaskMutationResult.from(objectAt("/tasks/${enc(taskId)}", "PATCH", json("status" to "done").withTaskVersion(version)))
    suspend fun cancelTask(taskId: String, version: Long? = null): TaskMutationResult =
        TaskMutationResult.from(objectAt("/tasks/${enc(taskId)}", "PATCH", json("status" to "canceled").withTaskVersion(version)))
    suspend fun reopenProjectTask(taskId: String, summary: String? = null, version: Long? = null): TaskMutationResult =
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
    suspend fun updateTask(taskId: String, title: String, summary: String): ProjectTask =
        patchTask(taskId, title = title, summary = summary).task
    suspend fun projectNodeRelations(projectId: String): List<ProjectNodeRelation> =
        rows("/projects/${enc(projectId)}/nodes").map(ProjectNodeRelation::from)
    suspend fun saveProjectNodeRelation(projectId: String, nodeId: String, description: String): JsonObject {
        require(projectId.isNotBlank() && nodeId.isNotBlank() && validNodePurpose(description))
        return objectAt("/projects/${enc(projectId)}/nodes/${enc(nodeId)}", "PATCH",
            json("relation_description" to description.trim()))
    }
    suspend fun saveProject(project: Project): String {
        val payload = json("name" to project.name, "description" to project.description,
            "context_note" to project.context_note, "group_id" to project.group_id)
        if (project.id.isBlank()) payload.add("member_relations", gson.toJsonTree(project.members.map(ProjectMember::payload)))
        return save("projects", project.id, payload).str("id", project.id)
    }
    suspend fun saveGroup(group: Group): String {
        val payload = json("name" to group.name, "description" to group.description, "context_note" to group.context_note)
        if (group.id.isBlank()) {
            payload.add("project_ids", gson.toJsonTree(group.project_ids))
            payload.add("member_relations", gson.toJsonTree(group.members.map(ProjectMember::payload)))
        }
        return save("project-groups", group.id, payload).str("id", group.id)
    }
    private fun projectCollection(kind: String) = if (kind == "project_group") "project-groups" else "projects"
    suspend fun memberRels(kind: String, id: String, members: List<ProjectMember>) {
        save(projectCollection(kind), id, json("member_relations" to members.map(ProjectMember::payload)))
    }
    suspend fun memberRel(kind: String, id: String, botId: String, description: String?) {
        if (description == null) save(projectCollection(kind), id, json("unlink_bot_ids" to listOf(botId)))
        else memberRels(kind, id, listOf(ProjectMember(botId, relation_description = description)))
    }
    suspend fun confirmProjectRelation(sessionId: String, message: Message, choice: String) =
        objectAt("/sessions/${enc(sessionId)}/project-relation", "POST", message.decisionFields("project-relation",
            json("proposal_id" to requireNotNull(message.question_card?.relation?.proposal_id), "choice" to choice)))
    suspend fun uploadAttachment(botId: String, sessionId: String, filename: String, mimeType: String, bytes: ByteArray, clientUploadId: String = UUID.randomUUID().toString()) =
        endpoint.uploadAttachment(botId, sessionId, filename, mimeType, bytes, clientUploadId).decode<Attachment>()
    internal suspend fun updateUploadTarget(nodeId: String): String =
        objectAt("/account/upload-target", "PATCH", json("node_id" to nodeId)).str("default_upload_node_id")
            .also { require(it == nodeId) }
    internal suspend fun uploadCloudFile(bot: String, session: String, file: IncomingAttachment, bytes: ByteArray, preview: Boolean) =
        cloudFileReceipt(endpoint.uploadCloudFile(bot, session, file.filename, bytes, file.localId), session, bytes.size.toLong(), preview)
    suspend fun deleteAttachment(id: String) = delete("attachments", id)
    suspend fun attachmentContent(attachment: Attachment): ByteArray {
        require(!attachment.deleting)
        require(attachment.content_url == "/api/v1/attachments/${enc(attachment.id)}/content")
        return endpoint.attachmentContent(attachment.content_url)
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
    data class History(val messages: List<Message>, val drafts: List<Attachment>, val before: String)
    suspend fun conversationHistory(id: String, before: String = "", through: String? = null): History {
        var cursor = before
        var drafts = emptyList<Attachment>()
        val rows = mutableListOf<Message>()
        do {
            val path = "/sessions/${enc(id)}/messages?message_limit=48"
            val page = objectAt(if (cursor.isBlank()) path else "$path&before_cursor=${enc(cursor)}")
            if (cursor == before) drafts = page.rows("draft_attachments").map { it.decode<Attachment>() }
            rows.addAll(0, page.rows("items").map(Message::from))
            val next = page.str("next_before_cursor")
            if (next == cursor) break
            cursor = next
        } while (cursor.isNotEmpty() && through != null && rows.none { it.id == through })
        return History(rows.uniqueMessages(), drafts, cursor)
    }
    suspend fun conversationMessages(id: String): List<Message> = conversationHistory(id).messages
    suspend fun retryMessage(sessionId: String, messageId: String) =
        objectAt("/sessions/${enc(sessionId)}/retry", "POST", json("message_id" to messageId))
    suspend fun markRead(id: String) { request("/sessions/${enc(id)}/read", "POST", json()) }
    suspend fun resetConversationState(id: String, status: String? = null, needsYou: Boolean? = null) {
        val payload = JsonObject().apply {
            status?.let { addProperty("status", it) }
            needsYou?.let { addProperty("needs_you", it) }
        }
        request("/sessions/${enc(id)}/state", "PATCH", payload)
    }
    suspend fun deleteConversation(id: String) { request("/sessions/${enc(id)}", "DELETE") }
    suspend fun chat(bot: String, message: String, conversation: String, execute: Boolean = false, agent: Agent? = null, attachmentIds: List<String> = emptyList()): String =
        chatDelivery(bot, message, conversation, execute, agent, attachmentIds).str("text")

    internal suspend fun chatDelivery(bot: String, message: String, conversation: String, execute: Boolean = false,
                                      agent: Agent? = null, attachmentIds: List<String> = emptyList(),
                                      interrupt: Boolean = false, newSessionId: String? = null,
                                      clientMessageId: String? = newDraftSessionId(),
                                      localFiles: List<DeviceFileRef> = emptyList(), reply: ReplyTarget? = null, explicitQueue: Boolean = false): JsonObject {
        require(!execute || (attachmentIds.isEmpty() && localFiles.isEmpty()))
        require(localFiles.size <= MAX_CHAT_DEVICE_FILES)
        require(newSessionId == null || (conversation.isBlank() && attachmentIds.isEmpty() &&
            newSessionId.matches(Regex("[0-9a-f]{32}")) && !clientMessageId.isNullOrBlank() &&
            clientMessageId.toByteArray(Charsets.UTF_8).size <= 128))
        val payload = json("message" to message, "delivery" to if (interrupt) "interrupt" else "queue")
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
        request("/sessions/${enc(sessionId)}/queue/${enc(messageId)}", "DELETE")
    }
    internal suspend fun interruptQueuedMessage(sessionId: String, messageId: String) =
        objectAt("/sessions/${enc(sessionId)}/queue/${enc(messageId)}/interrupt", "POST")
    internal suspend fun stopAll(sessionId: String): Conversation =
        Conversation.from(objectAt("/sessions/${enc(sessionId)}/stop", "POST", json("scope" to "all")).getAsJsonObject("session"))
    internal suspend fun stopChat(sessionId: String, turnId: String) =
        objectAt("/sessions/${enc(sessionId)}/stop", "POST", json("turn_id" to turnId))
}
