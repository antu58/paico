package com.paico.mobile

import com.google.gson.JsonObject
import java.net.URI
import java.time.Instant
import java.util.UUID

// A newer server may return additional engines. Keep valid IDs without inferring aliases.
@JvmInline
internal value class CloudEngine private constructor(val wire: String) {
    val title get() = titles[wire] ?: wire

    companion object {
        val Codex = CloudEngine("codex")
        val Claude = CloudEngine("claude")
        val Gemini = CloudEngine("gemini")
        val Agy = CloudEngine("agy")
        val ZCode = CloudEngine("zcode")
        val Copilot = CloudEngine("copilot")
        val Cursor = CloudEngine("cursor")
        val Kimi = CloudEngine("kimi")
        private val titles = mapOf(
            Codex.wire to "Codex", Claude.wire to "Claude Code", Gemini.wire to "Gemini CLI",
            Agy.wire to "Agy", ZCode.wire to "ZCode", Copilot.wire to "GitHub Copilot CLI",
            Cursor.wire to "Cursor CLI", Kimi.wire to "Kimi Code CLI"
        )
        val standard = titles.keys.map(::CloudEngine)
        private val engineId = Regex("[a-z0-9][a-z0-9_-]*")
        fun from(wire: String) = wire.takeIf(engineId::matches)?.let(::CloudEngine)
    }
}

internal data class CloudSelection(val engine: String, val model: String, val thinking: String) {
    fun wire() = json("engine" to engine, "model" to model, "thinking" to thinking)
    companion object {
        fun from(row: JsonObject) = CloudSelection(row.str("engine"), row.str("model"), row.str("thinking"))
    }
}

@ConsistentCopyVisibility
data class CloudSetup internal constructor(
    val authMode: String, val userManagedModels: Boolean, val authKind: String?, val setupRequired: Boolean,
    val onboardingCompleted: Boolean, val loggedInCount: Int,
    internal val chat: CloudSelection?, internal val exec: CloudSelection?
) {
    val needsSetup get() = userManagedModels && setupRequired
    internal fun wire() = json("auth_mode" to authMode, "user_managed_models" to userManagedModels,
        "auth_kind" to authKind, "setup_required" to setupRequired, "onboarding_completed" to onboardingCompleted,
        "logged_in_count" to loggedInCount, "chat_selection" to chat?.wire(), "exec_selection" to exec?.wire())

    companion object {
        internal fun from(row: JsonObject) = CloudSetup(row.str("auth_mode"), row.str("user_managed_models") == "true",
            row.str("auth_kind").ifBlank { null }, row.str("setup_required") == "true", row.str("onboarding_completed") == "true",
            row.str("logged_in_count").toIntOrNull() ?: 0, row.obj("chat_selection")?.let(CloudSelection::from),
            row.obj("exec_selection")?.let(CloudSelection::from))
    }
}

internal enum class CloudModelUse { Chat, Execution }

internal data class CloudAgent(
    val engine: CloudEngine, val name: String, val authKind: String, val found: Boolean, val loggedIn: Boolean,
    val available: Boolean, val runnable: Boolean, val status: String, val version: String?,
    val defaultModel: String?, val defaultThinking: String?, val models: List<ModelCapability>,
    val recommendedChat: CloudSelection?, val recommendedExec: CloudSelection?
) {
    fun selection(model: ModelCapability, thinking: String? = null): CloudSelection {
        val levels = model.supported_thinking_levels
        val resolved = listOfNotNull(thinking, model.default_thinking, defaultThinking).firstOrNull(levels::contains)
            ?: levels.firstOrNull().orEmpty()
        return CloudSelection(engine.wire, model.id, resolved)
    }

    fun wire() = json("engine" to engine.wire, "name" to name, "auth_kind" to authKind, "found" to found,
        "logged_in" to loggedIn, "available" to available, "runnable" to runnable, "status" to status, "version" to version,
        "default_model" to defaultModel, "default_thinking" to defaultThinking, "models" to models,
        "recommended_chat" to recommendedChat?.wire(), "recommended_exec" to recommendedExec?.wire())

    companion object {
        fun from(row: JsonObject): CloudAgent? {
            val engine = CloudEngine.from(row.str("engine")) ?: return null
            val name = if (engine in CloudEngine.standard) engine.title else row.str("name").ifBlank { engine.title }
            return CloudAgent(engine, name, row.str("auth_kind"),
                row.str("found") == "true", row.str("logged_in") == "true", row.str("available") == "true", row.str("runnable") == "true",
                row.str("status"), row.str("version").ifBlank { null }, row.str("default_model").ifBlank { null },
                row.str("default_thinking").ifBlank { null }, row.rows("models").map(ModelCapability::from),
                row.obj("recommended_chat")?.let(CloudSelection::from), row.obj("recommended_exec")?.let(CloudSelection::from))
        }
    }
}

internal data class CloudCatalog(
    val setup: CloudSetup, val engines: List<CloudAgent>, val recommendedChat: CloudSelection?, val recommendedExec: CloudSelection?
) {
    val installed get() = if (setup.userManagedModels) engines.filter { it.found } else emptyList()
    val loggedIn get() = installed.filter { it.loggedIn }
    val selectable get() = loggedIn.filter { it.models.isNotEmpty() }

    fun validated(selection: CloudSelection?): CloudSelection? {
        selection ?: return null
        val model = selectable.firstOrNull { it.engine.wire == selection.engine }?.models?.firstOrNull { it.id == selection.model }
            ?: return null
        val levels = model.supported_thinking_levels
        return selection.takeIf { if (levels.isEmpty()) it.thinking.isEmpty() else it.thinking in levels }
    }

    private fun recommendation(role: CloudModelUse, agent: CloudAgent) =
        validated(if (role == CloudModelUse.Chat) agent.recommendedChat else agent.recommendedExec)?.takeIf { it.engine == agent.engine.wire }

    fun recommended(role: CloudModelUse, preferred: CloudEngine? = null): CloudSelection? =
        selectable.firstOrNull { it.engine == preferred }?.let { selection(role, it) }
            ?: validated(if (role == CloudModelUse.Chat) recommendedChat else recommendedExec)
            ?: selectable.firstOrNull()?.let { selection(role, it) }

    fun selection(role: CloudModelUse, agent: CloudAgent): CloudSelection? = recommendation(role, agent)
        ?: (agent.models.firstOrNull { it.id == agent.defaultModel } ?: agent.models.firstOrNull { it.is_default }
            ?: agent.models.firstOrNull())?.let { agent.selection(it) }

    fun needsRemoveConfirmation(engine: CloudEngine) = setup.loggedInCount <= 1 && loggedIn.any { it.engine == engine }

    fun wire() = setup.wire().apply {
        add("available_engines", json("list" to engines.map(CloudAgent::wire)).get("list"))
        add("recommended_chat", recommendedChat?.wire())
        add("recommended_exec", recommendedExec?.wire())
    }

    companion object {
        fun from(row: JsonObject) = CloudCatalog(CloudSetup.from(row), row.rows("available_engines").mapNotNull(CloudAgent::from),
            row.obj("recommended_chat")?.let(CloudSelection::from), row.obj("recommended_exec")?.let(CloudSelection::from))
    }
}

// Deliberately not a data class: its printable representation never contains authorization material.
internal class CloudLoginSession(
    val id: String, val engine: CloudEngine, val status: Status, val expiresAt: Instant,
    val flow: Flow? = null, val authUrl: String? = null, val userCode: String? = null,
    val instructions: Instructions? = null, val agents: CloudCatalog? = null
) {
    enum class Status(val wire: String) {
        Pending("pending"), Completed("completed"), Failed("failed"), Expired("expired"), Canceled("canceled")
    }
    enum class Flow(val wire: String) { DeviceCode("device_code"), CallbackUrl("callback_url") }
    class Instructions(val zh: String, val en: String)
    val deviceCode get() = userCode?.trim()?.takeIf { status == Status.Pending && flow == Flow.DeviceCode && it.isNotEmpty() }
    val pendingId get() = id.takeIf { status == Status.Pending }
    val browserUrl: String? get() {
        if (status != Status.Pending || authUrl == null) return null
        val uri = runCatching { URI(authUrl) }.getOrNull() ?: return null
        return authUrl.takeIf { uri.scheme.equals("https", ignoreCase = true) && !uri.host.isNullOrEmpty() && uri.userInfo == null }
    }

    fun wire() = json("session_id" to id, "engine" to engine.wire, "status" to status.wire, "expires_at" to expiresAt.toString(),
        "flow" to flow?.wire, "auth_url" to authUrl, "user_code" to userCode,
        "instructions" to instructions?.let { json("zh" to it.zh, "en" to it.en) }, "agents" to agents?.wire())

    companion object {
        fun validCallback(text: String) = text.isNotEmpty() && text.toByteArray(Charsets.UTF_8).size <= 8192
        fun from(row: JsonObject): CloudLoginSession {
            val raw = row.str("status")
            val status = if (raw == "succeeded") Status.Completed
                else Status.entries.firstOrNull { it.wire == raw } ?: throw CloudFailure(CloudCode.Unavailable)
            val engine = CloudEngine.from(row.str("engine")) ?: throw CloudFailure(CloudCode.Unavailable)
            val deadline = runCatching { Instant.parse(row.str("expires_at")) }.getOrNull() ?: throw CloudFailure(CloudCode.Unavailable)
            val id = row.str("session_id").takeIf(cloudSessionId::matches) ?: throw CloudFailure(CloudCode.Unavailable)
            return CloudLoginSession(id, engine, status, deadline,
                Flow.entries.firstOrNull { it.wire == row.str("flow") }, row.str("auth_url").ifBlank { null },
                row.str("user_code").ifBlank { null }, row.obj("instructions")?.let { Instructions(it.str("zh"), it.str("en")) },
                row.obj("agents")?.let(CloudCatalog::from))
        }
    }
}

internal val cloudSessionId = Regex("[a-f0-9]{32}")
internal fun cliHint(reason: String, english: Boolean): String? = when (reason.uppercase()) {
    "CLI_AUTH_REQUIRED", "云端智能体登录已失效或未就绪，请重新登录后再试" ->
        if (english) "Sign in to your cloud agent again, then retry." else "云端智能体登录已失效或未就绪，请重新登录后再试。"
    "CLI_NOT_FOUND", "云端智能体未安装或无法启动，请切换智能体或联系管理员" ->
        if (english) "This cloud agent cannot start. Switch agents or contact your administrator." else "云端智能体未安装或无法启动，请切换智能体或联系管理员。"
    "CLI_MODEL_UNAVAILABLE", "当前模型不可用，请在云端模型设置中切换模型" ->
        if (english) "This model is unavailable. Choose another cloud model." else "当前模型不可用，请在云端模型设置中切换模型。"
    "CLI_QUOTA_EXHAUSTED", "当前模型额度不足，请检查账号额度或切换模型" ->
        if (english) "Check your model quota or switch models." else "当前模型额度不足，请检查账号额度或切换模型。"
    else -> null
}

internal enum class CloudCode(val wire: String) {
    AuthRequired("CLI_AUTH_REQUIRED"), NotFound("CLI_NOT_FOUND"),
    ModelUnavailable("CLI_MODEL_UNAVAILABLE"), QuotaExhausted("CLI_QUOTA_EXHAUSTED"),
    SetupRequired("CLOUD_AGENT_SETUP_REQUIRED"), ConfirmLast("LAST_CLOUD_AGENT_CONFIRM_REQUIRED"),
    PlatformManaged("CLOUD_MODE_PLATFORM_MANAGED"), InvalidCallback("INVALID_CLI_CALLBACK"),
    InvalidSelection("INVALID_CLOUD_SELECTION"), LoginMissing("CLI_LOGIN_NOT_FOUND"),
    LoginNotPending("CLI_LOGIN_NOT_PENDING"), AgentMissing("CLOUD_AGENT_NOT_FOUND"), Unavailable("CLOUD_AGENT_UNAVAILABLE");

    companion object {
        fun from(error: Throwable): CloudCode? = when (error) {
            is CloudFailure -> error.code
            is ApiFailure -> entries.firstOrNull { it.wire == error.body.str("code") }
            else -> null
        }
    }
}
internal class CloudFailure(val code: CloudCode) : Exception()

/** Used by isolated Preview and instrumentation only; it never makes external requests. */
enum class CloudPreviewMode { Onboarding, Managed, Platform }

internal val CloudEngine.previewNativeModel get() = when (this) {
    CloudEngine.Copilot, CloudEngine.Cursor -> "auto"
    CloudEngine.Kimi -> "default"
    else -> null
}

internal class PreviewCloud(private val mode: CloudPreviewMode, var expireNextLogin: Boolean = false,
                            private val agentCount: Int = CloudEngine.standard.size) {
    private val logged = if (mode == CloudPreviewMode.Managed) mutableSetOf(CloudEngine.Codex, CloudEngine.Claude) else mutableSetOf()
    private var chat = if (logged.isNotEmpty()) CloudSelection("codex", "preview-fast", "low") else null
    private var exec = if (logged.isNotEmpty()) CloudSelection("claude", "preview-pro", "high") else null
    private var completed = mode == CloudPreviewMode.Managed
    private var login: CloudLoginSession? = null
    private var reads = 0

    fun catalog(): CloudCatalog {
        val platform = mode == CloudPreviewMode.Platform
        val platformChat = CloudSelection("codex", "preview-fast", "low")
        val platformExec = CloudSelection("agy", "preview-pro", "high")
        val engines = if (platform) emptyList() else CloudEngine.standard.take(agentCount).map { engine ->
            val signedIn = engine in logged
            val native = engine.previewNativeModel
            val models = if (native != null) listOf(ModelCapability(native, is_default = true)) else listOf(
                ModelCapability("preview-fast", if (mode == CloudPreviewMode.Managed && engine == CloudEngine.Claude) "Sonnet" else "Swift", true, listOf("low", "medium"), "low"),
                ModelCapability("preview-pro", "Pro", false, listOf("high"), "high"),
                ModelCapability("preview-simple", "Mini")
            )
            CloudAgent(engine, engine.title, "cli_login", true, signedIn, signedIn, signedIn,
                if (signedIn) "available" else "unavailable", null, null, null, if (signedIn) models else emptyList(),
                CloudSelection(engine.wire, native ?: "preview-fast", if (native == null) "low" else "").takeIf { signedIn },
                CloudSelection(engine.wire, native ?: "preview-pro", if (native == null) "high" else "").takeIf { signedIn })
        }
        val setup = CloudSetup(if (platform) "platform_managed" else "user_cli", !platform,
            "cli_login".takeUnless { platform }, !platform && (!completed || chat == null || exec == null),
            platform || completed, logged.size, if (platform) platformChat else chat, if (platform) platformExec else exec)
        return CloudCatalog(setup, engines, engines.firstNotNullOfOrNull { it.recommendedChat }, engines.firstNotNullOfOrNull { it.recommendedExec })
    }

    private fun fail(code: CloudCode): Nothing = throw ApiFailure(409, json("code" to code.wire))

    fun request(path: String, method: String, body: JsonObject?): JsonObject {
        if (path.substringBefore('?') == "/api/v1/cloud/agents" && method == "GET") return catalog().wire()
        if (mode == CloudPreviewMode.Platform) fail(CloudCode.PlatformManaged)
        if (path == "/api/v1/cloud/preferences" && method == "PATCH") {
            val nextChat = catalog().validated(body?.obj("chat")?.let(CloudSelection::from)) ?: fail(CloudCode.InvalidSelection)
            val nextExec = catalog().validated(body?.obj("exec")?.let(CloudSelection::from)) ?: fail(CloudCode.InvalidSelection)
            chat = nextChat; exec = nextExec
            completed = completed || body?.str("complete_onboarding") == "true"
            return catalog().wire()
        }
        val parts = path.substringBefore('?').removePrefix("/api/v1/cloud/agents/").split('/')
        if (method == "DELETE" && parts.size == 1) {
            val engine = CloudEngine.from(parts[0]) ?: fail(CloudCode.AgentMissing)
            if (engine !in logged) fail(CloudCode.AgentMissing)
            if (catalog().needsRemoveConfirmation(engine) && !path.endsWith("?confirm=true")) fail(CloudCode.ConfirmLast)
            logged.remove(engine)
            if (chat?.engine == engine.wire) chat = catalog().recommended(CloudModelUse.Chat)
            if (exec?.engine == engine.wire) exec = catalog().recommended(CloudModelUse.Execution)
            if (logged.isEmpty()) completed = false
            return catalog().wire()
        }
        if (method == "POST" && parts.drop(1) == listOf("login", "start")) {
            val engine = catalog().installed.firstOrNull { it.engine.wire == parts[0] }?.engine ?: fail(CloudCode.AgentMissing)
            val flow = if (engine in listOf(CloudEngine.Claude, CloudEngine.Gemini, CloudEngine.Agy))
                CloudLoginSession.Flow.CallbackUrl else CloudLoginSession.Flow.DeviceCode
            val code = "DEMO-CODE".takeIf { engine in listOf(CloudEngine.Codex, CloudEngine.Copilot, CloudEngine.Kimi) }
            val help = when {
                flow == CloudLoginSession.Flow.CallbackUrl -> CloudLoginSession.Instructions(
                    "在浏览器中授权后，粘贴回调链接或授权码。", "Authorize in the browser, then paste the callback link or code.")
                code != null -> CloudLoginSession.Instructions("在浏览器中输入设备码，然后返回。", "Enter the device code in the browser, then return.")
                else -> CloudLoginSession.Instructions("在浏览器中授权后返回。", "Authorize in the browser, then return.")
            }
            return CloudLoginSession(UUID.randomUUID().toString().replace("-", ""), engine, CloudLoginSession.Status.Pending,
                Instant.now().plusSeconds(300), flow, "https://example.invalid/authorize", code, help)
                .also { login = it; reads = 0 }.wire()
        }
        val current = login?.takeIf { parts.firstOrNull() == "login" && parts.getOrNull(1) == it.id } ?: fail(CloudCode.LoginMissing)
        if (current.status != CloudLoginSession.Status.Pending) return current.wire()
        val status = when {
            method == "POST" && parts.getOrNull(2) == "callback" -> {
                if (current.flow != CloudLoginSession.Flow.CallbackUrl || body?.str("callback") != "demo") fail(CloudCode.InvalidCallback)
                CloudLoginSession.Status.Completed
            }
            method == "POST" && parts.getOrNull(2) == "cancel" -> CloudLoginSession.Status.Canceled
            method == "GET" && expireNextLogin -> {
                expireNextLogin = false
                CloudLoginSession.Status.Expired
            }
            method == "GET" && ++reads >= 3 && current.flow == CloudLoginSession.Flow.DeviceCode -> CloudLoginSession.Status.Completed
            else -> return current.wire()
        }
        if (status == CloudLoginSession.Status.Completed) logged.add(current.engine)
        return CloudLoginSession(current.id, current.engine, status, current.expiresAt,
            agents = catalog().takeIf { status == CloudLoginSession.Status.Completed }).also { login = it }.wire()
    }
}
