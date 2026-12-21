package com.paico.mobile

import android.content.Intent
import android.net.Uri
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
    CloudCode.InvalidSelection -> t("可用模型已变化，请重新选择。", "Available models changed. Choose again.")
    CloudCode.AgentMissing -> t("账号已移除。", "Account removed.")
    CloudCode.SetupRequired -> t("云端模型不可用，请选择其他模型或联系管理员。", "Choose another cloud model or contact your administrator.")
    else -> t("暂时无法连接派派引擎，请重试。", "Pai Engine isn’t reachable right now. Try again.")
}

@Composable
internal fun CloudPanel(model: AppModel) {
    val repo = model.cloudRepository ?: return
    var catalog by remember(repo) { mutableStateOf<CloudCatalog?>(null) }
    var source by remember(repo) { mutableStateOf(CloudSource()) }
    var revision by remember { mutableIntStateOf(0) }
    var message by remember { mutableStateOf("") }
    fun preferencesChanged() {
        model.cloudDirectory.invalidateListing()
        message = ""; revision++
        model.refreshCloudWorkspace()
    }
    fun failed(e: Exception) {
        if (e is SessionExpired) { model.cloudSessionExpired(repo); return }
        message = model.cloudError(CloudCode.from(e))
    }
    LaunchedEffect(repo, revision, model.cloudRefresh) {
        source = source.copy(reading = true, error = "")
        message = ""
        try {
            val result = model.cloudDirectory.catalog(repo, model.cloudRefresh)
            currentCoroutineContext().ensureActive()
            catalog = result
            source = CloudSource(result.accounts, retry = { revision++ })
            result.accounts.filter { it.ready && (it.id == result.chat?.account_id || it.id == result.exec?.account_id) }
                .forEach { account ->
                    launch {
                        try { model.cloudDirectory.models(repo, account.directoryKey) }
                        catch (e: Exception) {
                            currentCoroutineContext().ensureActive()
                            if (e is SessionExpired) failed(e)
                        }
                    }
                }
        } catch (e: Exception) {
            currentCoroutineContext().ensureActive()
            failed(e)
            source = source.copy(reading = false, error = message, retry = { revision++ })
        }
    }
    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally) {
        Column(Modifier.widthIn(max = 520.dp).fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (message.isNotBlank()) Text(message, color = linear.secondary)
            val data = catalog
            if (data != null && source.error.isNotEmpty()) LinearTextButton(source.retry) { Text(model.t("重试", "Retry")) }
            if (data == null) {
                if (message.isBlank()) CircularProgressIndicator(Modifier.size(20.dp), color = linear.muted)
                else LinearTextButton({ revision++ }) { Text(model.t("重试", "Retry")) }
            } else {
                CloudChoice(model, model.t("默认对话", "Default chat"), data.chat, inherited = data.chatInherited, source = source) {
                    catalog = catalog?.copy(chat = it); preferencesChanged()
                }
                CloudChoice(model, model.t("默认执行", "Default execution"), data.exec, inherited = data.execInherited, exec = true, source = source) {
                    catalog = catalog?.copy(exec = it); preferencesChanged()
                }
            }
        }
    }
}

internal data class CloudSource(val accounts: List<CloudAccount> = emptyList(), val reading: Boolean = false,
                               val error: String = "", val retry: () -> Unit = {})

@Composable
private fun DefaultRow(label: String, value: String) {
    Row(Modifier.fillMaxWidth().heightIn(min = 42.dp).padding(vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
        Text(label, color = linear.secondary, fontSize = 14.sp)
        Text(value, Modifier.weight(1f), color = linear.ink, fontSize = 15.sp, fontWeight = FontWeight.Medium,
            textAlign = androidx.compose.ui.text.style.TextAlign.End, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
internal fun CloudChoice(model: AppModel, title: String, current: CloudSelection?, bot: String? = null, inherited: Boolean = false,
                         exec: Boolean = false, source: CloudSource? = null,
                         changed: ((CloudSelection?) -> Unit)? = null) {
    val repo = model.cloudRepository ?: return
    val override = bot != null
    var open by remember(repo, bot) { mutableStateOf(false) }
    if (!override) {
        val saved = source?.accounts?.find { it.id == current?.account_id }
        val empty = model.t("未设置", "Not set")
        ProfileCard(if (inherited && current != null) title + model.t(" · 跟随默认", " · Following default") else title) {
            Row(Modifier.testTag(if (exec) "cloud-exec" else "cloud-chat").clickable { open = true }
                .padding(horizontal = 15.dp), verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(9.dp)) {
                Column(Modifier.weight(1f)) {
                    DefaultRow(model.t("账号", "Account"), when {
                        current == null -> empty
                        saved == null -> model.t("账号已失效", "Account unavailable")
                        else -> saved.name.ifBlank { saved.title }
                    })
                    HorizontalDivider(color = ProfileStyle.separator)
                    DefaultRow(model.t("模型", "Model"), current?.model?.ifBlank { empty } ?: empty)
                }
                LinearChevronRight(size = 16.dp)
            }
        }
    } else Row(Modifier.fillMaxWidth().background(linear.floating, LinearTokens.md).heightIn(min = 48.dp)
        .testTag("cloud-override").clickable { open = true }.padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(title, color = linear.ink, fontSize = 14.sp)
        Text(current?.model ?: model.t("跟随默认", "Follow default"),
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
    val valid = if (value == null) edited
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
            CloudCode.AgentMissing, CloudCode.AuthRequired, CloudCode.InvalidSelection -> {
                snapshot = null; cache.reset()
                return model.cloudError(CloudCode.from(e))
            }
            else -> return fallback
        }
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
                repo.saveCloud(value, bot, exec)
                currentCoroutineContext().ensureActive()
                if (changed != null) changed(value) else model.cloudOverrideSaved(bot, value)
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
        account == null && value != null -> model.t("请选择其他账号", "Choose another account")
        accounts.isEmpty() -> model.t("暂无可用模型，请联系管理员。", "No models available. Contact your administrator.")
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
            }, "cloud-account", accounts.map { it.title }, !busy && data.error.isEmpty() && (accounts.size > 1 || account == null), data.reading, accounts, account) {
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
        if (!inherited && current != null && value != null) LinearTextButton({ select(null) }, enabled = !busy) {
            Text(model.t("跟随默认", "Follow default"))
        }
    }
}
