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

data class CloudSelection(val account_id: String, val model: String, val thinking: String = "") {
    fun wire() = json("account_id" to account_id, "model" to model).apply {
        if (thinking.isNotBlank()) addProperty("thinking", thinking)
    }
    companion object {
        fun from(row: JsonObject) = CloudSelection(row.str("account_id"), row.str("model"), row.str("thinking"))
    }
}

data class CloudSetup(val authMode: String, val userManagedModels: Boolean, val setupRequired: Boolean, val loggedInCount: Int) {
    val needsSetup get() = userManagedModels && setupRequired
    internal fun wire() = json("auth_mode" to authMode, "user_managed_models" to userManagedModels,
        "setup_required" to setupRequired, "logged_in_count" to loggedInCount)

    companion object {
        internal fun from(row: JsonObject) = CloudSetup(row.str("auth_mode"), row.str("user_managed_models") == "true",
            row.str("setup_required") == "true", row.str("logged_in_count").toIntOrNull() ?: 0)
    }
}

internal val loginProviders = mapOf("openai-codex" to "ChatGPT", "anthropic" to "Claude", "github-copilot" to "GitHub Copilot",
    "kimi-coding" to "Kimi Code", "xai" to "xAI", "openrouter" to "OpenRouter", "google" to "Google")
internal val keyProviders = mapOf("deepseek" to "DeepSeek", "qwen" to "Qwen", "zai" to "Z.AI", "minimax" to "MiniMax",
    "google" to "Google Gemini", "openai" to "OpenAI", "anthropic" to "Anthropic", "openrouter" to "OpenRouter",
    "openai-completions" to "OpenAI · Completions", "anthropic-messages" to "Anthropic · Messages")

internal data class CloudAccount(val id: String, val provider: String, val status: String, val methods: List<String>,
                                val name: String = "", val model: String = "", val base_url: String = "", val revision: String = "",
                                val added: Boolean = false, val quota: AgentQuota? = null) {
    val ready get() = status == "ready"
    val key get() = id.startsWith("key_")
    val linked get() = !key && (ready || status == "reauth" || status == "unavailable" && added)
    val dynamic get() = key && provider == "openai-completions" && model.isEmpty()
    val loginMethods get() = methods.filter { it in listOf("device_code", "browser", "copy_code") }
        .sortedBy { it != "device_code" }
    val title get() = if (key) listOfNotNull(name, keyProviders[provider]).joinToString(" · ") else loginProviders[provider] ?: "—"

    companion object {
        fun from(row: JsonObject) = CloudAccount(row.str("id"), row.str("provider"), row.str("status"), row.strings("methods"),
            row.str("name"), row.str("model"), row.str("base_url"), row.str("revision"), row.str("added") == "true", row.obj("quota")?.let(AgentQuota::from))
    }
}
internal data class CloudModel(val id: String, val thinking: List<String>)
internal data class CloudCatalog(val accounts: List<CloudAccount>, val chat: CloudSelection?, val exec: CloudSelection?) {
    companion object {
        fun from(row: JsonObject) = CloudCatalog(row.rows("accounts").map(CloudAccount::from),
            row.obj("chat")?.let(CloudSelection::from), row.obj("exec")?.let(CloudSelection::from))
    }
}

internal class CloudLoginSession(
    val id: String, val status: Status, val expiresAt: Instant,
    val flow: Flow? = null, val authUrl: String? = null, val userCode: String? = null,
) {
    enum class Status(val wire: String) {
        Pending("pending"), Completed("completed"), Failed("failed"), Expired("expired"), Canceled("canceled")
    }
    enum class Flow(val wire: String) { DeviceCode("device_code"), CallbackUrl("callback_url"), CopyCode("copy_code") }
    val deviceCode get() = userCode?.trim()?.takeIf { status == Status.Pending && flow == Flow.DeviceCode && it.isNotEmpty() }
    val pendingId get() = id.takeIf { status == Status.Pending }
    val browserUrl: String? get() {
        if (status != Status.Pending || authUrl == null) return null
        val uri = runCatching { URI(authUrl) }.getOrNull() ?: return null
        return authUrl.takeIf { uri.scheme.equals("https", ignoreCase = true) && !uri.host.isNullOrEmpty() && uri.userInfo == null }
    }

    fun wire() = json("session_id" to id, "status" to status.wire, "expires_at" to expiresAt.toString(),
        "flow" to flow?.wire, "auth_url" to authUrl, "user_code" to userCode)

    companion object {
        fun validCallback(text: String) = text.isNotEmpty() && text.toByteArray(Charsets.UTF_8).size <= 8192
        fun from(row: JsonObject): CloudLoginSession {
            val raw = row.str("status")
            val status = if (raw == "succeeded") Status.Completed
                else Status.entries.firstOrNull { it.wire == raw } ?: throw CloudFailure(CloudCode.Unavailable)
            val deadline = runCatching { Instant.parse(row.str("expires_at")) }.getOrNull() ?: throw CloudFailure(CloudCode.Unavailable)
            val id = row.str("session_id").takeIf(cloudSessionId::matches) ?: throw CloudFailure(CloudCode.Unavailable)
            return CloudLoginSession(id, status, deadline,
                Flow.entries.firstOrNull { it.wire == row.str("flow") }, row.str("auth_url").ifBlank { null },
                row.str("user_code").ifBlank { null })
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
    LoginNotPending("CLI_LOGIN_NOT_PENDING"), AgentMissing("CLOUD_ACCOUNT_NOT_FOUND"),
    AccountChanged("CLOUD_ACCOUNT_CHANGED"), DirectoryEmpty("CLOUD_DIRECTORY_EMPTY"),
    StoreUnavailable("CLOUD_STORE_UNAVAILABLE"), DirectoryFailed("CLOUD_DIRECTORY_FAILED"),
    DirectoryUnsupported("CLOUD_DIRECTORY_UNSUPPORTED"), DirectoryDenied("CLOUD_DIRECTORY_DENIED"),
    TestLimit("CLOUD_TEST_LIMIT"), TestFailed("CLOUD_TEST_FAILED"), Unavailable("CLOUD_AGENT_UNAVAILABLE");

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

internal class PreviewCloud(mode: CloudPreviewMode, var expireNextLogin: Boolean = false) {
    private val platform = mode == CloudPreviewMode.Platform
    private var chat = if (mode == CloudPreviewMode.Onboarding) null else CloudSelection("oauth_google", "gemini-pro")
    private var exec: CloudSelection? = null
    private val accounts = loginProviders.keys.filter { !platform || it == "google" }.map { p ->
        val methods = when (p) {
            "openai-codex" -> listOf("browser", "device_code")
            "anthropic" -> listOf("browser", "copy_code")
            "google", "openrouter" -> listOf("browser")
            else -> listOf("device_code")
        }
        CloudAccount("oauth_$p", p, if (chat?.account_id == "oauth_$p") "ready" else "disconnected",
            if (platform) emptyList() else methods, revision = "preview")
    }.toMutableList()
    private var login: CloudLoginSession? = null
    private var target = ""
    private var reads = 0

    fun catalog() = CloudCatalog(accounts.toList(), chat, exec)
    fun setup() = CloudSetup(if (platform) "platform_managed" else "user_cli", !platform,
        !platform && accounts.none { it.ready && it.id == chat?.account_id }, accounts.count { it.ready })
    private fun fail(code: CloudCode): Nothing = throw ApiFailure(409, json("code" to code.wire))
    private fun account(id: String) = accounts.firstOrNull { it.id == id } ?: fail(CloudCode.AgentMissing)
    private fun finish(current: CloudLoginSession, status: CloudLoginSession.Status): JsonObject {
        if (status == CloudLoginSession.Status.Completed) {
            val a = account(target)
            accounts[accounts.indexOf(a)] = a.copy(status = "ready")
        }
        return CloudLoginSession(current.id, status, current.expiresAt).also { login = it }.wire()
    }
    fun request(path: String, method: String, body: JsonObject?): JsonObject {
        val base = "/api/v1/cloud/agents"
        if (path == base && method == "GET") return json("accounts" to accounts, "chat" to chat?.wire(), "exec" to exec?.wire())
        if (path.startsWith("$base?account_id=")) {
            val a = account(path.substringAfter('=').substringBefore('&'))
            if (!a.ready) fail(CloudCode.InvalidSelection)
            val prefix = if (a.provider == "google") "gemini" else a.provider
            return json("id" to a.id, "models" to if (a.key && !a.dynamic) listOf(json("id" to a.model)) else
                listOf(json("id" to "$prefix-pro", "thinking" to if (a.dynamic) emptyList() else listOf("low", "medium", "high")), json("id" to "$prefix-fast")))
        }
        if (platform) fail(CloudCode.PlatformManaged)
        if (path == "$base/discover" && method == "POST") {
            val provider = body?.str("provider") ?: fail(CloudCode.InvalidSelection)
            return json("models" to listOf(json("id" to "$provider-pro"), json("id" to "$provider-fast")))
        }
        if (path == "/api/v1/cloud/preferences" && method == "PATCH") {
            if (body?.has("chat") == true) chat = body.obj("chat")?.let(CloudSelection::from)
            if (body?.has("exec") == true) exec = body.obj("exec")?.let(CloudSelection::from)
            return JsonObject()
        }
        if (path == base && method == "POST" && body != null) {
            val id = "key_" + UUID.randomUUID().toString().replace("-", "")
            accounts += CloudAccount(id, body.str("provider"), "ready", emptyList(), body.str("name"), body.str("model"), body.str("base_url"), "preview")
            return json("id" to id)
        }
        val parts = path.substringBefore('?').removePrefix("$base/").split('/')
        if (parts.first() == "login") {
            val current = login?.takeIf { it.id == parts[1] } ?: fail(CloudCode.LoginMissing)
            if (current.pendingId == null) return current.wire()
            return when (parts.getOrNull(2)) {
                "cancel" -> finish(current, CloudLoginSession.Status.Canceled)
                "callback" -> {
                    if (body?.str("callback").isNullOrBlank() || current.deviceCode != null) fail(CloudCode.InvalidCallback)
                    finish(current, CloudLoginSession.Status.Completed)
                }
                else -> when {
                    expireNextLogin -> { expireNextLogin = false; finish(current, CloudLoginSession.Status.Expired) }
                    current.deviceCode != null && ++reads >= 3 -> finish(current, CloudLoginSession.Status.Completed)
                    else -> current.wire()
                }
            }
        }
        val a = account(parts.first())
        val i = accounts.indexOf(a)
        when {
            method == "DELETE" -> {
                if ((setup().loggedInCount <= 1 || a.id == chat?.account_id || a.id == exec?.account_id) &&
                    !path.endsWith("?confirm=${a.revision}")) fail(CloudCode.ConfirmLast)
                if (a.key) accounts.removeAt(i) else accounts[i] = a.copy(status = "disconnected")
            }
            method == "PATCH" && body != null -> accounts[i] = a.copy(name = body.str("name", a.name),
                model = body.str("model", a.model), provider = body.str("provider", a.provider), base_url = body.str("base_url", a.base_url),
                status = when (body.str("enabled")) { "true" -> "ready"; "false" -> "disabled"; else -> a.status })
            path.endsWith("/test") && a.key && a.ready -> Unit
            path.endsWith("/login/start") -> {
                val option = body?.str("method")?.takeIf { it in a.methods } ?: fail(CloudCode.InvalidSelection)
                target = a.id; reads = 0
                val flow = when (option) {
                    "device_code" -> CloudLoginSession.Flow.DeviceCode
                    "copy_code" -> CloudLoginSession.Flow.CopyCode
                    else -> CloudLoginSession.Flow.CallbackUrl
                }
                return CloudLoginSession(UUID.randomUUID().toString().replace("-", ""), CloudLoginSession.Status.Pending,
                    Instant.now().plusSeconds(300), flow, "https://example.invalid/", "DEMO-CODE".takeIf { option == "device_code" })
                    .also { login = it }.wire()
            }
            else -> fail(CloudCode.Unavailable)
        }
        return JsonObject()
    }
}
