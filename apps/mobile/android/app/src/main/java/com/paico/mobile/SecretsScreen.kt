package com.paico.mobile

import android.content.ClipData
import android.content.ClipboardManager
import android.os.PersistableBundle
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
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
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.UUID

// UI-thread confined. A transport can finish after cancellation; item IDs
// are not request identities, even when the same card stays on screen.
internal class SecretReadRequests {
    private var generation = 0L
    private var job: Job? = null

    fun cancel() {
        generation++
        job?.cancel()
        job = null
    }

    fun launch(scope: CoroutineScope, finished: () -> Unit, read: suspend CoroutineScope.(() -> Boolean) -> Unit) {
        cancel()
        val request = generation
        val next = scope.launch(start = CoroutineStart.LAZY) {
            try {
                read { generation == request }
            } finally {
                if (generation == request) {
                    job = null
                    finished()
                }
            }
        }
        job = next
        next.start()
    }
}

@Composable
internal fun SecretHandoff(model: AppModel, card: SecretExportCard) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val account = model.workspace.account?.user_id
    var pending by remember(account, card) { mutableStateOf<String?>(null) }
    var revealed by remember(account, card) { mutableStateOf<Pair<String, String>?>(null) }
    val requests = remember(account, card) { SecretReadRequests() }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    DisposableEffect(requests, lifecycle, model.foreground) {
        fun clear() {
            requests.cancel()
            revealed = null
            pending = null
        }
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_PAUSE || event == Lifecycle.Event.ON_STOP) clear()
        }
        lifecycle.addObserver(observer)
        if (!model.foreground) clear()
        onDispose {
            lifecycle.removeObserver(observer)
            clear()
        }
    }
    fun read(item: SecretExportCard.Item, copy: Boolean) {
        if (pending != null || !model.foreground) return
        pending = item.id
        requests.launch(scope, { pending = null }) { current ->
            try {
                check(!model.preview)
                val value = model.secrets.reveal(item.id)
                ensureActive()
                if (account != model.workspace.account?.user_id || !model.foreground || !current()) return@launch
                if (copy) {
                    val clip = ClipData.newPlainText(item.handle, value)
                    clip.description.extras = PersistableBundle().apply {
                        putBoolean("android.content.extra.IS_SENSITIVE", true)
                    }
                    context.getSystemService(ClipboardManager::class.java).setPrimaryClip(clip)
                    model.showOperationToast("已复制", "Copied")
                } else revealed = item.handle to value
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) {
                if (current() && account == model.workspace.account?.user_id && model.foreground)
                    model.showOperationToast("无法读取密钥", "Couldn’t read secret", error = true)
            }
        }
    }
    Column(Modifier.fillMaxWidth().background(linear.panel, LinearTokens.md).padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(model.t("密钥交接卡", "Secret handoff"), style = MaterialTheme.typography.titleSmall, color = linear.ink)
        card.note?.takeIf { it.isNotBlank() }?.let { Text(it, color = linear.secondary) }
        card.items.forEach { item ->
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(item.handle, Modifier.weight(1f), fontFamily = FontFamily.Monospace, color = linear.ink)
                if (pending == item.id) CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp)
                TextButton({ read(item, false) }, enabled = pending == null) { Text(model.t("查看", "View")) }
                TextButton({ read(item, true) }, enabled = pending == null) { Text(model.t("复制", "Copy")) }
            }
        }
    }
    revealed?.let { (handle, value) ->
        AlertDialog(onDismissRequest = { revealed = null },
            properties = DialogProperties(securePolicy = SecureFlagPolicy.SecureOn),
            title = { Text(handle) },
            text = { Text(value, Modifier.verticalScroll(rememberScrollState()), fontFamily = FontFamily.Monospace) },
            confirmButton = { TextButton({ revealed = null }) { Text(model.t("关闭", "Close")) } })
    }
}

@Composable
internal fun SecretsEntry(model: AppModel, open: () -> Unit) {
    Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("secrets-entry").clickable(onClick = open)
        .padding(horizontal = 15.dp), verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        val ink = linear.secondary
        Canvas(Modifier.size(20.dp)) {
            val u = size.width / 20
            drawCircle(ink, 5*u, Offset(13*u, 7*u), style = Stroke(1.6f*u))
            drawLine(ink, Offset(9*u, 11*u), Offset(2*u, 18*u), 1.6f*u)
            drawLine(ink, Offset(5*u, 15*u), Offset(7*u, 17*u), 1.6f*u)
        }
        Text(model.t("密钥管理", "Secrets"), Modifier.weight(1f), style = MaterialTheme.typography.titleSmall, color = linear.ink)
        LinearChevronRight(color = linear.secondary, size = 14.dp)
    }
}

@Composable
internal fun SecretsScreen(model: AppModel, back: () -> Unit) {
    val account = model.workspace.account?.user_id
    var rows by remember(account) { mutableStateOf<List<SecretMetadata>?>(null) }
    var editor by remember(account) { mutableStateOf<SecretMetadata?>(null) }
    var retry by remember { mutableIntStateOf(0) }
    var failed by remember { mutableStateOf(false) }
    BackHandler(onBack = back)
    LaunchedEffect(account, retry, model.foreground) {
        failed = false
        try { rows = if (model.preview) rows.orEmpty() else model.secrets.list() }
        catch (e: CancellationException) { throw e }
        catch (_: Exception) { failed = true }
    }
    Column(Modifier.fillMaxSize().background(ProfileStyle.canvas).testTag("secrets-screen")) {
        PageTopBar(model, model.t("密钥管理", "Secrets"), back, containerColor = ProfileStyle.canvas) {
            LinearIconAction("+", model.t("新建密钥", "New secret"), Modifier.testTag("secret-create")) {
                editor = SecretMetadata("", "", "", "env", "", "", "", true, emptyList(), "")
            }
        }
        Column(Modifier.align(Alignment.CenterHorizontally).widthIn(max = 640.dp).fillMaxWidth()
            .verticalScroll(rememberScrollState()).padding(15.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (failed) TextButton({ retry++ }) { Text(model.t("加载失败，点击重试", "Couldn’t load secrets. Retry")) }
            else if (rows == null) CircularProgressIndicator(Modifier.align(Alignment.CenterHorizontally))
            else if (rows.isNullOrEmpty()) Text(model.t("暂无密钥", "No secrets yet"),
                Modifier.align(Alignment.CenterHorizontally).padding(vertical = 40.dp), color = linear.secondary)
            rows.orEmpty().forEach { row ->
                ProfileCard {
                    Column(Modifier.fillMaxWidth().testTag("secret-row").clickable { editor = row }.padding(15.dp),
                        verticalArrangement = Arrangement.spacedBy(5.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text(row.name, Modifier.weight(1f), style = MaterialTheme.typography.titleSmall, color = linear.ink)
                            Text(if (row.enabled) model.t("已启用", "Enabled") else model.t("已停用", "Disabled"),
                                color = if (row.enabled) ProfileStyle.verified else linear.secondary,
                                style = MaterialTheme.typography.labelSmall)
                        }
                        val type = if (row.kind == "env") model.t("环境变量", "Environment variable") else model.t("文件", "File")
                        Text("${row.handle} · $type", color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                        if (row.description.isNotEmpty()) Text(row.description, color = linear.ink, style = MaterialTheme.typography.bodyMedium)
                        val count = row.authorized_bot_ids.size
                        val used = row.last_used_at?.let { raw ->
                            runCatching {
                                val stamp = Instant.parse(raw).atZone(ZoneId.systemDefault()).format(DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm"))
                                model.t("最近使用 ", "Last used ") + stamp
                            }.getOrNull()
                        } ?: model.t("未使用", "Never used")
                        Text(model.t("已授权 $count 个派派", if (count == 1) "1 authorized Pai" else "$count authorized Pais") + " · " + used,
                            color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
        }
    }
    editor?.let { initial ->
        SecretEditor(model, initial, { editor = null }) { saved ->
            rows = listOfNotNull(saved) + rows.orEmpty().filterNot { it.id == initial.id }
            editor = null
            retry++
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun SecretEditor(model: AppModel, initial: SecretMetadata, close: () -> Unit, done: (SecretMetadata?) -> Unit) {
    val scope = rememberCoroutineScope()
    var row by remember { mutableStateOf(initial) }
    var value by remember { mutableStateOf("") } // intentionally never rememberSaveable
    var busy by remember { mutableStateOf(false) }
    var confirmation by remember { mutableStateOf(false) }
    var deletion by remember { mutableStateOf(false) }
    var failure by remember { mutableStateOf("") }
    val creating = initial.id.isEmpty()
    val file = row.kind == "file"
    val valid = row.name.isNotBlank() && row.handle.isNotBlank() && row.env_var_name.isNotBlank() &&
        (!file || row.file_name.isNotBlank()) && (!creating || value.isNotEmpty())
    fun submit(remove: Boolean) {
        if (busy) return
        if (!remove && value.isNotEmpty() && (value.trim().toByteArray().size < 6 || value.toByteArray().size > 32768)) {
            failure = model.t("密钥值应为 6 至 32768 字节。", "Enter a value of 6 to 32,768 bytes.")
            return
        }
        busy = true
        scope.launch {
            try {
                val saved = if (remove) {
                    if (!model.preview) model.secrets.delete(row.id)
                    null
                } else if (model.preview) row.copy(id = row.id.ifEmpty { UUID.randomUUID().toString() })
                else model.secrets.save(row, value)
                value = ""
                if (remove) model.showOperationToast("密钥已删除", "Secret deleted")
                else model.showOperationToast("密钥已保存", "Secret saved")
                done(saved)
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { failure = model.t("操作失败，请检查输入后重试。", "Check the fields and try again.") }
            finally { busy = false }
        }
    }
    ModalBottomSheet(onDismissRequest = { if (!busy) close() },
        containerColor = linear.floating, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)) {
        Column(Modifier.fillMaxWidth().imePadding().dismissKeyboardOnBlankTap().testTag("secret-editor")) {
            LinearTopBar(title = { Text(if (creating) model.t("新建密钥", "New secret") else model.t("编辑密钥", "Edit secret")) },
                navigationIcon = { LinearIconAction("×", model.t("取消", "Cancel"), enabled = !busy, onClick = close) },
                containerColor = linear.floating, actions = {
                    if (busy) CircularProgressIndicator(Modifier.size(24.dp))
                    else TextButton(onClick = {
                        if (!creating && initial.enabled && !row.enabled) { deletion = false; confirmation = true }
                        else submit(false)
                    }, enabled = valid, modifier = Modifier.testTag("secret-save")) { Text(model.t("保存", "Save")) }
                })
            if (failure.isNotEmpty()) Text(failure, Modifier.padding(horizontal = 16.dp), color = linear.danger)
            Column(Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState()).padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)) {
                LinearInput(row.name, { row = row.copy(name = it) }, Modifier.fillMaxWidth().testTag("secret-name"),
                    enabled = !busy, singleLine = true, label = { Text(model.t("名称", "Name")) })
                LinearInput(row.handle, { row = row.copy(handle = it) }, Modifier.fillMaxWidth().testTag("secret-handle"),
                    enabled = creating && !busy, singleLine = true, label = { Text(model.t("代号", "Handle")) })
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    for (kind in listOf("env", "file")) {
                        val select = { row = row.copy(kind = kind) }
                        Row(Modifier.weight(1f).heightIn(min = 48.dp).clickable(enabled = creating && !busy, onClick = select),
                            verticalAlignment = Alignment.CenterVertically) {
                            RadioButton(selected = row.kind == kind, onClick = select, enabled = creating && !busy)
                            Text(if (kind == "env") model.t("环境变量", "Environment variable") else model.t("文件", "File"))
                        }
                    }
                }
                if (file) LinearInput(row.file_name, { row = row.copy(file_name = it) }, Modifier.fillMaxWidth(),
                    enabled = creating && !busy, singleLine = true, label = { Text(model.t("文件名", "File name")) })
                LinearInput(row.env_var_name, { row = row.copy(env_var_name = it) }, Modifier.fillMaxWidth().testTag("secret-env"),
                    enabled = creating && !busy, singleLine = true, label = {
                        Text(if (file) model.t("文件路径变量", "File path variable") else model.t("环境变量名", "Environment variable"))
                    })
                LinearInput(value, { value = it }, Modifier.fillMaxWidth().testTag("secret-value"),
                    enabled = !busy, singleLine = !file, maxLines = if (file) 3 else 1,
                    label = { Text(if (creating) model.t("密钥值", "Secret value") else model.t("轮换密钥", "Rotate secret")) },
                    placeholder = { if (!creating) Text(model.t("留空不更改", "Leave blank to keep current value")) },
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                    visualTransformation = PasswordVisualTransformation())
                LinearInput(row.description, { row = row.copy(description = it) }, Modifier.fillMaxWidth().testTag("secret-purpose"),
                    enabled = !busy, label = { Text(model.t("用途", "Purpose")) })
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Text(model.t("启用", "Enabled"), Modifier.weight(1f))
                    Switch(row.enabled, { row = row.copy(enabled = it) }, modifier = Modifier.testTag("secret-enabled"), enabled = !busy)
                }
                Text(model.t("授权派派", "Authorized Pais"), style = MaterialTheme.typography.titleSmall)
                model.workspace.bots.filter { it.deletingAt.isBlank() }.forEach { bot ->
                    val grants = row.authorized_bot_ids
                    val selected = bot.id in grants
                    Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("secret-grant").clickable(enabled = !busy) {
                        row = row.copy(authorized_bot_ids = if (selected) grants - bot.id else grants + bot.id)
                    }, verticalAlignment = Alignment.CenterVertically) {
                        Text(model.memberName(bot), Modifier.weight(1f))
                        Checkbox(selected, null, enabled = !busy)
                    }
                }
                if (!creating) TextButton({ deletion = true; confirmation = true }, enabled = !busy) {
                    Text(model.t("删除密钥", "Delete secret"), color = linear.danger)
                }
            }
        }
    }
    if (confirmation) AlertDialog(onDismissRequest = { confirmation = false },
        title = { Text(if (deletion) model.t("删除密钥？", "Delete secret?") else model.t("停用密钥？", "Disable secret?")) },
        text = { Text(if (deletion) model.t("“${row.name}”及其授权将永久删除。", "“${row.name}” and its grants will be permanently deleted.")
                      else model.t("新任务将无法使用“${row.name}”。", "New tasks will no longer use “${row.name}”.")) },
        confirmButton = { TextButton({ confirmation = false; submit(deletion) }) {
            Text(if (deletion) model.t("删除", "Delete") else model.t("停用", "Disable"), color = linear.danger)
        } },
        dismissButton = { TextButton({ confirmation = false }) { Text(model.t("取消", "Cancel")) } })
}
