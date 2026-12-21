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
    CloudCode.AccountChanged -> t("账号已变化，请刷新后重试。", "Account changed. Refresh and retry.")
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
    var adding by remember(repo, personal) { mutableStateOf(false) }
    var login by remember(repo, personal) { mutableStateOf<CloudAccount?>(null) }
    var confirm by remember(repo, personal) { mutableStateOf<CloudAccount?>(null) }
    var testing by remember(repo, personal) { mutableStateOf<CloudAccount?>(null) }
    var editing by remember(repo, personal) { mutableStateOf<CloudAccount?>(null) }
    var keyForm by remember(repo, personal) { mutableStateOf(false) }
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
    fun addAccount(target: CloudAccount?) {
        login = target
        adding = target == null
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
    val surface = if (onboarding) Modifier.fillMaxSize().background(ProfileStyle.canvas).safeDrawingPadding()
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
                data.exec?.let { Text(model.t("默认执行模型", "Default execution model") + " · " + it.model, color = linear.muted) }
            } else {
                ProfileCard {
                    CloudChoice(model, model.t("默认对话模型", "Default chat model"), data.chat, source = source, connect = ::addAccount) {
                        catalog = catalog?.copy(chat = it); preferencesChanged()
                    }
                    if (!onboarding) {
                        ProfileDivider()
                        CloudChoice(model, model.t("默认执行模型", "Default execution model"), data.exec, exec = true,
                            source = source, connect = ::addAccount) {
                            catalog = catalog?.copy(exec = it); preferencesChanged()
                        }
                    }
                }
                val accounts = data.accounts.filter { it.linked }
                val keys = data.accounts.filter { it.key }
                Heading(model.t("账号", "Accounts")) {
                    if (accounts.isNotEmpty()) TextButton({ adding = true }, Modifier.testTag("cloud-add"), enabled = !busy) {
                        Text(model.t("＋ 添加", "+ Add"))
                    }
                }
                ProfileCard {
                    if (accounts.isEmpty()) TextButton({ adding = true }, Modifier.fillMaxWidth().testTag("cloud-add"), enabled = !busy) {
                        Text(model.t("＋ 添加账号", "+ Add account"))
                    }
                    accounts.forEachIndexed { index, a ->
                        if (index > 0) ProfileDivider()
                        var menu by remember(a) { mutableStateOf(false) }
                        Box {
                            Row(Modifier.fillMaxWidth().testTag("cloud-manage-${a.provider}")
                                .clickable(!busy) { menu = true }.padding(horizontal = 15.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically) {
                                Column(Modifier.weight(1f)) {
                                    Text(a.title, color = linear.ink)
                                    Text(when {
                                        a.ready -> model.t("已连接", "Connected")
                                        a.status == "reauth" -> model.t("需要重新登录", "Sign in again")
                                        else -> model.t("暂不可用", "Unavailable")
                                    }, color = if (a.ready) linear.success else linear.warning, fontSize = 12.sp)
                                }
                                Text("⋯", color = linear.secondary)
                            }
                            LinearDropdownMenu(menu, { menu = false }) {
                                if (a.loginMethods.isNotEmpty()) LinearDropdownItem(model.t("重新登录", "Sign in again"), {
                                    menu = false; login = a
                                })
                                LinearDropdownItem(model.t("移除账号", "Remove account"), { menu = false; confirm = a }, danger = true)
                            }
                        }
                        if (a.ready && a.quota != null) Column(Modifier.padding(horizontal = 15.dp)) {
                            QuotaLine(a.id, a.quota, model.display.english())
                        }
                    }
                }
                Heading("API Key") {
                    TextButton({ editing = null; keyForm = true }, Modifier.testTag("cloud-key-add"), enabled = !busy) {
                        Text(model.t("＋ 添加", "+ Add"))
                    }
                }
                ProfileCard {
                    if (keys.isEmpty()) Box(Modifier.fillMaxWidth().heightIn(min = 48.dp), contentAlignment = Alignment.Center) {
                        Text(model.t("暂无 API Key", "No API keys"), color = linear.muted, fontSize = 14.sp)
                    }
                    keys.forEachIndexed { index, a ->
                        if (index > 0) ProfileDivider()
                        var menu by remember(a) { mutableStateOf(false) }
                        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Column(Modifier.weight(1f).clickable(!busy) { editing = a; keyForm = true }
                                .padding(horizontal = 15.dp, vertical = 10.dp)) {
                                Text(a.title, color = linear.ink)
                                Text(when {
                                    a.status == "disabled" -> model.t("已停用", "Disabled")
                                    !a.ready -> model.t("暂不可用", "Unavailable")
                                    a.dynamic -> model.t("已连接", "Connected")
                                    else -> a.model
                                }, color = linear.muted, fontSize = 12.sp)
                            }
                            Box {
                                LinearIconAction("⋯", model.t("管理", "Manage"), enabled = !busy, onClick = { menu = true })
                                LinearDropdownMenu(menu, { menu = false }) {
                                    if (a.ready && !a.dynamic) LinearDropdownItem(model.t("测试连接", "Test connection"), { menu = false; testing = a })
                                    LinearDropdownItem(if (a.status == "disabled") model.t("启用", "Enable") else model.t("停用", "Disable"), {
                                        menu = false
                                        act { repo.saveKey(a.id, json("enabled" to (a.status == "disabled"))); changed() }
                                    })
                                    LinearDropdownItem(model.t("移除", "Remove"), { menu = false; confirm = a }, danger = true)
                                }
                            }
                        }
                    }
                }
            }
            if (onboarding) LinearSecondaryButton({ model.logout() }, Modifier.testTag("cloud-sign-out")) { Text(model.t("退出登录", "Sign out")) }
        }
    }
    if (adding) CloudSheet(model, model.t("添加账号", "Add account"), { adding = false }) {
        val services = source.accounts.filter { !it.key && !it.linked && it.loginMethods.isNotEmpty() }
        if (services.isEmpty()) Text(model.t("可用账号均已添加", "All available accounts have been added"), color = linear.muted)
        services.forEach { account ->
            Row(Modifier.fillMaxWidth().testTag("cloud-login-${account.provider}").clickable { addAccount(account) }
                .heightIn(min = 48.dp).padding(horizontal = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(account.title, Modifier.weight(1f), color = linear.ink)
                LinearChevronRight(color = linear.secondary, size = 14.dp)
            }
        }
    }
    login?.let { a ->
        CloudLoginDialog(model, repo, a, { login = null }, { login = null; model.refreshCloudWorkspace() }, {
            login = null; changed()
            model.showOperationToast("${a.title} 已连接", "${a.title} connected")
        })
    }
    if (keyForm) CloudKeyForm(model, repo, editing, { keyForm = false }) {
        changed()
        model.showOperationToast("API Key 已保存", "API key saved")
    }
    val action = confirm ?: testing
    if (action != null) {
        val deleting = confirm != null
        fun close() { confirm = null; testing = null }
        LinearDialog(::close, title = { Text(if (deleting) model.t("移除 ${action.title}？", "Remove ${action.title}?") else action.title) }, text = {
            Text(if (deleting) model.t("相关对话或任务需要重新配置。", "Affected chats or tasks will need to be reconfigured.")
            else model.t("将请求一次模型，可能产生费用。", "A model request may incur charges."))
        }, confirmButton = {
            if (deleting) LinearDangerButton({
                close()
                act {
                    repo.removeCloudAgent(action.id, action.revision.ifBlank { null })
                    changed()
                }
            }) { Text(model.t("确认移除", "Remove")) }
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
                         exec: Boolean = false, source: CloudSource? = null, connect: ((CloudAccount?) -> Unit)? = null,
                         changed: ((CloudSelection?) -> Unit)? = null) {
    val repo = model.cloudRepository ?: return
    val override = bot != null || session != null
    var open by remember(repo, bot, session) { mutableStateOf(false) }
    Row(Modifier.fillMaxWidth().background(if (override) linear.floating else ProfileStyle.card, LinearTokens.md).heightIn(min = 48.dp)
        .testTag(when { override -> "cloud-override"; exec -> "cloud-exec"; else -> "cloud-chat" })
        .clickable { open = true }.padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(title, color = linear.ink, fontSize = 14.sp)
        Text(current?.model ?: if (override) model.t("继承", "Inherit") else model.t("未选择", "Not selected"),
            Modifier.weight(1f).padding(start = 8.dp), textAlign = androidx.compose.ui.text.style.TextAlign.End,
            color = linear.muted, fontSize = 13.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Text("  ›", color = linear.muted)
    }
    if (!open) return
    var local by remember { mutableStateOf(CloudSource(reading = true)) }
    var attempt by remember { mutableIntStateOf(0) }
    var edited by remember { mutableStateOf(false) }
    var draft by remember { mutableStateOf(current) }
    var busy by remember { mutableStateOf(false) }
    var saveError by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    val cache = model.cloudDirectory
    val data = source ?: local.copy(retry = { attempt++ })
    val accounts = data.accounts.filter { it.ready }
    val value = if (edited) draft else current ?: accounts.singleOrNull()?.let { CloudSelection(it.id, "") }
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
            CloudCode.AgentMissing, CloudCode.AuthRequired, CloudCode.InvalidSelection -> {
                snapshot = null; cache.reset()
                return model.cloudError(CloudCode.from(e))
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
        accounts.isEmpty() -> model.t("请先添加或重新登录账号。", "Add an account or sign in again.")
        value == null || loading -> ""
        modelError.isNotEmpty() -> modelError
        rows.isEmpty() -> model.t("暂无可用模型", "No models available")
        value.model.isNotBlank() && option == null -> model.t("原模型 ${value.model} 已不可用，请重新选择", "Model ${value.model} is unavailable. Choose another.")
        value.thinking.isNotEmpty() && value.thinking !in levels -> model.t("原思考深度 ${value.thinking} 已不可用，请重新选择", "Thinking level ${value.thinking} is unavailable. Choose again.")
        else -> ""
    }
    CloudForm(model, title, { open = false }, valid, busy, ::save) {
        if (!override) Text(if (exec) model.t("派派默认使用这个模型在云电脑上执行任务。", "Pai uses this model for cloud tasks by default.")
            else model.t("派派默认使用这个模型回复你的消息。", "Pai uses this model to reply to your messages."),
            style = MaterialTheme.typography.bodySmall, color = linear.secondary)
        key(key, retry) {
            CloudMenu(model.t("账号", "Account"), account?.title ?: when {
                data.reading -> wait
                accounts.isEmpty() -> model.t("无可用账号", "No accounts available")
                else -> model.t("未选择", "Not selected")
            }, "cloud-account", accounts.map { it.title }, !busy && data.error.isEmpty() && (accounts.size > 1 || account == null), data.reading) {
                val next = accounts[it]
                if (next.id != account?.id) select(CloudSelection(next.id, ""))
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
                accounts.isEmpty() && data.error.isEmpty() && connect != null -> {
                    val target = data.accounts.firstOrNull { it.loginMethods.isNotEmpty() && it.status == "reauth" }
                    LinearPrimaryButton({ open = false; connect(target) }, Modifier.fillMaxWidth(), enabled = !busy) {
                        Text(when {
                            target == null -> model.t("添加账号", "Add account")
                            target.linked -> model.t("重新登录 ${target.title}", "Sign in to ${target.title} again")
                            else -> model.t("添加 ${target.title} 账号", "Add ${target.title} account")
                        })
                    }
                }
                data.error.isNotEmpty() -> LinearTextButton(data.retry, enabled = !busy) { Text(model.t("重试", "Retry")) }
                account != null && (modelError.isNotEmpty() || rows.isEmpty()) -> LinearTextButton({ retry++ }, enabled = !busy) {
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
    enum class Issue { Failed, Expired, Canceled, Callback, Network, Poll, Store }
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
            catch (_: SessionExpired) { if (usable()) expired() }
            catch (e: Exception) {
                if (!closed && active()) {
                    when (CloudCode.from(e)) {
                        CloudCode.PlatformManaged -> modeChanged()
                        CloudCode.StoreUnavailable -> issue = Issue.Store
                        else -> issue = Issue.Network
                    }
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
            else -> issue?.takeUnless { it == Issue.Poll }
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
            catch (_: SessionExpired) { if (usable()) expired(); return }
            catch (e: Exception) {
                if (!usable() || busy || session?.pendingId != id) continue
                when (CloudCode.from(e)) {
                    CloudCode.LoginMissing -> { session = null; issue = Issue.Expired }
                    CloudCode.PlatformManaged -> { modeChanged(); return }
                    else -> if (++networkFailures >= 2) issue = Issue.Poll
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
            catch (_: SessionExpired) { if (usable()) expired() }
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

    fun reset() {
        method = null
        submitted = false
        val id = session?.pendingId
        session = null; issue = null
        if (id != null) scope.launch { cancel(id) }
    }

    fun close() {
        closed = true
        reset()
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
    var openFailed by remember(state.session?.pendingId) { mutableStateOf(false) }
    var retryPoll by remember { mutableIntStateOf(0) }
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
    LaunchedEffect(state) {
        val methods = account.loginMethods
        (methods.firstOrNull { it == "device_code" } ?: methods.singleOrNull())?.let(::start)
    }
    LaunchedEffect(state.session?.pendingId, state.session?.browserUrl, state.submitted, state.busy) {
        val session = state.session ?: return@LaunchedEffect
        if (model.preview || session.flow != CloudLoginSession.Flow.CallbackUrl || state.submitted || state.busy) return@LaunchedEffect
        val value = awaitCloudCallback(session.browserUrl ?: return@LaunchedEffect, session.expiresAt) ?: return@LaunchedEffect
        if (state.session?.pendingId == session.id && !state.busy && state.usable()) {
            callback = value
            state.submit(value, ::accept, modeChanged, expired)
        }
    }
    LaunchedEffect(state.submitted, state.issue) {
        if (state.submitted || state.issue == CloudLoginState.Issue.Callback) callback = ""
    }
    LaunchedEffect(state, state.session?.pendingId, model.foreground, retryPoll) {
        if (model.foreground) state.poll(::accept, modeChanged, expired)
    }
    LaunchedEffect(copied) { if (copied) { delay(60_000); clearClip() } }
    fun cancel() { state.close(); dismiss() }
    fun instructions(method: String?) = when (method) {
        "device_code" -> if (account.provider == "kimi-coding" || account.provider == "xai")
            model.t("打开授权页确认，如有提示再输入设备码，返回后自动确认", "Approve on the sign-in page. Enter the code if asked, then return for automatic confirmation.")
            else model.t("在授权页输入设备码，返回后自动确认", "Enter the device code on the sign-in page, then return for automatic confirmation.")
        "copy_code" -> model.t("授权后，复制完整授权码并粘贴到这里", "After authorization, copy the complete authorization code and paste it here.")
        else -> if (account.provider == "google")
            model.t("授权后，粘贴 Google 提供的授权码或完整返回链接", "After authorization, paste the code or full redirect URL from Google.")
            else model.t("授权后返回派派协作。若未自动连接，即使网页打不开，也请复制浏览器地址栏的完整链接，粘贴到这里。", "Return to PaiCo after authorization. If sign-in doesn’t finish, copy the full address from your browser and paste it here, even if the page won’t load.")
    }
    CloudSheet(model, account.title, ::cancel, closeTag = "cloud-cancel-login") {
        val session = state.session
        val browser = session?.browserUrl
        when {
            state.method == null -> account.loginMethods.forEach { method ->
                Row(Modifier.fillMaxWidth().testTag("cloud-method-$method").clickable { start(method) }
                    .heightIn(min = 48.dp).padding(8.dp), verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f).padding(end = 8.dp)) {
                        Text(when (method) {
                            "copy_code" -> model.t("复制授权码", "Copy authorization code")
                            "device_code" -> model.t("使用设备码", "Use device code")
                            else -> model.t("浏览器登录", "Browser sign-in")
                        }, color = linear.ink)
                        Text(if (method == "browser") model.t("授权后，粘贴完整返回链接", "Paste the full redirect URL after authorization")
                            else instructions(method), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                    }
                    LinearChevronRight(color = linear.secondary, size = 14.dp)
                }
            }
            session != null && browser != null && session.flow != null -> {
                if (!state.submitted) Text(instructions(state.method), color = linear.secondary)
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
                LinearPrimaryButton({
                    openFailed = !model.preview && runCatching {
                        context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(browser)))
                    }.isFailure
                }, Modifier.fillMaxWidth().testTag("cloud-browser")) {
                    Text(if (openFailed) model.t("重试打开授权页", "Retry opening sign-in page") else model.t("打开授权页", "Open sign-in page"))
                }
                if (openFailed) Text(model.t("无法打开授权页，请检查浏览器。", "Couldn’t open the sign-in page. Check your browser."), color = linear.danger)
                if (session.flow != CloudLoginSession.Flow.DeviceCode && !state.submitted) {
                    LinearInput(callback, { if (it.length <= 8192) callback = it }, Modifier.fillMaxWidth().testTag("cloud-callback"),
                        singleLine = true, placeholder = { Text(when {
                            account.provider == "google" -> model.t("授权码或完整返回链接", "Code or full redirect URL")
                            session.flow == CloudLoginSession.Flow.CopyCode -> model.t("完整授权码", "Full authorization code")
                            else -> model.t("完整返回链接", "Full redirect URL")
                        }) },
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
                        visualTransformation = PasswordVisualTransformation())
                    LinearSecondaryButton({ state.submit(callback.trim(), ::accept, modeChanged, expired) },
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
                CloudLoginState.Issue.Store -> model.t("密钥存储暂不可用，请稍后重试。", "Key storage is unavailable. Try again later.")
                CloudLoginState.Issue.Poll -> model.t("暂时无法确认登录状态，请重试。", "Can’t check sign-in status. Try again.")
                CloudLoginState.Issue.Network -> model.cloudError(CloudCode.Unavailable)
            }
            Text(message, Modifier.testTag("cloud-login-error"), color = linear.danger, style = MaterialTheme.typography.bodySmall)
            val method = state.method
            if (session == null && method != null) LinearSecondaryButton({ start(method) }, Modifier.testTag("cloud-retry-login"), enabled = !state.busy) {
                Text(model.t("重试", "Retry"))
            }
        }
        if (state.issue == CloudLoginState.Issue.Poll) LinearTextButton({ retryPoll++ }) {
            Text(model.t("重试", "Retry"))
        }
        val other = account.loginMethods.firstOrNull { it != state.method }
        if (state.method != null && other != null && (!state.submitted || session == null) && !state.busy) {
            LinearTextButton({ state.reset(); start(other) }, Modifier.testTag("cloud-method-$other")) {
                Text(when (other) {
                    "browser" -> model.t("改用浏览器登录", "Use browser sign-in")
                    "device_code" -> model.t("改用设备码登录", "Use device code")
                    else -> model.t("改用授权码登录", "Use authorization code")
                })
            }
        }
    }
}

@Composable internal fun LoginStatus(text: String) {
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = linear.muted)
        Text(text, color = linear.muted, style = MaterialTheme.typography.bodySmall)
    }
}
