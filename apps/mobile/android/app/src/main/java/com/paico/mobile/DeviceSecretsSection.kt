package com.paico.mobile

import android.view.View
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.BasicSecureTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.TextObfuscationMode
import androidx.compose.foundation.text.input.clearText
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.SecureFlagPolicy
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

private enum class SecretState { Loading, Ready, Saving, Offline, Denied, Failed }

private class SecretEdit(val row: DeviceSecret? = null, val delete: Boolean = false) {
    var conflict by mutableStateOf<String?>(null)
}

@Composable
internal fun DeviceSecretsSection(model: AppModel, node: Node) {
    val sync = model.hosts?.sync
    val host = sync?.baseline?.nodes?.get(node.node_id)
    val auth = model.hosts?.endpoint as? AuthClient
    DeviceSection {
        when {
            !node.online || host?.online == false -> SecretStatus(model, node, SecretState.Offline)
            sync == null || auth == null || sync.account.userId != model.workspace.account?.user_id ||
                node.owned != true || host?.owned != true || host.deviceType != node.device_type ||
                node.node_id == "." || node.node_id == ".." || node.isTemporary ->
                SecretStatus(model, node, SecretState.Denied)
            else -> key(sync, node.node_id, node.created_at) {
                SecretList(model, node, sync, auth)
            }
        }
    }
}

@Composable
private fun SecretHeading(model: AppModel, node: Node, action: @Composable () -> Unit = {}) {
    DeviceHelpHeading(model, node, model.t("环境变量", "Environment Variables"),
        model.t("环境变量使用说明", "About environment variables"),
        model.t("环境变量如何保护？", "How are environment variables protected?"),
        if (node.isCloud) model.t("可添加 API Key、令牌等。值在这台设备上加密保存，执行任务时安全注入。", "Add API keys or tokens. Values are encrypted on this device and injected securely when tasks run.")
        else model.t("可添加 API Key、令牌等。值仅在这台设备上加密保存，执行任务时安全注入，不在云端存储。", "Add API keys or tokens. Values are encrypted on this device, injected securely when tasks run, and never stored in the cloud."), action)
}

@Composable
private fun SecretStatus(model: AppModel, node: Node, state: SecretState) {
    SecretHeading(model, node)
    DeviceEmptyRow(when (state) {
        SecretState.Offline -> model.t("设备离线，暂无法查看或修改本机环境变量",
            "Device offline. You can’t view or change environment variables on this device right now.")
        SecretState.Denied -> model.t("无权查看或修改本机环境变量", "You don’t have permission to manage environment variables on this device.")
        SecretState.Failed -> model.t("无法读取环境变量，请重新打开设备详情", "Couldn’t load environment variables. Reopen device details.")
        else -> model.t("正在加载环境变量…", "Loading environment variables…")
    })
}

@Composable
private fun SecretList(model: AppModel, node: Node, sync: HostSync, auth: AuthClient) {
    var rows by remember { mutableStateOf(emptyList<DeviceSecret>()) }
    var state by remember { mutableStateOf(SecretState.Loading) }
    var editor by remember(model.deletingAccount) { mutableStateOf<SecretEdit?>(null) }
    val lease = sync.secretLease(node)
    fun current() = lease != null && model.foreground && !model.deletingAccount && model.hosts?.sync === sync &&
        model.hosts?.selectedNode?.value == node.node_id &&
        model.workspace.account?.user_id == sync.account.userId && model.workspace.nodes.any {
            it.node_id == node.node_id && it.created_at == node.created_at && sync.secretLease(it) == lease
        }
    val api = remember(lease) { auth.deviceSecrets(node.node_id, ::current) }
    // Reconnection may keep the previous rows on screen, never a live operation.
    val scope = key(lease) { rememberCoroutineScope() }
    fun failed(error: Exception? = null) {
        editor = null
        state = when {
            error is ApiFailure && error.status in listOf(409, 503) && error.body.str("code") == "node_offline" -> SecretState.Offline
            error is ApiFailure && error.status in listOf(401, 403) -> SecretState.Denied
            state == SecretState.Saving -> {
                model.showOperationToast("未能确认更改，请重新打开设备详情核对", "Changes unconfirmed. Reopen device details to check.", error = true)
                SecretState.Ready
            }
            else -> SecretState.Failed
        }
        if (state != SecretState.Ready) rows = emptyList()
    }
    LaunchedEffect(lease) {
        if (state == SecretState.Saving) failed()
        if (state != SecretState.Loading || !current()) return@LaunchedEffect
        try {
            val page = api.list()
            ensureActive()
            if (current()) {
                rows = page
                state = SecretState.Ready
            }
        } catch (e: CancellationException) { throw e }
        catch (e: Exception) { ensureActive(); if (current()) failed(e) }
    }
    if (state != SecretState.Ready && state != SecretState.Saving) {
        SecretStatus(model, node, state)
        return
    }
    val enabled = state == SecretState.Ready && sync.deviceDisplay?.nodes?.get(node.node_id)?.owned == true
    SecretHeading(model, node) {
        val label = model.t("添加环境变量", "Add environment variable")
        val add = { if (current()) editor = SecretEdit() }
        if (rows.isEmpty() && enabled) MemberAddButton(model, label, "secret-add", status = null, onClick = add)
        else DeviceAddAction(label, "secret-add", enabled, add)
    }
    if (state == SecretState.Saving) LinearProgressBar()
    rows.forEach { row ->
        HorizontalDivider(Modifier.padding(end = 14.dp), color = linear.hairline)
        Row(Modifier.fillMaxWidth().padding(vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(row.name, style = MaterialTheme.typography.titleSmall, fontFamily = FontFamily.Monospace, color = linear.ink)
                if (row.description.isNotBlank()) Text(row.description, style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
                val time = remember(row.updatedAt) { runCatching {
                    Instant.parse(row.updatedAt).atZone(ZoneId.systemDefault()).format(DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm"))
                }.getOrDefault(row.updatedAt) }
                Text(time, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
            }
            LinearTextButton({ if (current()) editor = SecretEdit(row) }, Modifier.heightIn(min = 48.dp).testTag("secret-update-${row.name}"), enabled) {
                Text(model.t("更新", "Update"))
            }
            LinearTextButton({ if (current()) editor = SecretEdit(row, true) }, Modifier.heightIn(min = 48.dp).testTag("secret-delete-${row.name}"), enabled) {
                Text(model.t("删除", "Delete"), color = if (enabled) linear.danger else linear.weak)
            }
        }
    }
    editor?.let { edit ->
        SecretDialog(model, node, rows, edit, enabled, { editor = null }) { name, value, description ->
            if (!current() || state != SecretState.Ready || editor !== edit) return@SecretDialog
            state = SecretState.Saving
            if (edit.row != null) editor = null
            scope.launch {
                try {
                    val updated = if (edit.delete) {
                        api.delete(name)
                        rows.filterNot { it.name == name }
                    } else {
                        val saved = api.save(name, value, description, createOnly = edit.row == null)
                        if (edit.row == null) rows + saved else rows.map { if (it.name == name) saved else it }
                    }
                    ensureActive()
                    if (current()) {
                        editor = null
                        rows = updated
                        state = SecretState.Ready
                        if (edit.delete) model.showOperationToast("环境变量已删除", "Environment variable deleted")
                        else model.showOperationToast("环境变量已保存", "Environment variable saved")
                    }
                } catch (e: CancellationException) { throw e }
                catch (e: Exception) {
                    ensureActive()
                    if (!current()) return@launch
                    if (edit.row == null && e is ApiFailure && e.status == 409 && e.body.str("code") == "secret_exists") {
                        edit.conflict = name
                        state = SecretState.Ready
                    } else failed(e)
                }
            }
        }
    }
}

@Composable
private fun SecretDialog(
    model: AppModel, node: Node, rows: List<DeviceSecret>, edit: SecretEdit, enabled: Boolean,
    close: () -> Unit, submit: (String, String, String) -> Unit
) {
    var name by remember { mutableStateOf(edit.row?.name.orEmpty()) }
    var description by remember { mutableStateOf(edit.row?.description.orEmpty()) }
    val value = remember { TextFieldState() }
    DisposableEffect(value) { onDispose { value.clearText() } }
    var confirm by remember { mutableStateOf(edit.delete) }
    LaunchedEffect(model.foreground) {
        if (!model.foreground) { value.clearText(); confirm = edit.delete }
    }
    val duplicate = edit.row == null && (edit.conflict == name || rows.any { it.name == name })
    val valid = enabled && !duplicate && variableName.matches(name) && (edit.delete || value.text.isNotBlank())
    val action = when {
        edit.delete -> model.t("删除环境变量", "Delete environment variable")
        edit.row != null -> model.t("更新环境变量", "Update environment variable")
        else -> model.t("添加环境变量", "Add environment variable")
    }
    LinearDialog(onDismissRequest = close, securePolicy = SecureFlagPolicy.SecureOn,
        title = { Text(action) },
        text = {
            val view = LocalView.current
            SideEffect { view.importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS }
            Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(model.nodeDisplayName(node).ifBlank { node.node_id }, color = linear.ink)
                if (confirm || edit.row != null) Text(name, fontFamily = FontFamily.Monospace, color = linear.ink)
                if (confirm) {
                    if (edit.delete) Text(model.t("删除后无法恢复。", "This can’t be undone."))
                    else if (edit.row != null) Text(model.t("新值将替换原值。", "The new value will replace the current one."))
                } else {
                    if (edit.row == null) {
                        LinearInput(name, { name = it }, Modifier.fillMaxWidth().testTag("secret-name"), enabled,
                            label = { Text(model.t("变量名", "Variable name")) }, singleLine = true,
                            placeholder = { Text("MY_API_KEY") })
                        Text(if (duplicate) model.t("该变量名已存在", "This variable name already exists.")
                            else model.t("仅限大写字母、数字和下划线，不能以数字开头", "Use uppercase letters, digits and underscores. Don’t start with a digit."),
                            color = if (duplicate || name.isNotEmpty() && !variableName.matches(name)) linear.danger else linear.secondary,
                            style = MaterialTheme.typography.bodySmall)
                    }
                    Text(model.t("变量值", "Variable value"), style = MaterialTheme.typography.labelMedium, color = linear.ink)
                    var focused by remember { mutableStateOf(false) }
                    BasicSecureTextField(state = value, enabled = enabled, textObfuscationMode = TextObfuscationMode.Hidden,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
                        textStyle = MaterialTheme.typography.bodyMedium.copy(color = linear.ink),
                        modifier = Modifier.fillMaxWidth().testTag("secret-value").onFocusChanged { focused = it.isFocused }
                            .border(1.dp, if (focused) linear.strongBorder else linear.border, LinearTokens.md)
                            .heightIn(min = 48.dp).padding(12.dp))
                    LinearInput(description, { description = it }, Modifier.fillMaxWidth().testTag("secret-description"), enabled,
                        label = { Text(model.t("说明（可选）", "Description (optional)")) }, maxLines = 3)
                }
            }
        },
        confirmButton = {
            if (edit.delete) LinearDangerButton({ submit(name, "", "") }, Modifier.testTag("secret-confirm"), valid) { Text(action) }
            else LinearPrimaryButton({
                if (confirm) {
                    confirm = false
                    submit(name, value.text.toString(), description)
                } else confirm = true
            }, Modifier.testTag(if (confirm) "secret-confirm" else "secret-next"), valid) {
                Text(if (confirm) action else model.t("继续", "Continue"))
            }
        },
        dismissButton = { LinearTextButton(close, Modifier.testTag("secret-cancel")) { Text(model.t("取消", "Cancel")) } }
    )
}
