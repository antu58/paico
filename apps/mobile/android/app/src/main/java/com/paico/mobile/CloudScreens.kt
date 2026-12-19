package com.paico.mobile

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.PersistableBundle
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.isActive
import java.time.Instant
import java.util.UUID

private fun AppModel.cloudError(code: CloudCode?) = code?.let { cliHint(it.wire, display.english()) } ?: when (code) {
    CloudCode.InvalidCallback -> t("请检查回调链接或授权码，然后重试。", "Check the callback link or authorization code, then try again.")
    CloudCode.InvalidSelection -> t("可用模型已变化，请重新选择。", "Available models changed. Choose again.")
    CloudCode.LoginMissing -> t("登录已过期，请重试。", "Sign-in expired. Try again.")
    CloudCode.AgentMissing -> t("账号已移除。", "Account removed.")
    CloudCode.TestLimit -> t("请稍后再测试。", "Wait a moment before testing again.")
    CloudCode.TestFailed -> t("连接失败，请检查账号和模型。", "Connection failed. Check the account and model.")
    CloudCode.SetupRequired -> t("请先完成派派引擎设置。", "Finish setting up Pai Engine first.")
    else -> t("暂时无法连接派派引擎，请重试。", "Pai Engine isn’t reachable right now. Try again.")
}

@Composable
internal fun CloudPanel(model: AppModel, onboarding: Boolean) {
    val repo = model.cloudRepository ?: return
    val personal = model.workspace.cloudSetup?.userManagedModels == true
    val scope = rememberCoroutineScope()
    var catalog by remember(repo, personal) { mutableStateOf<CloudCatalog?>(null) }
    var source by remember(repo, personal) { mutableStateOf(CloudSource()) }
    var revision by remember { mutableIntStateOf(0) }
    var message by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var login by remember(personal) { mutableStateOf<CloudAccount?>(null) }
    var confirm by remember(personal) { mutableStateOf<CloudAccount?>(null) }
    var testing by remember(personal) { mutableStateOf<CloudAccount?>(null) }
    var editing by remember(personal) { mutableStateOf<CloudAccount?>(null) }
    var keyForm by remember(personal) { mutableStateOf(false) }
    fun preferencesChanged() {
        model.cloudDirectory.invalidateListing()
        message = ""; revision++
        model.refreshCloudWorkspace()
    }
    fun changed() {
        model.cloudDirectory.reset()
        catalog = null
        source = CloudSource(reading = true)
        preferencesChanged()
    }
    fun failed(e: Exception) {
        if (e is CancellationException) throw e
        if (e is SessionExpired) { model.cloudSessionExpired(repo); return }
        if (CloudCode.from(e) == CloudCode.PlatformManaged) model.refreshCloudWorkspace()
        message = model.cloudError(CloudCode.from(e))
    }
    fun act(block: suspend () -> Unit) {
        if (busy) return
        busy = true; message = ""
        scope.launch {
            try { block() } catch (e: Exception) { failed(e) } finally { busy = false }
        }
    }
    fun remove(account: CloudAccount, confirmed: Boolean = false) = act {
        try { repo.removeCloudAgent(account.id, if (confirmed) account.revision else null); changed() }
        catch (e: CloudFailure) { if (e.code == CloudCode.ConfirmLast) confirm = account else throw e }
    }
    LaunchedEffect(repo, personal, revision, model.cloudRefresh) {
        source = source.copy(reading = true, error = "")
        message = ""
        try {
            val result = model.cloudDirectory.catalog(repo, model.cloudRefresh)
            currentCoroutineContext().ensureActive()
            catalog = result
            source = CloudSource(result.accounts, retry = { revision++ })
            if (personal) result.accounts.filter { it.ready && (it.id == result.chat?.account_id || it.id == result.exec?.account_id) }
                .forEach { account ->
                    launch {
                        try { model.cloudDirectory.models(repo, account.directoryKey) }
                        catch (e: Exception) {
                            currentCoroutineContext().ensureActive()
                            if (e is SessionExpired || CloudCode.from(e) == CloudCode.PlatformManaged) failed(e)
                        }
                    }
                }
        } catch (e: Exception) {
            currentCoroutineContext().ensureActive()
            failed(e)
            source = source.copy(reading = false, error = message, retry = { revision++ })
        }
    }
    val surface = if (onboarding) Modifier.fillMaxSize().background(linear.panel).safeDrawingPadding()
        .verticalScroll(rememberScrollState()).padding(18.dp).testTag("cloud-onboarding") else Modifier.fillMaxWidth()
    Column(surface, horizontalAlignment = Alignment.CenterHorizontally) {
        Column(Modifier.widthIn(max = 520.dp).fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (onboarding) Text(model.t("云端模型账号", "Cloud model accounts"), color = linear.ink,
                fontSize = 21.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.padding(vertical = 10.dp))
            if (message.isNotBlank()) Text(message, color = linear.secondary)
            val data = catalog
            if (data != null && source.error.isNotEmpty()) LinearTextButton(source.retry) { Text(model.t("重试", "Retry")) }
            if (data == null) {
                if (message.isBlank()) CircularProgressIndicator(Modifier.size(20.dp), color = linear.muted)
                else LinearTextButton({ revision++ }) { Text(model.t("重试", "Retry")) }
            } else if (!personal) {
                Heading(model.t("平台统一配置", "Managed by the platform"))
                Text(data.chat?.model ?: "—", Modifier.testTag("cloud-platform-models"), color = linear.ink)
                data.exec?.let { Text(model.t("云电脑执行", "Cloud execution") + " · " + it.model, color = linear.muted) }
            } else {
                CloudChoice(model, model.t("默认对话", "Default chat"), data.chat, source = source) { catalog = catalog?.copy(chat = it); preferencesChanged() }
                if (!onboarding && (data.exec != null || data.accounts.any { it.id == "oauth_google" && it.ready }))
                    CloudChoice(model, model.t("云电脑执行", "Cloud execution"), data.exec, exec = true, source = source) { catalog = catalog?.copy(exec = it); preferencesChanged() }
                Heading(model.t("账号登录", "Account sign-in"))
                Column(Modifier.fillMaxWidth().background(linear.floating, LinearTokens.md)) {
                    data.accounts.filterNot { it.key }.forEachIndexed { index, a ->
                        if (index > 0) HorizontalDivider(color = linear.border)
                        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Row(Modifier.weight(1f).testTag("cloud-login-${a.provider}").heightIn(min = 48.dp)
                                .clickable(!busy && a.methods.isNotEmpty()) { login = a }.padding(horizontal = 12.dp),
                                verticalAlignment = Alignment.CenterVertically) {
                                Text(model.t("登录 ${a.title} 账号", "Sign in to ${a.title}"), Modifier.weight(1f), color = linear.ink, fontSize = 14.sp)
                                Text(when { a.ready -> "✓"; a.status == "reauth" -> "!"; else -> "›" }, color = linear.muted)
                            }
                            if (a.status != "disconnected") LinearTextButton({ remove(a) }) { Text(model.t("移除", "Remove")) }
                        }
                    }
                }
                Heading("API Key") {
                    LinearTextButton({ editing = null; keyForm = true }, Modifier.testTag("cloud-key-add")) { Text(model.t("添加", "Add")) }
                }
                data.accounts.filter { it.key }.forEach { a ->
                    key(a.id) {
                        var menu by remember { mutableStateOf(false) }
                        Row(Modifier.fillMaxWidth().background(linear.floating, LinearTokens.md), verticalAlignment = Alignment.CenterVertically) {
                            Column(Modifier.weight(1f).clickable { editing = a; keyForm = true }.padding(12.dp)) {
                                Text(a.title, color = linear.ink)
                                Text(a.model, color = linear.muted, fontSize = 12.sp)
                            }
                            Box {
                                LinearIconAction("⋯", model.t("管理", "Manage"), onClick = { menu = true })
                                LinearDropdownMenu(menu, { menu = false }) {
                                    if (a.ready) LinearDropdownItem(model.t("测试连接", "Test connection"), { menu = false; testing = a })
                                    LinearDropdownItem(if (a.status == "disabled") model.t("启用", "Enable") else model.t("停用", "Disable"), {
                                        menu = false
                                        act { repo.saveKey(a.id, json("enabled" to (a.status == "disabled"))); changed() }
                                    })
                                    LinearDropdownItem(model.t("移除", "Remove"), { menu = false; remove(a) }, danger = true)
                                }
                            }
                        }
                    }
                }
            }
            if (onboarding) LinearSecondaryButton({ model.logout() }, Modifier.testTag("cloud-sign-out")) { Text(model.t("退出登录", "Sign out")) }
        }
    }
    login?.let { a ->
        CloudLoginDialog(model, repo, a, { login = null }, { login = null; model.refreshCloudWorkspace() }, { login = null; changed() })
    }
    if (keyForm) CloudKeyForm(model, repo, editing, { keyForm = false }, ::changed)
    val action = confirm ?: testing
    if (action != null) {
        val deleting = confirm != null
        fun close() { confirm = null; testing = null }
        LinearDialog(::close, title = { Text(action.title) }, text = {
            Text(if (deleting) model.t("相关对话或任务需要重新配置。", "Affected chats or tasks will need to be reconfigured.")
            else model.t("将请求一次模型，可能产生费用。", "A model request may incur charges."))
        }, confirmButton = {
            if (deleting) LinearDangerButton({ close(); remove(action, true) }) { Text(model.t("确认移除", "Remove")) }
            else LinearPrimaryButton({ close(); act { repo.testKey(action.id); message = model.t("连接成功", "Connected") } }) {
                Text(model.t("测试", "Test"))
            }
        }, dismissButton = { LinearTextButton(::close) { Text(model.t("取消", "Cancel")) } })
    }
}

internal data class CloudSource(val accounts: List<CloudAccount> = emptyList(), val reading: Boolean = false,
                               val error: String = "", val retry: () -> Unit = {})

@Composable
internal fun CloudChoice(model: AppModel, title: String, current: CloudSelection?, bot: String? = null, session: String? = null,
                         exec: Boolean = false, source: CloudSource? = null, changed: ((CloudSelection?) -> Unit)? = null) {
    val repo = model.cloudRepository ?: return
    val override = bot != null || session != null
    var open by remember(repo, bot, session) { mutableStateOf(false) }
    Row(Modifier.fillMaxWidth().background(linear.floating, LinearTokens.md).heightIn(min = 48.dp)
        .testTag(when { override -> "cloud-override"; exec -> "cloud-exec"; else -> "cloud-chat" })
        .clickable { open = true }.padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(title, color = linear.ink, fontSize = 14.sp)
        Spacer(Modifier.weight(1f))
        Text(current?.model ?: if (override) model.t("继承", "Inherit") else model.t("选择模型", "Choose model"),
            color = linear.muted, fontSize = 13.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Text("  ›", color = linear.muted)
    }
    if (!open) return
    var local by remember { mutableStateOf(CloudSource(reading = true)) }
    var attempt by remember { mutableIntStateOf(0) }
    var edited by remember { mutableStateOf(false) }
    var draft by remember { mutableStateOf(current) }
    val value = if (edited) draft else current
    val drafts = remember { mutableMapOf<CloudDirectory.Key, CloudSelection>() }
    var busy by remember { mutableStateOf(false) }
    var saveError by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    val cache = model.cloudDirectory
    val data = source ?: local.copy(retry = { attempt++ })
    val accounts = data.accounts.filter { it.ready && (!exec || it.id == "oauth_google") }
    val account = accounts.find { it.id == value?.account_id }
    val key = account?.directoryKey
    var retry by remember(key) { mutableIntStateOf(0) }
    var snapshot by remember(key, retry) { mutableStateOf(key?.let(cache::snapshot)) }
    var loading by remember(key, retry) { mutableStateOf(key != null && (retry > 0 || snapshot?.let(cache::fresh) != true)) }
    var modelError by remember(key, retry) { mutableStateOf("") }
    LaunchedEffect(snapshot, key, retry) {
        val entry = snapshot ?: return@LaunchedEffect
        if (entry.rows.isNotEmpty()) {
            delay(cache.remaining(entry))
            snapshot = null
            modelError = model.t("模型目录已过期，请刷新", "Model list expired. Refresh to continue.")
        }
    }
    val rows = snapshot?.rows.orEmpty()
    val option = rows.find { it.id == value?.model }
    val levels = option?.thinking.orEmpty()
    val ready = !data.reading && data.error.isEmpty() && account != null && !loading && modelError.isEmpty()
    val valid = if (value == null) edited && (override || exec)
        else ready && option != null && (value.thinking.isEmpty() || value.thinking in levels)
    fun select(next: CloudSelection?) {
        draft = next; edited = true; saveError = ""
    }
    suspend fun failure(e: Exception, fallback: String = model.cloudError(CloudCode.from(e))): String {
        if (e is CancellationException) throw e
        currentCoroutineContext().ensureActive()
        if (e is SessionExpired) {
            model.cloudSessionExpired(repo)
            return model.t("请重新登录派派协作", "Sign in to PaiCo again")
        }
        when (CloudCode.from(e)) {
            CloudCode.PlatformManaged -> { snapshot = null; cache.reset(); model.refreshCloudWorkspace() }
            CloudCode.AgentMissing, CloudCode.AuthRequired -> {
                snapshot = null; cache.reset()
                return model.t("请重新连接该账号", "Reconnect this account")
            }
            else -> return fallback
        }
        return model.cloudError(CloudCode.from(e))
    }
    if (source == null) LaunchedEffect(repo, model.cloudRefresh, attempt) {
        local = local.copy(reading = true, error = "")
        try {
            val result = cache.catalog(repo, model.cloudRefresh)
            currentCoroutineContext().ensureActive()
            local = CloudSource(result.accounts)
        } catch (e: Exception) { local = local.copy(reading = false, error = failure(e)) }
    }
    LaunchedEffect(repo, key, retry) {
        if (key != null) try {
            val result = cache.models(repo, key, force = retry > 0)
            currentCoroutineContext().ensureActive()
            snapshot = result
        } catch (e: Exception) {
            modelError = failure(e, if (snapshot == null) model.t("模型加载失败", "Failed to load models")
                else model.t("模型未能刷新，显示上次结果", "Could not refresh. Showing previous models."))
        } finally { if (currentCoroutineContext().isActive) loading = false }
    }
    fun save() {
        if (!valid || busy) return
        busy = true; saveError = ""
        scope.launch {
            try {
                repo.saveCloud(value, bot, session, exec)
                currentCoroutineContext().ensureActive()
                if (!override && !exec && model.workspace.cloudSetup?.needsSetup == true) model.openExistingCloudWelcome()
                if (changed != null) changed(value) else model.cloudOverrideSaved(bot, session, value)
                open = false
            } catch (e: Exception) {
                val message = failure(e)
                if (value != null && snapshot == null) modelError = message else saveError = message
            } finally { busy = false }
        }
    }
    val wait = model.t("加载中…", "Loading…")
    val issue = when {
        data.error.isNotEmpty() -> data.error
        data.reading -> ""
        account == null && value != null -> model.t("请重新连接该账号或选择其他账号", "Reconnect this account or choose another")
        accounts.isEmpty() -> model.t("暂无已连接账号", "No accounts connected")
        value == null || loading -> ""
        modelError.isNotEmpty() -> modelError
        rows.isEmpty() -> model.t("暂无可用模型", "No models available")
        value.model.isNotBlank() && option == null -> model.t("原模型 ${value.model} 已不可用，请重新选择", "Model ${value.model} is unavailable. Choose another.")
        value.thinking.isNotEmpty() && value.thinking !in levels -> model.t("原思考深度 ${value.thinking} 已不可用，请重新选择", "Thinking level ${value.thinking} is unavailable. Choose again.")
        else -> ""
    }
    CloudForm(model, title, { open = false }, valid, busy, ::save) {
        key(key, retry) {
            val saved = data.accounts.find { it.id == value?.account_id }
            CloudMenu(model.t("账号", "Account"), saved?.title ?: if (data.reading) wait else model.t("选择账号", "Choose account"),
                "cloud-account", accounts.map { it.title }, !busy && data.error.isEmpty(), data.reading) {
                val next = accounts[it]
                if (next.id != account?.id) {
                    if (key != null && value != null) drafts[key] = value
                    select(drafts[next.directoryKey] ?: CloudSelection(next.id, ""))
                }
            }
            CloudMenu(model.t("模型", "Model"), value?.model?.takeIf { it.isNotEmpty() } ?: if (loading) wait else model.t("选择模型", "Choose model"),
                "cloud-model", rows.map { it.id }, !busy && ready, loading) {
                if (value != null && rows[it].id != value.model) select(value.copy(model = rows[it].id, thinking = ""))
            }
            val default = model.t("默认", "Default")
            val thinking = when {
                !value?.thinking.isNullOrEmpty() -> value?.thinking
                option != null && levels.isEmpty() -> model.t("不支持", "Not supported")
                !value?.model.isNullOrEmpty() -> default
                loading -> wait
                else -> "—"
            }
            CloudMenu(model.t("思考深度", "Thinking"), thinking, "cloud-thinking", listOf(default) + levels,
                !busy && ready && levels.isNotEmpty(), loading) {
                select(value?.copy(thinking = levels.getOrNull(it - 1).orEmpty()))
            }
        }
        if (issue.isNotEmpty()) {
            Text(issue, color = linear.danger)
            when {
                data.error.isNotEmpty() || account == null -> LinearTextButton(data.retry, enabled = !busy) { Text(model.t("重试", "Retry")) }
                modelError.isNotEmpty() || rows.isEmpty() -> LinearTextButton({ retry++ }, enabled = !busy) {
                    Text(if (modelError.isEmpty()) model.t("刷新", "Refresh") else model.t("重试", "Retry"))
                }
                option != null && levels.isEmpty() -> LinearTextButton({ select(value?.copy(thinking = "")) }, enabled = !busy) {
                    Text(model.t("恢复默认", "Use default"))
                }
            }
        }
        if (saveError.isNotEmpty()) Text(saveError, color = linear.danger)
        if ((override || exec) && value != null) LinearTextButton({ select(null) }, enabled = !busy) {
            Text(if (exec) model.t("清除", "Clear") else model.t("恢复继承", "Inherit"))
        }
    }
}

internal class CloudLoginState(private val repo: Repository, private val scope: CoroutineScope, private val active: () -> Boolean) {
    enum class Issue { Failed, Expired, Canceled, Callback, Network }
    var method by mutableStateOf<String?>(null)
        private set
    var session by mutableStateOf<CloudLoginSession?>(null)
        private set
    var busy by mutableStateOf(false)
        private set
    var submitted by mutableStateOf(false)
        private set
    var issue by mutableStateOf<Issue?>(null)
        private set
    private var closed = false
    private var pollingStarted = false
    private var polls = 0
    private var networkFailures = 0

    fun start(id: String, method: String, accept: suspend (CloudLoginSession) -> Unit, modeChanged: () -> Unit, expired: () -> Unit) {
        if (closed || busy || session != null || !active()) return
        this.method = method
        pollingStarted = false
        busy = true; submitted = false; issue = null; session = null; polls = 0; networkFailures = 0
        // If the dialog leaves during POST, retrieve its session ID so it can still be canceled.
        scope.launch {
            try {
                val next = repo.startCloudLogin(id, method)
                if (closed || !active()) {
                    if (active()) next.pendingId?.let { id -> cancel(id) }
                } else accept(next)
            } catch (e: CancellationException) { throw e }
            catch (_: SessionExpired) { expired() }
            catch (e: Exception) {
                if (!closed && active()) {
                    if (CloudCode.from(e) == CloudCode.PlatformManaged) modeChanged() else issue = Issue.Network
                }
            } finally { busy = false }
        }
    }

    fun accept(next: CloudLoginSession, completed: () -> Unit) {
        if (!usable() || (session != null && session?.id != next.id)) return
        networkFailures = 0
        session = next.takeIf { it.status == CloudLoginSession.Status.Pending }
        if (next.status == CloudLoginSession.Status.Completed) {
            closed = true
            completed()
            return
        }
        issue = when (next.status) {
            CloudLoginSession.Status.Failed -> Issue.Failed
            CloudLoginSession.Status.Expired -> Issue.Expired
            CloudLoginSession.Status.Canceled -> Issue.Canceled
            else -> issue
        }
    }

    fun usable() = !closed && active()

    suspend fun poll(accept: suspend (CloudLoginSession) -> Unit, modeChanged: () -> Unit, expired: () -> Unit) {
        if (session == null) return
        var resuming = pollingStarted
        pollingStarted = true
        while (usable()) {
            val previous = session ?: return
            val id = previous.pendingId ?: return
            val immediate = resuming
            resuming = false
            if (!immediate) {
                delay(if (networkFailures > 0) minOf(15_000L, 2_000L shl minOf(networkFailures, 3)) else if (polls < 5) 2_000L else 4_000L)
            }
            if (!usable() || session?.pendingId != id) return
            if (busy) continue
            if (!immediate && previous.expiresAt <= Instant.now()) {
                session = null; issue = Issue.Expired
                scope.launch { cancel(id) }
                return
            }
            try {
                polls++
                val next = repo.cloudLogin(id)
                currentCoroutineContext().ensureActive()
                if (usable() && !busy && session?.pendingId == id) accept(next)
            } catch (e: CancellationException) { throw e }
            catch (_: SessionExpired) { expired(); return }
            catch (e: Exception) {
                if (!usable() || busy || session?.pendingId != id) continue
                when (CloudCode.from(e)) {
                    CloudCode.LoginMissing -> { session = null; issue = Issue.Expired }
                    CloudCode.PlatformManaged -> { modeChanged(); return }
                    else -> networkFailures++
                }
            }
        }
    }

    fun submit(callback: String, accept: suspend (CloudLoginSession) -> Unit, modeChanged: () -> Unit, expired: () -> Unit) {
        val id = session?.pendingId ?: return
        if (!usable() || busy || submitted || session?.flow !in listOf(CloudLoginSession.Flow.CallbackUrl, CloudLoginSession.Flow.CopyCode)) return
        if (!CloudLoginSession.validCallback(callback)) { issue = Issue.Callback; return }
        busy = true; issue = null
        scope.launch {
            try {
                val next = try { repo.submitCloudCallback(id, callback) }
                catch (e: CloudFailure) { if (e.code == CloudCode.LoginNotPending) repo.cloudLogin(id) else throw e }
                if (usable()) { submitted = true; accept(next) }
            } catch (e: CancellationException) { throw e }
            catch (_: SessionExpired) { expired() }
            catch (e: Exception) {
                if (usable()) when (CloudCode.from(e)) {
                    CloudCode.InvalidCallback -> issue = Issue.Callback
                    CloudCode.LoginMissing -> { session = null; issue = Issue.Expired }
                    CloudCode.PlatformManaged -> modeChanged()
                    else -> issue = Issue.Network
                }
            } finally { busy = false }
        }
    }

    private suspend fun cancel(id: String) {
        if (active()) try { repo.cancelCloudLogin(id) }
        catch (e: CancellationException) { throw e }
        catch (_: Exception) { /* The server also bounds the lifetime of the session. */ }
    }

    fun close() {
        closed = true
        val id = session?.pendingId
        session = null; issue = null
        if (id != null) scope.launch { cancel(id) }
    }
}

@Composable
private fun CloudLoginDialog(model: AppModel, repo: Repository, account: CloudAccount,
                             dismiss: () -> Unit, modeChanged: () -> Unit, completed: () -> Unit) {
    val state = remember(repo) { CloudLoginState(repo, model.cloudScope) { model.cloudRepository === repo } }
    val context = LocalContext.current
    val clipboard = remember(context) { context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager }
    val clipLabel = remember { UUID.randomUUID().toString() }
    var callback by remember(state.session?.pendingId) { mutableStateOf("") }
    var copied by remember { mutableStateOf(false) }
    fun clearClip() {
        if (copied && !model.preview && clipboard.primaryClipDescription?.label == clipLabel && android.os.Build.VERSION.SDK_INT >= 28)
            clipboard.clearPrimaryClip()
        copied = false
    }
    val expired = { model.cloudSessionExpired(repo) }
    suspend fun accept(next: CloudLoginSession) {
        if (!state.usable()) return
        if (next.deviceCode == null) clearClip()
        state.accept(next, completed)
    }
    fun start(method: String) {
        callback = ""; clearClip()
        state.start(account.id, method, ::accept, modeChanged, expired)
    }
    DisposableEffect(state) { onDispose { callback = ""; clearClip(); state.close() } }
    LaunchedEffect(state) { account.methods.singleOrNull()?.let(::start) }
    LaunchedEffect(state, state.session?.pendingId, model.foreground) {
        if (model.foreground) state.poll(::accept, modeChanged, expired)
    }
    LaunchedEffect(copied) { if (copied) { delay(60_000); clearClip() } }
    fun cancel() { state.close(); dismiss() }
    Dialog(onDismissRequest = ::cancel, properties = DialogProperties(usePlatformDefaultWidth = false,
        securePolicy = if (model.preview) SecureFlagPolicy.Inherit else SecureFlagPolicy.SecureOn)) {
        ToastDialogHost()
        Surface(Modifier.widthIn(max = 510.dp).fillMaxWidth(0.92f), shape = LinearTokens.floating,
            color = linear.floating, border = linearFloatingBorder, tonalElevation = 0.dp) {
            Column {
                LinearTopBar(
                    tag = "cloud-login-top-bar",
                    title = { Text(account.title) },
                    containerColor = linear.floating,
                    navigationIcon = {
                        LinearIconAction("×", model.t("取消", "Cancel"), modifier = Modifier.testTag("cloud-cancel-login"), onClick = ::cancel)
                    }
                )
                Column(Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState()).padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(14.dp)) {
                    val session = state.session
                    val browser = session?.browserUrl
                    when {
                        state.method == null -> account.methods.forEach { method ->
                            LinearSecondaryButton({ start(method) }, Modifier.fillMaxWidth().testTag("cloud-method-$method")) {
                                Text(when (method) {
                                    "copy_code" -> model.t("复制授权码", "Copy authorization code")
                                    "device_code" -> model.t("使用设备码", "Use device code")
                                    else -> model.t("浏览器登录", "Browser sign-in")
                                })
                            }
                        }
                        session != null && browser != null -> {
                            val code = session.deviceCode
                            if (code != null) Surface(shape = LinearTokens.md, color = linear.raised) {
                                Row(Modifier.fillMaxWidth().padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                                    Text(code, Modifier.weight(1f).testTag("cloud-device-code"), fontFamily = FontFamily.Monospace, color = linear.ink)
                                    LinearTextButton({
                                        if (!model.preview) clipboard.setPrimaryClip(ClipData.newPlainText(clipLabel, code).apply {
                                            description.extras = PersistableBundle().apply { putBoolean("android.content.extra.IS_SENSITIVE", true) }
                                        })
                                        copied = true
                                    }, Modifier.testTag("cloud-copy-code")) {
                                        Text(if (copied) model.t("已复制", "Copied") else model.t("复制", "Copy"))
                                    }
                                }
                            }
                            LinearPrimaryButton({ if (!model.preview) runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(browser))) } },
                                Modifier.testTag("cloud-browser")) { Text(model.t("在浏览器中授权", "Authorize in browser")) }
                            if (session.flow != CloudLoginSession.Flow.DeviceCode && !state.submitted) {
                                LinearInput(callback, { if (it.length <= 8192) callback = it }, Modifier.fillMaxWidth().testTag("cloud-callback"),
                                    singleLine = true, placeholder = { Text(if (session.flow == CloudLoginSession.Flow.CopyCode) model.t("授权码 code#state", "Code#state") else model.t("回跳链接", "Redirect URL")) },
                                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
                                    visualTransformation = PasswordVisualTransformation())
                                LinearSecondaryButton({ val value = callback.trim(); callback = ""; state.submit(value, ::accept, modeChanged, expired) },
                                    Modifier.testTag("cloud-submit-callback"), !state.busy && CloudLoginSession.validCallback(callback.trim())) {
                                    Text(model.t("提交", "Submit"))
                                }
                            }
                            if (session.flow == CloudLoginSession.Flow.DeviceCode || state.submitted || state.busy)
                                LoginStatus(model.t("等待授权…", "Waiting for authorization…"))
                        }
                        session != null || state.busy -> LoginStatus(model.t("正在准备授权页…", "Preparing the authorization page…"))
                    }
                    state.issue?.let { issue ->
                        val message = when (issue) {
                            CloudLoginState.Issue.Failed -> model.t("未能完成登录，请重试。", "Sign-in didn’t complete. Try again.")
                            CloudLoginState.Issue.Expired -> model.cloudError(CloudCode.LoginMissing)
                            CloudLoginState.Issue.Canceled -> model.t("登录已取消。", "Sign-in was canceled.")
                            CloudLoginState.Issue.Callback -> model.cloudError(CloudCode.InvalidCallback)
                            CloudLoginState.Issue.Network -> model.cloudError(CloudCode.Unavailable)
                        }
                        Text(message, Modifier.testTag("cloud-login-error"), color = linear.danger, style = MaterialTheme.typography.bodySmall)
                        val method = state.method
                        if (session == null && method != null) LinearSecondaryButton({ start(method) }, Modifier.testTag("cloud-retry-login"), enabled = !state.busy) {
                            Text(model.t("重试", "Retry"))
                        }
                    }
                }
            }
        }
    }
}

@Composable private fun LoginStatus(text: String) {
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = linear.muted)
        Text(text, color = linear.muted, style = MaterialTheme.typography.bodySmall)
    }
}
