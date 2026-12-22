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

internal data class CloudAccount(val id: String, val kind: String, val displayName: String)

internal data class CloudThinking(val state: String, val value: String) {
    companion object {
        fun from(row: JsonObject?) = CloudThinking(row?.str("state").orEmpty(), row?.str("value").orEmpty())
    }
}

internal data class EffectiveModel(val status: String, val source: CloudAccount, val model: String,
                                  val thinking: CloudThinking, val inherited: Boolean) {
    val selection get() = CloudSelection(source.id, model,
        thinking.value.takeIf { status == "ready" && thinking.state in listOf("auto", "explicit") }.orEmpty())

    companion object {
        fun from(row: JsonObject) = EffectiveModel(row.str("status"),
            CloudAccount(row.str("account_id"), row.str("source_kind"), row.str("source_display_name")),
            row.str("model"), CloudThinking.from(row.obj("thinking")), row.str("inherited") == "true")
    }
}

internal data class CloudModel(val id: String, val levels: List<String>, val thinking: CloudThinking) {
    // Compatible APIs run with fixed off, but do not accept a thinking parameter.
    val fixed get() = thinking.state == "unsupported" ||
        (levels.isEmpty() && thinking == CloudThinking("auto", "off"))
    val known get() = fixed || levels.isNotEmpty() && thinking.state in listOf("provider_default", "auto", "explicit")

    fun choose(account: String, current: EffectiveModel?): CloudSelection {
        val same = current?.takeIf { it.source.id == account && it.model == id }
        val level = same?.selection?.thinking ?: thinking.value.takeIf { thinking.state in listOf("auto", "explicit") }
        return CloudSelection(account, id, level?.takeIf { !fixed && it in levels }.orEmpty())
    }

    fun accepts(value: CloudSelection) = id == value.model && known &&
        (if (fixed) value.thinking.isEmpty() else value.thinking in levels)

    companion object {
        fun from(row: JsonObject, chat: Boolean) = CloudModel(row.str("id"),
            row.strings("thinking").distinct().filter { thinkingLabel(it, true) != "—" },
            CloudThinking.from(row.obj(if (chat) "chat_thinking" else "exec_thinking")))
    }
}

internal data class CloudCatalog(val accounts: List<CloudAccount>, val chat: CloudSelection?, val exec: CloudSelection?,
                                 val chatInherited: Boolean, val execInherited: Boolean,
                                 val revision: String, val effective: EffectiveModel?) {
    companion object {
        fun from(row: JsonObject, bot: String? = null) = CloudCatalog(
            row.rows("accounts").filter { it.str("status") == "ready" && it.str("id").isNotBlank() &&
                it.str("display_name").isNotBlank() && it.str("kind").isNotBlank() }
                .map { CloudAccount(it.str("id"), it.str("kind"), it.str("display_name")) }.distinctBy { it.id },
            row.obj("chat")?.let(CloudSelection::from), row.obj("exec")?.let(CloudSelection::from),
            row.str("chat_inherited") == "true", row.str("exec_inherited") == "true", row.str("catalog_revision"),
            row.obj(if (bot == null) "effective_exec" else "effective_bot_chat")?.let(EffectiveModel::from))
    }
}

internal fun cliHint(reason: String, english: Boolean): String? = when (reason.uppercase()) {
    "CLI_AUTH_REQUIRED", "云端模型不可用，请选择其他模型或联系管理员", "云端智能体登录已失效或未就绪，请重新登录后再试" ->
        if (english) "Choose another cloud model or contact your administrator." else "云端模型不可用，请选择其他模型或联系管理员。"
    "CLI_NOT_FOUND", "云端智能体未安装或无法启动，请切换智能体或联系管理员" ->
        if (english) "The cloud model could not start. Try another model or contact your administrator." else "云端模型无法启动，请切换模型或联系管理员。"
    "CLI_MODEL_UNAVAILABLE", "当前模型不可用，请在云端模型设置中切换模型" ->
        if (english) "This model is unavailable. Choose another cloud model." else "当前模型不可用，请选择其他模型。"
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
    private var exec: CloudSelection? = null
    private val accounts = buildList {
        if (systemChat != null) add(CloudAccount("oauth_google", "oauth_google", "Google"))
        if (mode == CloudPreviewMode.Pool) {
            add(CloudAccount("oauth_openai-codex", "oauth_openai", "OpenAI"))
            add(CloudAccount("key_studio", "api_key", "Studio · North · Creative Research & Design"))
        }
    }
    fun catalog() = CloudCatalog(accounts, systemChat, exec ?: systemChat, true, exec == null, "preview", null)
    fun setup() = CloudSetup(accounts.size)
    private fun effective(selected: CloudSelection?, chat: Boolean): JsonObject {
        val choice = selected ?: systemChat ?: return json("status" to "unconfigured")
        val a = accounts.firstOrNull { it.id == choice.account_id }
        val effort = when {
            choice.thinking.isNotEmpty() -> CloudThinking("explicit", choice.thinking)
            choice.model.endsWith("-fast") -> CloudThinking("unsupported", "")
            else -> CloudThinking("auto", if (chat) "medium" else "low")
        }
        return json("status" to if (a == null || choice.model == "removed") "invalid" else "ready",
            "inherited" to (selected == null), "account_id" to choice.account_id, "source_kind" to a?.kind,
            "source_display_name" to a?.displayName, "model" to choice.model, "thinking" to effort)
    }
    fun request(path: String, method: String, body: JsonObject?, botChat: CloudSelection? = null): JsonObject {
        val base = "/api/v1/cloud/agents"
        if ((path == base || path.startsWith("$base?bot_id=")) && method == "GET") return json(
            "accounts" to accounts.map { json("id" to it.id, "kind" to it.kind, "display_name" to it.displayName, "status" to "ready") },
            "catalog_revision" to "preview", "chat" to catalog().chat?.wire(), "exec" to catalog().exec?.wire(),
            "chat_inherited" to true, "exec_inherited" to (exec == null), "effective_exec" to effective(exec, false)
        ).apply { if (path != base) add("effective_bot_chat", effective(botChat, true)) }
        if (path.startsWith("$base?account_id=") && method == "GET") {
            val a = accounts.firstOrNull { it.id == path.substringAfter('=').substringBefore('&') } ?: throw ApiFailure(404)
            val prefix = if (a.kind == "oauth_google") "gemini" else "gpt"
            return json("id" to a.id, "models" to listOf(
                json("id" to "$prefix-pro", "thinking" to listOf("low", "medium", "high"),
                    "chat_thinking" to CloudThinking("auto", "medium"), "exec_thinking" to CloudThinking("auto", "low")),
                json("id" to "$prefix-fast", "chat_thinking" to CloudThinking("unsupported", ""),
                    "exec_thinking" to CloudThinking("unsupported", ""))))
        }
        if (path == "/api/v1/cloud/preferences" && method == "PATCH") {
            require(body?.keySet() == setOf("exec"))
            if (body?.has("exec") == true) exec = body.obj("exec")?.let(CloudSelection::from)
            return JsonObject()
        }
        throw ApiFailure(404)
    }
}
