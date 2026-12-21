package com.paico.mobile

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
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.SecureFlagPolicy
import com.google.gson.JsonObject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import kotlinx.coroutines.ensureActive

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun CloudSheet(model: AppModel, title: String, close: () -> Unit, busy: Boolean = false,
                        closeTag: String = "cloud-close", provider: String? = null, back: (() -> Unit)? = null,
                        actions: @Composable RowScope.() -> Unit = {},
                        content: @Composable ColumnScope.() -> Unit) {
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val background = if (provider == "openai-codex") ProfileStyle.canvas else linear.floating
    ModalBottomSheet(onDismissRequest = close, sheetState = sheet, sheetGesturesEnabled = !busy,
        // Leave room for the fixed copy toast above the redirect form when the keyboard opens.
        modifier = if (provider == "openai-codex" && back != null) Modifier.padding(top = navigationBarHeight + 48.dp) else Modifier,
        containerColor = background, properties = ModalBottomSheetProperties(
            securePolicy = if (model.preview) SecureFlagPolicy.Inherit else SecureFlagPolicy.SecureOn,
            shouldDismissOnBackPress = !busy, shouldDismissOnClickOutside = !busy)) {
        if (back != null) androidx.activity.compose.BackHandler(onBack = back)
        ToastDialogHost()
        Column(Modifier.fillMaxWidth().imePadding().dismissKeyboardOnBlankTap()) {
            @Composable fun closeButton() = LinearIconAction("×", model.t("关闭", "Close"),
                Modifier.testTag(closeTag), enabled = !busy, onClick = close)
            LinearTopBar(title = {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    EngineBrand(provider, Modifier.padding(end = 8.dp))
                    Text(title, style = if (provider == null) LocalTextStyle.current else MaterialTheme.typography.titleMedium)
                }
            }, containerColor = background, actions = {
                if (back != null) closeButton() else actions()
            }, navigationIcon = {
                if (back != null) LinearIconAction("‹", model.t("返回", "Back"), Modifier.testTag("cloud-back"), onClick = back)
                else closeButton()
            })
            Column(Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(key(title) { rememberScrollState() }).padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp), content = content)
        }
    }
}

@Composable
internal fun CloudForm(model: AppModel, title: String, close: () -> Unit, valid: Boolean, busy: Boolean,
                       save: () -> Unit, fields: @Composable ColumnScope.() -> Unit) {
    CloudSheet(model, title, close, busy, actions = {
        TextButton(save, Modifier.testTag("cloud-save"), enabled = valid && !busy) {
            if (busy) CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
            else Text(model.t("保存", "Save"))
        }
    }, content = fields)
}

@Composable
internal fun CloudMenu(label: String, value: String?, tag: String, options: List<String>, enabled: Boolean = true, loading: Boolean = false,
                       accounts: List<CloudAccount> = emptyList(), account: CloudAccount? = null, choose: (Int) -> Unit) {
    val active = enabled && !loading && options.isNotEmpty()
    var expanded by remember(active, options) { mutableStateOf(false) }
    Box {
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).background(linear.raised, LinearTokens.md)
            .testTag(tag).clickable(active) { expanded = true }.padding(horizontal = 12.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(label, color = linear.muted, style = MaterialTheme.typography.bodySmall)
            Row(Modifier.weight(1f), horizontalArrangement = Arrangement.End, verticalAlignment = Alignment.CenterVertically) {
                EngineBrand(account?.takeUnless { it.key }?.provider, Modifier.padding(end = 6.dp))
                Text(value ?: "—", textAlign = TextAlign.End, color = if (active) linear.ink else linear.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            if (loading) CircularProgressIndicator(Modifier.size(16.dp), color = linear.muted, strokeWidth = 2.dp)
            else if (active) Text("⌄", color = linear.muted)
        }
        LinearDropdownMenu(expanded && active, { expanded = false }) {
            options.forEachIndexed { index, item ->
                val option = accounts.getOrNull(index)
                LinearDropdownItem(item, { expanded = false; choose(index) },
                    selected = if (option == null) value == item else account?.id == option.id,
                    leadingIcon = if (option == null || option.key) null else ({ EngineBrand(option.provider) }))
            }
        }
    }
}

@Composable
internal fun CloudKeyForm(model: AppModel, repo: Repository, account: CloudAccount?, close: () -> Unit, changed: () -> Unit) {
    val scope = rememberCoroutineScope()
    var provider by remember { mutableStateOf(account?.provider ?: "deepseek") }
    var alias by remember { mutableStateOf(account?.name.orEmpty()) }
    var variant by remember { mutableStateOf(account?.model.orEmpty()) }
    var url by remember { mutableStateOf(account?.base_url.orEmpty()) }
    var secret by remember { mutableStateOf("") }
    var error by remember { mutableStateOf("") }
    var checking by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var models by remember { mutableStateOf<List<String>?>(null) }
    val custom = provider == "openai-completions" || provider == "anthropic-messages"
    val discover = provider == "openai-completions"
    val needKey = provider != account?.provider || url != account.base_url
    val disabled = account?.status == "disabled"
    val canConnect = !disabled && (!needKey || secret.isNotBlank()) && (!custom || url.startsWith("https://"))
    val rename = alias != account?.name && !needKey && secret.isEmpty() && models == null && error.isEmpty()
    val valid = alias.isNotBlank() && when {
        discover -> rename || canConnect && !models.isNullOrEmpty()
        disabled -> rename
        else -> canConnect && variant.isNotBlank()
    }

    fun invalidate() { models = null; error = "" }
    fun failure(e: Exception) {
        if (e is CancellationException) throw e
        if (e is SessionExpired) { model.cloudSessionExpired(repo); return }
        error = when (CloudCode.from(e)) {
            CloudCode.AccountChanged -> model.t("连接已变化，请关闭后重新打开。", "Connection changed. Close and reopen this form.")
            CloudCode.DirectoryEmpty -> model.t("此连接暂无可用模型", "No models available for this connection")
            CloudCode.StoreUnavailable -> model.t("密钥存储暂不可用，请稍后重试。", "Key storage is unavailable. Try again later.")
            CloudCode.DirectoryFailed -> model.t("模型列表加载失败，请检查地址后重试。", "Couldn’t load models. Check the URL and retry.")
            CloudCode.DirectoryUnsupported -> model.t("此接口不支持获取模型列表。", "This endpoint does not support model listing.")
            CloudCode.DirectoryDenied -> model.t("无权获取模型，请检查密钥和套餐权限。", "Access denied. Check your key and plan permissions.")
            CloudCode.PlatformManaged -> { model.refreshCloudWorkspace(); "" }
            else -> if (checking) model.t("未能获取模型，请检查地址和网络后重试。", "Couldn’t load models. Check the URL and connection, then retry.")
                else model.t("保存失败，请检查连接后重试。", "Couldn’t save. Check your connection and retry.")
        }
    }
    fun connect() {
        if (busy || checking || !canConnect) return
        val target = url
        val key = secret
        checking = true; invalidate()
        scope.launch {
            try {
                val result = repo.discoverModels(account, target, key)
                coroutineContext.ensureActive()
                if (target == url && key == secret && provider == "openai-completions") models = result
            } catch (e: Exception) { failure(e) }
            finally { checking = false }
        }
    }
    fun save() {
        if (busy || checking || !valid) return
        val fields = JsonObject().apply {
            if (alias != account?.name) addProperty("name", alias)
            if (provider != account?.provider) addProperty("provider", provider)
            if (discover && models != null) {
                addProperty("model", "")
                if (account != null) addProperty("revision", account.revision)
            } else if (!discover && variant != account?.model) addProperty("model", variant)
            if (url != account?.base_url.orEmpty()) addProperty("base_url", url)
            if (secret.isNotEmpty()) addProperty("api_key", secret)
        }
        secret = ""; invalidate()
        if (fields.size() == 0) { close(); return }
        busy = true
        scope.launch {
            try {
                repo.saveKey(account?.id, fields)
                coroutineContext.ensureActive()
                changed(); close()
            } catch (e: Exception) { failure(e) }
            finally { busy = false }
        }
    }
    CloudForm(model, if (discover) model.t("自定义 API", "Custom API") else "API Key", close, valid && !checking, busy, ::save) {
        val focus = LocalFocusManager.current
        val editable = !busy && !checking && !disabled
        val options = keyProviders.map { (id, name) -> when (id) {
            "openai-completions" -> model.t("自定义 · OpenAI 兼容", "Custom · OpenAI compatible")
            "anthropic-messages" -> model.t("自定义 · ", "Custom · ") + name
            else -> name
        } }
        CloudMenu(model.t("协议", "Protocol"), options.getOrNull(keyProviders.keys.indexOf(provider)), "cloud-provider", options, editable) {
            provider = keyProviders.keys.elementAt(it); secret = ""; url = ""; variant = ""; invalidate()
        }
        LinearInput(alias, { alias = it }, Modifier.fillMaxWidth().testTag("cloud-alias"), enabled = !busy && !checking, singleLine = true,
            label = { Text(model.t("名称", "Name")) })
        if (custom) LinearInput(url, { url = it.trim(); secret = ""; invalidate() }, Modifier.fillMaxWidth().testTag("cloud-url"),
            enabled = editable, maxLines = 3, label = { Text(model.t("接口地址", "Base URL")) }, placeholder = { Text("https://…") },
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false))
        if (!discover) LinearInput(variant, { variant = it }, Modifier.fillMaxWidth().testTag("cloud-key-model"), enabled = editable,
            singleLine = true, label = { Text(model.t("模型 ID", "Model ID")) }, keyboardOptions = KeyboardOptions(autoCorrectEnabled = false))
        LinearInput(secret, { secret = it; invalidate() }, Modifier.fillMaxWidth().testTag("cloud-key"), singleLine = true, enabled = editable,
            label = { Text("API Key") }, placeholder = { if (!needKey) Text(model.t("留空保留原密钥", "Leave blank to keep existing key")) },
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
            visualTransformation = PasswordVisualTransformation())
        if (disabled) Text(model.t("请先启用此连接，再更新连接设置。", "Enable this connection before changing its settings."), color = linear.secondary)
        else if (discover) {
            if (checking) LoginStatus(model.t("正在获取可用模型…", "Loading available models…"))
            else LinearSecondaryButton({ focus.clearFocus(); connect() }, Modifier.fillMaxWidth().testTag("cloud-discover"), enabled = canConnect && editable) {
                Text(if (error.isNotEmpty() || models?.isEmpty() == true) model.t("重试", "Retry")
                    else model.t("确认向此地址发送密钥并获取模型", "Send key to this URL and load models"))
            }
            models?.let {
                if (it.isEmpty()) Text(model.t("此连接暂无可用模型", "No models available for this connection"), color = linear.muted)
                else {
                    Text(model.t("已获取 ${it.size} 个可用模型", "Available models · ${it.size}"), color = linear.success)
                    Text(it.joinToString(" · "), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                }
            }
        }
        if (error.isNotEmpty()) Text(error, color = linear.danger)
    }
}
