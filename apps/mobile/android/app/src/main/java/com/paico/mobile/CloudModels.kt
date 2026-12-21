package com.paico.mobile

import com.google.gson.JsonObject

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

data class CloudSetup(val loggedInCount: Int) {
    internal fun wire() = json("logged_in_count" to loggedInCount)
    companion object {
        internal fun from(row: JsonObject) = CloudSetup(row.str("logged_in_count").toIntOrNull() ?: 0)
    }
}

internal val loginProviders = mapOf("openai-codex" to "ChatGPT", "anthropic" to "Claude", "github-copilot" to "GitHub Copilot",
    "kimi-coding" to "Kimi Code", "xai" to "xAI", "openrouter" to "OpenRouter", "google" to "Google")
internal val keyProviders = mapOf("deepseek" to "DeepSeek", "qwen" to "Qwen", "zai" to "Z.AI", "minimax" to "MiniMax",
    "google" to "Google Gemini", "openai" to "OpenAI", "anthropic" to "Anthropic", "openrouter" to "OpenRouter",
    "openai-completions" to "OpenAI · Completions", "anthropic-messages" to "Anthropic · Messages")

internal data class CloudAccount(val id: String, val provider: String, val status: String,
                                val name: String = "", val revision: String = "") {
    val ready get() = status == "ready"
    val key get() = id.startsWith("key_")
    val title get() = if (key) listOfNotNull(name, keyProviders[provider]).joinToString(" · ") else loginProviders[provider] ?: name

    companion object {
        fun from(row: JsonObject) = CloudAccount(row.str("id"), row.str("provider"), row.str("status"), row.str("name"), row.str("revision"))
    }
}
internal data class CloudModel(val id: String, val thinking: List<String>)
internal data class CloudCatalog(val accounts: List<CloudAccount>, val chat: CloudSelection?, val exec: CloudSelection?,
                                 val chatInherited: Boolean = false, val execInherited: Boolean = false) {
    companion object {
        fun from(row: JsonObject) = CloudCatalog(row.rows("accounts").map(CloudAccount::from).filter { it.ready },
            row.obj("chat")?.let(CloudSelection::from), row.obj("exec")?.let(CloudSelection::from),
            row.str("chat_inherited") == "true", row.str("exec_inherited") == "true")
    }
}

internal fun cliHint(reason: String, english: Boolean): String? = when (reason.uppercase()) {
    "CLI_AUTH_REQUIRED", "云端模型不可用，请选择其他模型或联系管理员", "云端智能体登录已失效或未就绪，请重新登录后再试" ->
        if (english) "Choose another cloud model or contact your administrator." else "云端模型不可用，请选择其他模型或联系管理员。"
    "CLI_NOT_FOUND", "云端智能体未安装或无法启动，请切换智能体或联系管理员" ->
        if (english) "This cloud agent cannot start. Switch agents or contact your administrator." else "云端智能体未安装或无法启动，请切换智能体或联系管理员。"
    "CLI_MODEL_UNAVAILABLE", "当前模型不可用，请在云端模型设置中切换模型" ->
        if (english) "This model is unavailable. Choose another cloud model." else "当前模型不可用，请在云端模型设置中切换模型。"
    "CLI_QUOTA_EXHAUSTED", "当前模型额度不足，请切换模型或联系管理员", "当前模型额度不足，请检查账号额度或切换模型" ->
        if (english) "Model quota exhausted. Switch models or contact your administrator." else "当前模型额度不足，请切换模型或联系管理员。"
    else -> null
}

internal enum class CloudCode(val wire: String) {
    AuthRequired("CLI_AUTH_REQUIRED"), NotFound("CLI_NOT_FOUND"),
    ModelUnavailable("CLI_MODEL_UNAVAILABLE"), QuotaExhausted("CLI_QUOTA_EXHAUSTED"),
    SetupRequired("CLOUD_AGENT_SETUP_REQUIRED"), InvalidSelection("INVALID_CLOUD_SELECTION"),
    AgentMissing("CLOUD_ACCOUNT_NOT_FOUND"),
    AccountChanged("CLOUD_ACCOUNT_CHANGED"), DirectoryEmpty("CLOUD_DIRECTORY_EMPTY"),
    StoreUnavailable("CLOUD_STORE_UNAVAILABLE"), DirectoryFailed("CLOUD_DIRECTORY_FAILED"),
    DirectoryUnsupported("CLOUD_DIRECTORY_UNSUPPORTED"), DirectoryDenied("CLOUD_DIRECTORY_DENIED"),
    Unavailable("CLOUD_AGENT_UNAVAILABLE");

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
enum class CloudPreviewMode { Empty, Managed, Pool }

internal val CloudEngine.previewNativeModel get() = when (this) {
    CloudEngine.Copilot, CloudEngine.Cursor -> "auto"
    CloudEngine.Kimi -> "default"
    else -> null
}

internal class PreviewCloud(mode: CloudPreviewMode) {
    private val systemChat = if (mode == CloudPreviewMode.Empty) null else CloudSelection("oauth_google", "gemini-pro")
    private var chat: CloudSelection? = null
    private var exec: CloudSelection? = null
    private val accounts = buildList {
        if (systemChat != null) add(CloudAccount("oauth_google", "google", "ready"))
        if (mode == CloudPreviewMode.Pool) {
            add(CloudAccount("oauth_openai-codex", "openai-codex", "ready"))
            add(CloudAccount("key_studio", "openai-completions", "ready", "Studio"))
        }
    }
    fun catalog() = CloudCatalog(accounts, chat ?: systemChat, exec, chat == null, exec == null)
    fun setup() = CloudSetup(accounts.size)
    fun request(path: String, method: String, body: JsonObject?): JsonObject {
        val base = "/api/v1/cloud/agents"
        if (path == base && method == "GET") return json("accounts" to accounts, "chat" to catalog().chat?.wire(), "exec" to exec?.wire(),
            "chat_inherited" to (chat == null), "exec_inherited" to (exec == null))
        if (path.startsWith("$base?account_id=") && method == "GET") {
            val a = accounts.firstOrNull { it.id == path.substringAfter('=').substringBefore('&') } ?: throw ApiFailure(404)
            val prefix = if (a.provider == "google") "gemini" else a.provider
            return json("id" to a.id, "models" to listOf(json("id" to "$prefix-pro", "thinking" to listOf("low", "medium", "high")), json("id" to "$prefix-fast")))
        }
        if (path == "/api/v1/cloud/preferences" && method == "PATCH") {
            if (body?.has("chat") == true) chat = body.obj("chat")?.let(CloudSelection::from)
            if (body?.has("exec") == true) exec = body.obj("exec")?.let(CloudSelection::from)
            return JsonObject()
        }
        throw ApiFailure(404)
    }
}
