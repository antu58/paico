package com.paico.mobile

import com.google.gson.JsonObject

import android.app.Application
import android.os.Build
import android.net.Uri
import java.io.File
import java.io.IOException
import java.util.UUID
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.structuralEqualityPolicy
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withContext
import kotlinx.coroutines.yield
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import java.util.Locale

enum class Language { system, zh, en }
enum class Appearance { system, light, dark }
data class DisplaySettings(val language: Language = Language.system, val appearance: Appearance = Appearance.system) {
    fun english(system: Locale = Locale.getDefault()) = language == Language.en || (language == Language.system && system.language != "zh")
    fun dark(systemDark: Boolean) = when (appearance) {
        Appearance.system -> systemDark
        Appearance.light -> false
        Appearance.dark -> true
    }
}
enum class Page { Bots, Tasks, Projects, Skills, Mcp, Nodes, Search, Me, Privacy, Schedules }
data class ActionCompletion(val id: Long, val failure: Throwable?)

internal fun deviceFailureHint(reason: String): Pair<String, String>? = when (reason.trimEnd('。').uppercase()) {
    "CHAT_ENGINE_UNAVAILABLE", "SESSION_ENGINE_UNAVAILABLE", "HOST_AGENT_UNAVAILABLE", "CLOUD_AGENT_SETUP_REQUIRED",
    "当前平台默认对话智能体暂不可用，请稍后重试或联系管理员" ->
        "对话智能体暂不可用，请在派派所在的设备上登录并启用支持对话的智能体。" to
            "Chat is unavailable. Sign in to a chat-capable agent on this Pai’s device and enable it."
    "CLI_AUTH_REQUIRED" -> "请在设备上重新登录智能体。" to "Sign in to the agent again on the device."
    "CLI_NOT_FOUND" -> "请在设备上检查智能体是否已安装。" to "Check that the agent is installed on the device."
    "HOST_MODEL_UNAVAILABLE", "CLI_MODEL_UNAVAILABLE" ->
        "当前模型不可用，请在派派信息中重新选择对话模型。" to "This model is unavailable. Choose a chat model in Pai details."
    "CLI_QUOTA_EXHAUSTED" -> "当前模型额度不足，请检查智能体账号额度。" to "Check the model quota for your agent account."
    "CLOUD_STORAGE_QUOTA_EXCEEDED" -> "存储空间不足，请释放空间后重试。" to "Storage is full. Free up space and try again."
    else -> null
}

internal fun nodeAliasErrorText(e: Throwable, english: Boolean): String? {
    if (e !is ApiFailure) return null
    fun t(zh: String, en: String) = if (english) en else zh
    val message = e.body.str("error", e.body.str("message"))
    return when {
        e.status == 400 && message.startsWith("invalid device alias") -> when {
            "60 characters" in message -> t("设备名称最多 60 个字符。", "Use at most 60 characters for the device name.")
            "control characters" in message -> t("设备名称不能包含控制字符或换行。", "The device name cannot contain control characters or line breaks.")
            else -> t("请输入有效的设备名称。", "Enter a valid device name.")
        }
        e.status == 404 && message == "device not found" ->
            t("该设备已不存在。", "This device no longer exists.")
        else -> null
    }
}

internal suspend fun ResourceClient.submitTransfer(
    card: MessageResource, action: String, onConflict: (Pair<String, String>) -> Unit
): MessageResource = try {
    update(card, action)
} catch (e: ApiFailure) {
    if (e.status != 409) throw e
    currentCoroutineContext().ensureActive()
    onConflict(resourceError(e.body.str("code").ifBlank { "CONFLICT" }))
    update(card, null)
}

internal fun workspaceActionErrorText(e: Throwable, english: Boolean): String {
    fun t(zh: String, en: String) = if (english) en else zh
    if (e is ApiFailure && e.status == 409) {
        if (e.body.str("status") == "expired") {
            return t("配置已变化，确认卡已失效，请重新提出。", "Configuration changed. This request expired; ask again.")
        }
        val code = e.body.str("code")
        val raw = e.body.str("error", e.body.str("message"))
        if (code == "ACTIVE_WORKERS_EXIST" || "ACTIVE_WORKERS_EXIST" in raw) {
            return t("设备智能体仍有任务执行，请等待结束或先停止执行。", "The device agent is still running tasks. Wait for them to finish or stop them first.")
        }
        return t("确认暂不可用，请刷新后重试。", "Confirmation is unavailable. Refresh and try again.")
    }
    return t("暂时无法保存，请稍后重试。", "Could not save. Try again later.")
}

internal fun projectNodeRelationErrorText(e: Throwable, english: Boolean): String {
    fun t(zh: String, en: String) = if (english) en else zh
    if (e is ApiFailure) {
        when (e.status) {
            400 -> return t("请输入不含凭据的一句话用途备注（最多 200 字）。", "Enter a one-line purpose without credentials, up to 200 characters.")
            404 -> return t("项目或设备已不存在。", "The project or device no longer exists.")
        }
    }
    return t("暂时无法保存，请稍后重试。", "Could not save. Try again later.")
}

internal fun projectTaskErrorText(e: Throwable, english: Boolean): String {
    fun t(zh: String, en: String) = if (english) en else zh
    if (e is ApiFailure) {
        when (e.status) {
            409 -> return t("任务已结项，请刷新查看。", "This task has already closed. Refresh to view it.")
            404 -> return t("任务已不存在。", "The task no longer exists.")
            400 -> return t("请检查任务标题和摘要。", "Check the task title and summary.")
        }
    }
    return t("暂时无法保存，请稍后重试。", "Could not save. Try again later.")
}

internal fun taskCanceledNotice(hasActiveWorkers: Boolean): JsonObject = if (hasActiveWorkers) json(
    "kind" to "local.info",
    "title" to "任务已取消；设备仍在执行，如需停止请前往会话或设备取消。",
    "title_en" to "Task canceled. Device runs continue. Stop them from the chat or device if needed.",
    "duration_ms" to 5000L
) else json("title" to "任务已取消", "title_en" to "Task canceled")

internal fun reopenProjectTaskErrorText(e: Throwable, english: Boolean): String {
    fun t(zh: String, en: String) = if (english) en else zh
    if (e is ApiFailure) {
        when (e.status) {
            401 -> return t("请重新登录后再试。", "Sign in again and retry.")
            403 -> return t("没有权限重新打开此任务。", "You do not have permission to reopen this task.")
            404 -> return projectTaskErrorText(e, english)
            400 -> return t("请检查任务摘要。", "Check the task summary.")
            409 -> return t("任务状态已变化，请刷新后重试。", "The task status changed. Refresh and try again.")
        }
    }
    return t("无法重新打开任务，请稍后重试。", "Could not reopen task. Try again later.")
}

/** Identity/OAuth errors are distinct from ordinary workspace API errors. */
internal fun loginErrorText(e: Throwable, english: Boolean, phone: Boolean = false): String? {
    fun t(zh: String, en: String) = if (english) en else zh
    val expired = t("登录验证已失效，请重新发送验证码。", "Sign-in session expired. Please request a new verification code.")
    val network = t("网络连接失败或服务暂不可用，请检查网络后稍后重试。", "Network error or service unavailable. Check your connection and try again.")
    if (e is AuthFailure) return expired
    if (e is IOException) return network
    if (e !is ApiFailure) return null
    val path = e.path.substringBefore('?')
    if (path !in setOf("/login", "/login/codes", "/oauth2/authorize", "/oauth2/token")) return null
    val fields = listOf("code", "error", "error_description", "message").map {
        e.body.str(it).lowercase(Locale.ROOT).replace('_', ' ').replace('-', ' ')
    }
    fun contains(vararg terms: String) = fields.any { field -> terms.any { it in field } }
    return when {
        e.status == 429 || contains("too soon", "rate limit", "too many requests") ->
            if (e.retryAfter > 0) t("发送过于频繁，请 ${e.retryAfter} 秒后再试。", "Too many requests. Try again in ${e.retryAfter}s.")
            else t("发送过于频繁，请稍后再试。", "Too many requests. Please try again later.")
        contains("user not found or disabled", "account disabled", "account not", "not registered", "not enabled",
            "registration disabled", "auto registration", "access denied") ->
            if (phone) t("该手机号尚未开通账号或已被停用，请检查是否输错或联系管理员。", "This phone number does not have an active account. Check for typos or contact your administrator.")
            else t("该邮箱尚未开通账号或已被停用，请检查是否输错或联系管理员。", "This email does not have an active account. Check for typos or contact your administrator.")
        contains("identifier is required", "valid email address", "invalid email", "invalid identifier", "invalid phone") ->
            if (phone) t("请输入有效的手机号。", "Enter a valid phone number.")
            else t("请输入正确的邮箱地址。", "Please enter a valid email address.")
        contains("invalid login challenge", "login context expired") -> expired
        contains("delivery failed") ->
            if (phone) t("短信发送失败，请检查手机号或稍后重试。", "Could not send the SMS. Check your phone number or try again later.")
            else t("验证码发送失败，请检查邮箱地址或稍后重试。", "Failed to send verification code. Check your email address or try again later.")
        e.status in 500..599 || contains("server error", "temporarily unavailable", "persist verification code") -> network
        contains("invalid verification code", "verification code does not match", "verification code expired",
            "verification code is invalid", "verification code is expired") ||
            (path == "/login" && (e.status == 401 || contains("invalid grant"))) ->
            t("验证码错误或已过期，请核对后重试或重新获取。", "Verification code is invalid or expired. Check it or request a new code.")
        else -> if (phone) t("登录失败，请检查手机号或重新获取验证码。", "Sign-in failed. Check your phone number or request a new code.")
            else t("登录失败，请检查邮箱或重新发送验证码后重试。", "Sign-in failed. Check your email or request a new code and try again.")
    }
}

class AppModel internal constructor(application: Application, val gateway: Gateway,
                                    transport: Transport = HttpTransport(gateway),
                                    private val hostExtensions: HostExtensions = HostExtensions()) : AndroidViewModel(application) {
    // The production ViewModel always uses the official gateway. Tests can inject a fixture in code.
    constructor(application: Application) : this(application, Gateway())
    internal var clipboard: AppClipboard = SystemClipboard(application)
    internal val storage = AppStorage.current(application)
    private val settings = storage.settings()
    private val store = SecureSession(storage)
    var display by mutableStateOf(DisplaySettings(
        runCatching { Language.valueOf(settings.getString("language", "system")!!) }.getOrDefault(Language.system),
        runCatching { Appearance.valueOf(settings.getString("appearance", "system")!!) }.getOrDefault(Appearance.system)))
        private set
    private val auth = AuthClient(gateway, store, transport) {
        when (display.language) {
            Language.zh -> "zh-CN"
            Language.en -> "en-US"
            Language.system -> Locale.getDefault().toLanguageTag()
        }
    }
    internal val secrets = SecretsApi(auth)
    internal var usageRefresh by mutableLongStateOf(0)
        private set
    internal suspend fun tokenUsage(days: Int) = repository?.tokenUsage(days) ?: throw ApiFailure(401)
    internal val mcp get() = repository?.mcp
    internal var profileNickname by mutableStateOf("")
        private set
    internal var profileContact by mutableStateOf("")
        private set

    internal fun updateProfileIdentity(person: JsonObject) {
        profileNickname = person.str("name").trim()
        profileContact = person.str("email").ifBlank { person.str("phone") }
    }

    private var previewAccount = PreviewAccountEndpoint()
    internal suspend fun accountRequest(path: String, method: String = "GET", body: JsonObject? = null): JsonObject {
        suspend fun perform() = if (preview) previewAccount.request(path, method, body) else auth.accountRequest(path, method, body)
        return try {
            if (path == "/api/me/deletion" && method == "POST") withContext(NonCancellable) {
                val result = perform()
                if (result.str("status") == "deleted") {
                    auth.clearSession()
                    resetWorkspace()
                }
                result
            } else perform()
        } catch (e: SessionExpired) { resetWorkspace(); throw e }
    }
    private var repository: Repository? = null
    internal var hosts by mutableStateOf<HostClient?>(null)
        private set
    private var hostLogin = 0L

    internal fun createFirst(host: String, name: String) {
        val client = hosts ?: return
        client.sync.cancelAcquisition()
        viewModelScope.launch {
            client.createFirst(host, name)
            if (hosts === client) requestWorkspaceSync(refreshNodes = true)
        }
    }

    internal fun refreshHosts() {
        if (!notificationConnected && !preview) reconnectRealtime()
        else requestWorkspaceSync(refreshNodes = true)
    }

    internal fun saveHostChat(snapshot: HostSnapshot, botId: String, choice: HostChat?) {
        val client = hosts ?: return
        viewModelScope.launch {
            try {
                client.saveChat(snapshot, botId, choice)
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) {
                if (hosts === client) showOperationToast("未能保存，请重新选择", "Couldn’t save. Choose again.", error = true)
            } finally {
                if (hosts === client) requestWorkspaceSync(refreshNodes = true)
            }
        }
    }

    internal val deviceTools = DeviceToolsController(viewModelScope)
    internal var toolNetworkAvailable by mutableStateOf(true)
        private set

    internal fun setToolNetworkAvailable(available: Boolean) {
        if (!available) hosts?.sync?.connectionReady(false)
        else if (!toolNetworkAvailable && hosts != null) reconnectRealtime()
        toolNetworkAvailable = available
        deviceTools.reconcile()
    }

    internal fun deviceToolsOnline(node: Node) = node.showsDeviceTools && node.online && (preview || toolNetworkAvailable)

    internal fun attachDeviceTools(presentation: Any, node: String) {
        val account = workspace.account ?: return
        val repo = repository ?: return
        fun read(): Node? {
            if (repo !== repository || workspace.account?.subject != account.subject || workspace.account?.user_id != account.user_id) return null
            val current = workspace.nodes.firstOrNull { it.node_id == node && it.showsDeviceTools } ?: return null
            return if (deviceToolsOnline(current)) current else current.copy(online = false)
        }
        deviceTools.attach(presentation, DeviceToolsController.Context(node, ::read, client = {
            if (read() == null) throw DeviceToolsException(DeviceToolFailure.Forbidden)
            repo.deviceToolsClient()
        }, apply = { tools, bootstrap ->
            val current = read()
            if (current != null && (!bootstrap || current.tools.isEmpty()) && tools != current.tools) {
                workspace = workspace.copy(nodes = workspace.nodes.map { if (it.node_id == node) it.copy(tools = tools) else it })
            }
        }))
    }
    internal val cloudRepository get() = repository

    internal fun cloudOverrideSaved(bot: String, value: CloudSelection?) {
        workspace = workspace.copy(bots = workspace.bots.map { if (it.id == bot) it.copy(chat = value) else it })
        refreshCloudWorkspace()
    }

    internal fun refreshCloudWorkspace() = requestWorkspaceSync(refreshCloud = true)

    internal fun cloudSessionExpired(repo: Repository) {
        if (repository === repo) {
            resetWorkspace()
            error = SessionExpired()
        }
    }
    private val installation = settings.getString("device_installation", null) ?: UUID.randomUUID().toString().also {
        settings.edit().putString("device_installation", it).apply()
    }
    private val push = SkiffPushSession(application, viewModelScope, installation, gateway, { auth.notificationToken() })
    private val pushLinks = PushLinkQueue()
    private var pushNavigationJob: Job? = null
    private var pushSequence = 0L
    internal var pushNavigationVersion by mutableLongStateOf(0L)
        private set

    internal fun receivePushLink(raw: String) {
        pushSequence++
        pushNavigationJob?.cancel(); pushNavigationJob = null
        pushLinks.submit(raw)
        consumePushLink()
    }
    private fun consumePushLink() {
        val repo = repository ?: return
        if (pushNavigationJob != null) return
        fun ready() = !busy && !loading && foreground
        val target = pushLinks.take(signedIn, preview, ready()) ?: return
        val sequence = pushSequence
        fun current() = repository === repo && pushSequence == sequence && signedIn && !preview
        fun closeOverlays() {
            notificationOpen = false
            globalSearchOpen = false
            referenceWarning = null
            pushNavigationVersion++
        }
        fun home() { closeOverlays(); page = Page.Bots; updateSelection(Selection()); chatNavigation = -1 }
        val job = viewModelScope.launch(start = kotlinx.coroutines.CoroutineStart.LAZY) {
            var backoff = 1_000L
            try {
                while (current()) {
                    if (!ready()) { pushLinks.restoreIfEmpty(target); return@launch }
                    when (target) {
                        SkiffPushLink.Home -> { home(); return@launch }
                        is SkiffPushLink.Conversation -> {
                            try {
                                openSearchHit(SearchHit.SessionHit(target.session, "", target.bot, "", "", "", "", "", emptyList())) {
                                    if (current() && ready()) { closeOverlays(); true }
                                    else { if (current()) pushLinks.restoreIfEmpty(target); false }
                                }
                                return@launch
                            } catch (e: CancellationException) { throw e }
                            catch (e: Exception) {
                                if (!current()) return@launch
                                if (!ready()) { pushLinks.restoreIfEmpty(target); return@launch }
                                val verified = workspace.bots.any { it.id == target.bot && it.deletingAt.isBlank() } &&
                                    book.sessions.any { it.id == target.session && it.botId == target.bot && it.deletingAt.isBlank() }
                                when (pushFailureAction(e, verified)) {
                                    PushFailureAction.Home -> { home(); return@launch }
                                    PushFailureAction.OpenCached -> {
                                        closeOverlays()
                                        openChat(target.bot, target.session)
                                        requestWorkspaceSync(sessionIds = setOf(target.session))
                                        return@launch
                                    }
                                    PushFailureAction.KeepCurrent -> return@launch
                                    PushFailureAction.Retry -> { delay(backoff); backoff = (backoff * 2).coerceAtMost(15_000) }
                                }
                            }
                        }
                    }
                }
            } finally {
                if (pushSequence == sequence) {
                    pushNavigationJob = null
                    consumePushLink()
                }
            }
        }
        pushNavigationJob = job
        job.start()
    }
    private fun device(demo: Boolean = false) = AndroidDevice(
        if (demo) "preview" else installation,
        if (demo) t("Android（预览）", "Android (Preview)") else (Build.MANUFACTURER + " " + Build.MODEL).trim().take(32).ifBlank { "Android" },
        if (demo) "preview" else gateway.canonical,
        if (demo) "Android 15" else "Android ${Build.VERSION.RELEASE}")
    var nodeOperations by mutableStateOf<NodeOperations?>(null)
        private set
    var foreground by mutableStateOf(true)
        private set
    var workspace by mutableStateOf(Workspace())
        private set
    var recommendedSkills by mutableStateOf<List<RecommendedSkill>?>(null)
        private set
    var recommendedError by mutableStateOf<Throwable?>(null)
        private set
    var recommendedLoading by mutableStateOf(false)
        private set
    var recommendedDetailLoading by mutableStateOf<String?>(null)
        private set
    var recommendedInstalling by mutableStateOf<String?>(null)
        private set
    var book by mutableStateOf(SessionBook())
        private set
    var selection by mutableStateOf(Selection())
        private set
    internal var sessionShelf by mutableStateOf(SessionShelf())
        private set
    private var newSessionDrafts by mutableStateOf(NewSessionDrafts())
    private var installedCanvas by mutableStateOf<CanvasHost?>(null)
    internal fun installCanvas(host: CanvasHost?) {
        if (installedCanvas !== host) installedCanvas?.state?.close()
        installedCanvas = host
    }
    internal fun canvasFor(id: String) = installedCanvas?.takeIf {
        workspace.account?.subject?.isNotBlank() == true && it.state.account == draftAccountScope && it.state.session == id
    }
    internal val draftAccountScope get() = "${gateway.canonical}|${workspace.account?.subject.orEmpty()}"
    internal val activeSessionDraft get() = newSessionDrafts.find(selection)
    internal fun sessionDraft(target: Selection) = newSessionDrafts.find(target)
    internal data class UploadSelection(val selection: Selection, val account: String?, val epoch: Long, val nodeId: String)
    internal var attachmentPickerTarget: UploadSelection? = null
    private var uploadEpoch = 0L
    private val outgoingChatTransfers = mutableMapOf<String, Job>()
    private var uploadingSessions by mutableStateOf(emptySet<String>())
    private var uploadErrors by mutableStateOf<Map<String, String>>(emptyMap())
    internal fun uploadError(id: String) = uploadErrors[id]
    internal fun uploadingFiles(id: String) = id in uploadingSessions
    internal var uploadPreferenceError by mutableStateOf<String?>(null)
        private set
    internal var outbox by mutableStateOf(LocalChatTurns())
        private set
    internal fun localSends(row: Conversation) = outbox.visible(draftAccountScope, row)
    private fun forgetSends(id: String) {
        if (installedCanvas?.state?.session == id) installCanvas(null)
        replyDrafts.remove(id)
        outbox = LocalChatTurns(outbox.rows.filterNot { it.id == id })
    }
    // An uploaded attachment projects a server row, but does not admit a message.
    private val attachmentShellByBot = mutableStateMapOf<String, String>()
    private val lastEditedHistory = mutableMapOf<String, String>()
    internal fun hasDraftContent(target: Selection) = target.conversation in textDraftIds || hasDrafts(target.conversation) || outbox.has(target.conversation)
    internal fun resumableChat(bot: String): Selection? {
        pendingNewChat(bot)?.let { return it }
        val candidates = book.sessions.filter {
            it.botId == bot && it.id !in sessionShelf.hidden && it.closedAt.isEmpty() &&
                (hasDrafts(it.id) || !realTextDrafts[it.id].isNullOrBlank())
        }
        val row = candidates.find { it.id == lastEditedHistory[bot] } ?: candidates.minWithOrNull(conversationOrder)
        return row?.let { Selection(bot, it.id) }
    }
    private fun localDraft(bot: String) = draftRows[SessionDraftKey(draftAccountScope, bot)]
        ?.takeIf { hasDraftContent(Selection(bot, it.id)) }
    internal fun pendingNewChat(bot: String): Selection? =
        localDraft(bot)?.let { Selection(bot, it.id) } ?: attachmentShellByBot[bot]?.let { id ->
            book.sessions.firstOrNull { it.id == id && it.botId == bot && it.realMessages.isEmpty() && hasDraftContent(Selection(bot, id)) &&
                it.preview.isBlank() && it.activeTurnId == null && it.closedAt.isEmpty() }?.let { Selection(bot, id) }
        }
    private var realTextDrafts by mutableStateOf<Map<String, String>>(emptyMap())
    private val replyDrafts = mutableStateMapOf<String, ReplyTarget>()
    internal fun replyDraft(id: String) = replyDrafts[id]
    internal fun setReply(id: String, message: Message?, focus: Boolean = true) {
        if (selection.conversation != id) return
        if (message == null) replyDrafts.remove(id)
        else {
            replyDrafts[id] = message.replyTarget ?: return
            if (focus) composerFocusRequest = ComposerFocusRequest(selection, ++focusToken)
        }
    }
    internal fun locateMessage(id: String) {
        searchMessageTarget = SearchMessageTarget(selection.conversation, id, ++searchTargetSequence)
    }
    private val textRevisions = mutableMapOf<String, Long>()
    internal fun composerText(target: Selection) = sessionDraft(target)?.text ?: realTextDrafts[target.conversation].orEmpty()
    // Preserve the existing Android saved-state behavior for *real* conversations
    // only. Draft IDs and their text never cross this boundary.
    internal fun exportRealComposerText(): List<String> = listOf(draftAccountScope, "v3") +
        realTextDrafts.filter { (id, text) -> text.isNotBlank() && book.sessions.any { it.id == id } }.flatMap { (id, text) ->
            listOf(id, text)
        }
    internal fun importRealComposerText(saved: List<String>) {
        if (saved.firstOrNull() != draftAccountScope) return
        // Legacy v2 rows also carried a single intent key and content signature. Ignore both.
        val version = saved.getOrNull(1)
        val width = if (version == "v2") 4 else 2
        val restored = saved.drop(if (version == "v2" || version == "v3") 2 else 1).chunked(width).filter { row ->
            row.size == width && row[1].isNotBlank() && row[0] !in textRevisions && book.sessions.any { it.id == row[0] }
        }.associate { row ->
            row[0] to row[1]
        }
        restored.keys.forEach { textRevisions.putIfAbsent(it, 0L) }
        realTextDrafts = restored + realTextDrafts
    }
    internal fun updateComposerText(target: Selection, text: String) {
        val draft = sessionDraft(target)
        if (draft != null) newSessionDrafts = newSessionDrafts.put(draft.edit(text))
        else if (book.sessions.any { it.id == target.conversation && it.botId == target.bot }) {
            if (text.isNotBlank()) lastEditedHistory[target.bot] = target.conversation
            textRevisions[target.conversation] = (textRevisions[target.conversation] ?: 0) + 1
            realTextDrafts = if (text.isEmpty()) realTextDrafts - target.conversation else realTextDrafts + (target.conversation to text)
        }
    }
    internal fun submitComposerText(target: Selection, text: String, interrupt: Boolean, queue: Boolean = false) {
        if (selection != target) return
        send(text, execute = false, interrupt = interrupt, queue = queue)
    }
    // Lists observe membership, not the text or client message ID of each edit.
    private val draftRows by derivedStateOf(structuralEqualityPolicy()) { newSessionDrafts.entries.mapValues { it.value.render() } }
    internal fun draftRow(target: Selection) = draftRows.values.find { it.id == target.conversation && it.botId == target.bot }
    internal val textDraftIds by derivedStateOf(structuralEqualityPolicy()) {
        realTextDrafts.filterValues { it.isNotBlank() }.keys +
            newSessionDrafts.entries.values.filter { it.text.isNotBlank() }.map { it.draftSessionId }
    }
    private val activeShortcuts by derivedStateOf { shortcuts(selection.bot, selection) }
    internal val sessionTabs get() = activeShortcuts.asTabs(selection)
        .withActiveDraft(draftRow(selection), selection).includingPending(pendingNewChat(selection.bot))
    private fun beginDraft(bot: String): NewSessionDraft? {
        if (workspace.bots.none { it.id == bot && it.deletingAt.isEmpty() } || workspace.account == null) return null
        val (next, draft) = newSessionDrafts.getOrCreate(SessionDraftKey(draftAccountScope, bot))
        newSessionDrafts = next
        return draft
    }
    private fun discardDraft(draft: NewSessionDraft) {
        forgetSends(draft.draftSessionId)
        newSessionDrafts = newSessionDrafts.remove(draft)
        clearSessionAttachments(draft.draftSessionId)
        if (attachmentPickerTarget?.selection == draft.selection) attachmentPickerTarget = null
    }
    private fun promoteDraft(session: Conversation) {
        val draft = sessionDraft(Selection(session.botId, session.id)) ?: return
        // The submitted text was already consumed. Even identical text here is a new edit.
        val unsent = draft.text
        if (unsent.isNotEmpty()) realTextDrafts = realTextDrafts + (session.id to unsent)
        if (draft.key.delegationId.isEmpty() && session.draft_attachments.isNotEmpty() && session.realMessages.isEmpty()) {
            attachmentShellByBot[session.botId] = session.id
        }
        newSessionDrafts = newSessionDrafts.remove(draft)
        updateSessionShelf(sessionShelf.reopen(session))
    }
    internal fun memberListCandidates() = sessionShelf.listCandidates(book.sessions)
    private fun shortcuts(bot: String, current: Selection?) = sessionShelf.visible(
        book.sessions, bot, textDraftIds + attachmentDrafts.keys, if (localDraft(bot) == null) 0 else 1, current
    )
    internal fun memberShortcuts(bot: String, keepTabs: Boolean = true) =
        if (keepTabs && selection.bot == bot) activeShortcuts else shortcuts(bot, null)
    internal fun conversationRows(bot: String, sidebar: Boolean = false, wide: Boolean = false): List<Conversation> {
        val rows = if (sidebar) memberShortcuts(bot, keepTabs = wide) else book.sessions.filter { it.botId == bot }.sortedWith(conversationOrder)
        val local = localDraft(bot)?.takeIf { it.id in textDraftIds || outbox.has(it.id) } ?: return rows
        return if (rows.any { it.id == local.id }) rows else listOf(local) + rows
    }
    private fun updateSessionShelf(next: SessionShelf) { sessionShelf = next }
    private var pendingConversationView = false
    var viewedConversation by mutableStateOf("")
        private set
    var chatNavigation by mutableStateOf(0)
        private set
    internal var composerFocusRequest by mutableStateOf<ComposerFocusRequest?>(null)
        private set
    private var focusToken = 0L
    internal fun consumeComposerFocus(request: ComposerFocusRequest) {
        if (composerFocusRequest == request) composerFocusRequest = null
    }
    var projectNavigation by mutableStateOf<Pair<String, String>?>(null)
        private set
    internal var taskJump by mutableStateOf<ProjectTaskJump?>(null)
        private set
    internal fun consumeTaskJump(jump: ProjectTaskJump) {
        if (taskJump == jump) taskJump = null
    }
    internal var globalSearchOpen by mutableStateOf(false)
    internal var searchMessageTarget by mutableStateOf<SearchMessageTarget?>(null)
        private set
    private var searchTargetSequence = 0L

    internal fun consumeSearchMessageTarget(target: SearchMessageTarget) {
        if (searchMessageTarget == target) searchMessageTarget = null
    }

    internal suspend fun search(options: SearchOptions): SearchResponse {
        val repo = repository ?: throw ApiFailure(401)
        return try {
            repo.search(options).also { if (repository !== repo) throw CancellationException("Workspace changed") }
        } catch (e: SessionExpired) {
            if (repository === repo) resetWorkspace()
            throw e
        }
    }

    /** Resolve the actual result again, even if its parent is already cached.
     * No search navigation may fall back to a newer session or create a chat. */
    internal suspend fun openSearchHit(hit: SearchHit, allowConversation: () -> Boolean = { true }) {
        val repo = repository ?: throw ApiFailure(401)
        try {
            snapshotLock.withLock {
                if (repository !== repo) throw CancellationException("Workspace changed")
                when (hit) {
                    is SearchHit.ProjectHit -> {
                        when (hit.kind) {
                            "project" -> {
                                val project = repo.projectDetail(hit.id).takeIf { it.id == hit.id } ?: throw ApiFailure(404)
                                val task = hit.taskCode?.let { code ->
                                    repo.tasks(project.id, "all", taskCode = code).tasks
                                        .singleOrNull { it.project_id == project.id && it.code.equals(code, true) }
                                        ?: throw ApiFailure(404)
                                }
                                if (repository !== repo) throw CancellationException("Workspace changed")
                                val old = workspace.projects.find { it.id == project.id }
                                val merged = project.copy(tasks = project.tasks ?: old?.tasks,
                                    archived_task_count = old?.archived_task_count ?: project.archived_task_count)
                                workspace = workspace.copy(projects = workspace.projects.filterNot { it.id == project.id } + merged)
                                if (task != null) workspace = workspace.withProjectTask(task)
                                if (task != null) openTaskProject(task) else openProject(project.id, "project")
                            }
                            "group" -> {
                                val group = repo.groupDetail(hit.id).takeIf { it.id == hit.id } ?: throw ApiFailure(404)
                                if (repository !== repo) throw CancellationException("Workspace changed")
                                workspace = workspace.copy(groups = workspace.groups.filterNot { it.id == group.id } + group)
                                openProject(group.id, "project_group")
                            }
                            else -> throw ApiFailure(404)
                        }
                    }
                    else -> {
                        val botId = when (hit) { is SearchHit.MessageHit -> hit.botId; is SearchHit.SessionHit -> hit.botId; else -> error("group") }
                        val sessionId = when (hit) { is SearchHit.MessageHit -> hit.sessionId; is SearchHit.SessionHit -> hit.id; else -> error("group") }
                        val session = repo.memberSessions(botId).find { it.id == sessionId && it.botId == botId }
                            ?: throw ApiFailure(404)
                        val messageId = (hit as? SearchHit.MessageHit)?.id
                        val (messages, drafts, before) = repo.conversationHistory(sessionId, through = messageId)
                        if (messageId != null && messages.none { it.id == messageId }) throw ApiFailure(404)
                        val member = repo.searchMember(botId)
                        if (member.id != botId) throw ApiFailure(404)
                        if (repository !== repo) throw CancellationException("Workspace changed")
                        if (!allowConversation()) return@withLock
                        val loaded = session.copy(messages = messages, draft_attachments = drafts, beforeCursor = before)
                            .mergeResources(book.sessions.find { it.id == sessionId })
                        if (workspace.bots.none { it.id == botId }) workspace = workspace.copy(bots = workspace.bots + member)
                        workspace = workspace.copy(sessions = workspace.sessions.filterNot { it.id == sessionId } + loaded)
                        book = book.copy(sessions = book.sessions.filterNot { it.id == sessionId } + loaded)
                        reconcileDrafts(book.sessions)
                        openChat(botId, sessionId)
                        searchMessageTarget = messageId?.let { SearchMessageTarget(sessionId, it, ++searchTargetSequence) }
                    }
                }
                globalSearchOpen = false
            }
        } catch (e: SessionExpired) {
            if (repository === repo) resetWorkspace()
            throw e
        }
    }
    private val draftStore = AttachmentDraftStore(storage)
    private var attachmentDrafts by mutableStateOf<Map<String, List<AttachmentDraft>>>(emptyMap())
    private val cancelledUploads = mutableSetOf<String>()
    private var deletingAttachments by mutableStateOf(emptySet<String>())
    internal val softAvatarCatalog = SoftAvatarCatalog.get(application)
    val avatars: List<AvatarAsset> = softAvatarCatalog.assets()
    private val avatarCache = AvatarCache(storage.avatars)
    private var avatarSource: AvatarSource? = null
    suspend fun avatarBytes(fileId: String, filename: String) = if (preview) null else
        avatarSource?.let { avatarCache.load(fileId, filename, it) }
    internal val userAvatarCache = UserAvatarCache(storage.userAvatars)
    var userAvatarBusy by mutableStateOf(false)
        private set
    var userAvatarError by mutableStateOf("")
        private set
    var userAvatarVersion by mutableStateOf(0)
        private set
    fun clearUserAvatarError() { userAvatarError = "" }
    suspend fun userAvatarBytes(profile: UserProfile?): ByteArray? {
        val current = profile ?: return null
        val sha = current.avatar_sha256 ?: return null
        val url = current.avatar_url ?: return null
        val repo = repository ?: return null
        if (!current.hasCustomAvatar) return null
        val source = object : UserAvatarSource {
            override suspend fun fetch(userId: String, sha256: String, url: String): ByteArray =
                repo.userAvatarContent(userId, sha256, url)
        }
        return userAvatarCache.load(current.user_id, sha, url, source)
    }
    fun uploadUserAvatarFromUri(uri: android.net.Uri) {
        if (userAvatarBusy) return
        val repo = repository ?: return
        userAvatarBusy = true
        userAvatarError = ""
        viewModelScope.launch {
            try {
                val prepared = withContext(Dispatchers.IO) { prepareUserAvatarUpload(getApplication(), uri) }
                applyUploadedUserAvatar(repo, prepared.bytes, prepared.mimeType, prepared.filename)
            } catch (e: CancellationException) {
                throw e
            } catch (e: SessionExpired) {
                if (repository === repo) { resetWorkspace(); error = e }
            } catch (e: Exception) {
                if (repository === repo) userAvatarError = userAvatarErrorMessage(this@AppModel, e)
            } finally {
                userAvatarBusy = false
            }
        }
    }
    internal fun uploadUserAvatarBytes(bytes: ByteArray, mimeType: String, filename: String = "avatar.png") {
        if (userAvatarBusy) return
        val repo = repository ?: return
        userAvatarBusy = true
        userAvatarError = ""
        viewModelScope.launch {
            try {
                applyUploadedUserAvatar(repo, bytes, mimeType, filename)
            } catch (e: CancellationException) {
                throw e
            } catch (e: SessionExpired) {
                if (repository === repo) { resetWorkspace(); error = e }
            } catch (e: Exception) {
                if (repository === repo) userAvatarError = userAvatarErrorMessage(this@AppModel, e)
            } finally {
                userAvatarBusy = false
            }
        }
    }
    private suspend fun applyUploadedUserAvatar(repo: Repository, bytes: ByteArray, mimeType: String, filename: String) {
        val updated = repo.uploadUserAvatar(bytes, mimeType, filename)
        if (repository !== repo) return
        val userId = updated.user_id.ifBlank { workspace.account?.user_id.orEmpty() }
        userAvatarCache.reconcile(userId, updated.avatar_sha256)
        workspace = workspace.copy(profile = updated)
        if (updated.hasCustomAvatar) {
            userAvatarBytes(updated)
        }
        userAvatarVersion++
        showOperationToast("头像已更新", "Avatar updated")
    }
    fun resetUserAvatar() {
        if (userAvatarBusy) return
        val repo = repository ?: return
        userAvatarBusy = true
        userAvatarError = ""
        viewModelScope.launch {
            try {
                val updated = repo.deleteUserAvatar()
                if (repository !== repo) return@launch
                val userId = updated.user_id.ifBlank { workspace.account?.user_id.orEmpty() }
                userAvatarCache.reconcile(userId, null)
                workspace = workspace.copy(profile = updated)
                userAvatarVersion++
                showOperationToast("已恢复默认头像", "Default avatar restored")
            } catch (e: CancellationException) {
                throw e
            } catch (e: SessionExpired) {
                if (repository === repo) { resetWorkspace(); error = e }
            } catch (e: Exception) {
                if (repository === repo) userAvatarError = userAvatarErrorMessage(this@AppModel, e)
            } finally {
                userAvatarBusy = false
            }
        }
    }
    internal var taskDetail by mutableStateOf<ProjectTask?>(null)
    private var activePage by mutableStateOf(Page.Bots)
    var page: Page
        get() = activePage
        set(value) {
            if (value != activePage) {
                hosts?.sync?.cancelAcquisition()
                hosts?.addingHost = false
                activePage = value
            }
        }
    var loading by mutableStateOf(true)
        private set
    var busy by mutableStateOf(false)
        private set
    internal var quietAction by mutableStateOf(false)
        private set
    internal var cancelingWorkers by mutableStateOf(emptySet<String>())
        private set
    private var memberProfileDrafts by mutableStateOf<Map<String, MemberProfileDraft>>(emptyMap())
    private var memberProfileErrors by mutableStateOf<Map<String, Throwable>>(emptyMap())
    private val memberProfileJobs = mutableMapOf<String, Job>()
    internal fun memberProfileDraft(id: String) = memberProfileDrafts[id] ?: MemberProfileDraft()
    internal fun memberProfileError(id: String) = memberProfileErrors[id]
    var signedIn by mutableStateOf(false)
        private set
    var preview by mutableStateOf(false)
        private set
    var challengeIdentifier by mutableStateOf("")
        private set
    var resendAt by mutableStateOf(0L)
        private set
    var error by mutableStateOf<Throwable?>(null)
        private set
    var referenceWarning by mutableStateOf<Pair<String, List<String>>?>(null)
        private set
    var retryRestore by mutableStateOf(false)
        private set
    private var active = true
    private var refreshJob: Job? = null
    private var authJob: Job? = null
    internal var notificationCenter by mutableStateOf(NotificationCenterState())
        private set
    internal var notificationOpen by mutableStateOf(false)
    internal val releaseTransport = auth.publicTransport
    internal val updateRequired get() = auth.upgradeRequired.value || appUpdate?.forced == true
    internal var appUpdate by mutableStateOf<AppUpdate?>(null)
    internal var betaUpdates by mutableStateOf(settings.getBoolean("betaUpdates", false))
        private set
    internal fun changeBetaUpdates(enabled: Boolean) {
        if (updateRequired) return
        settings.edit().putBoolean("betaUpdates", enabled).remove("dismissedUpdate").apply()
        appUpdate = null
        betaUpdates = enabled
    }
    internal fun dismissUpdate() {
        if (updateRequired) return
        val update = appUpdate ?: return
        settings.edit().putString("dismissedUpdate", update.id).apply()
        appUpdate = null
    }
    internal var retryingNotifications by mutableStateOf(emptySet<String>())
        private set
    private var notificationRevision = 0L
    internal fun receiveNotification(event: WorkspaceEvent) {
        if (event.type == "question.updated" && event.resourceType == "session") {
            settleDecision(event.resourceId, event.payload.str("task_id"), event.payload.str("activity_id"), event.payload.str("status"))
            return
        }
        if (event.type !in setOf("notification.created", "notification.updated", "toast")) return
        notificationRevision++
        notificationCenter = notificationCenter.event(event)
        retryingNotifications = retryingNotifications - event.resourceId - event.payload.str("resolved_notification_id")
    }
    internal fun showOperationToast(zh: String, en: String, error: Boolean = false, isCopy: Boolean = false) {
        notificationCenter = notificationCenter.showToast(ToastNotice(
            "local:${UUID.randomUUID()}", zh, en, "", "", if (error) 4800L else 3300L, error, isCopy = isCopy
        ))
    }
    private fun toastFailure(zh: String, en: String): (Exception) -> Unit = {
        showOperationToast(zh, en, error = true)
    }
    internal fun consumeToast(id: String) { notificationCenter = notificationCenter.consumeToast(id) }
    internal fun retryNotification(id: String) = launchAction(quiet = true) {
        val repo = repository ?: return@launchAction
        val row = notificationCenter.pending.find { it.id == id && it.canRetry } ?: return@launchAction
        retryingNotifications = retryingNotifications + id
        try {
            repo.retryNotification(id)
            if (preview) {
                syncWorkspace(repo)
                if (notificationCenter.pending.none { it.id == id }) receiveNotification(WorkspaceEvent(
                    UUID.randomUUID().toString(), "toast", row.resourceId,
                    json("title" to "操作已完成", "title_en" to "Operation completed", "resolved_notification_id" to id)))
                retryingNotifications = retryingNotifications - id
            }
        } catch (e: Exception) { retryingNotifications = retryingNotifications - id; throw e }
    }
    internal fun dismissNotification(id: String) = launchAction(quiet = true) {
        val row = repository?.dismissNotification(id) ?: return@launchAction
        notificationRevision++
        notificationCenter = notificationCenter.update(row)
        retryingNotifications = retryingNotifications - id
    }
    private var viewJob: Job? = null
    private var windowFocused = false
    internal fun setWindowFocused(value: Boolean) {
        windowFocused = value
        renewView()
    }
    internal fun renewView() {
        viewJob?.cancel()
        val stream = notifications ?: return
        if (!notificationConnected || preview) return
        viewJob = viewModelScope.launch {
            do {
                val locked = getApplication<Application>().getSystemService(android.app.KeyguardManager::class.java)?.isKeyguardLocked != false
                val session = if (foreground && windowFocused && !locked && page == Page.Bots &&
                    !globalSearchOpen && taskDetail == null) viewedConversation else ""
                try { stream.reportView(session) } catch (e: CancellationException) { throw e } catch (_: Exception) {}
                if (session.isEmpty()) return@launch
                delay(12_000)
            } while (notificationConnected)
        }
    }
    private var notificationJob: Job? = null
    private var notifications: WorkspaceNotifications? = null
    private var notificationConnected by mutableStateOf(false)
    internal val approvalsOnline get() = preview || (notificationConnected && toolNetworkAvailable)
    internal var approvalRequests by mutableStateOf(emptySet<String>())
        private set
    private var realtimeGeneration = 0L
    private var invalidations = SnapshotInvalidations()
    private var pendingNodes = false
    private var pendingCloud = false
    private var pendingProjects = false
    private var pendingProfile = false
    private var pendingStreams = false
    private var pendingIdentity = false
    private var pendingSessionIds = emptySet<String>()
    private val pendingReadIds = mutableSetOf<String>()
    private var sceneGeneration = 0
    internal var projectHistoryRevision by mutableStateOf(0L)
        private set
    internal var workspaceActionsInFlight by mutableStateOf(emptySet<String>())
        private set
    internal var taskActionsInFlight by mutableStateOf(emptySet<String>())
        private set
    // Entries retain the protocol cursor; only a visible turn reads its text.
    internal class StreamRow(entry: LiveChatStreams.Entry) {
        val turn = entry.stream.turnId
        val ended = entry.ended
        val visible = entry.stream.text.isNotBlank()
        val showedBody = entry.showedBody
        var text by mutableStateOf(entry.stream.text)
    }
    private val streamRows = mutableStateMapOf<String, StreamRow>()
    internal fun streamRow(id: String) = streamRows[id]
    internal var liveChatStreams = LiveChatStreams()
        private set(value) {
            for (id in field.entries.keys - value.entries.keys) streamRows.remove(id)
            for ((id, entry) in value.entries) {
                if (entry === field.entries[id]) continue
                val row = streamRows[id]
                if (row == null || row.turn != entry.stream.turnId || row.ended != entry.ended ||
                    row.visible != entry.stream.text.isNotBlank() || row.showedBody != entry.showedBody)
                    streamRows[id] = StreamRow(entry)
                else row.text = entry.stream.text
            }
            field = value
        }
    internal var avatarFeedback by mutableStateOf<Map<String, AvatarTurnFeedback>>(emptyMap())
        private set
    internal var memorySaveHints by mutableStateOf<Map<String, MemorySaveHint>>(emptyMap())
        private set
    private val memorySaveTracker = MemorySaveStatusTracker(viewModelScope) { memorySaveHints = it }
    internal fun memorySaveHintFor(sessionId: String): MemorySaveHint? = memorySaveHints[sessionId]
    internal fun receiveMemorySaveStatus(event: WorkspaceEvent) {
        val id = event.payload.str("session_id").trim().ifBlank { event.resourceId }
        val bot = event.payload.str("bot_id").trim()
        val row = book.sessions.firstOrNull { it.id == id }
        if (row != null && bot.isNotEmpty() && row.botId != bot) return
        memorySaveTracker.accept(event)
    }
    internal fun clearMemorySaveHints() {
        memorySaveTracker.clearAll()
    }
    private val snapshotLock = Mutex()
    private var actionJob: Job? = null
    private var actionRevision = 0L
    var actionId = 0L
        private set
    var actionCompletion by mutableStateOf<ActionCompletion?>(null)
        private set
    private var completedActions by mutableStateOf<Map<Long, ActionCompletion>>(emptyMap())
    internal fun completionFor(id: Long?) = id?.let { completedActions[it] }
    private var deferredInvalidation = false
    private val chatJobs = mutableStateMapOf<String, Job>()
    private data class AvatarSend(val target: Selection, val started: Long)
    private val avatarSends = mutableStateMapOf<String, AvatarSend>()
    internal fun avatarSendPending(botId: String, sessionId: String?): Boolean {
        val ended = sessionId?.let { avatarFeedback[it]?.endedAt } ?: Long.MIN_VALUE
        return avatarSends.values.any {
            it.target.bot == botId && it.target.conversation == sessionId.orEmpty() && it.started > ended
        }
    }
    private val liveChatInFlight get() = chatJobs.isNotEmpty()
    internal fun isGenerating(session: Conversation) = !session.activeTurnId.isNullOrBlank()
    internal var chatControlsInFlight by mutableStateOf(emptySet<String>())
        private set
    private var previewChatEndpoint: PreviewEndpoint? = null

    init {
        restore()
    }
    fun t(zh: String, en: String) = if (display.english()) en else zh
    fun nodeDisplayName(node: Node): String =
        if (node.isCloud && (preview || node.displayName == node.node_id))
            t("云电脑", "Cloud Computer") else node.displayName
    fun nodeDisplayName(id: String?, fallback: String? = null): String? =
        if (id == "cloud") t("云电脑", "Cloud Computer") else workspace.nodes.firstOrNull { it.node_id == id }?.let(::nodeDisplayName) ?: fallback
    fun memberName(bot: Bot) = if (hosts != null) bot.name else bot.displayName(display.english())
    fun memberName(id: String, fallback: String = "") = workspace.bots.firstOrNull { it.id == id }?.let(::memberName) ?: fallback
    fun changeLanguage(value: Language) {
        if (!signedIn || preview) {
            applyLanguage(value)
            return
        }
        changeRegion("preferred_locale", when (value) {
            Language.zh -> "zh-CN"
            Language.en -> "en-US"
            Language.system -> null
        })
    }
    private var zoneJob: Job? = null
    internal fun syncSystemZone() {
        val repo = repository ?: return
        val account = workspace.account?.user_id ?: return
        if (preview || !signedIn || !foreground || zoneJob?.isActive == true) return
        zoneJob = viewModelScope.launch {
            try {
                do {
                    val zone = systemZone() ?: return@launch
                    fun current() = repository === repo && workspace.account?.user_id == account
                    val before = workspace.profile
                    val profile = repo.syncZone(account, zone) { current() && foreground && systemZone() == zone }
                    if (profile != null) snapshotLock.withLock {
                        if (current() && workspace.profile == before) workspace = workspace.copy(profile = profile)
                    }
                } while (foreground && systemZone() != zone)
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { /* Retry on next foreground or timezone change. */ }
        }
    }
    private fun changeRegion(field: String, value: String?) {
        val repo = repository ?: return
        val account = workspace.account?.user_id ?: return
        launchAction {
            val updated = repo.updateRegion(field, value)
            snapshotLock.withLock {
                if (repository === repo && workspace.account?.user_id == account && updated.user_id == account) {
                    workspace = workspace.copy(profile = updated)
                    if (field == "preferred_locale") applyLanguage(updated.language)
                }
            }
        }
    }
    private fun applyLanguage(value: Language) {
        display = display.copy(language = value)
        settings.edit().putString("language", value.name).apply()
    }
    fun changeAppearance(value: Appearance) {
        display = display.copy(appearance = value)
        settings.edit().putString("appearance", value.name).apply()
    }

    fun errorText(e: Throwable): String = loginErrorText(e, display.english()) ?: nodeAliasErrorText(e, display.english()) ?: connectorErrorText(e) ?: when (e) {
        is EllaUnavailable -> t("暂时找不到首位派派，请刷新后重试。", "Your first Pai is unavailable. Refresh and try again.")
        is IntegrityFailure -> t("文件 SHA-256 校验失败，请重试。", "File SHA-256 verification failed. Retry.")
        is CloudFailure -> cliHint(e.code.wire, display.english()) ?: t("请稍后重试。", "Try again later.")
        is ApiFailure -> when (val code = e.body.str("code").ifBlank { e.body.str("error") }) {
            "SECRETARY_PROTECTED", "MANAGER_PROTECTED" -> t("首位派派不可删除。", "Your first Pai cannot be deleted.")
            "ATTACHMENT_TOO_LARGE" -> t("单个附件不能超过 20 MiB。", "An attachment cannot exceed 20 MiB.")
            "CHAT_IMAGE_SIZE_EXCEEDED" -> t("每条消息的图片合计不能超过 40 MiB。", "Images cannot exceed 40 MiB per message.")
            "CHAT_ATTACHMENT_LIMIT" -> t("每条消息最多添加 5 个附件。", "Add up to 5 attachments per message.")
            "PROJECT_RELATION_STALE", "PROJECT_RELATION_EXPIRED" -> t("该项目关系确认已处理或失效。", "This project relationship confirmation was already handled or has expired.")
            "PENDING_CONFIRMATION" -> t("请先处理当前确认卡。", "Resolve the pending confirmation first.")
            "CLI_DEFAULT" -> t("请先更改默认智能体", "Change the default agent first")
            "ACTIVE_WORKERS_EXIST" -> t("仍有任务正在执行，请等待完成或停止后再删除。", "Tasks are still running. Wait for them to finish or stop them before deleting.")
            "AGENT_ADAPTER_UNAVAILABLE", "AGENT_NOT_INSTALLED" -> t("该智能体暂不可用。", "This agent is unavailable.")
            "CODEX_RESET_OFFLINE" -> t("设备已离线，请连接后重试。", "The device is offline. Reconnect and try again.")
            "CODEX_RESET_BUSY" -> t("正在处理其他重置卡请求，请稍后重试。", "Another reset card request is in progress. Try again shortly.")
            "CODEX_RESET_TIMEOUT" -> t("Codex 响应超时，请重试。", "Codex did not respond in time. Try again.")
            "CODEX_RESET_UNAVAILABLE" -> t("暂时无法获取 Codex 重置卡，请检查登录状态后重试。", "Could not access Codex reset cards. Check sign-in and try again.")
            "SESSION_ID_CONFLICT" -> t("原会话已被占用，请在新会话中重新发送。", "This conversation ID is in use. Send again in the new conversation.")
            "INTENT_CONFLICT", "INTENT_CANCELED" -> t("消息已更改或取消，请检查会话后再发送。", "The message changed or was canceled. Check the conversation before sending again.")
            "SESSION_CLOSED" -> t("当前会话已关闭，请新建或选择其他会话。", "This chat is closed. Start a new chat or select another.")
            "CLOUD_NODE_PROTECTED" -> t("云电脑受保护，不可删除。", "Cloud Computer is protected.")
            "NODE_BUSY" -> t("设备仍有活动任务或未完成的文件传输，请完成后再删除。", "The device has active tasks or unfinished transfers. Wait for them before deleting.")
            "SCHEDULE_ALREADY_RUNNING" -> t("定时任务正在执行或等待执行。", "This scheduled task is running or waiting to run.")
            "SCHEDULE_LIMIT_REACHED" -> t("已达到活跃定时任务上限，请先暂停其他任务。", "Active schedule limit reached. Pause another task first.")
            "SCHEDULE_TIME_IN_PAST" -> t("单次任务的执行时间已过。", "The scheduled time has passed.")
            "AGENT_UNAVAILABLE", "NODE_OFFLINE", "SELECT_NODE" -> t("请检查设备的状态。", "Check the device status.")
            else -> deviceFailureHint(code)?.let { t(it.first, it.second) } ?: when (e.status) {
            400 -> t("请求内容无效，请检查填写项。", "Invalid request. Check the form.")
            401 -> if (e is SessionExpired) t("登录已过期，请重新登录。", "Your session expired. Sign in again.")
                else t("认证暂不可用，请稍后重试。", "Authentication is temporarily unavailable. Try again.")
            403 -> t("没有访问权限，请检查设备或项目归属。", "Access denied. Check device or project ownership.")
            404 -> t("记录不存在。", "Record not found.")
            409 -> t("数据冲突或仍有引用，请刷新并检查。", "Conflict or active references. Refresh and review.")
            429 -> t("请求过于频繁，请稍后重试。", "Too many requests. Try again later.")
            503 -> if (e.path.contains("/queue/")) t("附件暂时无法清理，请重试取消。", "Couldn't remove attachments. Try canceling again.")
                else t("服务或设备暂不可用，请检查设备状态。", "Service or device unavailable. Check your device.")
            else -> t("服务请求失败", "Service request failed") + " (HTTP ${e.status})"
            }
        }
        is IllegalArgumentException -> t("请检查填写项。", "Check the form.")
        else -> t("操作失败，请检查网络后重试。", "Operation failed. Check your connection and retry.")
    }
    private fun connectorErrorText(e: Throwable): String? {
        if (e !is ApiFailure || !e.path.contains("/connectors")) return null
        return when (e.body.str("error", e.body.str("message"))) {
            "target_url must be a public HTTPS URL" -> t("请输入公网 HTTPS 地址。", "Enter a public HTTPS URL.")
            "invalid connector name" -> t("连接器名称须为 1–120 个字符。", "Connector name must contain 1–120 characters.")
            "provider account already connected" -> t("这个平台账号已连接，请先停用原连接器。", "This account is already connected. Disable its existing connector first.")
            "provider credentials required" -> t("请填写平台账号和密钥。", "Enter the platform account ID and secret.")
            "invalid sender", "invalid allowed_senders" -> t("请检查发送者 ID，每项最多 256 字节，最多可添加 1000 项。", "Check the sender IDs. Use up to 1,000 IDs of 256 bytes each.")
            "invalid signing_header" -> t("签名请求头无效。", "Invalid signing header.")
            "connector configuration changed during test" -> t("测试期间配置已更新，请重新测试。", "Configuration changed during the test. Test again.")
            "connector credential unavailable", "connector encryption key not configured" -> t("连接器凭据暂不可用，请联系管理员。", "Connector credentials are unavailable. Contact your administrator.")
            else -> null
        }
    }
    fun clearError() { error = null }
    private fun launchAction(
        onFailure: ((Exception) -> Unit)? = null, quiet: Boolean = false,
        retryAutomatic: (() -> Unit)? = null, action: suspend () -> Unit
    ) {
        if (busy) return
        val startedInScene = sceneGeneration
        busy = true; quietAction = quiet
        if (retryAutomatic == null) error = null
        actionRevision++
        val id = ++actionId
        actionJob = viewModelScope.launch {
            var failure: Throwable? = null
            try { action() }
            catch (e: CancellationException) {
                failure = e
                throw e
            }
            catch (e: Exception) {
                failure = e
                if (preview && CloudCode.from(e) == CloudCode.SetupRequired) refreshCloudWorkspace()
                if (e is SessionExpired && (signedIn || repository != null || retryRestore)) {
                    resetWorkspace()
                }
                if (retryAutomatic != null && suppressMobileError(e, foreground, automatic = true)) {
                    retryAutomatic()
                } else if (!suppressMobileError(e, foreground && sceneGeneration == startedInScene)) {
                    if (onFailure != null) onFailure(e) else error = e
                }
            } finally {
                val completion = ActionCompletion(id, failure)
                actionCompletion = completion
                completedActions = (completedActions + (id to completion)).filterKeys { it >= id - 32 }
                busy = false; quietAction = false; loading = false
                actionRevision++
                consumePushLink()
                if (deferredInvalidation) {
                    deferredInvalidation = false
                    invalidations.request()
                }
                if (pendingConversationView) viewModelScope.launch {
                    // Let the action finish before starting the newly selected history load.
                    yield()
                    loadViewedConversation()
                }
            }
        }
    }
    fun restore() = launchAction(onFailure = { e ->
        retryRestore = e !is SessionExpired
        error = e
    }) {
        retryRestore = false
        auth.restore()?.let { open(auth, it.email, false) }
    }
    fun clearLoginInput() {
        challengeIdentifier = ""
        clearError()
    }
    fun sendCode(identifier: String) = launchAction {
        challengeIdentifier = ""
        val normalized = identifier.trim().lowercase()
        try { auth.sendCode(normalized) }
        catch (e: ApiFailure) {
            if (e.status == 429) setLoginCooldown(e.retryAfter)
            throw e
        }
        challengeIdentifier = normalized
        setLoginCooldown(60)
    }
    fun login(identifier: String, code: String) = launchAction(onFailure = { e ->
        if (e is ApiFailure && e.status == 429) setLoginCooldown(e.retryAfter)
        error = e; retryRestore = repository != null
    }) {
        val token = auth.login(identifier, code)
        open(auth, token.email, false)
    }
    private fun setLoginCooldown(retryAfter: Int) {
        val duration = if (retryAfter > 0) retryAfter else 60
        resendAt = maxOf(resendAt, System.currentTimeMillis() + duration * 1000L)
    }
    fun enterPreview() = enterPreview(PreviewEndpoint(display.english()))
    internal fun enterPreview(endpoint: Endpoint) = launchAction {
        check(BuildConfig.UI_TEST_STORAGE) // Legacy fixtures are isolated from authenticated sessions.
        stopRealtime()
        auth.clearSession()
        resetWorkspace()
        open(endpoint, "preview@skiff.test", true)
    }
    private suspend fun open(endpoint: Endpoint, email: String, demo: Boolean) {
        clearMemorySaveHints()
        val device = device(demo)
        val repo = Repository(endpoint, email, device, isForeground = { foreground })
        zoneJob?.cancel()
        hosts?.sync?.close()
        hosts = null
        if (!demo) repo.hostClient = { identity ->
            if (repository !== repo) throw StaleHostRead()
            hosts?.also {
                if (it.sync.account.userId != identity.user_id) {
                    it.sync.close()
                    throw SessionExpired()
                }
            } ?: run {
                val sync = HostSync(HostAccount(gateway.canonical, identity.user_id, ++hostLogin))
                sync.foreground(foreground)
                HostClient(sync, endpoint, hostExtensions).also { hosts = it }
            }
        }
        repository = repo
        preview = demo
        previewChatEndpoint = (endpoint as? PreviewEndpoint)?.also { fixture ->
            fixture.enableLiveChat(viewModelScope) { event ->
                if (repository === repo) {
                    receiveRuntimeActivity(event)
                    when {
                        event.type.startsWith("chat.stream.") -> receiveLiveStream(event)
                        event.type == MEMORY_SAVE_EVENT_TYPE -> receiveMemorySaveStatus(event)
                        else -> requestWorkspaceSync(
                            refreshNodes = event.refreshesNodes(),
                            refreshProjects = event.refreshesProjects(),
                            refreshProfile = event.refreshesProfile(),
                            refreshIdentity = true,
                            sessionIds = setOfNotNull(event.resourceId.takeIf { event.type == "session.updated" || event.type == "question.updated" })
                        )
                    }
                }
            }
        }
        avatarSource = (endpoint as? AuthClient)?.let(::GatewayAvatarSource)
        syncWorkspace(repo)
        val subject = requireNotNull(workspace.account).subject
        val local = device.id(subject)
        nodeOperations?.close()
        nodeOperations = NodeOperations(getApplication(), viewModelScope, local, device,
            subject, requireNotNull(workspace.account).user_id, if (demo) null else DeviceApi(auth), demo,
            workspace.nodes.firstOrNull { it.node_id == local }?.created_at.orEmpty(), storage,
            onCompleted = { row ->
                receiveNotification(transferCompletedEvent(row, local))
            }, isForeground = { foreground }).also {
            it.reconcileRegistration(workspace.nodes)
        }
        notifications = (endpoint as? AuthClient)?.let { WorkspaceNotifications(it, requireNotNull(workspace.account).user_id).also { stream ->
            stream.installation = installation.replace("-", "").lowercase()
        } }
        nodeOperations?.start()
        signedIn = true
        syncSystemZone()
        if (!demo) runCatching { push.login(requireNotNull(workspace.account).user_id, false) }
        consumePushLink()
        authJob?.cancel()
        if (!demo) authJob = viewModelScope.launch {
            try { auth.maintain(snapshotFlow { foreground }) }
            catch (e: SessionExpired) { resetWorkspace(); error = e }
        }
        retryRestore = false
        startRealtime()
    }
    fun logout() = launchAction {
        zoneJob?.cancel()
        cancelResourceJobs()
        deviceTools.detach()
        stopRealtime()
        authJob?.cancel(); authJob = null
        nodeOperations?.close()
        if (!preview) push.logout()
        auth.logout()
        resetWorkspace()
    }
    private fun resetWorkspace() {
        hosts?.sync?.close()
        hosts = null
        cancelResourceJobs()
        zoneJob?.cancel()
        deviceTools.detach()
        pendingReadIds.clear()
        push.abandon(); pushLinks.clear()
        pushSequence++; pushNavigationJob?.cancel(); pushNavigationJob = null
        stopRealtime()
        authJob?.cancel(); authJob = null
        notifications = null
        notificationCenter = NotificationCenterState(); notificationOpen = false; retryingNotifications = emptySet()
        notificationRevision++
        invalidations = SnapshotInvalidations()
        pendingNodes = false; pendingCloud = false; pendingProjects = false; pendingProfile = false; pendingStreams = false; pendingIdentity = false; pendingSessionIds = emptySet()
        approvalRequests = emptySet()
        projectHistoryRevision = 0L; workspaceActionsInFlight = emptySet(); taskActionsInFlight = emptySet()
        chatJobs.values.toList().forEach { it.cancel() }
        chatJobs.clear()
        avatarSends.clear()
        installCanvas(null)
        outbox = LocalChatTurns()
        chatControlsInFlight = emptySet()
        previewChatEndpoint?.disableLiveChat()
        previewChatEndpoint = null
        liveChatStreams = LiveChatStreams()
        avatarFeedback = emptyMap()
        clearMemorySaveHints()
        deferredInvalidation = false
        nodeOperations?.close(); nodeOperations = null
        workspace.account?.let { account -> if (!preview) draftStore.clear(gateway.canonical, account.subject) }
        attachmentDrafts = emptyMap()
        cancelledUploads.clear(); deletingAttachments = emptySet()
        uploadEpoch++; outgoingChatTransfers.values.toList().forEach(Job::cancel)
        uploadingSessions = emptySet(); uploadErrors = emptyMap(); uploadPreferenceError = null
        storage.attachments.deleteRecursively()
        userAvatarCache.clearAll()
        userAvatarBusy = false; userAvatarError = ""; userAvatarVersion++
        profileNickname = ""
        profileContact = ""
        previewAccount = PreviewAccountEndpoint()
        recommendedSkills = null; recommendedError = null; recommendedLoading = false
        recommendedDetailLoading = null; recommendedInstalling = null
        workspace = Workspace(); book = SessionBook(); selection = Selection()
        newSessionDrafts = NewSessionDrafts(); attachmentShellByBot.clear(); attachmentPickerTarget = null
        realTextDrafts = emptyMap(); replyDrafts.clear(); textRevisions.clear(); lastEditedHistory.clear()
        cancelingWorkers = emptySet()
        sessionShelf = SessionShelf()
        memberProfileJobs.values.forEach { it.cancel() }; memberProfileJobs.clear()
        memberProfileDrafts = emptyMap(); memberProfileErrors = emptyMap()
        pendingConversationView = false; viewedConversation = ""; avatarSource = null; chatNavigation = 0; composerFocusRequest = null; projectNavigation = null; taskJump = null; taskDetail = null; globalSearchOpen = false; searchMessageTarget = null
        repository = null; signedIn = false; preview = false; retryRestore = false
        challengeIdentifier = ""; resendAt = 0L; page = Page.Bots; referenceWarning = null
    }
    fun setActive(value: Boolean) {
        if (foreground != value) sceneGeneration++
        active = value; foreground = value
        hosts?.sync?.foreground(value)
        deviceTools.setForeground(value)
        if (value) { syncSystemZone(); nodeOperations?.start(); reconnectRealtime(); consumePushLink() }
        else stopRealtime()
    }
    /** Restart the stream and its local backoff even if the old job still appears active. */
    fun reconnectRealtime() {
        if (!signedIn || !foreground) return
        stopRealtime()
        invalidations = SnapshotInvalidations()
        startRealtime()
    }
    private fun stopRealtime() {
        hosts?.sync?.connectionReady(false)
        realtimeGeneration++
        viewJob?.cancel(); viewJob = null
        notificationJob?.cancel(); notificationJob = null
        refreshJob?.cancel(); refreshJob = null
        notificationConnected = false
        clearMemorySaveHints()
    }
    private fun startRealtime() {
        if (!signedIn) return
        val repo = repository ?: return
        val generation = realtimeGeneration
        if (preview) repo.cloudDirectory.invalidate()
        fun current() = repository === repo && realtimeGeneration == generation
        viewModelScope.launch {
            if (notifications != null) delay(450)
            if (current() && !notificationConnected) {
                requestWorkspaceSync(refreshNodes = true, refreshProjects = true, refreshProfile = true,
                    recoverStreams = !preview, refreshIdentity = true, refreshCloud = preview)
                nodeOperations?.requestSync()
            }
        }
        if (refreshJob?.isActive != true) refreshJob = viewModelScope.launch {
            invalidations.run(5_000, onError = { e ->
                if (e is SessionExpired && current()) {
                    actionJob?.cancel()
                    resetWorkspace()
                    error = e
                }
                // Network errors are retried without flashing an error banner.
            }) {
                if (current() && foreground) {
                    syncWorkspace(repo, background = true)
                    if (current() && foreground && (!busy || liveChatInFlight)) {
                        for (id in pendingReadIds.toList()) {
                            try { recordRead(repo, id) }
                            catch (e: CancellationException) { throw e }
                            catch (e: SessionExpired) { throw e }
                            catch (e: IOException) { throw e }
                            catch (_: Exception) { pendingReadIds.remove(id) }
                        }
                    }
                }
            }
        }
        val stream = notifications ?: return
        if (notificationJob?.isActive != true) notificationJob = viewModelScope.launch {
            stream.subscribe(
                onConnection = { connected ->
                    if (current()) {
                        hosts?.sync?.connectionReady(connected && toolNetworkAvailable)
                        if (!connected || !notificationConnected) clearMemorySaveHints()
                        notificationConnected = connected
                        renewView()
                    }
                },
                onEvent = { event ->
                    if (current()) {
                        if (event != null) hosts?.sync?.let { sync ->
                            val confirmed = sync.current != null
                            sync.event(event)
                            if (confirmed && sync.current == null) requestWorkspaceSync(refreshNodes = true)
                        }
                        if (event?.type == "cloud_storage.updated" || event?.type == "token_usage.updated") return@subscribe
                        if (event == null) clearMemorySaveHints()
                        if (event?.type != MEMORY_SAVE_EVENT_TYPE) event?.let(::receiveNotification)
                        event?.let(::receiveRuntimeActivity)
                        when {
                            event?.type?.startsWith("chat.stream.") == true -> receiveLiveStream(event)
                            event?.type == MEMORY_SAVE_EVENT_TYPE -> receiveMemorySaveStatus(event)
                            event.invalidatesWorkspace() -> requestWorkspaceSync(
                                refreshNodes = event.refreshesNodes(), refreshProjects = event.refreshesProjects(), refreshProfile = event.refreshesProfile(), recoverStreams = event == null,
                                refreshIdentity = event == null || event.type == "attachment.updated",
                                sessionIds = setOfNotNull(event?.takeIf { it.type == "session.updated" || (it.type == "question.updated" && it.resourceType == "session") }?.resourceId
                                    ?: event?.payload?.str("session_id")?.takeIf(String::isNotBlank)))
                        }
                        if (event == null || event.type.startsWith("transfer."))
                            nodeOperations?.requestSync(signalChanged = event == null || event.type == "transfer.signal")
                        if (event?.type == "node.deleted" && event.resourceId == nodeOperations?.localNode)
                            nodeOperations?.registrationRemoved()
                    }
                },
                onResync = { if (current()) hosts?.sync?.resync() },
                onUnauthorized = {
                    if (current()) {
                        actionJob?.cancel()
                        resetWorkspace()
                        error = ApiFailure(401)
                    }
                })
        }
    }
    internal suspend fun observeDevices() = observeDeviceMetrics {
        if (foreground && signedIn && !preview) requestWorkspaceSync(refreshNodes = true)
    }

    private fun requestWorkspaceSync(refreshNodes: Boolean = false, refreshProjects: Boolean = false,
                                     refreshProfile: Boolean = false,
                                     recoverStreams: Boolean = false, refreshIdentity: Boolean = false,
                                     refreshCloud: Boolean = false, sessionIds: Set<String> = emptySet()) {
        pendingCloud = pendingCloud || refreshCloud
        pendingNodes = pendingNodes || refreshNodes
        pendingProjects = pendingProjects || refreshProjects
        pendingProfile = pendingProfile || refreshProfile
        pendingStreams = pendingStreams || recoverStreams
        pendingIdentity = pendingIdentity || refreshIdentity
        pendingSessionIds = pendingSessionIds + sessionIds
        if (recoverStreams) pendingSessionIds = pendingSessionIds + outbox.rows.map { it.id } +
            book.sessions.filter { session -> session.messages.any { it.resource != null } }.map { it.id } +
            listOfNotNull(viewedConversation.takeIf(String::isNotBlank))
        invalidations.request()
    }
    internal fun receiveLiveStream(event: WorkspaceEvent) {
        val id = event.resourceId
        val turn = event.payload.str("turn_id")
        val messageId = event.payload.str("message_id").ifBlank { null }
        val previous = liveChatStreams.entries[id]
        if (previous?.stream?.turnId != turn && book.sessions.find { it.id == id }?.messages?.persistedTurn(turn, messageId) == true) return
        val hadStream = previous != null
        val updated = liveChatStreams.accept(event)
        if (updated == liveChatStreams) return
        liveChatStreams = updated
        val entry = updated.entries[id]
        if (entry != null && (previous?.stream?.turnId != turn || previous.stream.text.isEmpty() || entry.ended)) {
            val now = android.os.SystemClock.elapsedRealtime()
            var feedback = avatarFeedback[id]?.takeIf { it.turnId == turn } ?: AvatarTurnFeedback(turn)
            if (event.type in setOf("chat.stream.delta", "chat.stream.snapshot") && entry.stream.text.isNotEmpty() &&
                previous?.stream?.turnId == turn && previous.stream.text.isEmpty()) {
                feedback = feedback.text(now)
            }
            if (event.type == "chat.stream.end") feedback = feedback.end(event.payload.str("status"), now)
            avatarFeedback = avatarFeedback + (id to feedback)
        }
        if (event.type == "chat.stream.end") {
            requestWorkspaceSync(refreshIdentity = true, sessionIds = setOf(id))
        } else if (!hadStream || event.type == "chat.stream.start" || updated.entries[id]?.needsRecovery == true) {
            book = book.status(id, "running")
            updateSessionShelf(sessionShelf.reconcile(book.sessions))
            requestWorkspaceSync(recoverStreams = updated.entries[id]?.needsRecovery == true, sessionIds = setOf(id))
        }
    }

    private suspend fun syncWorkspace(repo: Repository, background: Boolean = false, forceNodes: Boolean = false,
                                      forceProjects: Boolean = false,
                                      requestedSessions: Set<String> = emptySet()) = snapshotLock.withLock {
        if (repository !== repo) return@withLock
        // Preserve the selection/optimistic state of short local mutations;
        // long-running chat requests can still receive live messages.
        if (background && busy && !liveChatInFlight) {
            deferredInvalidation = true
            return@withLock
        }
        val revision = actionRevision
        val noticeRevision = notificationRevision
        val refreshNodes = pendingNodes || forceNodes
        val refreshCloud = pendingCloud
        val refreshProjects = pendingProjects || forceProjects
        val refreshProfile = pendingProfile
        val recoverStreams = pendingStreams
        val refreshIdentity = pendingIdentity
        var sessionIds = pendingSessionIds + requestedSessions
        pendingNodes = false; pendingCloud = false; pendingProjects = false; pendingProfile = false; pendingStreams = false; pendingIdentity = false; pendingSessionIds = emptySet()
        try {
            if (recoverStreams && workspace.cursor != null) {
                val before = liveChatStreams.entries
                val activeStreams = repo.activeChatStreams()
                if (repository !== repo) return@withLock
                liveChatStreams = liveChatStreams.restore(activeStreams, before)
                sessionIds = sessionIds + before.keys + activeStreams.map { it.sessionId }
            }
            val ended = liveChatStreams.terminalTurns
            val checkedTurns = liveChatStreams.activeTurns
            sessionIds = sessionIds + ended.keys
            val baseTools = workspace.nodes.filter { it.showsDeviceTools }.associate { it.node_id to it.tools }
            val next = repo.load(workspace.copy(sessions = book.sessions), refreshNodes, sessionIds, refreshIdentity = !background || refreshIdentity,
                refreshProjects = refreshProjects, refreshProfile = refreshProfile, refreshCloud = refreshCloud)
            if (repository !== repo) return@withLock
            if (background && (revision != actionRevision || (busy && !liveChatInFlight))) {
                pendingNodes = pendingNodes || refreshNodes
                pendingCloud = pendingCloud || refreshCloud
                pendingProjects = pendingProjects || refreshProjects
                pendingProfile = pendingProfile || refreshProfile
                pendingIdentity = pendingIdentity || refreshIdentity
                pendingSessionIds = pendingSessionIds + sessionIds
                if (busy) deferredInvalidation = true else invalidations.request()
                return@withLock
            }
            if (noticeRevision == notificationRevision) {
                val unchanged = notificationCenter.pending.filter { old -> next.notifications.any { it == old } }.map { it.id }.toSet()
                retryingNotifications = retryingNotifications.intersect(unchanged)
                notificationCenter = notificationCenter.snapshot(next.notifications)
            }
            liveChatStreams = liveChatStreams.reconcile(next.sessions, ended,
                if (next.cursor == null) emptyMap() else checkedTurns, next.sessionChanges)
            applyWorkspace(next, repo, baseTools)
            val client = hosts
            if (client != null && client.sync.awaitingAcquisition && repository === repo) {
                client.consumeWelcome()
                when (val arrival = client.sync.takeAcquisition(workspace)) {
                    is HostSync.Arrival.Name -> {
                        if (client.firstHost !in client.sync.current?.firstTargets.orEmpty()) client.firstHost = arrival.id
                        client.addingHost = false
                        page = Page.Bots
                    }
                    is HostSync.Arrival.Detail -> {
                        client.addingHost = false
                        client.selectedNode.value = arrival.id
                        page = Page.Nodes
                    }
                    null -> Unit
                }
            }
            if (client != null && client.welcome && repository === repo) {
                val snapshot = client.sync.current ?: return@withLock
                val bot = snapshot.onboarding.firstBotId ?: return@withLock
                val session = snapshot.onboarding.firstSessionId
                if (session == null || book.sessions.none { it.botId == bot && it.id == session }) {
                    val rows = repo.memberSessions(bot)
                    if (repository !== repo || client.sync.current !== snapshot) return@withLock
                    val ids = book.sessions.mapTo(mutableSetOf()) { it.id }
                    val missing = rows.filter { (it.botId.isEmpty() || it.botId == bot) && ids.add(it.id) }
                        .map { it.copy(botId = bot) }
                    book = book.copy(sessions = book.sessions + missing)
                }
                client.consumeWelcome()
                if (session != null && book.sessions.any { it.id == session && it.botId == bot }) openChat(bot, session)
                else { page = Page.Bots; updateSelection(Selection(bot)) }
            }
            if (refreshProjects) projectHistoryRevision++
        } catch (e: Exception) {
            if (repository === repo) {
                pendingNodes = pendingNodes || refreshNodes
                pendingCloud = pendingCloud || refreshCloud
                pendingProjects = pendingProjects || refreshProjects
                pendingProfile = pendingProfile || refreshProfile
                pendingStreams = pendingStreams || recoverStreams
                pendingIdentity = pendingIdentity || refreshIdentity
                pendingSessionIds = pendingSessionIds + sessionIds
                if (e is StaleHostRead) { invalidations.request(); return@withLock }
            }
            throw e
        }
    }
    private suspend fun applyWorkspace(next: Workspace, repo: Repository, baseTools: Map<String, List<DeviceTool>>) {
        val removedBots = workspace.bots.map { it.id }.toSet() - next.bots.map { it.id }.toSet()
        removedBots.forEach { id -> memberProfileJobs.remove(id)?.cancel() }
        memberProfileDrafts = memberProfileDrafts - removedBots
        memberProfileErrors = memberProfileErrors - removedBots
        val sameAccount = workspace.account?.subject == next.account?.subject && workspace.account?.user_id == next.account?.user_id
        val known = if (sameAccount) book.sessions.associateBy { it.id } else emptyMap()
        val incoming = next.sessionChanges?.takeIf { sameAccount }?.let { changed ->
            (book.sessions.filterNot { it.id in changed } + next.sessions.filter { it.id in changed })
                .filter { session -> next.bots.any { it.id == session.botId } }
                .sortedWith(compareByDescending<Conversation> { it.latest }.thenBy { it.id })
        } ?: next.sessions
        val projectedSessions = incoming.map { it.mergeResources(known[it.id]) }.filterNot { row ->
            sameAccount && outbox.rows.any { it.first != null && it.id == row.id && !it.matches(row) }
        }
        val removedSessions = book.sessions.map { it.id }.toSet() - projectedSessions.map { it.id }.toSet()
        // Removing the last unbound attachment hides an otherwise unused shell.
        // Keep owned composers (including background Pais) without navigating away.
        val hiddenComposers = book.sessions.filter {
            sameAccount && it.id in removedSessions && it.id !in sessionShelf.hidden &&
                (attachmentShellByBot[it.botId] == it.id || it.id == selection.conversation && it.botId == selection.bot) &&
                it.realMessages.isEmpty() && it.preview.isBlank() && it.connectorKind.isBlank() && it.draft_attachments.isNotEmpty()
        }.associate { Selection(it.botId, it.id) to realTextDrafts[it.id].orEmpty() }
        newSessionDrafts.entries.values.filter { it.key.botId in removedBots }.forEach(::discardDraft)
        // A persisted reply can win the race with the SSE end frame. Only a turn
        // we actually observed running may trigger a smile (never old history).
        val now = android.os.SystemClock.elapsedRealtime()
        val feedback = avatarFeedback.toMutableMap()
        val previousTurns = book.sessions.associate { it.id to it.activeTurnId }
        projectedSessions.forEach { session ->
            val previous = previousTurns[session.id]
            val prior = feedback[session.id]
            val pulse = if (previous != null && prior?.terminal != null && prior.turnId != previous)
                AvatarTurnFeedback(previous)
            else prior ?: previous?.let(::AvatarTurnFeedback)
            if (pulse != null && pulse.terminal == null) {
                val reply = session.messages.firstOrNull { it.completes(pulse.turnId) }
                if (reply != null) {
                    val status = if (reply.interrupted || reply.status in setOf("failed", "canceled", "cancelled") ||
                        reply.error.isNotBlank()) "canceled" else "completed"
                    feedback[session.id] = pulse.end(status, now)
                }
            }
        }
        removedSessions.forEach { feedback.remove(it) }
        avatarFeedback = feedback
        removedSessions.forEach(::clearSessionAttachments)
        removedSessions.forEach(memorySaveTracker::clearSession)
        projectedSessions.filter { it.deletingAt.isNotBlank() }.forEach { memorySaveTracker.clearSession(it.id) }
        if (!sameAccount) clearMemorySaveHints()
        val previousUserId = workspace.account?.user_id
        val nextUserId = next.account?.user_id
        if (!sameAccount) deviceTools.detach()
        if (previousUserId != null && !sameAccount) {
            cancelResourceJobs()
            attachmentDrafts = emptyMap()
            attachmentPickerTarget = null
            newSessionDrafts = NewSessionDrafts()
            realTextDrafts = emptyMap(); replyDrafts.clear()
            installCanvas(null)
            textRevisions.clear(); outbox = LocalChatTurns()
            lastEditedHistory.clear()
            attachmentShellByBot.clear()
            composerFocusRequest = null
            userAvatarCache.clearAll()
            userAvatarVersion++
        }
        val profileChanged = workspace.profile != next.profile
        if (profileChanged && !preview && next.profile?.default_locale != null && next.profile.user_id == nextUserId) {
            applyLanguage(next.profile.language)
        }
        val removedSkills = workspace.userSkills.map { it.id }.toSet() - next.userSkills.map { it.id }.toSet()
        val projection = if (sameAccount) {
            val last = workspace.nodes.filter { it.showsDeviceTools && it.tools.isNotEmpty() }.associateBy { it.node_id }
            next.copy(nodes = next.nodes.map { node ->
                // Don't let an omitted node domain or an older in-flight projection undo a local receipt.
                if (node.showsDeviceTools && (node.tools.isEmpty() || node.tools == baseTools[node.node_id])) {
                    last[node.node_id]?.let { node.copy(tools = it.tools) } ?: node
                } else node
            })
        } else next
        if (!sameAccount) repo.cloudDirectory = CloudDirectory()
        else if (workspace.cloudSetup != projection.cloudSetup) repo.cloudDirectory.invalidate()
        if (workspace != projection) workspace = projection
        deviceTools.reconcile()
        if (profileChanged) {
            val targetUserId = next.profile?.user_id?.ifBlank { nextUserId.orEmpty() } ?: nextUserId.orEmpty()
            if (targetUserId.isNotBlank()) {
                userAvatarCache.reconcile(targetUserId, next.profile?.avatar_sha256)
            }
            userAvatarVersion++
        }
        recommendedSkills = recommendedSkills?.map { it.reconcile(next.userSkills, removedSkills) }
        nodeOperations?.reconcileRegistration(next.nodes)
        val nextBook = SessionBook(projectedSessions.map { session ->
            if (liveChatStreams.entries[session.id]?.ended == false) session.copy(status = "running") else session
        })
        if (book != nextBook) book = nextBook
        updateSessionShelf(sessionShelf.reconcile(book.sessions))
        newSessionDrafts = newSessionDrafts.retain(draftAccountScope, next.bots.map { it.id }.toSet())
        projectedSessions.filter { it.deletingAt.isNotEmpty() }.forEach { forgetSends(it.id) }
        projectedSessions.forEach(::promoteDraft)
        realTextDrafts = realTextDrafts - removedSessions
        removedSessions.forEach { textRevisions.remove(it); forgetSends(it) }
        hiddenComposers.forEach { (target, priorText) ->
            // A fresh local ID avoids trying to lazily create over a hidden server shell.
            if (selection != target && priorText.isBlank()) return@forEach
            beginDraft(target.bot)?.let { draft ->
                if (priorText.isNotEmpty() && draft.text.isEmpty()) newSessionDrafts = newSessionDrafts.put(draft.edit(priorText))
                if (selection == target) updateSelection(draft.selection)
            }
        }
        attachmentShellByBot.entries.removeAll { (bot, id) ->
            book.sessions.none { it.botId == bot && it.id == id && it.realMessages.isEmpty() && it.preview.isBlank() }
        }
        reconcileDrafts(projectedSessions)
        reconcileSelection()
        syncViewed(repo)
    }
    internal suspend fun loadEarlier(id: String, cursor: String, target: String? = null) {
        val repo = repository ?: return
        try {
            snapshotLock.withLock {
                val session = book.sessions.firstOrNull { it.id == id } ?: return
                if (repository !== repo || session.beforeCursor != cursor || cursor.isEmpty()) return
                val page = repo.conversationHistory(id, cursor, target)
                if (repository !== repo) return
                book = book.copy(sessions = book.sessions.map { row ->
                    if (row.id != id) row else {
                        val ids = row.messages.mapTo(mutableSetOf()) { it.id }
                        row.copy(messages = page.messages.filterNot { it.id in ids } + row.messages, beforeCursor = page.before)
                    }
                })
            }
        } catch (e: CancellationException) { throw e }
        catch (e: Exception) { if (repository === repo) error = e }
    }
    private suspend fun syncViewed(repo: Repository) {
        val id = viewedConversation
        val current = book.sessions.firstOrNull { it.id == id }
        if (current != null && current.beforeCursor == null && !preview) {
            val (messages, drafts, before) = repo.conversationHistory(id)
            if (repository !== repo) return
            book = book.copy(sessions = book.sessions.map { row ->
                if (row.id == id) row.copy(messages = messages, draft_attachments = drafts, beforeCursor = before).mergeResources(row) else row
            })
            reconcileDrafts(book.sessions)
        }
        if (active && id.isNotBlank() && id !in pendingReadIds && book.sessions.firstOrNull { it.id == id }?.unread == true) {
            markReadSilently(repo, id)
        }
    }
    fun refresh() = launchAction { repository?.let { syncWorkspace(it, forceNodes = true) } }
    internal fun loadMemberConnectors(bot: String) = launchAction(quiet = true) {
        val repo = repository ?: return@launchAction
        val rows = repo.connectors(bot)
        if (repository === repo) replaceMemberConnectors(bot, rows)
    }

    private fun replaceMemberConnectors(bot: String, rows: List<Connector>) {
        workspace = workspace.copy(bots = workspace.bots.map { if (it.id == bot) it.copy(connectors = rows) else it })
    }

    internal fun writeConnector(bot: String, id: String, body: JsonObject, saved: (JsonObject) -> Unit = {}) =
        launchAction(quiet = true, onFailure = toastFailure("无法保存连接器，请重试。", "Could not save the connector. Try again.")) {
            val repo = repository ?: return@launchAction
            val result = repo.saveConnector(bot, id, body)
            if (repository !== repo) return@launchAction
            saved(result)
            showOperationToast("连接器已保存", "Connector saved")
            syncAfterWrite(repo)
        }

    internal fun rotateConnector(bot: String, id: String, secret: String, saved: (JsonObject) -> Unit) =
        launchAction(quiet = true, onFailure = toastFailure("无法轮换密钥，请重试。", "Could not rotate the secret. Try again.")) {
            val repo = repository ?: return@launchAction
            val result = repo.rotateConnectorSecret(bot, id, secret)
            if (repository !== repo) return@launchAction
            saved(result)
            showOperationToast("密钥已轮换", "Secret rotated")
            syncAfterWrite(repo)
        }

    internal fun testConnector(bot: String, id: String) = mutate(
        onFailure = toastFailure("连接测试失败，请重试。", "Connection test failed. Try again.")
    ) {
        val result = testConnector(bot, id)
        if (result.str("ok").toBoolean()) showOperationToast("连接测试通过", "Connection test passed")
        else showOperationToast("连接测试失败，请检查配置。", "Connection test failed. Check the settings.", error = true)
        val status = connectorStatus(bot, id)
        val rows = workspace.bots.firstOrNull { it.id == bot }?.connectors.orEmpty()
        replaceMemberConnectors(bot, rows.map { if (it.id == id) it.copy(status = status.str("status"),
            last_test_ok = status.str("last_test_ok").toBooleanStrictOrNull(),
            last_tested_at = status.str("last_tested_at"), last_test_error = status.str("last_test_error")) else it })
    }

    internal fun removeConnector(bot: String, id: String) = mutate(
        onFailure = toastFailure("无法删除连接器，请重试。", "Could not delete the connector. Try again.")
    ) {
        deleteConnector(bot, id)
        showOperationToast("连接器已删除", "Connector deleted")
    }
    internal fun openActivity(activity: ProjectActivity) {
        val bot = activity.bot_id ?: return
        val session = activity.session_id ?: return
        fun locate() {
            val chat = book.sessions.find { it.id == session && it.botId == bot } ?: throw ApiFailure(404)
            val time = runCatching { java.time.Instant.parse(activity.updated_at).toEpochMilli() }.getOrNull()
            val anchor = activity.message_id ?: chat.messages.lastOrNull { message ->
                message.id == activity.id || message.task_card?.id == activity.id || message.question_card?.activity_id == activity.id ||
                    message.question_card?.collaboration?.id == activity.id
            }?.id ?: time?.let { target ->
                chat.messages.mapNotNull { message ->
                    runCatching { kotlin.math.abs(java.time.Instant.parse(message.createdAt).toEpochMilli() - target) to message.id }.getOrNull()
                }.minByOrNull { it.first }?.second
            } ?: activity.activity_id ?: activity.id
            taskDetail = null
            if (page != Page.Bots || selection.conversation != session) openChat(bot, session)
            searchMessageTarget = SearchMessageTarget(session, anchor, ++searchTargetSequence)
        }
        if (book.sessions.any { it.id == session && it.botId == bot }) locate()
        else launchAction {
            val repo = repository ?: return@launchAction
            syncWorkspace(repo, requestedSessions = setOf(session))
            if (repository === repo) locate()
        }
    }
    internal fun openSourceConversation(botId: String, sessionId: String) {
        if (book.sessions.any { it.id == sessionId && it.botId == botId }) openChat(botId, sessionId)
        else launchAction {
            val repo = repository ?: return@launchAction
            syncWorkspace(repo, requestedSessions = setOf(sessionId))
            if (book.sessions.any { it.id == sessionId && it.botId == botId }) openChat(botId, sessionId)
            else throw ApiFailure(404)
        }
    }
    internal fun toggleSchedule(id: String, enabled: Boolean) = mutate(
        onFailure = toastFailure("无法更新定时任务，请重试。", "Could not update the schedule. Try again.")
    ) {
        val task = workspace.schedules.firstOrNull { it.id == id } ?: throw ApiFailure(404)
        if (task.canToggle && task.enabled != enabled) {
            toggleSchedule(id, enabled)
            if (enabled) showOperationToast("定时任务已启用", "Schedule enabled")
            else showOperationToast("定时任务已暂停", "Schedule paused")
        }
    }
    internal fun runSchedule(id: String) = mutate(
        onFailure = toastFailure("无法执行定时任务，请重试。", "Could not run the schedule. Try again.")
    ) {
        val task = workspace.schedules.firstOrNull { it.id == id } ?: throw ApiFailure(404)
        if (task.canRun) {
            runSchedule(id)
            showOperationToast("已提交执行", "Run requested")
        }
    }
    internal fun deleteSchedule(id: String) = mutate(
        onFailure = toastFailure("无法删除定时任务，请重试。", "Could not delete the schedule. Try again.")
    ) {
        deleteSchedule(id)
        showOperationToast("定时任务已删除", "Schedule deleted")
    }
    internal fun openScheduleConversation(task: ScheduledTask) {
        val id = task.session_id ?: return
        openSourceConversation(task.executor_bot_id, id)
    }
    internal fun leaveComposer() {
        val id = selection.conversation
        val draft = activeSessionDraft
        if (draft != null && draft.discardOnLeave(hasDrafts(id) || outbox.has(id))) {
            discardDraft(draft)
        } else if (!hasDrafts(id) && realTextDrafts[id]?.isBlank() == true) {
            realTextDrafts = realTextDrafts - id
        }
    }

    private fun updateSelection(next: Selection) {
        if (searchMessageTarget?.sessionId != next.conversation) searchMessageTarget = null
        if (composerFocusRequest?.target != next) composerFocusRequest = null
        if (next != selection) {
            memorySaveTracker.clearSession(selection.conversation)
            leaveComposer()
            invalidateChatUpload()
        }
        selection = next
    }

    private fun reconcileSelection() {
        if (activeSessionDraft != null && workspace.bots.any { it.id == selection.bot }) return
        updateSelection(selection.reconcile(workspace, SessionBook(memberListCandidates())))
    }

    fun selectBot(id: String) {
        val target = resumableChat(id) ?: memberShortcuts(id).firstOrNull()?.let { Selection(id, it.id) }
            ?: beginDraft(id)?.selection ?: return
        selectSession(id, target.conversation)
    }

    fun selectConversation(id: String) = selectSession(selection.bot, id)

    fun selectSession(botId: String, sessionId: String) {
        val target = Selection(botId, sessionId)
        if (sessionDraft(target) != null) { updateSelection(target); return }
        book.sessions.find { it.id == sessionId && it.botId == botId }?.let {
            updateSessionShelf(sessionShelf.reopen(it))
        }
        updateSelection(Selection(botId, sessionId).reconcile(workspace, SessionBook(memberListCandidates())))
    }

    internal fun closeSessionTab(tab: Selection) {
        sessionDraft(tab)?.let { draft ->
            val tabs = sessionTabs
            discardDraft(draft)
            if (selection == tab) updateSelection(tabs.close(tab).active ?: Selection(tab.bot))
            return
        }
        val session = book.sessions.find { it.id == tab.conversation && it.botId == tab.bot } ?: return
        fun hide() {
            if (attachmentShellByBot[tab.bot] == tab.conversation) attachmentShellByBot.remove(tab.bot)
            val tabs = sessionTabs
            updateSessionShelf(sessionShelf.hide(session))
            if (selection == tab) updateSelection(tabs.close(tab).active?.takeUnless { it == tab } ?: Selection(tab.bot))
        }
        if (session.connectorKind.isEmpty() || session.closedAt.isNotEmpty()) {
            hide()
        } else launchAction(quiet = true) {
            val repo = repository ?: return@launchAction
            val closed = repo.closeConversation(session.id)
            if (repository !== repo) return@launchAction
            book = book.copy(sessions = book.sessions.map { if (it.id == session.id) it.copy(closedAt = closed.closedAt) else it })
            hide()
            syncAfterWrite(repo)
        }
    }
    private fun invalidateChatUpload() {
        uploadEpoch++
        attachmentPickerTarget = null
        outgoingChatTransfers.values.toList().forEach(Job::cancel)
    }
    fun viewConversation(id: String) {
        if (id != viewedConversation && viewedConversation.isNotEmpty()) {
            memorySaveTracker.clearSession(viewedConversation)
            invalidateChatUpload()
        }
        viewedConversation = id
        renewView()
        pendingConversationView = id.isNotBlank()
        loadViewedConversation()
    }

    private fun loadViewedConversation() {
        if (busy || !pendingConversationView) return
        val id = viewedConversation
        pendingConversationView = false
        val current = book.sessions.firstOrNull { it.id == id } ?: return
        if (current.beforeCursor != null && !current.unread) return
        launchAction(retryAutomatic = {
            if (viewedConversation == id) {
                pendingReadIds += id
                requestWorkspaceSync(sessionIds = setOf(id))
            }
        }) {
            repository?.let { repo ->
                // A concurrent Worker cancellation must not leave a stale history snapshot
                // overwriting the subsequent authoritative workspace refresh.
                snapshotLock.withLock {
                    if (repository !== repo) return@withLock
                    syncViewed(repo)
                }
            }
        }
    }
    private suspend fun recordRead(repo: Repository, id: String) {
        if (repository !== repo) return
        repo.markRead(id)
        if (repository === repo) {
            pendingReadIds.remove(id)
            book = book.read(id)
        }
    }

    private suspend fun markReadSilently(repo: Repository, id: String) {
        if (!foreground) {
            pendingReadIds += id
            return
        }
        try { recordRead(repo, id) }
        catch (e: SessionExpired) { throw e }
        catch (e: CancellationException) {
            if (repository === repo) {
                pendingReadIds += id
                invalidations.request()
            }
            throw e
        }
        catch (_: IOException) {
            if (repository === repo) {
                pendingReadIds += id
                invalidations.request()
            }
        }
        catch (_: ApiFailure) { /* A stale/removed session may no longer be marked read. */ }
    }

    fun markRead(id: String) {
        val repo = repository ?: return
        viewModelScope.launch {
            try { markReadSilently(repo, id) }
            catch (e: SessionExpired) {
                if (repository === repo) { resetWorkspace(); error = e }
            }
        }
    }
    fun resetConversation(id: String, idle: Boolean = false, clearNeeds: Boolean = false) =
        mutate { resetConversationState(id, if (idle) "idle" else null, if (clearNeeds) false else null) }
    fun deleteConversation(id: String) = launchAction {
        repository?.let { repo ->
            try { repo.deleteConversation(id) }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { runCatching { syncWorkspace(repo) }; throw e }
            forgetSends(id)
            clearSessionAttachments(id)
            memorySaveTracker.clearSession(id)
            book = book.remove(id)
            realTextDrafts = realTextDrafts - id
            textRevisions.remove(id)
            reconcileSelection()
            syncWorkspace(repo)
        }
    }
    private fun focusNewChat(bot: String): Boolean {
        val target = pendingNewChat(bot) ?: beginDraft(bot)?.selection ?: return false
        selectSession(bot, target.conversation)
        composerFocusRequest = ComposerFocusRequest(target, ++focusToken)
        return true
    }
    fun addConversation() { focusNewChat(selection.bot) }
    fun openNewConversation(botId: String) {
        if (!focusNewChat(botId)) return
        page = Page.Bots
        chatNavigation++
    }
    fun openChat(botId: String, session: String = "") {
        composerFocusRequest = null
        if (session.isNotBlank()) selectSession(botId, session) else selectBot(botId)
        page = Page.Bots
        chatNavigation++
    }
    fun consumeChatNavigation() { chatNavigation = 0 }
    internal fun openTaskProject(task: ProjectTask) {
        openProject(task.project_id ?: return, "project")
        taskJump = ProjectTaskJump(task.project_id, task.id, !task.active, ++searchTargetSequence)
    }

    internal var projectOrigin: Page? = null
    fun openProject(entityId: String, kind: String) {
        taskJump = null
        searchMessageTarget = null
        projectOrigin = page.takeIf { it == Page.Tasks || it == Page.Bots || it == Page.Search }
        projectNavigation = entityId to kind
        page = Page.Projects
    }
    fun consumeProjectNavigation() { projectNavigation = null }
    fun createMember(description: String) {
        if (repository == null || description.isBlank()) return
        val ella = workspace.secretary
        if (ella == null) {
            error = EllaUnavailable()
            return
        }
        // A delegation is always a fresh conversation, without replacing an
        // unfinished composer (or its attachments) already belonging to Ella.
        val draft = NewSessionDraft(SessionDraftKey(draftAccountScope, ella.id, newDraftSessionId()))
        newSessionDrafts = newSessionDrafts.put(draft)
        updateSelection(draft.selection)
        composerFocusRequest = null
        page = Page.Bots
        chatNavigation++
        send(NewPaiDelegation.message(description, display.english()), execute = false)
    }
    internal val resourceJobs = mutableStateMapOf<Pair<String, String>, Job>()
    private fun cancelResourceJobs() {
        resourceJobs.values.toList().forEach { it.cancel() }
        resourceJobs.clear()
    }

    internal fun resourceRequest(session: String, card: MessageResource, block: suspend (ResourceClient) -> Unit) {
        val repo = repository ?: return
        val client = repo.resources ?: return
        val key = session to card.id
        if (key in resourceJobs || book.sessions.find { it.id == session }?.messages
                ?.singleOrNull { it.id == card.id }?.resource != card) return
        val job = viewModelScope.launch(start = kotlinx.coroutines.CoroutineStart.LAZY) {
            try {
                block(client)
            } catch (e: CancellationException) {
                throw e
            } catch (e: SessionExpired) {
                if (repository === repo) resetWorkspace()
            } catch (e: Exception) {
                currentCoroutineContext().ensureActive()
                val error = resourceError(e)
                showOperationToast(error.first, error.second, true)
            } finally {
                if (resourceJobs[key] === currentCoroutineContext()[Job]) resourceJobs.remove(key)
            }
        }
        resourceJobs[key] = job
        job.start()
    }

    internal fun transferAction(session: String, card: MessageResource, action: String) {
        if (action !in card.actions) return
        resourceRequest(session, card) { client ->
            val newer = client.submitTransfer(card, action) { error ->
                showOperationToast(error.first, error.second, true)
            }
            currentCoroutineContext().ensureActive()
            if (newer.id != card.id || newer.rev <= card.rev || newer.kind != "transfer") return@resourceRequest
            fun replace(rows: List<Conversation>) = rows.map { row ->
                if (row.id != session) row else row.copy(messages = row.messages.map { message ->
                    if (message.id == card.id && message.resource?.kind == newer.kind && message.resource.rev < newer.rev)
                        message.copy(resource = newer) else message
                })
            }
            book = book.copy(sessions = replace(book.sessions))
            workspace = workspace.copy(sessions = replace(workspace.sessions))
        }
    }

    private fun settleDecision(sessionId: String, taskId: String, activityId: String, status: String) {
        if (taskId.isBlank() || activityId.isBlank()) return
        fun settle(rows: List<Conversation>) = rows.map { session ->
            if (session.id != sessionId) session else session.copy(messages = session.messages.map { message ->
                message.settleDecision(taskId, activityId, status)
            })
        }
        val settled = settle(book.sessions)
        if (settled == book.sessions) return
        actionRevision++ // Ignore a background delta that predates this terminal receipt.
        book = book.copy(sessions = settled)
        workspace = workspace.copy(sessions = settle(workspace.sessions))
    }

    internal suspend fun refreshApproval(id: String, message: Message) {
        val repo = repository ?: return
        try {
            val row = repo.conversationMessages(id).firstOrNull { it.id == message.id && it.decisionTaskId == message.decisionTaskId }
            if (repository === repo && row != null) settleDecision(id, row.decisionTaskId.orEmpty(), row.id, row.card_status.orEmpty())
        } catch (e: CancellationException) { throw e }
        catch (e: SessionExpired) { if (repository === repo) resetWorkspace() }
        catch (_: Exception) { /* Reconcile via the session delta on reconnect. */ }
        finally { if (repository === repo) requestWorkspaceSync(refreshProjects = true, sessionIds = setOf(id)) }
    }

    internal fun answerApproval(id: String, message: Message, decision: String) {
        val repo = repository ?: return
        val current = book.sessions.firstOrNull { it.id == id }?.messages?.firstOrNull { it.id == message.id } ?: return
        if (id.isBlank() || current.question_card != message.question_card ||
            current.approvalState(approvalsOnline, current.id in approvalRequests) != ApprovalState.Pending) return
        approvalRequests += current.id
        viewModelScope.launch {
            try {
                val status = repo.answerApproval(id, current, decision)
                if (repository !== repo) return@launch
                settleDecision(id, current.decisionTaskId.orEmpty(), current.id, status)
                requestWorkspaceSync(refreshProjects = true, sessionIds = setOf(id))
            } catch (e: CancellationException) { throw e }
            catch (e: SessionExpired) { if (repository === repo) resetWorkspace() }
            catch (e: Exception) {
                if (repository !== repo) return@launch
                requestWorkspaceSync(refreshProjects = true, sessionIds = setOf(id))
                if (e is ApiFailure && e.status == 409)
                    showOperationToast("申请状态已变更，请查看最新消息", "Request changed. Check the latest message.")
                else showOperationToast("未能确认申请，请检查连接", "Could not confirm. Check your connection.", true)
            } finally { if (repository === repo) approvalRequests -= current.id }
        }
    }

    fun confirmProjectRelation(id: String, message: Message, choice: String) = mutate { confirmProjectRelation(id, message, choice) }
    fun submitWorkerDecision(sessionId: String, message: Message, optionId: String, customInput: String = "") {
        val session = book.sessions.firstOrNull { it.id == sessionId } ?: return
        if (!message.bound || session.messages.none { it.id == message.id && it.pendingWorkerDecision && it.question_card == message.question_card }) return
        mutate { submitWorkerDecision(sessionId, message, optionId, customInput) }
    }
    internal suspend fun answerWorkspaceAction(sessionId: String, message: Message, choice: String): String? {
        val repo = repository ?: return workspaceActionErrorText(ApiFailure(401), display.english())
        if (!message.bound || message.id in workspaceActionsInFlight) return null
        val pending = book.sessions.firstOrNull { it.id == sessionId }?.messages?.singleOrNull {
            it.id == message.id && it.pendingWorkspaceAction && it.question_card == message.question_card
        } ?: return null
        val proposalId = pending.question_card?.workspace_action?.proposal_id ?: return null
        workspaceActionsInFlight = workspaceActionsInFlight + message.id
        return try {
            repo.answerWorkspaceAction(sessionId, pending, choice)
            if (repository === repo) {
                settleDecision(sessionId, pending.decisionTaskId.orEmpty(), pending.id, if (choice == "confirm") "confirmed" else "canceled")
                syncWorkspace(repo, forceNodes = true, forceProjects = true, requestedSessions = setOf(sessionId))
                receiveNotification(WorkspaceEvent(UUID.randomUUID().toString(), "toast", proposalId,
                    json("title" to "已更新", "title_en" to "Updated")))
            }
            null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (repository !== repo) return null
            if (e is SessionExpired) {
                resetWorkspace()
                return errorText(e)
            }
            runCatching { syncWorkspace(repo, requestedSessions = setOf(sessionId)) }
            if (e is ApiFailure && e.status == 409 && e.body.str("status") == "expired" && repository === repo) {
                settleDecision(sessionId, pending.decisionTaskId.orEmpty(), pending.id, "expired")
            }
            workspaceActionErrorText(e, display.english())
        } finally {
            if (repository === repo) workspaceActionsInFlight = workspaceActionsInFlight - message.id
        }
    }
    fun cancelCollaboration(id: String) = mutate { cancelCollaboration(id) }
    fun cancelWorker(workerId: String) {
        val repo = repository ?: return
        if (workerId.isBlank() || workerId in cancelingWorkers) return
        val startedInScene = sceneGeneration
        // Cancel independently of other requests, including a live chat turn.
        cancelingWorkers = cancelingWorkers + workerId
        error = null
        viewModelScope.launch {
            try {
                repo.cancelWorker(workerId)
                syncWorkspace(repo)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (repository === repo) {
                    if (e is SessionExpired) {
                        actionJob?.cancel()
                        resetWorkspace()
                    } else {
                        // The task may have reached a terminal state while the request was in flight.
                        invalidations.request()
                    }
                    if (!suppressMobileError(e, foreground && sceneGeneration == startedInScene)) error = e
                }
            } finally {
                if (repository === repo) cancelingWorkers = cancelingWorkers - workerId
            }
        }
    }
    fun cancelExecution(id: String, message: Message) = mutate { cancelExecution(id, message) }
    fun confirmExecution(id: String, message: Message, confirmation: ExecutionConfirmation) = launchAction {
        val repo = repository ?: return@launchAction
        if (!preview) {
            val target = hosts?.sync?.current?.nodes?.get(confirmation.node)
            if (target?.canWork != true || confirmation.localPath != null && !target.capabilities.workingFolders) {
                showOperationToast("设备状态已变化，请重新选择。", "Device status changed. Choose again.", error = true)
                return@launchAction
            }
        }
        try { repo.confirmExecution(id, message, confirmation) }
        catch (e: CancellationException) { throw e }
        catch (e: Exception) {
            runCatching { syncWorkspace(repo, requestedSessions = setOf(id)) }
            throw e
        }
        // Only the persisted card can supply the next activity ID after a conflict.
        syncWorkspace(repo, requestedSessions = setOf(id))
    }
    fun deleteNode(id: String) = mutate {
        val current = workspace.nodes.find { it.node_id == id } ?: throw ApiFailure(404)
        if (current.isCloud || current.isTemporary)
            throw ApiFailure(409, json("code" to "CLOUD_NODE_PROTECTED"))
        if (current.owned != true) throw ApiFailure(403)
        this.deleteNode(id)
        if (id == nodeOperations?.localNode) nodeOperations?.registrationRemoved()
    }
    fun saveAgent(node: Node, agent: NodeAgent) = mutate { require(node.isPhysical); saveAgent(node.node_id, agent) }
    fun setDefaultWorker(node: Node, engine: String?) = mutate {
        val current = workspace.nodes.firstOrNull { it.node_id == node.node_id && it.created_at == node.created_at }
            ?: throw ApiFailure(404)
        setDefaultWorker(current, engine)
    }
    internal fun updateClient(node: Node) = launchAction(quiet = true, onFailure = { e ->
        val reason = (e as? ApiFailure)?.body?.str("error").orEmpty()
        when {
            reason == "device already updating" -> showOperationToast("设备正在更新", "The device is already updating")
            reason.startsWith("UNSUPPORTED") -> showOperationToast("请在电脑上手动更新", "Update manually on the computer", true)
            reason == "device disconnected" || reason == "device offline or unavailable" ->
                showOperationToast("设备已断开，请重新连接后再试", "Device disconnected. Reconnect and try again.", true)
            e is ApiFailure && e.status == 404 -> showOperationToast("找不到这台设备", "Device not found", true)
            else -> showOperationToast("检查更新失败，请重试", "Could not check for updates. Try again.", true)
        }
        requestWorkspaceSync(refreshNodes = true)
    }) {
        val repo = repository ?: return@launchAction
        val target = workspace.nodes.firstOrNull { it.node_id == node.node_id && it.created_at == node.created_at && it.canUpdateClient }
            ?: return@launchAction
        repo.updateClient(target)
        snapshotLock.withLock {
            if (repository !== repo) return@launchAction
            // A node.updated refresh may already have advanced past checking.
            workspace = workspace.copy(nodes = workspace.nodes.map {
                if (it === target) it.copy(update_status = "checking") else it
            })
        }
        requestWorkspaceSync(refreshNodes = true)
    }
    fun renameNode(node: Node, alias: String) = launchAction {
        val repo = repository ?: return@launchAction
        val current = workspace.nodes.firstOrNull { it.node_id == node.node_id && it.created_at == node.created_at && it.canRename }
            ?: throw ApiFailure(404, json("error" to "device not found"))
        val saved = repo.renameNode(current, alias)
        snapshotLock.withLock {
            if (repository !== repo) throw CancellationException("Workspace changed")
            workspace = workspace.copy(nodes = workspace.nodes.map {
                if (it.node_id == current.node_id && it.created_at == current.created_at) it.copy(alias = saved) else it
            })
        }
        syncAfterWrite(repo)
    }
    fun configureAgent(node: Node, agent: NodeAgent, model: String, thinking: String) = mutate {
        configureAgent(node, agent, model, thinking)
    }
    fun toggleAgent(node: Node, engine: String, enabled: Boolean) = mutate(refreshNodes = true) {
        val current = workspace.nodes.first { it.node_id == node.node_id }
        toggleAgent(current, engine, enabled)
    }
    fun manageCLI(node: Node, engine: String, action: String) = mutate(refreshNodes = true) {
        manageCLI(workspace.nodes.first { it.node_id == node.node_id }, engine, action)
    }
    fun probeAgents(node: Node) = launchAction {
        val repo = repository ?: return@launchAction
        val current = workspace.nodes.first { it.node_id == node.node_id }
        val probes = repo.probeAgents(current)
        if (repository !== repo) return@launchAction
        // Show the response immediately, even when the subsequent workspace refresh fails.
        fun applyProbes() {
            workspace = workspace.copy(nodes = workspace.nodes.map {
                if (it.node_id == current.node_id && it.created_at == current.created_at) it.copy(agent_probes = probes) else it
            })
        }
        snapshotLock.withLock { if (repository === repo) applyProbes() }
        try { syncAfterWrite(repo, refreshNodes = true) }
        finally { snapshotLock.withLock { if (repository === repo) applyProbes() } }
    }
    fun removeAgent(node: Node, agent: NodeAgent) = mutate { require(node.isPhysical); deleteAgent(node.node_id, agent) }
    private suspend fun applyResetQuota(repo: Repository, node: String, agent: String, quota: AgentQuota?) {
        if (repository !== repo) throw CancellationException("Workspace changed")
        if (quota == null) return
        fun timestamp(value: String?) = value?.let { runCatching { java.time.Instant.parse(it) }.getOrNull() } ?: java.time.Instant.MIN
        snapshotLock.withLock {
            if (repository !== repo) throw CancellationException("Workspace changed")
            workspace = workspace.copy(nodes = workspace.nodes.map { n ->
                if (n.node_id != node) n else n.copy(agents = n.agents.map { a ->
                    if (a.id == agent && timestamp(quota.updated_at) >= timestamp(a.quota?.updated_at)) a.copy(quota = quota) else a
                })
            })
        }
    }
    suspend fun resetCredits(node: String, agent: String): CodexResetCredits {
        val repo = repository ?: throw SessionExpired()
        val result = repo.resetCredits(node, agent)
        applyResetQuota(repo, node, agent, result.quota)
        return result
    }
    suspend fun consumeResetCredit(node: String, agent: String, creditId: String?, idempotencyKey: String): CodexResetResult {
        val repo = repository ?: throw SessionExpired()
        val result = repo.consumeResetCredit(node, agent, creditId, idempotencyKey)
        applyResetQuota(repo, node, agent, result.quota)
        if (repository === repo) requestWorkspaceSync(refreshNodes = true)
        return result
    }
    private fun mutate(refreshNodes: Boolean = false, onFailure: ((Exception) -> Unit)? = null, action: suspend Repository.() -> Unit) = launchAction(onFailure = onFailure) {
        val repo = repository ?: return@launchAction
        try { repo.action() }
        catch (e: CancellationException) { throw e }
        catch (e: Exception) {
            // Multi-step writes can have partially succeeded; reload without masking original error.
            runCatching { syncWorkspace(repo) }
            throw e
        }
        syncAfterWrite(repo, refreshNodes)
    }
    private suspend fun syncAfterWrite(repo: Repository, refreshNodes: Boolean = false) {
        try { syncWorkspace(repo, forceNodes = refreshNodes) }
        catch (e: CancellationException) { throw e }
        catch (e: SessionExpired) { throw e }
        catch (e: Exception) {
            invalidations.request()
            if (!suppressMobileError(e, foreground, automatic = true)) error = e
        }
    }
    fun saveBot(bot: Bot, baseline: Bot) {
        val avatarChanged = bot.avatarId != baseline.avatarId
        mutate(onFailure = {
            if (avatarChanged) showOperationToast("头像保存失败，请重试。", "Could not save the avatar. Try again.", error = true)
            else showOperationToast("派派资料保存失败，请重试。", "Could not save Pai details. Try again.", error = true)
        }) {
            saveBot(bot, baseline)
            if (avatarChanged) showOperationToast("派派头像已更新", "Pai avatar updated")
            else showOperationToast("派派资料已更新", "Pai details updated")
        }
    }
    internal fun editMemberProfile(id: String, name: String? = null, summary: String? = null) {
        if (workspace.bots.none { it.id == id }) return
        val draft = memberProfileDraft(id)
        memberProfileDrafts = memberProfileDrafts + (id to draft.copy(name = name ?: draft.name, summary = summary ?: draft.summary))
        memberProfileErrors = memberProfileErrors - id
        scheduleMemberProfileSave(id)
    }
    internal fun flushMemberProfile(id: String) {
        if (id in memberProfileDrafts && id !in memberProfileErrors) scheduleMemberProfileSave(id, immediate = true)
    }
    internal fun retryMemberProfile(id: String) {
        memberProfileErrors = memberProfileErrors - id
        scheduleMemberProfileSave(id, immediate = true)
    }
    private fun scheduleMemberProfileSave(id: String, immediate: Boolean = false) {
        memberProfileJobs.remove(id)?.cancel()
        memberProfileJobs[id] = viewModelScope.launch {
            if (!immediate) delay(550)
            snapshotFlow { busy }.first { !it }
            val member = workspace.bots.find { it.id == id } ?: return@launch
            val draft = memberProfileDraft(id)
            if (draft.empty || !draft.valid(member)) return@launch
            val updated = draft.applyTo(member)
            fun clearSaved() {
                val remaining = memberProfileDraft(id).afterSaving(draft)
                memberProfileDrafts = if (remaining.empty) memberProfileDrafts - id else memberProfileDrafts + (id to remaining)
            }
            if (updated == member) { clearSaved(); return@launch }
            launchAction(onFailure = {
                if (workspace.bots.any { bot -> bot.id == id }) memberProfileErrors = memberProfileErrors + (id to it)
            }, quiet = true) {
                val repo = repository ?: return@launchAction
                repo.saveBot(updated, member)
                // Apply only the submitted fields; a later edit remains pending.
                workspace = workspace.copy(bots = workspace.bots.map {
                    if (it.id == id) draft.applyTo(it) else it
                })
                clearSaved()
                memberProfileErrors = memberProfileErrors - id
                syncAfterWrite(repo)
            }
        }
    }
    internal fun changeBotSkills(id: String, baseline: Set<String>, chosen: Set<String>) = mutate(onFailure = {
        showOperationToast("派派技能保存失败，请重试。", "Could not save Pai skills. Try again.", error = true)
    }) {
        val member = workspace.bots.first { it.id == id }
        val changes = memberSkillChanges(workspace.userSkills, baseline, chosen)
        (changes.add - member.skills).forEach { addBotSkill(id, it) }
        changes.remove.intersect(member.skills).forEach { removeBotSkill(id, it) }
        showOperationToast("派派技能已更新", "Pai skills updated")
    }
    fun removeBotSkill(id: String, skill: String) = mutate(onFailure = {
        showOperationToast("无法移除技能，请重试。", "Could not remove the skill. Try again.", error = true)
    }) {
        removeBotSkill(id, skill)
        showOperationToast("已移除技能", "Skill removed")
    }
    fun deleteBot(id: String) = launchAction(quiet = true) {
        val repo = repository ?: return@launchAction
        val bot = workspace.bots.first { it.id == id }
        repo.deleteBotAsync(bot)
        // Acceptance is not deletion. Only an authoritative snapshot removes the member.
        if (preview) {
            syncWorkspace(repo)
            if (workspace.bots.none { it.id == id })
                receiveNotification(WorkspaceEvent(UUID.randomUUID().toString(), "toast", id,
                    json("title" to "已删除「${bot.name}」", "title_en" to "Deleted \"${bot.name}\"")))
        } else invalidations.request()
    }
    internal suspend fun refreshProjectTasks(id: String) {
        val repo = repository ?: return
        if (workspace.projects.find { it.id == id }?.hasStructuredTasks(workspace) == true) return
        try {
            snapshotLock.withLock {
                if (repository !== repo) return@withLock
                val tasks = repo.projectActiveTasks(id)
                if (repository === repo) workspace = workspace.copy(projects = workspace.projects.map {
                    if (it.id == id) it.copy(active_tasks = tasks) else it
                })
            }
        } catch (e: CancellationException) { throw e }
        catch (e: Exception) {
            if (repository === repo) {
                if (e is SessionExpired) resetWorkspace() else error = e
            }
        }
    }

    internal suspend fun loadProjectHistoryTasks(projectId: String): List<ProjectTask> {
        val repo = repository ?: throw ApiFailure(401)
        return try {
            val result = repo.projectTasks(projectId, "all")
            if (repository !== repo) throw CancellationException("Workspace changed")
            result.tasks.filterNot { it.active }
        } catch (e: SessionExpired) {
            if (repository === repo) resetWorkspace()
            throw e
        }
    }

    internal suspend fun saveProjectNodeRelation(projectId: String, nodeId: String, description: String): String? {
        val repo = repository ?: return projectNodeRelationErrorText(ApiFailure(401), display.english())
        return try {
            repo.saveProjectNodeRelation(projectId, nodeId, description)
            if (repository === repo) {
                syncWorkspace(repo, forceProjects = true)
                receiveNotification(WorkspaceEvent(UUID.randomUUID().toString(), "toast", "$projectId:$nodeId",
                    json("title" to "已更新", "title_en" to "Updated")))
            }
            null
        } catch (e: CancellationException) { throw e }
        catch (e: Exception) {
            if (repository !== repo) return null
            if (e is SessionExpired) { resetWorkspace(); return errorText(e) }
            projectNodeRelationErrorText(e, display.english())
        }
    }

    internal suspend fun loadCards(id: String, before: Long, cardId: String? = null): List<HandoffCard> {
        val repo = repository ?: throw ApiFailure(401)
        val rows = repo.taskCards(id, before, cardId)
        if (repository !== repo) throw CancellationException("Workspace changed")
        return rows
    }

    internal suspend fun loadReport(file: HandoffFile, offset: Long): ReportPage {
        val repo = repository ?: throw ApiFailure(401)
        val page = repo.taskReport(file.task_id ?: throw ApiFailure(404), file.ref, offset)
        if (repository !== repo) throw CancellationException("Workspace changed")
        return page
    }

    internal suspend fun loadTasks(status: String): List<ProjectTask> {
        val repo = repository ?: throw ApiFailure(401)
        try {
            val tasks = repo.tasks(status = status).tasks
            if (repository !== repo) throw CancellationException("Workspace changed")
            return tasks
        } catch (e: SessionExpired) {
            if (repository === repo) resetWorkspace()
            throw e
        }
    }

    internal suspend fun createProjectTask(projectId: String?, title: String, description: String, status: String = "planned",
                                           requestId: String = UUID.randomUUID().toString()): String? =
        runTaskAction("create:$projectId", "已新建任务", "Task created") { repo ->
            TaskMutationResult(repo.createProjectTask(projectId, title, description, status, requestId), false)
        }

    internal suspend fun linkTask(task: ProjectTask, projectId: String?): String? =
        runTaskAction(task.id, "已更新", "Updated") { repo ->
            repo.linkTask(task.id, projectId, task.version).also {
                require(it.task.id == task.id && it.task.code == task.code && it.task.project_id == projectId)
            }
        }

    internal suspend fun startProjectTask(task: ProjectTask): String? =
        runTaskAction(task.id, "任务已开始", "Task started") { it.startTask(task.id, task.version) }

    internal suspend fun completeProjectTask(task: ProjectTask): String? =
        runTaskAction(task.id, "任务已完成", "Task completed") { it.completeTask(task.id, task.version) }

    internal suspend fun cancelProjectTask(task: ProjectTask): String? =
        runTaskAction(task.id, "任务已取消", "Task canceled", canceling = true) { it.cancelTask(task.id, task.version) }

    internal suspend fun reopenProjectTask(task: ProjectTask, summary: String? = null): String? =
        runTaskAction(task.id, "任务已重新打开", "Task reopened", reopening = true) { it.reopenProjectTask(task.id, summary, task.version) }

    internal suspend fun editProjectTask(task: ProjectTask, title: String, summary: String, status: String? = null, description: String? = null): String? =
        runTaskAction(task.id, "已更新", "Updated") { it.patchTask(task.id, version = task.version, title = title, summary = summary, status = status, description = description) }

    private suspend fun runTaskAction(
        key: String, successZh: String, successEn: String, canceling: Boolean = false, reopening: Boolean = false,
        action: suspend (Repository) -> TaskMutationResult
    ): String? {
        val repo = repository ?: return projectTaskErrorText(ApiFailure(401), display.english())
        if (key.isBlank() || key in taskActionsInFlight) return null
        taskActionsInFlight = taskActionsInFlight + key
        return try {
            snapshotLock.withLock {
                if (repository !== repo) return@withLock
                val result = action(repo)
                if (repository !== repo) return@withLock
                workspace = workspace.withProjectTask(result.task)
                projectHistoryRevision++
                val payload = if (canceling) taskCanceledNotice(result.hasActiveWorkers) else
                    json("title" to successZh, "title_en" to successEn)
                receiveNotification(WorkspaceEvent(UUID.randomUUID().toString(), "toast", result.task.id, payload))
            }
            if (repository === repo) requestWorkspaceSync(refreshProjects = true)
            null
        } catch (e: CancellationException) { throw e }
        catch (e: Exception) {
            if (repository !== repo) return null
            if (e is SessionExpired) { resetWorkspace(); return errorText(e) }
            if (e is ApiFailure && e.status == 409) requestWorkspaceSync(refreshProjects = true)
            if (reopening) reopenProjectTaskErrorText(e, display.english()) else projectTaskErrorText(e, display.english())
        } finally {
            if (repository === repo) taskActionsInFlight = taskActionsInFlight - key
        }
    }

    fun saveProject(project: Project) = launchAction {
        val repo = repository ?: return@launchAction
        val id = repo.saveProject(project)
        syncAfterWrite(repo)
        if (project.id.isBlank()) openProject(id, "project")
    }
    fun removeProject(id: String) = mutate { delete("projects", id) }
    fun saveGroup(group: Group) = launchAction {
        val repo = repository ?: return@launchAction
        val id = repo.saveGroup(group)
        syncAfterWrite(repo)
        if (group.id.isBlank()) openProject(id, "project_group")
    }
    fun removeGroup(id: String) = mutate { delete("project-groups", id) }
    fun memberRel(kind: String, id: String, botId: String, description: String?) = mutate {
        memberRel(kind, id, botId, description)
    }
    fun memberRels(kind: String, id: String, members: List<ProjectMember>) = mutate {
        memberRels(kind, id, members)
    }
    fun loadRecommendedSkills() {
        if (busy) return
        val repo = repository ?: return
        recommendedLoading = true
        recommendedSkills = null
        recommendedError = null
        launchAction(onFailure = { recommendedError = it }, quiet = true) {
            try { recommendedSkills = repo.recommendedSkills().map { it.reconcile(workspace.userSkills) } }
            finally { recommendedLoading = false }
        }
    }
    fun loadRecommendedSkill(id: String) {
        if (busy) return
        val repo = repository ?: return
        recommendedDetailLoading = id
        recommendedError = null
        launchAction(onFailure = { recommendedError = it }, quiet = true) {
            try {
                val detail = repo.recommendedSkill(id).reconcile(workspace.userSkills)
                recommendedSkills = recommendedSkills?.map { if (it.id == id) detail else it }
            } finally { recommendedDetailLoading = null }
        }
    }
    fun installRecommendedSkill(id: String) {
        if (busy) return
        val repo = repository ?: return
        val recommendation = recommendedSkills?.firstOrNull { it.id == id && !it.installed } ?: return
        recommendedInstalling = id
        recommendedError = null
        launchAction(onFailure = { recommendedError = it }, quiet = true) {
            try {
                val saved = repo.installRecommendedSkill(id)
                // The POST returns metadata; the following workspace sync is authoritative.
                workspace = workspace.copy(skills = workspace.userSkills.filterNot { it.id == saved.id } +
                    saved.copy(content = saved.content.ifBlank { recommendation.content.orEmpty() }))
                recommendedSkills = recommendedSkills?.map {
                    if (it.id == id) it.copy(installed = true, installedSkillId = saved.id) else it
                }
                syncAfterWrite(repo)
            } finally { recommendedInstalling = null }
        }
    }
    suspend fun skillReferenceContent(id: String, path: String): SkillReferenceContent =
        requireNotNull(repository).skillReferenceContent(id, path)

    fun saveSkill(skill: Skill) = mutate { saveSkill(skill, workspace.skills.find { it.id == skill.id }) }
    fun requestSkillDelete(id: String) = launchAction {
        val repo = repository ?: return@launchAction
        try { repo.deleteSkill(id); syncWorkspace(repo) }
        catch (e: SkillReferences) { referenceWarning = id to e.names }
    }
    fun resolveSkillDelete(confirm: Boolean) {
        val id = referenceWarning?.first ?: return
        referenceWarning = null
        if (confirm) mutate { deleteSkill(id, true) }
    }
    fun answerTask(message: Message, status: String, decision: String) = mutate { answerTask(message, status, decision) }
    fun drafts(sessionId: String): List<AttachmentDraft> = attachmentDrafts[sessionId].orEmpty()
    fun hasDrafts(sessionId: String) = drafts(sessionId).isNotEmpty()
    fun canSendAttachments(sessionId: String) = sessionId !in uploadingSessions && drafts(sessionId).none {
            it.uploading || it.error != null || (it.attachment == null && it.deviceFile == null) ||
                it.attachment?.deleting == true || it.localId in deletingAttachments
        }
    fun canCancelAttachment(localId: String): Boolean =
        localId !in deletingAttachments &&
            (activeSessionDraft?.takeIf { it.submitting }?.let { draft -> drafts(draft.draftSessionId).none { it.localId == localId } } != false)
    private fun setDrafts(sessionId: String, entries: List<AttachmentDraft>) {
        attachmentDrafts = if (entries.isEmpty()) attachmentDrafts - sessionId
            else attachmentDrafts + (sessionId to entries)
    }
    private fun removeDraftReference(attachmentId: String) {
        val updated = attachmentDrafts.mapValues { (_, values) -> values.filterNot { it.attachment?.id == attachmentId } }.filterValues { it.isNotEmpty() }
        if (updated != attachmentDrafts) attachmentDrafts = updated
    }
    private fun clearSessionAttachments(sessionId: String) {
        drafts(sessionId).filter { it.uploading }.forEach {
            cancelledUploads.add(it.localId)
            outgoingChatTransfers[it.localId]?.cancel()
        }
        uploadErrors = uploadErrors - sessionId
        setDrafts(sessionId, emptyList())
        workspace.account?.let { draftStore.clearSession(gateway.canonical, it.subject, sessionId) }
    }
    private fun reconcileDrafts(sessions: List<Conversation>) {
        outbox.rows.filter { it.reply != null && it.account == draftAccountScope && sessions.any(it::matches) }
            .forEach(::acceptReply)
        outbox = outbox.observe(draftAccountScope, sessions)
        val localIds = newSessionDrafts.entries.values.map { it.draftSessionId }.toSet()
        val existing = sessions.map { it.id }.toSet() + localIds
        val removed = attachmentDrafts.keys - existing
        removed.forEach(::clearSessionAttachments)
        attachmentDrafts = (attachmentDrafts.filterKeys { it in localIds } + sessions.associate { session ->
            val local = drafts(session.id)
            val reserved = outbox.rows.filter { it.id == session.id && it.reply == null }.flatMap { it.attachments }.map { it.id }.toSet()
            val authoritative = session.draft_attachments.filterNot { it.id in reserved }
                .associateBy { it.id }.toMutableMap()
            fun slot(attachment: Attachment, key: String) =
                AttachmentDraft(key, attachment.filename, attachment.size_bytes, attachment, uploading = false)
            val ordered = local.mapNotNull { draft ->
                val id = draft.attachment?.id
                if (id == null) draft else authoritative.remove(id)?.let { slot(it, draft.localId) }
            }
            session.id to (ordered + authoritative.values.map { slot(it, it.id) })
        }).filterValues { it.isNotEmpty() }
    }
    internal fun captureUploadSelection(): UploadSelection? =
        selection.takeIf { it.bot.isNotBlank() && it.conversation.isNotBlank() }
            ?.let { UploadSelection(it, workspace.account?.user_id, uploadEpoch, workspace.defaultUploadNodeId) }
    internal fun ensureAttachmentSession(onReady: () -> Unit) {
        attachmentPickerTarget = captureUploadSelection() ?: return
        onReady()
    }
    internal fun changeUploadTarget(id: String) {
        val client = hosts
        if (client != null && client.sync.current == null) return
        val special = if (preview) id == CLOUD_UPLOAD_TARGET else id.isEmpty()
        if (!special && workspace.nodes.none { it.node_id == id && it.isUploadComputer }) return
        val repo = repository ?: return
        val account = workspace.account?.user_id
        uploadPreferenceError = null
        launchAction(onFailure = {
            uploadPreferenceError = t("无法更新保存位置，请重试。", "Could not update the save location. Try again.")
        }) {
            val value = repo.updateUploadTarget(id)
            if (repository === repo && workspace.account?.user_id == account) workspace = workspace.copy(defaultUploadNodeId = value)
        }
    }

    internal fun addAttachments(uris: List<Uri>, picked: UploadSelection? = captureUploadSelection(),
                                imageOnly: Boolean = false) = launchAction {
        picked ?: return@launchAction
        val repo = repository ?: return@launchAction
        val target = picked.selection
        val session = target.conversation
        val context = getApplication<Application>()
        fun current() = repository === repo && picked.account == workspace.account?.user_id &&
            picked.epoch == uploadEpoch && selection == target &&
            (sessionDraft(target) != null || book.sessions.any { it.id == session && it.botId == target.bot && it.closedAt.isEmpty() })
        fun fail(message: String) { if (current()) uploadErrors = uploadErrors + (session to message) }
        try {
            if (uris.isEmpty() || !current() || sessionDraft(target) != null && outbox.has(target.conversation)) return@launchAction
            uploadingSessions = uploadingSessions + session
            uploadErrors = uploadErrors - session
            var shell: Conversation? = null
            for (uri in uris.take(MAX_CHAT_ATTACHMENTS + MAX_CHAT_DEVICE_FILES + 1)) {
                if (!current()) break
                val file = try { inspectAttachments(context, listOf(uri)).single() }
                catch (e: CancellationException) { throw e }
                catch (_: Exception) {
                    fail(t("无法读取所选文件，请重新选择。", "Could not read the selected file. Choose it again."))
                    continue
                }
                if (!validUploadName(file.filename)) {
                    fail(t("请缩短文件名或移除特殊字符。", "Shorten the file name or remove special characters."))
                    continue
                }
                val image = try {
                    withContext(Dispatchers.IO) {
                        requireNotNull(context.contentResolver.openInputStream(file.uri)).use { stream ->
                            val bytes = ByteArray(12)
                            var length = 0
                            while (length < bytes.size) {
                                val count = stream.read(bytes, length, bytes.size - length)
                                if (count <= 0) break
                                length += count
                            }
                            isChatImage(bytes.copyOf(length))
                        }
                    }
                } catch (e: CancellationException) { throw e }
                catch (_: Exception) {
                    fail(t("无法读取所选文件，请重新选择。", "Could not read the selected file. Choose it again."))
                    continue
                }
                if (imageOnly && !image) {
                    fail(t("请选择 PNG、JPEG、WebP 或 GIF 图片。", "Choose a PNG, JPEG, WebP, or GIF image."))
                    continue
                }
                val cloud = preview && picked.nodeId == CLOUD_UPLOAD_TARGET
                val computer = workspace.nodes.find { it.node_id == picked.nodeId && it.isUploadComputer }
                if (!image && !cloud && computer?.online != true) {
                    fail(if (computer == null) t("接收设备不可用，无法上传文件。", "The receiving computer is unavailable.")
                        else t("${computer.displayName} 已离线，无法上传文件。", "${computer.displayName} is offline. Could not upload the file."))
                    continue
                }
                val existing = drafts(session)
                if (image && existing.count { it.attachment != null } >= MAX_CHAT_ATTACHMENTS ||
                    !image && existing.count { it.deviceFile != null } >= MAX_CHAT_DEVICE_FILES) {
                    fail(if (image) t("每条消息最多添加 5 张图片。", "Add up to 5 images per message.")
                        else t("每条消息最多添加 10 个文件。", "Add up to 10 files per message."))
                    continue
                }
                if (!current()) break
                setDrafts(session, existing + AttachmentDraft(file.localId, file.filename, file.size, sourceUri = file.uri.takeIf { image }))
                try {
                    val completed = if (image || cloud) {
                        val bytes = readAttachment(context, file.uri)
                        require(isChatImage(bytes) == image) { "The selected file changed" }
                        if (image && existing.mapNotNull { it.attachment }.filter { it.kind == "image" }.sumOf { it.size_bytes } +
                            bytes.size > MAX_CHAT_IMAGE_BYTES) throw attachmentLimit("CHAT_IMAGE_SIZE_EXCEEDED")
                        if (!current() || file.localId in cancelledUploads) continue
                        if (shell == null) sessionDraft(target)?.let { local ->
                            newSessionDrafts = newSessionDrafts.put(local.copy(shellCreated = true))
                            shell = repo.createConversation(target.bot, session)
                            sessionDraft(target)?.let { newSessionDrafts = newSessionDrafts.put(it.copy(shellReady = true)) }
                        }
                        if (!current() || file.localId in cancelledUploads) continue
                        if (image) {
                            val uploaded = repo.uploadAttachment(target.bot, session, file.filename, file.mime, bytes, file.localId)
                            if (!current() || file.localId in cancelledUploads) {
                                runCatching { repo.deleteAttachment(uploaded.id) }
                                continue
                            }
                            if (shell != null && book.sessions.none { it.id == session }) {
                                val used = requireNotNull(shell).copy(draft_attachments = listOf(uploaded))
                                book = book.copy(sessions = book.sessions + used)
                                promoteDraft(used)
                            }
                            AttachmentDraft(file.localId, uploaded.filename, uploaded.size_bytes, uploaded, uploading = false)
                        } else {
                            val ref = repo.uploadCloudFile(target.bot, session, file, bytes, preview = preview)
                            AttachmentDraft(file.localId, ref.name, ref.size_bytes, uploading = false, deviceFile = ref)
                        }
                    } else {
                        val node = requireNotNull(computer)
                        val ref = if (preview) {
                            val size = withContext(Dispatchers.IO) {
                                requireNotNull(context.contentResolver.openInputStream(file.uri)).use { stream ->
                                    val buffer = ByteArray(CHUNK_SIZE)
                                    var total = 0L
                                    while (true) {
                                        currentCoroutineContext().ensureActive()
                                        val count = stream.read(buffer)
                                        if (count < 0) break
                                        total += count
                                    }
                                    total
                                }
                            }
                            requireNotNull(previewChatEndpoint).receiveDeviceFile(node, file.filename, size)
                        } else coroutineScope {
                            val job = async { requireNotNull(nodeOperations).sendChatFile(node, file) }
                            outgoingChatTransfers[file.localId] = job
                            try { job.await() } finally { outgoingChatTransfers.remove(file.localId) }
                        }
                        AttachmentDraft(file.localId, ref.name, ref.size_bytes, uploading = false, deviceFile = ref)
                    }
                    if (current() && file.localId !in cancelledUploads) setDrafts(session, drafts(session).map {
                        if (it.localId == file.localId) completed else it
                    }.distinctBy { it.deviceFile?.key ?: it.localId })
                } catch (e: CancellationException) { currentCoroutineContext().ensureActive() }
                catch (e: SessionExpired) { throw e }
                catch (e: Exception) {
                    fail(when {
                        image -> errorText(e)
                        cloud -> cloudUploadError(e, display.english())
                        else -> t("上传到 ${computer?.displayName} 失败，请检查网络和磁盘空间。",
                            "Upload to ${computer?.displayName} failed. Check the connection and disk space.")
                    })
                } finally {
                    cancelledUploads.remove(file.localId)
                    if (repository === repo) setDrafts(session, drafts(session).filterNot { it.localId == file.localId && it.uploading })
                }
            }
            if (repository === repo && preview) syncWorkspace(repo)
        } catch (e: CancellationException) { throw e }
        catch (e: SessionExpired) { throw e }
        catch (_: Exception) { fail(t("无法读取所选文件，请重新选择。", "Could not read the selected files. Choose them again.")) }
        finally {
            uploadingSessions = uploadingSessions - session
            // Only remove the app's temporary camera capture, not a user-selected file.
            uris.filter { it.authority == context.packageName + ".attachments" &&
                it.lastPathSegment?.matches(Regex("photo-[A-Za-z0-9_-]+\\.jpg")) == true }.forEach {
                val file = File(storage.attachments, "camera/${it.lastPathSegment}")
                val ownUri = androidx.core.content.FileProvider.getUriForFile(context, context.packageName + ".attachments", file)
                if (it == ownUri) file.delete()
            }
        }
    }
    fun cancelAttachment(localId: String) {
        if (!canCancelAttachment(localId)) return
        val (sessionId, entry) = attachmentDrafts.entries.firstNotNullOfOrNull { (session, entries) ->
            entries.firstOrNull { it.localId == localId }?.let { session to it }
        } ?: return
        if (entry.uploading) {
            cancelledUploads.add(localId)
            outgoingChatTransfers[localId]?.let {
                it.cancel()
                uploadErrors = uploadErrors + (sessionId to t("已取消文件上传。", "File upload canceled."))
            }
            setDrafts(sessionId, drafts(sessionId).filterNot { it.localId == localId })
            return
        }
        val attachment = entry.attachment
        if (attachment == null) {
            sessionDraft(Selection(selection.bot, sessionId))?.let { newSessionDrafts = newSessionDrafts.put(it.copy(clientMessageId = newDraftSessionId())) }
            setDrafts(sessionId, drafts(sessionId).filterNot { it.localId == localId })
            return
        }
        val repo = repository ?: return
        if (localId in deletingAttachments) return
        val startedInScene = sceneGeneration
        deletingAttachments = deletingAttachments + localId
        viewModelScope.launch {
            try {
                try { repo.deleteAttachment(attachment.id) }
                catch (e: ApiFailure) { if (e.status != 404) throw e }
                if (repository === repo) {
                    removeDraftReference(attachment.id)
                    if (busy) invalidations.request() else syncWorkspace(repo)
                }
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                if (repository === repo) {
                    if (busy) invalidations.request() else runCatching { syncWorkspace(repo) }
                    if (!suppressMobileError(e, foreground && sceneGeneration == startedInScene)) error = e
                }
            }
            finally { deletingAttachments = deletingAttachments - localId }
        }
    }
    private fun attachmentSession(attachment: Attachment): String? =
        book.sessions.firstOrNull { session -> session.messages.any { message -> message.attachments.any { it.id == attachment.id } } }?.id
            ?: outbox.rows.firstOrNull { turn -> turn.attachments.any { it.id == attachment.id } }?.id
            ?: attachmentDrafts.entries.firstOrNull { (_, entries) -> entries.any { it.attachment?.id == attachment.id } }?.key
    suspend fun attachmentBytes(attachment: Attachment): ByteArray? {
        if (attachment.deleting) return null
        val repo = repository ?: return null
        val session = attachmentSession(attachment) ?: return null
        return try {
            val bytes = repo.attachmentContent(attachment)
            bytes.takeIf { repository === repo && attachmentSession(attachment) == session && it.size.toLong() == attachment.size_bytes }
        } catch (e: CancellationException) { throw e }
        catch (_: Exception) { null }
    }
    suspend fun downloadAttachment(attachment: Attachment): File? {
        val account = workspace.account ?: return null
        val repo = repository ?: return null
        val session = attachmentSession(attachment) ?: return null
        val origin = gateway.canonical
        val bytes = attachmentBytes(attachment) ?: return null
        if (repository !== repo || attachmentSession(attachment) != session) return null
        val file = withContext(Dispatchers.IO) { draftStore.write(origin, account.subject, session, attachment, bytes) }
        return if (repository === repo && attachmentSession(attachment) == session) file
            else { file.delete(); null }
    }

    // Each submission has its own request lifetime. A synchronous first reply may
    // remain outstanding after the server has accepted multiple later messages.
    private fun launchChat(target: Selection, action: suspend (Repository, String) -> Unit) {
        val repo = repository ?: return
        val startedInScene = sceneGeneration
        val jobKey = UUID.randomUUID().toString()
        val job = viewModelScope.launch(start = kotlinx.coroutines.CoroutineStart.LAZY) {
            try {
                val sessionId = target.conversation
                avatarSends[jobKey]?.let { avatarSends[jobKey] = it.copy(target = Selection(target.bot, sessionId)) }
                action(repo, sessionId)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (repository === repo) {
                    if (e is SessionExpired) resetWorkspace()
                    if (!suppressMobileError(e, foreground && sceneGeneration == startedInScene)) error = e
                }
            } finally {
                if (repository === repo) {
                    chatJobs.remove(jobKey)
                    avatarSends.remove(jobKey)
                }
            }
        }
        chatJobs[jobKey] = job
        avatarSends[jobKey] = AvatarSend(target, android.os.SystemClock.elapsedRealtime())
        job.start()
    }

    private suspend fun refreshChatMutation(repo: Repository, sessionId: String) {
        pendingSessionIds = pendingSessionIds + sessionId
        try { syncWorkspace(repo) }
        catch (e: CancellationException) { throw e }
        catch (e: Exception) { invalidations.request(); throw e }
    }

    private suspend fun mergeChatReceipt(repo: Repository, turn: LocalSend, reply: JsonObject) = snapshotLock.withLock {
        if (repository !== repo || !outbox.owns(turn)) return@withLock
        val id = turn.id
        val message = reply.obj("message")?.let(Message::from)
        val projection = reply.obj("session")?.let(Conversation::from)
        check(reply.str("session_id") == id)
        check(projection == null || projection.id == id && projection.botId == turn.target.bot)
        val current = book.sessions.firstOrNull { it.id == id && it.botId == turn.target.bot }
        if (message == null) {
            check(turn.canvas == null)
            // Legacy synchronous responses require a history read for real IDs.
            check(current != null && (reply.has("text") || reply.has("messages") || reply.str("message_id").isNotBlank()))
            outbox = outbox.finish(turn)
            return@withLock
        }
        check(message.role == "user" && message.id.isNotBlank() &&
            message.quote?.message_id == turn.reply?.id &&
            (message.clientMessageId == null || message.clientMessageId == turn.key) &&
            reply.str("message_id").let { it.isEmpty() || it == message.id })
        val base = current ?: checkNotNull(sessionDraft(turn.target)?.let { projection ?: it.render() })
        check(turn.admit(message))
        val liveTurn = liveChatStreams.entries[id]?.takeUnless { it.ended }?.stream?.turnId
        val summary = projection?.takeUnless { current != null && current.updatedAt > it.updatedAt } ?: base
        val known = base.messages.any { it.id == message.id || it.role == "user" && it.clientMessageId == turn.key }
        val stale = projection != null && base.updatedAt > projection.updatedAt
        val used = if (known || stale && message.status == "queued") base else base.copy(
            runtimeActivity = summary.runtimeActivity,
            messages = base.messages + message,
            activeTurnId = liveTurn ?: summary.activeTurnId,
            status = if (liveTurn != null) "running" else summary.status,
            title = summary.title.ifBlank { base.title },
            lastMessageAt = summary.lastMessageAt.ifBlank { base.lastMessageAt },
            draft_attachments = base.draft_attachments.filterNot { it.id in turn.attachments.map(Attachment::id) })
        book = book.copy(sessions = if (current == null) book.sessions + used else book.sessions.map { if (it.id == id) used else it })
        promoteDraft(used)
        updateSessionShelf(sessionShelf.reconcile(book.sessions))
        outbox = outbox.finish(turn)
    }

    private fun acceptReply(turn: LocalSend) {
        if (replyDrafts[turn.id] == turn.reply && textRevisions[turn.id] == turn.revision) {
            replyDrafts.remove(turn.id)
            realTextDrafts = turn.submission.clear(realTextDrafts)
        }
        if (turn.slots.isNotEmpty()) setDrafts(turn.id, drafts(turn.id) - turn.slots.toSet())
    }

    private fun currentReply(id: String, reply: ReplyTarget): Boolean {
        val row = book.sessions.find { it.id == id }
        if (reply.valid && row != null && reply.source(row) != null) return true
        requestWorkspaceSync(refreshProjects = true, sessionIds = setOf(id))
        showOperationToast("引用已失效，请重新选择。", "Reply unavailable. Select a message again.", error = true)
        return false
    }

    fun send(input: String, execute: Boolean, agent: Agent? = null, interrupt: Boolean = false, queue: Boolean = false) {
        if (repository == null || !canSubmitChat(selection.bot)) return
        val target = selection
        val id = target.conversation
        val first = sessionDraft(target)
        val slots = drafts(id).toList()
        val reply = replyDrafts[id]
        if (reply != null) {
            if (!currentReply(id, reply)) return
            if (execute) {
                showOperationToast("引用消息时不能执行操作。", "Actions cannot run in a reply.", error = true)
                return
            }
            if (reply.question && (slots.isNotEmpty() || agent != null || input.isBlank())) {
                showOperationToast("回答仅支持文字，请先移除附件。", "Answers must be text only. Remove attachments first.", error = true)
                return
            }
            outbox.rows.find { it.target == target && it.reply == reply && it.text == input && it.slots == slots }?.let {
                if (it.failed) retrySend(it.key)
                return
            }
        }
        if (first != null && (outbox.has(id) || first.preparingAttachments || interrupt)) return
        if (first == null && book.sessions.none { it.id == id && it.botId == target.bot && it.closedAt.isEmpty() && it.deletingAt.isEmpty() }) return
        if (!canSendAttachments(id) || target.bot.isBlank() || execute && slots.isNotEmpty() ||
            input.isBlank() && slots.isEmpty()) return
        val plain = LocalSend(draftAccountScope, target, input, slots, execute, agent, interrupt && reply?.question != true,
            first, textRevisions[id], reply = reply, explicitQueue = queue && reply?.question != true)
        val turn = try {
            canvasFor(id)?.let { it.state.prepare(plain, it::drain) } ?: plain
        } catch (_: Exception) {
            showOperationToast("作品状态未确认，请重试。", "Could not confirm the artifact state. Try again.", error = true)
            return
        }
        outbox = outbox.begin(turn)
        if (reply != null) {
            deliver(turn)
            return
        }
        if (first != null) {
            newSessionDrafts = newSessionDrafts.put(first.copy(submitting = true, clientMessageId = newDraftSessionId(),
                text = first.text.takeUnless { it == input }.orEmpty()))
        } else if (realTextDrafts[id] == input) realTextDrafts = turn.submission.clear(realTextDrafts)
        setDrafts(id, emptyList())
        deliver(turn)
    }

    internal fun discardSend(key: String) {
        outbox = outbox.discard(key)
    }

    internal fun canSubmitChat(bot: String) = preview || hosts?.sync?.current?.canChat(bot) == true

    internal fun retrySend(key: String) {
        val (next, turn) = outbox.retry(key) ?: return
        if (!canSubmitChat(turn.target.bot) || repository == null || turn.account != draftAccountScope || selection != turn.target ||
            workspace.bots.none { it.id == turn.target.bot && it.deletingAt.isEmpty() }) return
        val row = book.sessions.find { it.id == turn.id && it.botId == turn.target.bot }
            ?: sessionDraft(turn.target)?.render() ?: return
        if (row.closedAt.isNotEmpty() || row.deletingAt.isNotEmpty() || turn.matches(row)) return
        if (!toolNetworkAvailable) {
            showOperationToast("网络未连接，请联网后重发。", "You’re offline. Reconnect before resending.", error = true)
            return
        }
        if (turn.reply != null && !currentReply(turn.id, turn.reply)) return
        outbox = next
        sessionDraft(turn.target)?.let { newSessionDrafts = newSessionDrafts.put(it.copy(submitting = true)) }
        deliver(turn)
    }

    private fun rejectSend(turn: LocalSend) {
        turn.canvas?.discard(turn)
        outbox = outbox.finish(turn)
        val draft = sessionDraft(turn.target)
        val text = draft?.text?.ifEmpty { turn.text }.orEmpty()
        val slots = (drafts(turn.id) + turn.slots).distinctBy { it.attachment?.id ?: it.deviceFile?.key ?: it.localId }
        if (draft != null) newSessionDrafts = newSessionDrafts.put(draft.copy(text = text, submitting = false))
        else realTextDrafts = turn.submission.restore(realTextDrafts, textRevisions[turn.id])
        setDrafts(turn.id, slots)
    }

    private fun deliver(turn: LocalSend) = launchChat(turn.target) { repo, id ->
        if (!outbox.owns(turn)) return@launchChat
        if (!toolNetworkAvailable) {
            outbox = outbox.fail(turn, LocalSend.Failure.Offline)
            sessionDraft(turn.target)?.let { newSessionDrafts = newSessionDrafts.put(it.copy(submitting = false)) }
            return@launchChat
        }
        try {
            val reply = kotlinx.coroutines.withTimeout(15_000) { turn.post(repo) }
            if (!outbox.owns(turn) || repository !== repo) return@launchChat
            mergeChatReceipt(repo, turn, reply)
            if (turn.reply != null && repository === repo) acceptReply(turn)
        } catch (e: Exception) {
            // A canceled call is ambiguous; a canceled owner must not touch another account.
            currentCoroutineContext().ensureActive()
            if (repository !== repo || !outbox.owns(turn)) return@launchChat
            val failure = e as? ApiFailure
            val code = failure?.chatCode
            val saved = failure?.body?.takeIf { it.str("session_id") == id }?.str("message_id").orEmpty()
            val hostOffline = failure?.status == 409 && code == "PAI_HOST_OFFLINE"
            val uncertain = uncertainAdmission(e) || turn.canvas != null && saved.isNotBlank()
            if (uncertain || saved.isNotBlank() || failure?.status == 409 && !hostOffline) {
                try {
                    kotlinx.coroutines.withTimeout(5_000) {
                        val hit = if (uncertain && saved.isBlank()) try {
                            repo.findAdmission(turn)
                        } catch (_: Exception) { currentCoroutineContext().ensureActive(); null } else null
                        if (repository !== repo || !outbox.owns(turn)) return@withTimeout
                        if (hit != null) {
                            mergeChatReceipt(repo, turn, json("session_id" to id, "message" to hit))
                            if (turn.reply != null && repository === repo) acceptReply(turn)
                            requestWorkspaceSync(sessionIds = setOf(id), refreshProjects = turn.reply != null)
                        } else syncWorkspace(repo, requestedSessions = setOf(id), forceProjects = turn.reply != null, background = true)
                    }
                } catch (_: Exception) { currentCoroutineContext().ensureActive() }
                if (repository !== repo || !outbox.owns(turn)) return@launchChat
            }
            if (saved.isNotBlank() && turn.canvas == null) {
                // A persisted input belongs to the assistant retry path even if the read failed.
                val base = book.sessions.firstOrNull { it.id == id && it.botId == turn.target.bot } ?: sessionDraft(turn.target)?.render()
                if (base != null && base.messages.none { it.id == saved }) {
                    val sent = turn.bubble.copy(id = saved, status = "sent", quote = turn.reply?.let { MessageQuote(it.id) })
                    val used = base.copy(messages = base.messages + sent)
                    book = book.copy(sessions = book.sessions.filterNot { it.id == id } + used)
                    promoteDraft(used)
                }
                if (turn.reply != null) acceptReply(turn)
                outbox = outbox.finish(turn)
                requestWorkspaceSync(sessionIds = setOf(id))
                return@launchChat
            }
            if (hostOffline || uncertain) {
                outbox = outbox.fail(turn, if (hostOffline) LocalSend.Failure.HostOffline else LocalSend.Failure.Unconfirmed)
                sessionDraft(turn.target)?.let { newSessionDrafts = newSessionDrafts.put(it.copy(submitting = false)) }
                return@launchChat
            }
            if (turn.reply == null) rejectSend(turn) else outbox = outbox.finish(turn)
            if (preview && code == CloudCode.SetupRequired.wire) refreshCloudWorkspace()
            else if (failure?.status == 409) {
                val hint = deviceFailureHint(code.orEmpty())
                    ?: ("消息未发送，请核对会话和内容。" to "Message not sent. Check the conversation and content.")
                showOperationToast(hint.first, hint.second, error = true)
                return@launchChat
            }
            throw e
        }
        if (repository === repo) requestWorkspaceSync(refreshProjects = turn.reply != null, sessionIds = setOf(id))
    }

    private fun chatControl(sessionId: String, key: String, action: suspend (Repository) -> Unit) {
        val repo = repository ?: return
        if (key in chatControlsInFlight) return
        val startedInScene = sceneGeneration
        chatControlsInFlight = chatControlsInFlight + key
        viewModelScope.launch {
            try {
                action(repo)
                refreshChatMutation(repo, sessionId)
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                if (repository === repo) {
                    if (e is SessionExpired) resetWorkspace()
                    else {
                        runCatching { refreshChatMutation(repo, sessionId) }
                        // A 409 means the queue item was already claimed.
                        if ((e as? ApiFailure)?.status != 409 &&
                            !suppressMobileError(e, foreground && sceneGeneration == startedInScene)) error = e
                    }
                }
            } finally {
                if (repository === repo) chatControlsInFlight = chatControlsInFlight - key
            }
        }
    }

    private fun receiveRuntimeActivity(event: WorkspaceEvent) {
        val activity = event.runtimeActivity ?: return
        book = book.copy(sessions = book.sessions.map {
            if (it.id == event.resourceId) it.copy(runtimeActivity = activity) else it
        })
    }

    // The server returns a summary, not a transcript. Preserve history while
    // the targeted read installs interrupted text, and fence a newer turn.
    private suspend fun mergeStop(repo: Repository, observed: Conversation, summary: Conversation, all: Boolean) =
        snapshotLock.withLock {
            val id = observed.id
            if (repository !== repo || summary.id != id || observed.botId != summary.botId) return@withLock
            val current = book.sessions.firstOrNull { it.id == id } ?: return@withLock
            val live = liveChatStreams.entries[id]?.takeUnless { it.ended }?.stream?.turnId
            if (live != null && live != observed.activeTurnId) return@withLock
            if (current.activeTurnId != null && current.activeTurnId != observed.activeTurnId) return@withLock
            if (runCatching { java.time.Instant.parse(current.updatedAt) > java.time.Instant.parse(summary.updatedAt) }
                    .getOrDefault(false)) return@withLock
            if (summary.activeTurnId == null) liveChatStreams = liveChatStreams.retire(id)
            val stopped = all && summary.runtimeActivity?.running == false
            val messages = summary.messages.ifEmpty {
                current.messages.filterNot { stopped && it.role == "user" && it.status == "queued" }
            }
            book = book.copy(sessions = book.sessions.map {
                if (it.id == id) summary.copy(messages = messages, beforeCursor = it.beforeCursor).mergeResources(it) else it
            })
        }

    fun stopAll(sessionId: String) {
        val observed = book.sessions.firstOrNull { it.id == sessionId } ?: return
        if (observed.runtimeActivity?.running != true && observed.backgroundWork(workspace).isEmpty()) return
        chatControl(sessionId, "all:$sessionId") { repo ->
            mergeStop(repo, observed, repo.stopAll(sessionId), all = true)
        }
    }

    fun stopChat(sessionId: String, turnId: String) {
        val observed = book.sessions.firstOrNull { it.id == sessionId } ?: return
        if (turnId.isBlank() || (observed.activeTurnId != turnId && liveChatStreams.activeTurns[sessionId] != turnId)) return
        chatControl(sessionId, "stop:$turnId") { repo ->
            val summary = repo.stopChat(sessionId, turnId).obj("session") ?: return@chatControl
            mergeStop(repo, observed, Conversation.from(summary), all = false)
        }
    }
    fun cancelQueuedMessage(sessionId: String, messageId: String) =
        chatControl(sessionId, messageId) { repo -> repo.cancelQueuedMessage(sessionId, messageId) }
    fun interruptQueuedMessage(sessionId: String, messageId: String) =
        chatControl(sessionId, messageId) { repo -> repo.interruptQueuedMessage(sessionId, messageId) }

    fun retryMessage(sessionId: String, messageId: String) = chatControl(sessionId, messageId) { repo ->
        if (book.sessions.find { it.id == sessionId }?.messages?.any { it.id == messageId && it.allowsRetry } == true)
            repo.retryMessage(sessionId, messageId)
    }
    override fun onCleared() {
        hosts?.sync?.close()
        deviceTools.detach()
        nodeOperations?.close()
        previewChatEndpoint?.disableLiveChat()
        stopRealtime()
        authJob?.cancel()
        super.onCleared()
    }
}
