package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject

import android.app.Application
import android.content.ActivityNotFoundException
import android.content.Intent
import android.os.Build
import android.os.SystemClock
import android.net.Uri
import java.io.File
import java.io.IOException
import java.util.UUID
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableIntStateOf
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
enum class Page { Bots, Tasks, Skills, Mcp, Nodes, Search, Notifications, Me, Privacy, Schedules }
data class ActionCompletion(val id: Long, val failure: Throwable?)

internal fun deviceFailureHint(reason: String): Pair<String, String>? = when (reason.trimEnd('。').uppercase()) {
    "CHAT_ENGINE_UNAVAILABLE", "SESSION_ENGINE_UNAVAILABLE", "HOST_AGENT_UNAVAILABLE", "CLOUD_AGENT_SETUP_REQUIRED",
    "当前平台默认对话智能体暂不可用，请稍后重试或联系管理员" ->
        "对话智能体暂不可用，请在派派所在的设备上登录并启用支持对话的智能体。" to
            "Chat is unavailable. Sign in to a chat-capable agent on this Pai’s device and enable it."
    "CLI_AUTH_REQUIRED" -> "请在设备上重新登录智能体。" to "Sign in to the agent again on the device."
    "CLI_NOT_FOUND" -> "智能体无法启动，请在设备上检查是否已启用。" to "The agent couldn’t start. Check that it’s enabled on the device."
    "HOST_MODEL_UNAVAILABLE", "CLI_MODEL_UNAVAILABLE" ->
        "当前模型不可用，请在派派信息中重新选择对话模型。" to "This model is unavailable. Choose a chat model in Pai details."
    "CLI_QUOTA_EXHAUSTED" -> "当前模型额度不足，请检查智能体账号额度。" to "Check the model quota for your agent account."
    "云端模型不可用，请选择其他模型或联系管理员", "云端智能体登录已失效或未就绪，请重新登录后再试",
    "云端智能体未安装或无法启动，请切换智能体或联系管理员", "当前模型不可用，请在云端模型设置中切换模型",
    "当前模型额度不足，请切换模型或联系管理员", "当前模型额度不足，请检查账号额度或切换模型" ->
        "请检查设备上的智能体。" to "Check the agent on the device."
    "TURN_CHANGED" -> "当前轮次已变化，请确认后重试。" to "The active turn changed. Check the chat and try again."
    "TOPIC_ARCHIVED" -> "话题已归档，请先恢复话题。" to "This topic is archived. Restore it first."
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

internal fun taskErrorText(e: Throwable, english: Boolean): String {
    fun t(zh: String, en: String) = if (english) en else zh
    if (e is ApiFailure) {
        when (e.status) {
            409 -> return t("任务已变化，请刷新后重试。", "The task changed. Refresh and try again.")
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

internal fun reopenTaskErrorText(e: Throwable, english: Boolean): String {
    fun t(zh: String, en: String) = if (english) en else zh
    if (e is ApiFailure) {
        when (e.status) {
            401 -> return t("请重新登录后再试。", "Sign in again and retry.")
            403 -> return t("没有权限重新打开此任务。", "You do not have permission to reopen this task.")
            404 -> return taskErrorText(e, english)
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
    if (path == "/oauth2/authorize" && e.body.str("error") == "browser_unavailable")
        return t("无法打开浏览器，请检查浏览器设置。", "Can’t open a browser. Check your browser settings.")
    if (path.startsWith("/oauth2/providers/"))
        return t("第三方登录未完成，请稍后重试。", "Sign-in wasn’t completed. Try again later.")
    if (path == "/login/activate") return when {
        e.status == 429 && e.retryAfter > 0 ->
            t("尝试次数过多，请 ${e.retryAfter} 秒后再试。", "Too many attempts. Try again in ${e.retryAfter}s.")
        e.status == 429 -> t("尝试次数过多，请稍后再试。", "Too many attempts. Try again later.")
        e.body.str("error") == "invalid_invite_code" ->
            t("邀请码无效或已用完，请换一个重试。", "This invite code is invalid or used up. Try another code.")
        e.body.str("error") == "invalid_invite_ticket" ->
            t("登录验证已过期，请重新登录。", "Verification expired. Please sign in again.")
        e.body.str("error") == "registration_mode_changed" ->
            t("注册方式已变更，请重新登录。", "Registration settings changed. Please sign in again.")
        else -> t("注册暂时失败，请稍后重试。", "Registration failed. Try again later.")
    }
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

internal interface AppObserver {
    enum class Event { Connected, Disconnected, Conflict, Failure, Unconfirmed }
    fun event(value: Event)
    fun stream(model: AppModel, type: String, previous: LiveChatStreams.Entry?, next: LiveChatStreams.Entry?)
    fun workspace(old: Workspace, next: Workspace, known: Map<String, Conversation>, sessions: List<Conversation>)
    @androidx.compose.runtime.Composable fun Monitor(model: AppModel, window: android.view.Window)
    @androidx.compose.runtime.Composable fun PrivacySettings(model: AppModel)
}

class AppModel internal constructor(application: Application, val gateway: Gateway,
                                    transport: Transport = HttpTransport(gateway),
                                    private val hostExtensions: HostExtensions? = null,
                                    val seatSubscription: SeatSubscription? = AppEdition.subscription) : AndroidViewModel(application) {
    // The production ViewModel always uses the official gateway. Tests can inject a fixture in code.
    constructor(application: Application) : this(application, Gateway())
    internal var clipboard: AppClipboard = SystemClipboard(application)
    internal val storage = AppStorage.current(application)
    private val settings = storage.settings()
    init {
        // Discard obsolete opened-file copies without touching camera/upload drafts.
        storage.attachments.listFiles()?.filter { it.isDirectory && it.name.matches(Regex("[a-f0-9]{64}")) }
            ?.forEach { it.deleteRecursively() }
        storage.draftPreferences().edit().clear().apply()
    }
    var messageSize by mutableIntStateOf(settings.getInt("messageSize", 100))
        private set
    fun changeMessageSize(size: Int) {
        messageSize = size
        settings.edit().putInt("messageSize", size).apply()
    }
    private val store = SecureSession(storage)
    var display by mutableStateOf(DisplaySettings(
        runCatching { Language.valueOf(settings.getString("language", "system")!!) }.getOrDefault(Language.system),
        runCatching { Appearance.valueOf(settings.getString("appearance", "system")!!) }.getOrDefault(Appearance.system)))
        private set
    internal var seatLogin by mutableStateOf<SeatLogin?>(null)
        private set
    private val auth = AuthClient(gateway, store, transport, tablet = application.resources.configuration.smallestScreenWidthDp >= 600) {
        when (display.language) {
            Language.zh -> "zh-CN"
            Language.en -> "en-US"
            Language.system -> Locale.getDefault().toLanguageTag()
        }
    }
    internal suspend fun seatSubscriptionRequest(path: String, method: String = "GET", body: JsonObject? = null): JsonElement {
        require(seatSubscriptionRequests.permitsSubscription(path, method))
        val login = seatLogin ?: throw CancellationException()
        return login.whilePending { auth.request(path, method, body) }
    }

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
    internal val accountSession: Any? get() = if (preview) previewAccount else hosts?.sync?.account
    internal var deletingAccount by mutableStateOf(false)
        private set
    internal suspend fun accountRequest(path: String, method: String = "GET", body: JsonObject? = null): JsonObject {
        suspend fun perform() = if (preview) previewAccount.request(path, method, body) else auth.accountRequest(path, method, body)
        return try {
            if (path == "/api/me/deletion" && method == "POST") withContext(NonCancellable) {
                val owner = accountSession
                if (owner == null || deletingAccount) throw CancellationException()
                deletingAccount = true
                try {
                    val result = perform()
                    if (result.str("status") == "deleted" && owner == accountSession) {
                        auth.clearSession()
                        resetWorkspace()
                    }
                    result
                } finally { deletingAccount = false }
            } else perform()
        } catch (e: SessionExpired) { resetWorkspace(); throw e }
    }
    private var repository: Repository? = null
    internal var hosts by mutableStateOf<HostClient?>(null)
        private set
    private var hostLogin = 0L

    internal fun finishGuide(client: HostClient, created: String? = null) {
        if (hosts !== client) return
        client.closeGuide(created)
        saveDismissal(client)
    }

    private fun saveDismissal(client: HostClient) {
        viewModelScope.launch {
            try { client.saveDismissal() }
            catch (e: CancellationException) { throw e }
            catch (e: SessionExpired) { if (hosts === client) resetWorkspace() }
            catch (_: Exception) {
                if (hosts === client) showOperationToast("暂未保存引导设置，将在重新连接时重试",
                    "Couldn’t save your choice. We’ll retry on reconnect.", error = true)
            }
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
        if (!available) {
            hosts?.sync?.connectionReady(false)
            liveChatStreams = liveChatStreams.pauseThinking(SystemClock.elapsedRealtime())
        } else if (!toolNetworkAvailable && hosts != null) reconnectRealtime()
        toolNetworkAvailable = available
        deviceTools.reconcile()
    }

    internal fun deviceToolsOnline(node: Node) = node.showsDeviceTools && node.online && (preview || toolNetworkAvailable && AppEdition.permitsTools(this, node))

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
        }, signedIn = { showOperationToast("GitHub 登录成功", "Signed in to GitHub") }))
    }
    internal val activeRepository get() = repository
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
            taskDetail = null
            notificationOpen = false
            globalSearchOpen = false
            searchConversation = null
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
    // Navigation and chats don't observe the sync cursor or device telemetry.
    internal val workspaceAccount by derivedStateOf(structuralEqualityPolicy()) { workspace.account }
    internal val workspaceBots by derivedStateOf(structuralEqualityPolicy()) { workspace.bots }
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
    private val canvases = mutableStateMapOf<String, CanvasHost>()
    internal var canvasWindow by mutableStateOf<CanvasWindow?>(null)
    private fun clearCanvases() {
        canvasWindow = null
        canvases.values.forEach { it.close() }
        canvases.clear()
    }

    internal fun canvasFor(id: String) = canvases[id]?.takeIf { it.current() }

    private fun prepareCanvas() {
        val id = viewedConversation
        val repo = repository ?: return
        val client = repo.canvas ?: return
        val account = workspace.account ?: return
        if (!workspace.canvasEnabled || account.user_id.isBlank() || account.subject.isBlank()) {
            clearCanvases()
            return
        }
        canvases.keys.toList().filter { it != id && !outbox.has(it) }.forEach { canvases.remove(it)?.close() }
        canvasWindow?.let { window ->
            val message = book.sessions.find { it.id == window.key.session }?.let(window.key::row)
            val item = message?.resource?.items?.lastOrNull()
            if ((id.isNotEmpty() && id != window.key.session) || message?.canvasEligible != true ||
                item?.version != window.key.version || item.canvas == null) canvasWindow = null
        }
        if (id.isBlank() || book.sessions.none { it.id == id }) return
        if (id !in canvases) {
            val state = CanvasSession(draftAccountScope, id, System::currentTimeMillis)
            canvases[id] = CanvasHost(viewModelScope, client, account.user_id, state, { key, hash ->
                canvasWindow?.takeIf { it.key == key }?.let { window ->
                    if (window.hash != null && window.hash != hash) canvasWindow = null
                    else window.hash = hash
                }
            }, media) {
                repository === repo && workspace.canvasEnabled && workspace.account?.user_id == account.user_id &&
                    draftAccountScope == state.account && viewedConversation == id && foreground && toolNetworkAvailable &&
                    client.expires > System.currentTimeMillis()
            }
        }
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
    internal var outbox by mutableStateOf(LocalChatTurns())
        private set
    internal fun localSends(row: Conversation) = outbox.visible(draftAccountScope, row)
    private fun forgetSends(id: String) {
        canvases.remove(id)?.close()
        if (canvasWindow?.key?.session == id) canvasWindow = null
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
        textRevisions[id] = (textRevisions[id] ?: 0) + 1
    }
    internal fun locateMessage(id: String) {
        searchMessageTarget = SearchMessageTarget(selection.conversation, id, ++searchTargetSequence)
    }
    private val textRevisions = mutableMapOf<String, Long>()
    internal fun composerText(target: Selection) = sessionDraft(target)?.text ?: realTextDrafts[target.conversation].orEmpty()
    // Preserve the existing Android saved-state behavior for *real* conversations
    // only. Draft IDs and their text never cross this boundary.
    internal fun exportRealComposerText(): List<String> = listOf(draftAccountScope, "v4") +
        realTextDrafts.filter { (id, text) -> text.isNotBlank() && book.sessions.any { it.id == id } }.flatMap { (id, text) ->
            listOf(id, text, book.sessions.first { it.id == id }.historyClearedThrough.toString())
        }
    internal fun importRealComposerText(saved: List<String>) {
        if (saved.firstOrNull() != draftAccountScope) return
        // Legacy v2 rows also carried a single intent key and content signature. Ignore both.
        val version = saved.getOrNull(1)
        val width = when (version) { "v4" -> 3; "v2" -> 4; else -> 2 }
        val restored = saved.drop(if (version in setOf("v2", "v3", "v4")) 2 else 1).chunked(width).filter { row ->
            row.size == width && row[1].isNotBlank() && row[0] !in textRevisions && book.sessions.any {
                it.id == row[0] && it.historyClearedThrough == (if (version == "v4") row[2].toLongOrNull() else 0L)
            }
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
    internal fun submitComposerText(target: Selection, text: String, observedTurn: String?, queue: Boolean = false) {
        if (selection != target || composerText(target) != text) return
        send(text, execute = false, observedTurn = observedTurn, queue = queue)
    }
    // Lists observe membership, not the text or client message ID of each edit.
    private val draftRows by derivedStateOf(structuralEqualityPolicy()) { newSessionDrafts.entries.mapValues { it.value.render() } }
    internal fun draftRow(target: Selection) = draftRows.values.find { it.id == target.conversation && it.botId == target.bot }
    internal val textDraftIds by derivedStateOf(structuralEqualityPolicy()) {
        realTextDrafts.filterValues { it.isNotBlank() }.keys +
            newSessionDrafts.entries.values.filter { it.text.isNotBlank() }.map { it.draftSessionId }
    }
    internal var topics by mutableStateOf(TopicDirectory(this))
        private set
    internal val sessionTabs get() = topics.visible(selection).withActiveDraft(draftRow(selection), selection)

    internal fun mergeTopics(rows: List<Conversation>, mutation: Boolean = false) {
        val changes = rows.associateBy { it.id }.toMutableMap()
        if (mutation) actionRevision++
        val updated = book.sessions.map { row ->
            val incoming = changes.remove(row.id)?.takeIf { it.botId == row.botId } ?: return@map row
            if (incoming.olderThan(row)) return@map row
            if (!row.sameHistory(incoming)) {
                forgetHistory(row.id)
                return@map incoming
            }
            if (mutation && row.messages.isEmpty() && incoming.messages.isNotEmpty()) return@map incoming
            row.copy(isMain = incoming.isMain, topicStatus = incoming.topicStatus,
                userId = incoming.userId, title = incoming.title, closedAt = incoming.closedAt)
        } + changes.values
        val selected = book.sessions.find { it.id == selection.conversation }
        book = book.copy(sessions = updated)
        bindMedia()
        if (updated.any { it.archivedSince(selected) }) selectBot(selection.bot)
        topics.reconcile(emptySet())
        if (selection.conversation.isBlank()) topics.main(selection.bot)?.let { updateSelection(Selection(it.botId, it.id)) }
        titleEditor?.let { if (it.current() == null) closeTitleEditor() }
    }

    internal fun settleProposal(main: Conversation, result: TopicCard.Split): Boolean {
        val current = book.sessions.singleOrNull { it.id == main.id && it.botId == main.botId && it.isMain == true } ?: return false
        val card = current.message(result.proposal)?.topicCard as? TopicCard.Split ?: return false
        if (card.status != "pending") return card.status == result.status && card.sessionId == result.sessionId
        actionRevision++
        book = book.copy(sessions = book.sessions.map { row ->
            if (row.id != current.id) row else row.updateCards {
                if (it.id == result.proposal) it.copy(topicCard = result) else it
            }
        })
        return true
    }

    internal suspend fun readProposal(repo: Repository, main: Conversation, id: String) {
        requestWorkspaceSync(sessionIds = setOf(main.id))
        val page = repo.conversationHistory(main.id, through = id)
        if (repo !== repository) return
        val card = page.messages.singleOrNull { it.id == id }?.topicCard as? TopicCard.Split ?: throw ApiFailure(404)
        if (card.status != "pending") settleProposal(main, card)
    }

    internal var titleEditor by mutableStateOf<SessionTitleEditor?>(null)
        private set

    internal fun canEditTitle(row: Conversation) = signedIn && row.isMain == false && row.topicStatus == "active" && row.hasTitleTarget(workspaceAccount?.user_id) &&
        workspaceBots.any { it.id == row.botId && it.deletingAt.isBlank() }

    internal fun editTitle(row: Conversation) {
        val repo = repository ?: return
        if (titleEditor != null) return
        val account = workspaceAccount ?: return
        fun current() = book.sessions.firstOrNull { it.id == row.id && it.botId == row.botId }?.takeIf {
            repository === repo && workspaceAccount?.user_id == account.user_id &&
                workspaceAccount?.subject == account.subject && canEditTitle(it)
        }
        titleEditor = SessionTitleEditor(current() ?: return, account.user_id, repo, viewModelScope, ::current) { saved ->
            fun rename(rows: List<Conversation>) = rows.map {
                if (it.id == saved.id && it.botId == saved.botId) it.copy(title = saved.title) else it
            }
            actionRevision++ // Discard any background snapshot that started before this receipt.
            book = book.copy(sessions = rename(book.sessions))
            workspace = workspace.copy(sessions = rename(workspace.sessions))
            topics.invalidate(saved.botId)
            titleEditor = null
        }
    }

    internal fun closeTitleEditor() {
        titleEditor?.close()
        titleEditor = null
    }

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
    internal fun memberShortcuts(bot: String) = topics.rows(bot, limit = 4)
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
    internal var searchConversation by mutableStateOf<Selection?>(null)
    internal var globalSearchOpen by mutableStateOf(false)
    internal var focusSearch = false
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
                    is SearchHit.TaskHit -> {
                        if (hit.id.isBlank()) throw ApiFailure(404)
                        val task = repo.tasks(status = "all", taskId = hit.id).tasks
                            .singleOrNull { it.id == hit.id && it.code == hit.code } ?: throw ApiFailure(404)
                        if (repository !== repo) throw CancellationException("Workspace changed")
                        taskDetail = task
                        return@withLock
                    }
                    else -> {
                        val botId = when (hit) { is SearchHit.MessageHit -> hit.botId; is SearchHit.SessionHit -> hit.botId; else -> error("group") }
                        val sessionId = when (hit) { is SearchHit.MessageHit -> hit.sessionId; is SearchHit.SessionHit -> hit.id; else -> error("group") }
                        val session = repo.memberSessions(botId).find { it.id == sessionId && it.botId == botId }
                            ?: throw ApiFailure(404)
                        val messageId = (hit as? SearchHit.MessageHit)?.id
                        val page = repo.conversationHistory(sessionId, through = messageId)
                        val member = workspace.bots.firstOrNull { it.id == botId && it.deletingAt.isEmpty() } ?: repo.searchMember(botId)
                        if (member.id != botId) throw ApiFailure(404)
                        if (repository !== repo) throw CancellationException("Workspace changed")
                        if (!allowConversation()) return@withLock
                        val previous = book.sessions.find { it.id == sessionId && it.botId == botId }?.takeIf {
                            session.sameHistory(it).also { same -> if (!same) forgetHistory(it.id) }
                        }
                        val source = if (session.olderThan(previous)) requireNotNull(previous) else session
                        val loaded = (if (messageId != null && (page.before.isNotEmpty() || page.after.isNotEmpty())) {
                            source.copy(messages = previous?.messages.orEmpty(), beforeCursor = previous?.beforeCursor,
                                draft_attachments = previous?.draft_attachments.orEmpty(),
                                window = MessageWindow(page.messages, page.before, page.after))
                        } else source.copy(messages = page.messages, draft_attachments = page.drafts,
                            beforeCursor = page.before, window = null)).mergeTopicState(previous).mergeResources(previous)
                        if (workspace.bots.none { it.id == botId }) workspace = workspace.copy(bots = workspace.bots + member)
                        workspace = workspace.copy(sessions = workspace.sessions.filterNot { it.id == sessionId } + loaded)
                        book = book.copy(sessions = book.sessions.filterNot { it.id == sessionId } + loaded)
                        bindMedia()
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
    internal val media = MediaStore(storage.media)
    private fun bindMedia() {
        val account = workspace.account ?: return
        media.bind("$draftAccountScope|${account.user_id}", book.sessions, workspace.nodes.filter { it.owned != false }.mapTo(mutableSetOf()) { it.node_id })
    }

    private fun forgetHistory(id: String) {
        historyRequests.remove(id)
        resourceJobs.filterKeys { it.first == id }.values.forEach { it.cancel() }
        liveChatStreams = liveChatStreams.retire(id)
        forgetSends(id)
        clearSessionAttachments(id)
        realTextDrafts = realTextDrafts - id
        textRevisions.remove(id)
        lastEditedHistory.values.removeAll { it == id }
        if (viewedConversation == id) { readingEarlier = false; searchMessageTarget = null }
    }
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
    private var taskTarget by mutableStateOf<Pair<Task, String?>?>(null)
    internal var taskDetail: Task?
        get() = taskTarget?.first
        set(value) { taskTarget = value?.let { it to null } }
    internal val detailActivityId get() = taskTarget?.second
    private var activePage by mutableStateOf(Page.Bots)
    var page: Page
        get() = activePage
        set(value) {
            if (value != activePage) {
                topics.navigation++
                topics.editor = null
                hosts?.sync?.cancelAcquisition()
                hosts?.waitingFor = null
                searchConversation = null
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
    var signedIn by mutableStateOf(false)
        private set
    var preview by mutableStateOf(false)
        private set
    val challengeIdentifier get() = auth.challengeIdentifier
    internal var invitePrefill by mutableStateOf("")
        private set
    internal val inviteExpiresAt get() = auth.inviteExpiresAt
    internal var inviteRetryAt by mutableLongStateOf(0L)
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
    internal var railMenu by mutableStateOf<Page?>(null)
    internal var notificationOpen: Boolean
        get() = railMenu == Page.Notifications
        set(value) { railMenu = if (value) Page.Notifications else null }
    internal var releaseTransport = auth.publicTransport
    internal var updateCheck by mutableStateOf(UpdateCheck.Idle)
    internal var updateJob: Job? = null
    internal var apkDownload by mutableStateOf(ApkDownload())
    internal var openingUpdate by mutableStateOf(false)
    internal var linkFailed by mutableStateOf(false)
    internal val updateRequired get() = auth.upgradeRequired.value || appUpdate?.forced == true
    internal var appUpdate by mutableStateOf<AppUpdate?>(null)
    internal var betaUpdates by mutableStateOf(settings.getBoolean("betaUpdates", false))
        private set
    internal fun changeBetaUpdates(enabled: Boolean) {
        if (updateRequired || apkDownload.busy || openingUpdate || enabled == betaUpdates) return
        settings.edit().putBoolean("betaUpdates", enabled).remove("dismissedUpdate").apply()
        clearUpdate()
        betaUpdates = enabled
        checkUpdate(manual = true)
    }
    internal fun dismissUpdate() {
        if (updateRequired || apkDownload.busy || openingUpdate) return
        val update = appUpdate ?: return
        settings.edit().putString("dismissedUpdate", update.id).apply()
        clearUpdate()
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
    internal fun showOperationToast(zh: String, en: String, error: Boolean = false, isCopy: Boolean = false,
                                    id: String = "local:${UUID.randomUUID()}") {
        notificationCenter = notificationCenter.showToast(ToastNotice(
            id, zh, en, "", "", if (error) 4800L else 3300L, error, isCopy = isCopy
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
    private var typingSession: String? = null
    private var typingUpdated = 0L
    internal fun composerTyping(session: String?) {
        val now = android.os.SystemClock.elapsedRealtime()
        if (session == typingSession && (session == null || now - typingUpdated < 2000)) return
        typingSession = session
        typingUpdated = now
        renewView()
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
                    viewingLatest(viewedConversation)) viewedConversation else ""
                try { stream.reportView(session, session == typingSession && android.os.SystemClock.elapsedRealtime() - typingUpdated < 4000) } catch (e: CancellationException) { throw e } catch (_: Exception) {}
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
    private var pendingDomains = emptySet<String>()
    private var pendingProfile = false
    private var pendingStreams = false
    private var pendingIdentity = false
    private var pendingSessionIds = emptySet<String>()
    private val pendingReads = mutableMapOf<String, Long>()
    private var readingEarlier = false
    private val historyRequests = mutableMapOf<String, Any>()
    private var sceneGeneration = 0
    internal var taskHistoryRevision by mutableStateOf(0L)
        private set
    internal var workspaceActionErrors by mutableStateOf(emptyMap<Pair<String, Long?>, String>())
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
        val thinkingSince = entry.thinkingSince
        val thinkingMillis = entry.stream.thinkingMillis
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
                    row.visible != entry.stream.text.isNotBlank() || row.showedBody != entry.showedBody ||
                    row.thinkingSince != entry.thinkingSince || row.thinkingMillis != entry.stream.thinkingMillis)
                    streamRows[id] = StreamRow(entry)
                else row.text = entry.stream.text
            }
            field = value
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
        if (node.isCloud && node.useCloudLabel)
            t(AppEdition.cloud, AppEdition.cloudEn) else node.displayName
    fun nodeDisplayName(id: String?, fallback: String? = null): String? =
        if (id == "cloud") t(AppEdition.cloud, AppEdition.cloudEn) else workspace.nodes.firstOrNull { it.node_id == id }?.let(::nodeDisplayName) ?: fallback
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
        is IntegrityFailure -> t("文件 SHA-256 校验失败，请重试。", "File SHA-256 verification failed. Retry.")
        is ApiFailure -> when (val code = e.body.str("code").ifBlank { e.body.str("error") }) {
            "SESSION_CACHE_BUSY" -> t("派派或设备正在执行任务，请等执行完成后再清理。", "Wait for the Pai or device to finish before clearing files.")
            "SESSION_HISTORY_CHANGED" -> t("聊天记录已变化，请重新确认。", "Chat history changed. Review it again.")
            "ATTACHMENT_TOO_LARGE" -> t("单个附件不能超过 20 MiB。", "An attachment cannot exceed 20 MiB.")
            "CHAT_IMAGE_SIZE_EXCEEDED" -> t("每条消息的图片合计不能超过 40 MiB。", "Images cannot exceed 40 MiB per message.")
            "CHAT_ATTACHMENT_LIMIT" -> t("每条消息最多添加 5 个附件。", "Add up to 5 attachments per message.")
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
            "CLOUD_NODE_PROTECTED" -> t(AppEdition.cloud + "受保护，不可删除。", AppEdition.cloudEn + " is protected.")
            "NODE_BUSY" -> t("设备仍有活动任务或未完成的文件传输，请完成后再删除。", "The device has active tasks or unfinished transfers. Wait for them before deleting.")
            "SCHEDULE_ALREADY_RUNNING" -> t("定时任务正在执行或等待执行。", "This scheduled task is running or waiting to run.")
            "SCHEDULE_LIMIT_REACHED" -> t("已达到活跃定时任务上限，请先暂停其他任务。", "Active schedule limit reached. Pause another task first.")
            "SCHEDULE_TIME_IN_PAST" -> t("单次任务的执行时间已过。", "The scheduled time has passed.")
            "AGENT_UNAVAILABLE", "NODE_OFFLINE", "SELECT_NODE" -> t("请检查设备的状态。", "Check the device status.")
            else -> deviceFailureHint(code)?.let { t(it.first, it.second) } ?: when (e.status) {
            400 -> t("请求内容无效，请检查填写项。", "Invalid request. Check the form.")
            401 -> if (e is SessionExpired) t("登录已过期，请重新登录。", "Your session expired. Sign in again.")
                else t("认证暂不可用，请稍后重试。", "Authentication is temporarily unavailable. Try again.")
            403 -> t("没有访问权限，请检查设备归属。", "Access denied. Check device ownership.")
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
        retryRestore = e !is SessionExpired && !(e is ApiFailure && e.status == 401 && auth.expired)
        error = e
    }) {
        retryRestore = false
        auth.restore()?.let { checkSeat() }
    }
    fun clearLoginInput() {
        auth.cancelLogin()
        clearError()
    }
    internal fun cancelInvite(expired: Boolean = false) {
        if (busy) return
        clearLoginInput()
        invitePrefill = ""
        inviteRetryAt = 0L
        if (expired) error = ApiFailure(400, json("error" to "invalid_invite_ticket"), path = "/login/activate")
    }
    internal fun receiveLoginLink(raw: String): Boolean {
        val link = LoginLink.parse(raw, gateway) ?: return false
        if (signedIn || seatLogin != null || retryRestore) return true
        if (link.invite.isNotEmpty()) invitePrefill = link.invite
        else if (auth.awaitsBrowserState(link.state)) completeLogin {
            if (link.code.isBlank()) invitePrefill = ""
            auth.finishBrowserLogin(link)
        }
        return true
    }
    internal suspend fun loginOptions() = auth.loginOptions()
    internal fun loginWithProvider(provider: String, credential: (suspend (String) -> String)? = null) = completeLogin {
        if (credential != null) auth.loginWithIdToken(provider, credential)
        else {
            val url = auth.browserLoginUrl(provider, invitePrefill)
            try {
                getApplication<Application>().startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
            } catch (_: ActivityNotFoundException) {
                auth.cancelLogin()
                throw ApiFailure(503, json("error" to "browser_unavailable"), path = "/oauth2/authorize")
            }
            null
        }
    }
    fun sendCode(identifier: String) = launchAction {
        try { auth.sendCode(identifier) }
        catch (e: ApiFailure) {
            if (e.status == 429) setLoginCooldown(e.retryAfter)
            throw e
        }
        setLoginCooldown(60)
    }
    fun login(identifier: String, code: String) = completeLogin { auth.login(identifier, code) }
    internal fun activateInvite(code: String) {
        if (inviteExpiresAt != null && System.currentTimeMillis() >= inviteRetryAt) completeLogin { auth.activateInvite(code) }
    }
    private fun completeLogin(action: suspend () -> TokenSession?) = launchAction(onFailure = { e ->
        if (e is ApiFailure && e.status == 429) {
            if (inviteExpiresAt == null) setLoginCooldown(e.retryAfter)
            else inviteRetryAt = if (e.retryAfter > 0) System.currentTimeMillis() + 1000L * e.retryAfter else 0L
        }
        if (e is ApiFailure && e.path == "/login/activate" && inviteExpiresAt == null) invitePrefill = ""
        error = e; retryRestore = !auth.expired
    }) {
        action() ?: return@launchAction
        loading = true
        checkSeat()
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
        val repo = Repository(endpoint, "preview@skiff.test", device(true), isForeground = { foreground })
        repository = repo
        preview = true
        previewChatEndpoint = (endpoint as? PreviewEndpoint)?.also { fixture ->
            fixture.enableLiveChat(viewModelScope) { event ->
                if (repository === repo) {
                    receiveRuntimeActivity(event)
                    topics.receive(event)
                    when {
                        event.type.startsWith("chat.stream.") -> receiveLiveStream(event)
                        else -> requestWorkspaceSync(
                            refreshNodes = event.refreshesNodes(),
                            forcedDomains = event.workspaceDomains(),
                            refreshProfile = event.refreshesProfile(),
                            refreshIdentity = true,
                            sessionIds = setOfNotNull(event.resourceId.takeIf { event.type == "session.updated" || event.type == "question.updated" })
                        )
                    }
                }
            }
        }
        syncWorkspace(repo)
        startWorkspace()
    }

    private suspend fun checkSeat() {
        invitePrefill = ""
        inviteRetryAt = 0L
        lateinit var login: SeatLogin
        login = SeatLogin(viewModelScope, auth, ::openWorkspace) { reason ->
            if (seatLogin !== login) return@SeatLogin
            resetWorkspace()
            when (reason) {
                "evicted_after_drain" -> showOperationToast("当前任务已完成，这台设备已退出登录。", "The task finished and this device was signed out.")
                "evicted_by_swap" -> showOperationToast("你已在另一台设备上确认退出这台设备。", "You signed this device out from another device.")
            }
        }
        seatLogin = login
        auth.onSeatRequired = {
            viewModelScope.launch {
                if (seatLogin !== login || !signedIn) return@launch
                auth.restricted = true
                actionJob?.cancel()
                resetWorkspace()
                loading = true
                try { checkSeat() }
                catch (e: CancellationException) { throw e }
                catch (e: Exception) { error = e; retryRestore = !auth.expired }
                finally { loading = false }
            }
        }
        try { login.start(foreground) }
        catch (e: Exception) {
            if (seatLogin === login) {
                login.close()
                seatLogin = null
                auth.onSeatRequired = null
                if (e is ApiFailure && e.status == 401) auth.clearSession()
            }
            throw e
        }
    }

    private fun openWorkspace(identity: Account) {
        val repo = Repository(auth, identity.email, device(), isForeground = { foreground })
        repository = repo
        avatarSource = GatewayAvatarSource(auth)
        val sync = HostSync(HostAccount(gateway.canonical, identity.user_id, ++hostLogin))
        sync.foreground(foreground)
        val client = AppEdition.client(this, auth, sync, hostExtensions)
        repo.hostClient = { account ->
            if (repository !== repo) throw StaleHostRead()
            if (identity.user_id != account.user_id || identity.subject != account.subject) throw SessionExpired()
            client
        }
        workspace = Workspace(account = identity)
        hosts = client
        notifications = WorkspaceNotifications(auth, identity.user_id).also { stream ->
            stream.installation = installation.replace("-", "").lowercase()
        }
        startWorkspace()
    }

    private fun startWorkspace() {
        signedIn = true
        syncSystemZone()
        if (!signedIn) return
        if (!preview) runCatching { push.login(requireNotNull(workspace.account).user_id, false) }
        consumePushLink()
        authJob?.cancel()
        if (!preview) authJob = viewModelScope.launch {
            try { auth.maintain(snapshotFlow { foreground }) }
            catch (e: SessionExpired) { resetWorkspace(); error = e }
        }
        retryRestore = false
        if (foreground) startRealtime()
    }
    fun logout() = launchAction {
        auth.onSeatRequired = null
        hosts?.sync?.close()
        zoneJob?.cancel()
        cancelResourceJobs()
        deviceTools.detach()
        stopRealtime()
        authJob?.cancel(); authJob = null
        nodeOperations?.close()
        if (!preview) {
            push.logout()
            runCatching { seatLogin?.logout() }
        }
        auth.logout()
        resetWorkspace()
    }
    private fun resetWorkspace() {
        seatLogin?.close()
        seatLogin = null
        auth.onSeatRequired = null
        topics = TopicDirectory(this)
        closeTitleEditor()
        hosts?.sync?.close()
        hosts = null
        cancelResourceJobs()
        zoneJob?.cancel()
        deviceTools.detach()
        pendingReads.clear(); historyRequests.clear(); readingEarlier = false
        push.abandon(); pushLinks.clear()
        pushSequence++; pushNavigationJob?.cancel(); pushNavigationJob = null
        stopRealtime()
        authJob?.cancel(); authJob = null
        notifications = null
        notificationCenter = NotificationCenterState(); notificationOpen = false; retryingNotifications = emptySet()
        notificationRevision++
        invalidations = SnapshotInvalidations()
        pendingNodes = false; pendingDomains = emptySet(); pendingProfile = false; pendingStreams = false; pendingIdentity = false; pendingSessionIds = emptySet()
        approvalRequests = emptySet()
        workspaceActionErrors = emptyMap()
        taskHistoryRevision = 0L; workspaceActionsInFlight = emptySet(); taskActionsInFlight = emptySet()
        chatJobs.values.toList().forEach { it.cancel() }
        chatJobs.clear()
        clearCanvases()
        outbox = LocalChatTurns()
        chatControlsInFlight = emptySet()
        previewChatEndpoint?.disableLiveChat()
        previewChatEndpoint = null
        liveChatStreams = LiveChatStreams()
        deferredInvalidation = false
        nodeOperations?.close(); nodeOperations = null
        media.reset()
        attachmentDrafts = emptyMap()
        cancelledUploads.clear(); deletingAttachments = emptySet()
        uploadEpoch++; outgoingChatTransfers.values.toList().forEach(Job::cancel)
        uploadingSessions = emptySet(); uploadErrors = emptyMap(); pastes = emptyList()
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
        pendingConversationView = false; viewedConversation = ""; avatarSource = null; chatNavigation = 0; composerFocusRequest = null; taskDetail = null; globalSearchOpen = false; focusSearch = false; searchMessageTarget = null
        searchConversation = null
        repository = null; signedIn = false; preview = false; retryRestore = false
        invitePrefill = ""; inviteRetryAt = 0L
        auth.cancelLogin(); resendAt = 0L; page = Page.Bots; referenceWarning = null
    }
    fun setActive(value: Boolean) {
        if (foreground != value) {
            sceneGeneration++
            seatLogin?.foreground(value)
            if (!value) filePreviewEpoch++
        }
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
    internal val observer = AppEdition.observer(this)
    private fun thinkingNow() = if (foreground && toolNetworkAvailable && (preview || notificationConnected)) SystemClock.elapsedRealtime() else null

    private fun stopRealtime() {
        liveChatStreams = liveChatStreams.pauseThinking(SystemClock.elapsedRealtime())
        hosts?.sync?.connectionReady(false)
        realtimeGeneration++
        viewJob?.cancel(); viewJob = null
        notificationJob?.cancel(); notificationJob = null
        refreshJob?.cancel(); refreshJob = null
        notificationConnected = false
    }
    private fun startRealtime() {
        if (!signedIn) return
        val repo = repository ?: return
        val generation = realtimeGeneration
        fun current() = repository === repo && realtimeGeneration == generation
        viewModelScope.launch {
            if (notifications != null) delay(450)
            if (current() && !notificationConnected) {
                requestWorkspaceSync(refreshNodes = true, forcedDomains = setOf("tasks"), refreshProfile = true,
                    recoverStreams = !preview, refreshIdentity = true)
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
                        for (id in pendingReads.keys.toList()) {
                            try { recordRead(repo, id) }
                            catch (e: CancellationException) { throw e }
                            catch (e: SessionExpired) { throw e }
                            catch (e: IOException) { throw e }
                            catch (e: ApiFailure) {
                                if (e.status == 429 || e.status >= 500) throw e
                                pendingReads.remove(id)
                                if (e.status != 404) error = e
                            }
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
                        if (connected) {
                            canvasFor(viewedConversation)?.invalidate()
                            hosts?.let(::saveDismissal)
                        }
                        if (!connected) liveChatStreams = liveChatStreams.pauseThinking(SystemClock.elapsedRealtime())
                        if (!preview && connected != notificationConnected) {
                            observer?.event(if (connected) AppObserver.Event.Connected else AppObserver.Event.Disconnected)
                        }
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
                        if (event?.type == "canvas.updated") {
                            canvasFor(viewedConversation)?.invalidate(event)
                            return@subscribe
                        }
                        if (event == null) usageRefresh++ // Ready can follow missed usage events.
                        if (event?.type == "token_usage.updated") { usageRefresh++; return@subscribe }
                        if (event?.type == "cloud_storage.updated") return@subscribe
                        event?.let(::receiveNotification)
                        event?.let(::receiveRuntimeActivity)
                        topics.receive(event)
                        when {
                            event?.type?.startsWith("chat.stream.") == true -> receiveLiveStream(event)
                            event.invalidatesWorkspace() -> requestWorkspaceSync(
                                refreshNodes = event.refreshesNodes(), forcedDomains = event.workspaceDomains(), refreshProfile = event.refreshesProfile(), recoverStreams = event == null,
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
    internal fun onDeviceListEntry() {
        if (foreground && signedIn && !preview) requestWorkspaceSync(refreshNodes = true)
    }

    private fun requestWorkspaceSync(refreshNodes: Boolean = false, forcedDomains: Set<String> = emptySet(),
                                     refreshProfile: Boolean = false,
                                     recoverStreams: Boolean = false, refreshIdentity: Boolean = false,
                                     sessionIds: Set<String> = emptySet()) {
        pendingNodes = pendingNodes || refreshNodes
        pendingDomains = pendingDomains + forcedDomains
        pendingProfile = pendingProfile || refreshProfile
        pendingStreams = pendingStreams || recoverStreams
        pendingIdentity = pendingIdentity || refreshIdentity
        pendingSessionIds = pendingSessionIds + sessionIds
        if (recoverStreams) pendingSessionIds = pendingSessionIds + outbox.rows.map { it.id } +
            book.sessions.filter { session -> session.messages.any { it.resource != null || it.resourceLinks.isNotEmpty() } }.map { it.id } +
            listOfNotNull(viewedConversation.takeIf(String::isNotBlank))
        invalidations.request()
    }
    internal fun receiveLiveStream(event: WorkspaceEvent) {
        val id = event.resourceId
        val turn = event.payload.str("turn_id")
        val messageId = event.payload.str("message_id").ifBlank { null }
        val previous = liveChatStreams.entries[id]
        val chat = book.sessions.find { it.id == id }
        val turnChanged = previous?.stream?.turnId != turn
        if (turnChanged && chat?.messages?.persistedTurn(turn, messageId) == true) return
        val updated = liveChatStreams.accept(event, thinkingNow(), chat)
        if (updated === liveChatStreams) return
        if (!preview) {
            observer?.stream(this, event.type, previous, updated.entries[id])
            if (event.type == "chat.stream.end" && event.payload.str("status") == "failed") observer?.event(AppObserver.Event.Failure)
        }
        liveChatStreams = updated
        if (event.type == "chat.stream.end") {
            requestWorkspaceSync(refreshIdentity = true, sessionIds = setOf(id))
            return
        }
        val gap = updated.entries[id]?.needsRecovery == true && (turnChanged || previous?.needsRecovery != true)
        if (turnChanged || gap) {
            book = book.copy(sessions = book.sessions.map {
                if (it.id == id) it.copy(activeTurnId = turn, status = "running") else it
            })
            updateSessionShelf(sessionShelf.reconcile(book.sessions))
            requestWorkspaceSync(recoverStreams = gap, sessionIds = setOf(id))
        }
    }

    private suspend fun syncWorkspace(repo: Repository, background: Boolean = false, forceNodes: Boolean = false,
                                      forceTasks: Boolean = false,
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
        val forcedDomains = if (forceTasks) pendingDomains + "tasks" else pendingDomains
        val refreshProfile = pendingProfile
        val recoverStreams = pendingStreams
        val refreshIdentity = pendingIdentity
        var sessionIds = pendingSessionIds + requestedSessions
        pendingNodes = false; pendingDomains = emptySet(); pendingProfile = false; pendingStreams = false; pendingIdentity = false; pendingSessionIds = emptySet()
        try {
            var recovered = emptyMap<String, LiveChatStreams.Entry>()
            if (recoverStreams && workspace.cursor != null) {
                val before = liveChatStreams.entries
                val activeStreams = repo.activeChatStreams()
                if (repository !== repo) return@withLock
                liveChatStreams = liveChatStreams.restore(activeStreams, before, thinkingNow())
                recovered = before.filterValues { it.pausedMillis != null && it.stream in activeStreams }
                sessionIds = sessionIds + before.keys + activeStreams.map { it.sessionId }
            }
            val ended = liveChatStreams.terminalTurns
            val checkedTurns = liveChatStreams.activeTurns
            sessionIds = sessionIds + ended.keys
            val baseTools = workspace.nodes.filter { it.showsDeviceTools }.associate { it.node_id to it.tools }
            val next = repo.load(workspace.copy(sessions = book.sessions), refreshNodes, sessionIds, refreshIdentity = !background || refreshIdentity,
                forcedDomains = forcedDomains, refreshProfile = refreshProfile,
                canCommit = { repository === repo && (!background || revision == actionRevision && (!busy || liveChatInFlight)) })
            if (repository !== repo) return@withLock
            if (background && (revision != actionRevision || (busy && !liveChatInFlight))) {
                pendingNodes = pendingNodes || refreshNodes
                pendingDomains = pendingDomains + forcedDomains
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
                if (next.cursor == null) emptyMap() else checkedTurns, next.sessionChanges, recovered, thinkingNow()) { chat ->
                next.bots.find { it.id == chat.botId }?.let { hosts?.sync?.isOffline(it) } == true
            }
            applyWorkspace(next, repo, baseTools)
            val client = hosts
            if (client != null && client.sync.awaitingAcquisition && repository === repo) {
                when (val arrival = client.sync.takeAcquisition(workspace)) {
                    HostSync.Arrival.Workspace -> page = Page.Bots
                    is HostSync.Arrival.Detail -> {
                        client.selectedNode.value = arrival.id
                        page = Page.Nodes
                    }
                    null -> Unit
                }
            }
            if ("tasks" in forcedDomains) taskHistoryRevision++
        } catch (e: Exception) {
            if (repository === repo) {
                pendingNodes = pendingNodes || refreshNodes
                pendingDomains = pendingDomains + forcedDomains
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
        if (hosts?.waitingFor in removedBots) hosts?.waitingFor = null
        val sameAccount = workspace.account?.subject == next.account?.subject && workspace.account?.user_id == next.account?.user_id
        val known = if (sameAccount) book.sessions.associateBy { it.id } else emptyMap()
        val incoming = next.sessionChanges?.takeIf { sameAccount }?.let { changed ->
            (book.sessions.filterNot { it.id in changed } + next.sessions.filter { it.id in changed })
                .filter { session -> next.bots.any { it.id == session.botId } }
                .sortedWith(compareByDescending<Conversation> { it.latest }.thenBy { it.id })
        } ?: next.sessions
        val projectedSessions = incoming.map { row ->
            val saved = known[row.id]
            if (row.olderThan(saved)) requireNotNull(saved) else row.mergeTopicState(saved).mergeResources(saved)
        }.filterNot { row ->
            sameAccount && outbox.rows.any { it.first != null && it.id == row.id && !it.matches(row) }
        }
        val removedSessions = book.sessions.map { it.id }.toSet() - projectedSessions.map { it.id }.toSet()
        // Removing the last unbound attachment hides an otherwise unused shell.
        // Keep owned composers (including background Pais) without navigating away.
        val hiddenComposers = book.sessions.filter {
            sameAccount && it.id in removedSessions && it.id !in sessionShelf.hidden &&
                it.isMain == null && (attachmentShellByBot[it.botId] == it.id || it.id == selection.conversation && it.botId == selection.bot) &&
                it.realMessages.isEmpty() && it.preview.isBlank() && it.connectorKind.isBlank() && it.draft_attachments.isNotEmpty()
        }.associate { Selection(it.botId, it.id) to realTextDrafts[it.id].orEmpty() }
        newSessionDrafts.entries.values.filter { it.key.botId in removedBots }.forEach(::discardDraft)
        removedSessions.forEach(::forgetHistory)
        projectedSessions.filter { known[it.id]?.sameHistory(it) == false }.forEach { forgetHistory(it.id) }
        val previousUserId = workspace.account?.user_id
        val nextUserId = next.account?.user_id
        if (!sameAccount) deviceTools.detach()
        if (previousUserId != null && !sameAccount) {
            pendingReads.clear()
            historyRequests.clear()
            readingEarlier = false
            liveChatStreams = LiveChatStreams()
            topics = TopicDirectory(this)
            selection = Selection()
            cancelResourceJobs()
            attachmentDrafts = emptyMap()
            attachmentPickerTarget = null
            newSessionDrafts = NewSessionDrafts()
            realTextDrafts = emptyMap(); replyDrafts.clear()
            clearCanvases()
            textRevisions.clear(); outbox = LocalChatTurns()
            lastEditedHistory.clear()
            attachmentShellByBot.clear()
            composerFocusRequest = null
            userAvatarCache.clearAll()
            userAvatarVersion++
        }
        if (sameAccount && !preview) observer?.workspace(workspace, next, known, projectedSessions)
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
        if (nodeOperations == null && (preview || next.cursor != null)) {
            val identity = requireNotNull(next.account)
            val device = device(preview)
            val local = device.id(identity.subject)
            nodeOperations = NodeOperations(getApplication(), viewModelScope, local, device,
                identity.subject, identity.user_id, if (preview) null else DeviceApi(auth), preview,
                next.nodes.firstOrNull { it.node_id == local }?.created_at.orEmpty(), storage,
                onCompleted = { row -> receiveNotification(transferCompletedEvent(row, local)) },
                isForeground = { foreground }).also {
                it.reconcileRegistration(next.nodes)
                it.start()
            }
        } else nodeOperations?.reconcileRegistration(next.nodes)
        hosts?.updateGuide(page == Page.Bots && !globalSearchOpen && !notificationOpen && taskDetail == null)
        val nextBook = SessionBook(projectedSessions.map { session ->
            val live = liveChatStreams.entryFor(session)
            if (live != null && !live.ended) session.copy(status = "running", activeTurnId = live.stream.turnId) else session
        })
        val priorTopic = book.sessions.find { it.id == selection.conversation }
        if (book != nextBook) book = nextBook
        bindMedia()
        if (sameAccount && projectedSessions.any { it.archivedSince(priorTopic) }) selectBot(selection.bot)
        topics.reconcile(removedBots)
        titleEditor?.let { if (it.current() == null) closeTitleEditor() }
        prepareCanvas()
        for (session in projectedSessions) canvases[session.id]?.reconcile(session)
        updateSessionShelf(sessionShelf.reconcile(book.sessions))
        newSessionDrafts = newSessionDrafts.retain(draftAccountScope, next.bots.map { it.id }.toSet())
        projectedSessions.filter { it.deletingAt.isNotEmpty() }.forEach { forgetSends(it.id) }
        projectedSessions.forEach(::promoteDraft)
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
    // A historical page is independent of the newest messages. A slow page fetch must
    // not hold the workspace lock or undo a newer jump, account switch, or receipt.
    internal suspend fun loadHistory(id: String, before: String = "", after: String = "", target: String? = null, latest: Boolean = false) {
        val repo = repository ?: return
        val original = book.sessions.find { it.id == id } ?: return
        if (target == null && !latest) {
            if (id in historyRequests) return
            if (before.isNotEmpty() && before != original.earlierCursor) return
            if (after.isNotEmpty() && after != original.window?.after) return
        }
        val request = Any()
        historyRequests[id] = request
        try {
            val page = if (latest && original.beforeCursor != null) null else repo.conversationHistory(id, before, target, after)
            snapshotLock.withLock {
                if (repository !== repo || historyRequests[id] !== request) return
                val row = book.sessions.find { it.sameHistory(original) } ?: return
                val next = when {
                    page == null -> row.copy(window = null)
                    latest -> row.copy(window = null, messages = page.messages, beforeCursor = page.before, draft_attachments = page.drafts)
                    target != null -> row.copy(window = MessageWindow(page.messages, page.before, page.after))
                    row.window != original.window -> return
                    else -> row.extendHistory(page, newer = after.isNotEmpty())
                }.mergeTopicState(row)
                book = book.copy(sessions = book.sessions.map { if (it.id == id) next else it })
                if (viewedConversation == id) {
                    if (latest) {
                        readingEarlier = false
                        searchMessageTarget = null
                        reconcileDrafts(book.sessions)
                    }
                    renewView()
                }
            }
            if (latest && viewingLatest(id) && book.sessions.any { it.id == id && it.unread }) markReadSilently(repo, id)
        } catch (e: CancellationException) { throw e }
        catch (e: SessionExpired) { if (repository === repo) resetWorkspace() }
        catch (e: Exception) {
            if (repository === repo && historyRequests[id] === request && viewedConversation == id) {
                if (target != null && searchMessageTarget?.messageId == target) {
                    searchMessageTarget = null
                    if (e is ApiFailure && (e.status == 403 || e.status == 404)) {
                        showOperationToast("找不到这条消息", "Message unavailable", error = true)
                        return
                    }
                }
                error = e
            }
        } finally {
            if (historyRequests[id] === request) historyRequests.remove(id)
        }
    }

    private fun viewingLatest(id: String) = id.isNotBlank() && viewedConversation == id && active && !readingEarlier &&
        !globalSearchOpen && railMenu == null && taskDetail == null && searchMessageTarget?.sessionId != id &&
        book.sessions.any { it.id == id && it.window == null && (preview || it.beforeCursor != null) }

    internal fun setReadingEarlier(id: String, value: Boolean) {
        if (id != viewedConversation || value == readingEarlier) return
        readingEarlier = value
        renewView()
        if (viewingLatest(id) && book.sessions.any { it.id == id && it.unread }) markRead(id)
    }

    private suspend fun syncViewed(repo: Repository) {
        val id = viewedConversation
        val current = book.sessions.firstOrNull { it.id == id }
        if (current != null && current.beforeCursor == null && current.window == null && !preview) {
            val (messages, drafts, before) = repo.conversationHistory(id)
            if (repository !== repo) return
            book = book.copy(sessions = book.sessions.map { row ->
                if (row.sameHistory(current)) row.copy(messages = messages, draft_attachments = drafts, beforeCursor = before).mergeTopicState(row).mergeResources(row) else row
            })
            reconcileDrafts(book.sessions)
            renewView()
        }
        if (viewingLatest(id) && id !in pendingReads && book.sessions.firstOrNull { it.id == id }?.unread == true) {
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
    internal fun openActivity(activity: TaskActivity) {
        val bot = activity.bot_id ?: return
        val session = activity.session_id ?: return
        fun locate() {
            val chat = book.sessions.find { it.id == session && it.botId == bot } ?: throw ApiFailure(404)
            val anchor = activity.message_id ?: chat.messages.lastOrNull { message ->
                message.id == activity.id || message.task_card?.id == activity.id || message.question_card?.activity_id == activity.id ||
                    message.question_card?.collaboration?.id == activity.id
            }?.id
            taskDetail = null
            globalSearchOpen = false
            if (page != Page.Bots || selection.conversation != session) openChat(bot, session)
            searchMessageTarget = anchor?.let { SearchMessageTarget(session, it, ++searchTargetSequence) }
        }
        if (book.sessions.any { it.id == session && it.botId == bot }) locate()
        else launchAction {
            val repo = repository ?: return@launchAction
            syncWorkspace(repo, requestedSessions = setOf(session))
            if (repository === repo) locate()
        }
    }
    internal fun openSourceConversation(botId: String, sessionId: String, messageId: String? = null) {
        fun open() {
            openChat(botId, sessionId)
            messageId?.let(::locateMessage)
        }
        if (book.sessions.any { it.id == sessionId && it.botId == botId }) open()
        else launchAction {
            val repo = repository ?: return@launchAction
            syncWorkspace(repo, requestedSessions = setOf(sessionId))
            if (repository !== repo) return@launchAction
            if (book.sessions.any { it.id == sessionId && it.botId == botId }) open()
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
            topics.navigation++
            topics.editor = null
            closeTitleEditor()
            searchConversation = null
            leaveComposer()
            invalidateChatUpload()
        }
        selection = next
        topics.visit(next)
    }

    private fun reconcileSelection() {
        if (activeSessionDraft != null && workspace.bots.any { it.id == selection.bot }) return
        if (book.sessions.any { it.id == selection.conversation && it.botId == selection.bot && it.deletingAt.isEmpty() }) return
        val bot = selection.bot.takeIf { id -> workspace.bots.any { it.id == id } }
            ?: workspace.secretary?.id ?: workspace.bots.firstOrNull()?.id.orEmpty()
        selectBot(bot)
    }

    fun selectBot(id: String) {
        updateSelection(Selection(id, topics.main(id)?.id.orEmpty()))
    }

    fun selectSession(botId: String, sessionId: String) {
        val target = Selection(botId, sessionId)
        if (sessionDraft(target) != null) { updateSelection(target); return }
        if (sessionId.isBlank()) return selectBot(botId)
        book.sessions.find { it.id == sessionId && it.botId == botId && it.deletingAt.isEmpty() }?.let {
            updateSessionShelf(sessionShelf.reopen(it))
            updateSelection(target)
        }
    }

    internal fun closeSessionTab(tab: Selection) = topics.close(tab)

    private fun invalidateChatUpload() {
        uploadEpoch++
        attachmentPickerTarget = null
        outgoingChatTransfers.values.toList().forEach(Job::cancel)
    }
    fun viewConversation(id: String) {
        if (id != viewedConversation && viewedConversation.isNotEmpty()) {
            topics.navigation++
            filePreviewEpoch++
            invalidateChatUpload()
        }
        if (foreground && id.isEmpty()) canvasWindow = null
        if (id != viewedConversation) {
            historyRequests.remove(viewedConversation)
            readingEarlier = false
        }
        viewedConversation = id
        prepareCanvas()
        renewView()
        pendingConversationView = id.isNotBlank()
        loadViewedConversation()
    }

    private fun loadViewedConversation() {
        if (busy || !pendingConversationView) return
        val id = viewedConversation
        pendingConversationView = false
        val current = book.sessions.firstOrNull { it.id == id } ?: return
        if (current.window != null || current.beforeCursor != null && !current.unread) return
        launchAction(retryAutomatic = {
            if (viewedConversation == id) {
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
        val row = book.sessions.find { it.id == id }
        val pending = pendingReads[id]
        if (row == null) { pendingReads.remove(id); return }
        if (pending != null && pending != (row.revision ?: 0)) {
            pendingReads.remove(id)
            if (!row.unread || !viewingLatest(id)) return
        }
        val receipt = repo.markRead(id, row.revision)
        if (repository !== repo) return
        pendingReads.remove(id, row.revision ?: 0)
        val current = book.sessions.find { it.id == id && it.botId == row.botId } ?: return
        if (current.revision != row.revision) return
        if (row.revision != null && (receipt == null || receipt.id != id || receipt.botId != row.botId ||
            receipt.unread || receipt.revision == null || receipt.revision - row.revision !in 0L..1L)) {
            requestWorkspaceSync(sessionIds = setOf(id))
            return
        }
        book = book.copy(sessions = book.sessions.map {
            if (it.id == id) it.copy(unreadCount = 0, revision = receipt?.revision ?: it.revision) else it
        })
    }

    private suspend fun markReadSilently(repo: Repository, id: String) {
        val row = book.sessions.find { it.id == id } ?: return
        fun retry() {
            if (repository === repo && book.sessions.any { it.id == id && it.revision == row.revision }) {
                pendingReads[id] = row.revision ?: 0
                invalidations.request()
            }
        }
        if (!foreground) { retry(); return }
        try { recordRead(repo, id) }
        catch (e: SessionExpired) { throw e }
        catch (e: CancellationException) { retry(); throw e }
        catch (_: IOException) { retry() }
        catch (e: ApiFailure) {
            if (e.status == 429 || e.status >= 500) retry()
            else if (e.status != 404) throw e
        }
    }

    fun markRead(id: String) {
        val repo = repository ?: return
        viewModelScope.launch {
            try { markReadSilently(repo, id) }
            catch (e: CancellationException) { throw e }
            catch (e: SessionExpired) { if (repository === repo) { resetWorkspace(); error = e } }
            catch (e: Exception) { if (repository === repo) error = e }
        }
    }
    fun resetConversation(id: String, idle: Boolean = false, clearNeeds: Boolean = false) =
        mutate { resetConversationState(id, if (idle) "idle" else null, if (clearNeeds) false else null) }
    internal fun requestHistoryClear(session: Conversation, show: (SessionCleanup) -> Unit) = launchAction(quiet = true) {
        val repo = repository ?: return@launchAction
        val version = repo.historyVersion(session.id)
        if (repository === repo && session == topics.session(session.id)) show(SessionCleanup(repo, session, version))
    }

    internal fun confirmSessionCleanup(request: SessionCleanup) {
        val id = request.session.id
        if (repository !== request.repo || topics.session(id) != request.session) return
        if (request.version == null) return deleteConversation(id)
        launchAction(quiet = true) {
            if (drafts(id).any { it.uploading }) throw ApiFailure(409, json("code" to "TOPIC_BUSY"))
            val through = request.repo.clearSessionHistory(id, request.version)
            if (repository !== request.repo) return@launchAction
            val current = topics.session(id) ?: return@launchAction
            if (current.sameHistory(request.session) && current.historyClearedThrough < through) {
                forgetHistory(id)
                val cleared = current.copy(messages = emptyList(), window = null, beforeCursor = "", preview = "",
                    draft_attachments = emptyList(), lastMessageAt = "", unreadCount = 0, needsYou = false,
                    revision = through, historyClearedThrough = through, historyPending = false)
                book = book.copy(sessions = book.sessions.map { if (it.id == id) cleared else it })
                workspace = workspace.copy(sessions = workspace.sessions.map { if (it.id == id) cleared else it })
                bindMedia()
            }
            topics.invalidate(current.botId)
            showOperationToast("已清空聊天记录，话题已保留", "Messages cleared. The topic is still here.")
            refreshChatMutation(request.repo, id)
        }
    }

    fun deleteConversation(id: String) = launchAction {
        if (book.sessions.any { it.id == id && it.isMain == true }) return@launchAction
        repository?.let { repo ->
            try { repo.deleteConversation(id) }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { runCatching { syncWorkspace(repo) }; throw e }
            if (repository !== repo) return@launchAction
            book.sessions.firstOrNull { it.id == id }?.let { topics.invalidate(it.botId) }
            forgetHistory(id)
            book = book.remove(id)
            bindMedia()
            reconcileSelection()
            syncWorkspace(repo)
        }
    }
    fun addConversation() = selectBot(selection.bot)
    fun openNewConversation(botId: String) = openChat(botId)
    fun openChat(botId: String, session: String = "") {
        hosts?.waitingFor = null
        taskDetail = null
        globalSearchOpen = false
        composerFocusRequest = null
        if (session.isNotBlank()) selectSession(botId, session) else selectBot(botId)
        page = Page.Bots
        chatNavigation++
    }
    fun consumeChatNavigation() { chatNavigation = 0 }
    internal fun createMember(host: String, guided: Boolean = false) = launchAction(quiet = true) {
        val repo = repository ?: return@launchAction
        val client = hosts
        val navigation = pushNavigationVersion
        if (guided && client?.guide != GuideStep.Create) return@launchAction
        if (!preview && client?.sync?.current?.nodes?.get(host)?.canCreate != true) throw ApiFailure(409)
        client?.sync?.cancelAcquisition()
        val id = try { repo.createMember(host) } finally {
            if (repository === repo && client != null) {
                client.sync.resync()
                requestWorkspaceSync(refreshNodes = true)
            }
        }
        if (repository !== repo || page != Page.Bots || pushNavigationVersion != navigation) return@launchAction
        if (client != null) {
            if (guided) finishGuide(client, id) else client.waitingFor = id
        } else if (preview) {
            syncWorkspace(repo)
            if (repository === repo && page == Page.Bots) openChat(id)
        }
    }

    internal fun retrySetup(id: String) = launchAction(quiet = true) {
        val repo = repository ?: return@launchAction
        val client = hosts ?: return@launchAction
        val current = client.sync.current ?: throw ApiFailure(409)
        val bot = current.bots[id] ?: throw ApiFailure(404)
        if (bot.setupStatus != "failed" || current.nodes[bot.hostId]?.canCreate != true) throw ApiFailure(409)
        client.waitingFor = id
        client.retryingSetup = id
        try {
            repo.retrySetup(id)
        } finally {
            if (repository === repo) {
                client.sync.resync()
                requestWorkspaceSync(refreshNodes = true)
            }
            client.retryingSetup = null
        }
    }
    internal val resourceJobs = mutableStateMapOf<Pair<String, String>, Job>()
    internal val fileClient get() = repository?.resources
    internal var filePreviewEpoch by mutableLongStateOf(0L)
        private set
    private fun cancelResourceJobs() {
        filePreviewEpoch++
        resourceJobs.values.toList().forEach { it.cancel() }
        resourceJobs.clear()
    }

    internal fun resourceRequest(session: String, card: MessageResource, reply: String? = null, block: suspend (ResourceClient) -> Unit) {
        val repo = repository ?: return
        val client = repo.resources ?: return
        val key = session to card.id
        val message = book.sessions.find { it.id == session }?.message(reply ?: card.id) ?: return
        if (key in resourceJobs || (if (reply == null) message.resource != card else message.results.values.none { it.card == card })) return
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
                if (row.id != session) row else row.updateCards { message ->
                    if (message.id == card.id && message.resource?.kind == newer.kind && message.resource.rev < newer.rev)
                        message.copy(resource = newer) else message
                }
            }
            book = book.copy(sessions = replace(book.sessions))
            workspace = workspace.copy(sessions = replace(workspace.sessions))
        }
    }

    private fun settleDecision(sessionId: String, taskId: String, activityId: String, status: String) {
        if (taskId.isBlank() || activityId.isBlank()) return
        fun settle(rows: List<Conversation>) = rows.map { session ->
            if (session.id != sessionId) session else session.updateCards { message ->
                message.settleDecision(taskId, activityId, status)
            }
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
            val row = repo.conversationHistory(id, through = message.id).messages.firstOrNull { it.id == message.id && it.decisionTaskId == message.decisionTaskId }
            if (repository === repo && row != null) settleDecision(id, row.decisionTaskId.orEmpty(), row.id, row.card_status.orEmpty())
        } catch (e: CancellationException) { throw e }
        catch (e: SessionExpired) { if (repository === repo) resetWorkspace() }
        catch (_: Exception) { /* Reconcile via the session delta on reconnect. */ }
        finally { if (repository === repo) requestWorkspaceSync(forcedDomains = setOf("tasks"), sessionIds = setOf(id)) }
    }

    internal fun paiDecision(id: String, message: Message, decision: String, preview: (String) -> Unit) {
        val repo = repository ?: return
        val row = book.sessions.firstOrNull { it.id == id }?.message(message.id) ?: return
        if (!approvalsOnline || row.id in approvalRequests || row != message || !row.bound ||
            row.question_card?.deadline?.isAfter(java.time.Instant.now()) != true) return
        approvalRequests += row.id
        viewModelScope.launch {
            try {
                val text = repo.paiDecision(id, row, decision)
                if (repository !== repo) return@launch
                if (decision == "preview" && text.isNotBlank()) { preview(text); return@launch }
            } catch (e: CancellationException) { throw e }
            catch (e: SessionExpired) { if (repository === repo) resetWorkspace() }
            catch (e: Exception) {
                if (repository !== repo) return@launch
                if (row.question_card?.kind == "pai-delete") {
                    if (e is ApiFailure && e.body.str("code") == "PAI_NOT_FOUND")
                        showOperationToast("该派派已不存在。", "This Pai no longer exists.", true)
                    else if (e is ApiFailure && e.status == 403)
                        showOperationToast("无权删除该派派。", "You no longer have permission to delete this Pai.", true)
                    else showOperationToast("删除申请未更新，请核对原卡及进行中的任务。", "Deletion not updated. Check the card and active tasks.", true)
                } else if (e is ApiFailure && e.body.str("code") in setOf("PAI_HOST_OFFLINE", "HOST_AGENT_UNAVAILABLE", "HOST_STORAGE_UNAVAILABLE", "HOST_TIMEOUT", "DEVICE_PAUSED"))
                    showOperationToast("设备暂不可用，请检查连接和智能体后重试。", "Device unavailable. Check the connection and agent, then retry.", true)
                else showOperationToast("未能处理创建申请，请核对原卡后重试。", "Could not process the request. Check the card and try again.", true)
            } finally { if (repository === repo) approvalRequests -= row.id }
            if (repository === repo) requestWorkspaceSync(forcedDomains = setOf("bots", "tasks"), sessionIds = setOf(id))
        }
    }

    internal fun answerApproval(id: String, message: Message, decision: String) {
        val repo = repository ?: return
        val current = book.sessions.firstOrNull { it.id == id }?.message(message.id) ?: return
        if (id.isBlank() || current.question_card != message.question_card ||
            current.approvalState(approvalsOnline, current.id in approvalRequests) != ApprovalState.Pending) return
        approvalRequests += current.id
        viewModelScope.launch {
            try {
                val status = repo.answerApproval(id, current, decision)
                if (repository !== repo) return@launch
                settleDecision(id, current.decisionTaskId.orEmpty(), current.id, status)
                requestWorkspaceSync(forcedDomains = setOf("tasks"), sessionIds = setOf(id))
            } catch (e: CancellationException) { throw e }
            catch (e: SessionExpired) { if (repository === repo) resetWorkspace() }
            catch (e: Exception) {
                if (repository !== repo) return@launch
                requestWorkspaceSync(forcedDomains = setOf("tasks"), sessionIds = setOf(id))
                if (e is ApiFailure && e.status == 409)
                    showOperationToast("申请状态已变更，请查看最新消息", "Request changed. Check the latest message.")
                else showOperationToast("未能确认申请，请检查连接", "Could not confirm. Check your connection.", true)
            } finally { if (repository === repo) approvalRequests -= current.id }
        }
    }

    fun submitWorkerDecision(sessionId: String, message: Message, optionId: String, customInput: String = "") {
        val session = book.sessions.firstOrNull { it.id == sessionId } ?: return
        val current = session.message(message.id) ?: return
        if (!message.bound || !current.pendingWorkerDecision || current.question_card != message.question_card) return
        mutate { submitWorkerDecision(sessionId, message, optionId, customInput) }
    }
    internal fun answerWorkspaceAction(repo: Repository?, sessionId: String, message: Message, choice: String) {
        if (repo == null || repository !== repo || sessionId != viewedConversation ||
            !message.pendingWorkspaceAction || message.id in workspaceActionsInFlight) return
        val session = book.sessions.singleOrNull { it.id == sessionId } ?: return
        if (session.message(message.id) != message) return
        val card = message.question_card ?: return
        val action = card.workspace_action ?: return
        val key = action.proposal_id to card.revision
        if (isGenerating(session)) return
        workspaceActionsInFlight += message.id
        workspaceActionErrors -= key
        // Keep the readback alive if the card scrolls off screen while the request is pending.
        viewModelScope.launch {
            fun settle(status: String) = settleDecision(sessionId, card.task_id.orEmpty(), message.id, status)
            try {
                repo.answerWorkspaceAction(sessionId, message, choice)
                if (repository !== repo) return@launch
                settle(if (choice == "confirm") "confirmed" else "canceled")
                receiveNotification(WorkspaceEvent(UUID.randomUUID().toString(), "toast", action.proposal_id,
                    json("title" to "已更新", "title_en" to "Updated")))
            } catch (e: CancellationException) { throw e }
            catch (e: SessionExpired) { if (repository === repo) resetWorkspace() }
            catch (e: Exception) {
                if (repository !== repo) return@launch
                if (e is ApiFailure && e.status == 409) {
                    if (e.body.str("status") == "expired") settle("expired")
                }
                val error = workspaceActionErrorText(e, display.english())
                workspaceActionErrors += key to error
            } finally {
                if (repository === repo) {
                    workspaceActionsInFlight -= message.id
                    requestWorkspaceSync(refreshNodes = true, forcedDomains = setOf("tasks"), sessionIds = setOf(sessionId))
                }
            }
        }
    }
    fun cancelCollaboration(id: String) = mutate { cancelCollaboration(id) }
    fun cancelWorkers(sessionId: String, activities: List<String>) {
        val repo = repository ?: return
        if (activities.isEmpty() || activities.any { it in cancelingWorkers }) return
        val startedInScene = sceneGeneration
        // Cancel independently of other requests, including a live chat turn.
        cancelingWorkers = cancelingWorkers + activities
        error = null
        viewModelScope.launch {
            try {
                repo.cancelWorkers(sessionId, activities)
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
                if (repository === repo) cancelingWorkers = cancelingWorkers - activities.toSet()
            }
        }
    }
    fun cancelExecution(id: String, message: Message) = mutate { cancelExecution(id, message) }
    fun confirmExecution(id: String, message: Message, confirmation: ExecutionConfirmation) = launchAction {
        val repo = repository ?: return@launchAction
        if (!preview) {
            val target = hosts?.sync?.current?.nodes?.get(confirmation.node)
            if (target?.canWork != true || confirmation.localPath != null && target.deviceType !in setOf("desktop", "server")) {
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
    fun changeDeviceWork(node: Node, enabled: Boolean) = mutate(refreshNodes = true) {
        val current = workspace.nodes.first { it.node_id == node.node_id && it.created_at == node.created_at }
        require(authorized(current))
        setDeviceWork(current, enabled)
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
        val avatarError = "local:avatar-save:${bot.id}"
        if (avatarChanged) consumeToast(avatarError)
        mutate(onFailure = {
            if (avatarChanged) showOperationToast("头像保存失败，请重试。", "Could not save the avatar. Try again.", error = true, id = avatarError)
            else showOperationToast("派派资料保存失败，请重试。", "Could not save Pai details. Try again.", error = true)
        }) {
            saveBot(bot, baseline)
            if (repository !== this) return@mutate
            if (avatarChanged) {
                workspace = workspace.copy(bots = workspace.bots.map {
                    if (it.id == bot.id && it.avatar == baseline.avatar) it.copy(avatar = bot.avatar) else it
                })
                showOperationToast("派派头像已更新", "Pai avatar updated")
            } else showOperationToast("派派资料已更新", "Pai details updated")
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
        if (!preview && hosts?.sync?.current?.bots?.containsKey(id) != true) throw ApiFailure(409)
        if (preview) repo.deleteBotAsync(bot) else repo.deleteBot(bot)
        if (repository !== repo) return@launchAction
        if (hosts?.waitingFor == id) hosts?.waitingFor = null
        hosts?.sync?.resync()
        syncWorkspace(repo, forceNodes = true)
        if (repository !== repo) return@launchAction
        if (workspace.bots.any { it.id == id && it.deletingAt.isEmpty() }) {
            if (preview) return@launchAction
            throw ApiFailure(409)
        }
        if (preview) receiveNotification(WorkspaceEvent(UUID.randomUUID().toString(), "toast", id,
            json("title" to "已删除「${bot.name}」", "title_en" to "Deleted \"${bot.name}\"")))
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

    internal fun openChatActivity(task: Task, id: String) {
        if (task.handoffActivity(id) != null) taskTarget = task to id
    }

    internal suspend fun loadTasks(status: String, id: String? = null): List<Task> {
        val repo = repository ?: throw ApiFailure(401)
        try {
            val tasks = repo.tasks(status = status, taskId = id).tasks
            if (repository !== repo) throw CancellationException("Workspace changed")
            return tasks
        } catch (e: SessionExpired) {
            if (repository === repo) resetWorkspace()
            throw e
        }
    }

    internal suspend fun createTask(title: String, description: String, status: String = "planned",
                                           requestId: String = UUID.randomUUID().toString()): String? =
        runTaskAction("create", "已新建任务", "Task created") { repo ->
            TaskMutationResult(repo.createTask(title, description, status, requestId), false)
        }

    internal suspend fun startTask(task: Task): String? =
        runTaskAction(task.id, "任务已开始", "Task started") { it.startTask(task.id, task.version) }

    internal suspend fun completeTask(task: Task): String? =
        runTaskAction(task.id, "任务已完成", "Task completed") { it.completeTask(task.id, task.version) }

    internal suspend fun cancelTask(task: Task): String? =
        runTaskAction(task.id, "任务已取消", "Task canceled", canceling = true) { it.cancelTask(task.id, task.version) }

    internal suspend fun reopenTask(task: Task, summary: String? = null): String? =
        runTaskAction(task.id, "任务已重新打开", "Task reopened", reopening = true) { it.reopenTask(task.id, summary, task.version) }

    internal suspend fun editTask(task: Task, title: String, summary: String, status: String? = null, description: String? = null): String? =
        runTaskAction(task.id, "已更新", "Updated") { it.patchTask(task.id, version = task.version, title = title, summary = summary, status = status, description = description) }

    private suspend fun runTaskAction(
        key: String, successZh: String, successEn: String, canceling: Boolean = false, reopening: Boolean = false,
        action: suspend (Repository) -> TaskMutationResult
    ): String? {
        val repo = repository ?: return taskErrorText(ApiFailure(401), display.english())
        if (key.isBlank() || key in taskActionsInFlight) return null
        taskActionsInFlight = taskActionsInFlight + key
        return try {
            snapshotLock.withLock {
                if (repository !== repo) return@withLock
                val result = action(repo)
                if (repository !== repo) return@withLock
                workspace = workspace.withTask(result.task)
                taskHistoryRevision++
                val payload = if (canceling) taskCanceledNotice(result.hasActiveWorkers) else
                    json("title" to successZh, "title_en" to successEn)
                receiveNotification(WorkspaceEvent(UUID.randomUUID().toString(), "toast", result.task.id, payload))
            }
            if (repository === repo) requestWorkspaceSync(forcedDomains = setOf("tasks"))
            null
        } catch (e: CancellationException) { throw e }
        catch (e: Exception) {
            if (repository !== repo) return null
            if (e is SessionExpired) { resetWorkspace(); return errorText(e) }
            if (e is ApiFailure && e.status == 409) {
                if (!preview) observer?.event(AppObserver.Event.Conflict)
                requestWorkspaceSync(forcedDomains = setOf("tasks"))
            }
            if (reopening) reopenTaskErrorText(e, display.english()) else taskErrorText(e, display.english())
        } finally {
            if (repository === repo) taskActionsInFlight = taskActionsInFlight - key
        }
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
        pastes = pastes.filterNot { it.target.selection.conversation == sessionId }
        setDrafts(sessionId, emptyList())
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
            val reserved = outbox.rows.filter { it.id == session.id }.flatMap { it.attachments }.map { it.id }.toSet() -
                local.mapNotNull { it.attachment?.id }.toSet()
            val authoritative = session.draft_attachments.filterNot { it.id in reserved }
                .associateBy { it.id }.toMutableMap()
            fun slot(attachment: Attachment, key: String) =
                AttachmentDraft(key, attachment.filename, attachment.size_bytes, attachment, uploading = false)
            val ordered = local.mapNotNull { draft ->
                val id = draft.attachment?.id
                if (id == null) draft else authoritative.remove(id)?.let { slot(it, draft.localId).copy(previewBytes = draft.previewBytes) }
            }
            session.id to (ordered + authoritative.values.map { slot(it, it.id) })
        }).filterValues { it.isNotEmpty() }
    }
    internal fun captureUploadSelection(): UploadSelection? =
        selection.takeIf { it.bot.isNotBlank() && it.conversation.isNotBlank() }
            ?.let { UploadSelection(it, workspace.account?.user_id, uploadEpoch, workspace.attachmentHost(it.bot)?.node_id.orEmpty()) }
    internal fun ensureAttachmentSession(onReady: () -> Unit) {
        attachmentPickerTarget = captureUploadSelection() ?: return
        onReady()
    }
    internal class Paste(val target: UploadSelection, val bytes: ByteArray) {
        val id = UUID.randomUUID().toString()
        val name = "Paste-$id.txt"
        var failed by mutableStateOf(false)
    }
    internal var pastes by mutableStateOf<List<Paste>>(emptyList())
        private set
    internal fun removePaste(file: Paste) { pastes = pastes - file }
    internal fun pasteText(text: String) {
        val picked = captureUploadSelection() ?: return
        val bytes = text.toByteArray()
        if (bytes.size > MAX_ATTACHMENT_BYTES || pastes.size >= MAX_CHAT_DEVICE_FILES) {
            uploadErrors = uploadErrors + (picked.selection.conversation to t("粘贴内容超过附件限制。", "Paste exceeds attachment limits."))
            return
        }
        pastes = pastes + Paste(picked, bytes)
    }
    internal fun uploadPaste(file: Paste) {
        val picked = captureUploadSelection() ?: return
        if (busy || file !in pastes || picked.selection != file.target.selection) return
        if (picked.nodeId != file.target.nodeId || picked.account != file.target.account) {
            file.failed = true
            return
        }
        addAttachments(emptyList(), picked, paste = file)
    }

    internal fun addAttachments(uris: List<Uri>, picked: UploadSelection? = captureUploadSelection(),
                                imageOnly: Boolean = false, paste: Paste? = null) = launchAction {
        picked ?: return@launchAction
        val repo = repository ?: return@launchAction
        val target = picked.selection
        val session = target.conversation
        val context = getApplication<Application>()
        fun current() = repository === repo && picked.account == workspace.account?.user_id &&
            picked.epoch == uploadEpoch && selection == target &&
            (sessionDraft(target) != null || book.sessions.any { it.id == session && it.botId == target.bot && it.topicStatus != "archived" && it.closedAt.isEmpty() })
        fun fail(message: String) { if (current()) uploadErrors = uploadErrors + (session to message) }
        val temporary = paste?.let { File(storage.attachments, it.name) }
        var accepted = false
        try {
            if (paste == null && uris.isEmpty() || !current() || sessionDraft(target) != null && outbox.has(target.conversation)) return@launchAction
            uploadingSessions = uploadingSessions + session
            uploadErrors = uploadErrors - session
            var shell: Conversation? = null
            val sources = if (temporary != null) {
                withContext(Dispatchers.IO) {
                    temporary.parentFile?.mkdirs()
                    temporary.writeBytes(paste.bytes)
                }
                listOf(androidx.core.content.FileProvider.getUriForFile(context, context.packageName + ".attachments", temporary))
            } else uris
            for (uri in sources.take(MAX_CHAT_ATTACHMENTS + MAX_CHAT_DEVICE_FILES + 1)) {
                if (!current()) break
                val file = try {
                    val source = inspectAttachments(context, listOf(uri)).single()
                    if (paste == null) source else source.copy(localId = paste.id)
                }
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
                val computer = workspace.attachmentHost(target.bot)
                if (computer?.online != true || computer.node_id != picked.nodeId) {
                    fail(t("派派所在电脑已离线，无法发送附件。", "This Pai’s computer is offline. Cannot send attachments."))
                    break
                }
                val privateUpload = image || computer.isCloud
                val existing = drafts(session)
                if (privateUpload && existing.count { it.attachment != null } >= MAX_CHAT_ATTACHMENTS ||
                    !privateUpload && existing.count { it.deviceFile != null } >= MAX_CHAT_DEVICE_FILES) {
                    fail(if (privateUpload) t("每条消息最多添加 5 个附件。", "Add up to 5 attachments per message.")
                        else t("每条消息最多添加 10 个文件。", "Add up to 10 files per message."))
                    continue
                }
                if (!current()) break
                setDrafts(session, existing + AttachmentDraft(file.localId, file.filename, file.size, sourceUri = file.uri.takeIf { image }))
                try {
                    if (shell == null) sessionDraft(target)?.let { local ->
                        newSessionDrafts = newSessionDrafts.put(local.copy(shellCreated = true))
                        shell = repo.createConversation(target.bot, session)
                        sessionDraft(target)?.let { newSessionDrafts = newSessionDrafts.put(it.copy(shellReady = true)) }
                    }
                    if (!current() || file.localId in cancelledUploads) continue
                    val completed = if (privateUpload) {
                        val bytes = readAttachment(context, file.uri)
                        if (image) {
                            require(isChatImage(bytes)) { "The selected file changed" }
                            if (existing.mapNotNull { it.attachment }.filter { it.kind == "image" }.sumOf { it.size_bytes } +
                                bytes.size > MAX_CHAT_IMAGE_BYTES) throw attachmentLimit("CHAT_IMAGE_SIZE_EXCEEDED")
                        }
                        if (!current() || file.localId in cancelledUploads) continue
                        val uploaded = repo.uploadAttachment(target.bot, session, computer.node_id, file.filename, file.mime, bytes, file.localId)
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
                        val node = computer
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
                            val job = async { requireNotNull(nodeOperations).sendChatFile(node, file, target) }
                            outgoingChatTransfers[file.localId] = job
                            try { job.await() } finally { outgoingChatTransfers.remove(file.localId) }
                        }
                        AttachmentDraft(file.localId, ref.name, ref.size_bytes, uploading = false, deviceFile = ref)
                    }
                    accepted = current() && file.localId !in cancelledUploads
                    if (accepted) setDrafts(session, drafts(session).map {
                        if (it.localId == file.localId) completed.copy(previewBytes = paste?.bytes) else it
                    }.distinctBy { it.deviceFile?.key ?: it.localId })
                } catch (e: CancellationException) { currentCoroutineContext().ensureActive() }
                catch (e: SessionExpired) { throw e }
                catch (e: Exception) {
                    fail(when {
                        privateUpload -> errorText(e)
                        else -> t("上传到 ${computer.displayName} 失败，请检查网络和磁盘空间。",
                            "Upload to ${computer.displayName} failed. Check the connection and disk space.")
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
            temporary?.delete()
            if (paste != null) {
                if (accepted) removePaste(paste) else paste.failed = true
            }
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
        pastes.firstOrNull { it.id == localId }?.let(::removePaste)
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
    private fun ownsAttachment(session: String, attachment: Attachment) =
        book.sessions.find { it.id == session }?.visibleMessages?.any { attachment in it.attachments } == true ||
            outbox.rows.any { it.id == session && attachment in it.attachments } ||
            attachmentDrafts[session]?.any { it.attachment == attachment } == true
    internal suspend fun chatImageBytes(path: String) = if (preview) null else auth.chatImageContent(path)

    suspend fun attachmentBytes(session: String, attachment: Attachment): ByteArray? {
        if (attachment.deleting || attachment.cleared || !ownsAttachment(session, attachment)) return null
        val repo = repository ?: return null
        val bytes = repo.attachmentContent(attachment)
        return bytes.takeIf { repository === repo && ownsAttachment(session, attachment) && it.size.toLong() == attachment.size_bytes }
    }
    internal suspend fun attachmentRange(session: String, attachment: Attachment, range: LongRange): ByteArray {
        val repo = repository ?: throw SessionExpired()
        if (!ownsAttachment(session, attachment)) throw CancellationException()
        val data = repo.attachmentRange(attachment, range)
        if (repository !== repo || !ownsAttachment(session, attachment)) throw CancellationException()
        return data
    }

    // Each submission has its own request lifetime. A synchronous first reply may
    // remain outstanding after the server has accepted multiple later messages.
    private fun launchChat(target: Selection, action: suspend (Repository, String) -> Unit) {
        val repo = repository ?: return
        val startedInScene = sceneGeneration
        val jobKey = UUID.randomUUID().toString()
        val job = viewModelScope.launch(start = kotlinx.coroutines.CoroutineStart.LAZY) {
            try {
                action(repo, target.conversation)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (repository === repo) {
                    if (e is SessionExpired) resetWorkspace()
                    if (!suppressMobileError(e, foreground && sceneGeneration == startedInScene)) error = e
                }
            } finally {
                if (repository === repo) chatJobs.remove(jobKey)
            }
        }
        chatJobs[jobKey] = job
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
        if (turn.canvas != null) check(reply.obj("message")?.str("session_id", id) == id)
        check(projection == null || projection.id == id && projection.botId == turn.target.bot)
        val current = book.sessions.firstOrNull { it.id == id && it.botId == turn.target.bot }
        if (current != null && projection != null && !projection.sameHistory(current)) return@withLock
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
        val stale = projection != null && projection.olderReceiptThan(base)
        val summary = projection?.takeUnless { stale } ?: base
        val known = base.messages.any { it.id == message.id || it.role == "user" && it.clientMessageId == turn.key }
        val used = if (known || stale && message.status == "queued") base else base.copy(
            revision = summary.revision, turnRevision = summary.turnRevision, updatedAt = summary.updatedAt,
            runtimeActivity = summary.runtimeActivity,
            needsYou = summary.needsYou,
            messages = base.messages.withReceipt(message),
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
        requestWorkspaceSync(forcedDomains = setOf("tasks"), sessionIds = setOf(id))
        showOperationToast("引用已失效，请重新选择。", "Reply unavailable. Select a message again.", error = true)
        return false
    }

    fun send(input: String, execute: Boolean, agent: Agent? = null, observedTurn: String? = null, queue: Boolean = false) {
        if (repository == null || !canSubmitChat(selection.bot)) return
        val target = selection
        val id = target.conversation
        if (outbox.sending(id)) return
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
        if (first != null && (outbox.has(id) || first.preparingAttachments || observedTurn != null)) return
        if (first == null && book.sessions.none { it.id == id && it.botId == target.bot && it.closedAt.isEmpty() && it.deletingAt.isEmpty() }) return
        if (!canSendAttachments(id) || target.bot.isBlank() || execute && slots.isNotEmpty() ||
            input.isBlank() && slots.isEmpty()) return
        val plain = LocalSend(draftAccountScope, target, input, slots, execute, agent, observedTurn != null && reply?.question != true,
            first, textRevisions[id], reply = reply, explicitQueue = queue && reply?.question != true,
            observedTurn = observedTurn)
        val turn = try {
            canvasFor(id)?.let { it.state.prepare(plain, it::drain) } ?: plain
        } catch (_: Exception) {
            showOperationToast("作品状态未确认，请重试。", "Could not confirm the artifact state. Try again.", error = true)
            return
        }
        outbox = outbox.begin(turn)
        replyDrafts.remove(id)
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

    internal fun canSubmitChat(bot: String) = (preview || hosts?.sync?.current?.canChat(bot) == true) &&
        book.sessions.none { it.id == selection.conversation && it.topicStatus == "archived" }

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
        if (turn.canvas != null && (canvasFor(turn.id)?.state !== turn.canvas || turn.canvas.retry(turn) == null)) {
            showOperationToast("作品已失效，请核对后重新发送。", "Check the updated artifact before sending.", error = true)
            return
        }
        if (turn.reply != null && !currentReply(turn.id, turn.reply)) return
        outbox = next
        if (turn.reply != null) acceptReply(turn)
        sessionDraft(turn.target)?.let { newSessionDrafts = newSessionDrafts.put(it.copy(submitting = true)) }
        deliver(turn)
    }

    private fun restoreSend(turn: LocalSend): Boolean {
        val draft = sessionDraft(turn.target)
        if (textRevisions[turn.id] != turn.revision || composerText(turn.target).isNotEmpty() || hasDrafts(turn.id)) {
            if (draft != null) newSessionDrafts = newSessionDrafts.put(draft.copy(submitting = false))
            return false
        }
        if (draft != null) newSessionDrafts = newSessionDrafts.put(draft.copy(text = turn.text, submitting = false))
        else {
            realTextDrafts = turn.submission.restore(realTextDrafts, textRevisions[turn.id])
            turn.reply?.let { replyDrafts[turn.id] = it }
        }
        setDrafts(turn.id, turn.slots)
        return true
    }

    private fun deliver(turn: LocalSend) = launchChat(turn.target) { repo, id ->
        if (!outbox.owns(turn)) return@launchChat
        if (!toolNetworkAvailable) {
            outbox = outbox.fail(turn, LocalSend.Failure.Offline)
            if (turn.reply != null) restoreSend(turn)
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
                        val hit = if (uncertain && (saved.isBlank() || turn.canvas != null)) try {
                            repo.findAdmission(turn)
                        } catch (_: Exception) { currentCoroutineContext().ensureActive(); null } else null
                        if (repository !== repo || !outbox.owns(turn)) return@withTimeout
                        if (hit != null) {
                            mergeChatReceipt(repo, turn, json("session_id" to id, "message" to hit))
                            if (turn.reply != null && repository === repo) acceptReply(turn)
                            requestWorkspaceSync(sessionIds = setOf(id), forcedDomains = if (turn.reply != null) setOf("tasks") else emptySet())
                        } else syncWorkspace(repo, requestedSessions = setOf(id), forceTasks = turn.reply != null, background = true)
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
            if (!preview && !hostOffline) observer?.event(when {
                uncertain -> AppObserver.Event.Unconfirmed
                failure?.status == 409 -> AppObserver.Event.Conflict
                else -> AppObserver.Event.Failure
            })
            if (hostOffline || uncertain) {
                outbox = outbox.fail(turn, if (hostOffline) LocalSend.Failure.HostOffline else LocalSend.Failure.Unconfirmed)
                if (turn.reply != null) restoreSend(turn)
                sessionDraft(turn.target)?.let { newSessionDrafts = newSessionDrafts.put(it.copy(submitting = false)) }
                return@launchChat
            }
            if (turn.canvas != null && failure?.status in setOf(403, 404, 409, 410)) {
                turn.canvas.retry(turn)?.forEach { edit ->
                    if (failure?.status == 409) turn.canvas.conflict(edit.key) else turn.canvas.revoke(edit.key.message)
                }
                canvasFor(turn.id)?.invalidate()
            }
            if (restoreSend(turn)) {
                turn.canvas?.discard(turn)
                outbox = outbox.finish(turn)
            } else outbox = outbox.fail(turn, LocalSend.Failure.Rejected)
            if (failure?.status == 409) {
                val hint = deviceFailureHint(code.orEmpty())
                    ?: ("消息未发送，请核对会话和内容。" to "Message not sent. Check the conversation and content.")
                showOperationToast(hint.first, hint.second, error = true)
                return@launchChat
            }
            throw e
        }
        if (repository === repo) requestWorkspaceSync(forcedDomains = if (turn.reply != null) setOf("tasks") else emptySet(), sessionIds = setOf(id))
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
                        if (repository !== repo) return@launch
                        if (e is ApiFailure && e.status == 409) {
                            deviceFailureHint(e.chatCode)?.let { showOperationToast(it.first, it.second, error = true) }
                        } else if (!suppressMobileError(e, foreground && sceneGeneration == startedInScene)) error = e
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
            if (it.id == event.resourceId && it.revision == null) it.copy(runtimeActivity = activity) else it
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
            if (!summary.sameHistory(current) || summary.olderReceiptThan(current)) return@withLock
            if (summary.activeTurnId == null) liveChatStreams = liveChatStreams.retire(id)
            val stopped = all && summary.runtimeActivity?.running == false
            val messages = summary.messages.ifEmpty {
                current.messages.filterNot { stopped && it.role == "user" && it.status == "queued" }
            }
            book = book.copy(sessions = book.sessions.map {
                if (it.id == id) summary.copy(messages = messages, beforeCursor = it.beforeCursor, window = it.window).mergeTopicState(it).mergeResources(it) else it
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
    fun interruptQueuedMessage(chat: Conversation, messageId: String) {
        val observedTurn = liveChatStreams.foregroundTurn(chat) ?: chat.activeTurnId
        chatControl(chat.id, messageId) { repo -> repo.interruptQueuedMessage(chat.id, messageId, observedTurn) }
    }

    fun retryMessage(sessionId: String, messageId: String) = chatControl(sessionId, messageId) { repo ->
        if (book.sessions.find { it.id == sessionId && it.topicStatus != "archived" }?.message(messageId)?.allowsRetry == true)
            repo.retryMessage(sessionId, messageId)
    }
    override fun onCleared() {
        seatLogin?.close()
        clearCanvases()
        hosts?.sync?.close()
        deviceTools.detach()
        nodeOperations?.close()
        previewChatEndpoint?.disableLiveChat()
        stopRealtime()
        authJob?.cancel()
        super.onCleared()
    }
}
