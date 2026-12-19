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
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import com.google.gson.JsonObject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

@Composable
internal fun CloudForm(model: AppModel, title: String, close: () -> Unit, valid: Boolean, busy: Boolean,
                       save: () -> Unit, fields: @Composable ColumnScope.() -> Unit) {
    Dialog(onDismissRequest = { if (!busy) close() }, properties = DialogProperties(
        securePolicy = if (model.preview) SecureFlagPolicy.Inherit else SecureFlagPolicy.SecureOn)) {
        Surface(shape = LinearTokens.floating, color = linear.floating, border = linearFloatingBorder) {
            Column(Modifier.widthIn(max = 480.dp).imePadding()) {
                LinearSheetTopBar(model, title, "cloud-form-bar", enabled = !busy, close = close)
                Column(Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState()).padding(horizontal = 16.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp), content = fields)
                LinearPrimaryButton(save, Modifier.fillMaxWidth().padding(16.dp).testTag("cloud-save"), enabled = valid && !busy) {
                    if (busy) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp) else Text(model.t("保存", "Save"))
                }
            }
        }
    }
}

@Composable
internal fun CloudMenu(label: String, value: String?, tag: String, options: List<String>, enabled: Boolean = true, loading: Boolean = false, choose: (Int) -> Unit) {
    val active = enabled && !loading && options.isNotEmpty()
    var expanded by remember(active, options) { mutableStateOf(false) }
    Box {
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).background(linear.raised, LinearTokens.md)
            .testTag(tag).clickable(active) { expanded = true }.padding(horizontal = 12.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(label, color = linear.muted, style = MaterialTheme.typography.bodySmall)
            Text(value ?: "—", Modifier.weight(1f), textAlign = TextAlign.End, color = if (active) linear.ink else linear.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (loading) CircularProgressIndicator(Modifier.size(16.dp), color = linear.muted, strokeWidth = 2.dp)
            else if (active) Text("⌄", color = linear.muted)
        }
        LinearDropdownMenu(expanded && active, { expanded = false }) {
            options.forEachIndexed { index, item ->
                LinearDropdownItem(item, { expanded = false; choose(index) }, selected = value == item)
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
    var failed by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    val custom = provider == "openai-completions" || provider == "anthropic-messages"
    val needKey = provider != account?.provider || url != account.base_url
    val valid = alias.isNotBlank() && variant.isNotBlank() && (!needKey || secret.isNotBlank()) && (!custom || url.startsWith("https://"))
    fun save() {
        val fields = JsonObject().apply {
            if (alias != account?.name) addProperty("name", alias)
            if (provider != account?.provider) addProperty("provider", provider)
            if (variant != account?.model) addProperty("model", variant)
            if (url != account?.base_url.orEmpty()) addProperty("base_url", url)
            if (secret.isNotEmpty()) addProperty("api_key", secret)
        }
        secret = ""
        if (fields.size() == 0) { close(); return }
        busy = true
        scope.launch {
            try { repo.saveKey(account?.id, fields); changed(); close() }
            catch (e: CancellationException) { throw e }
            catch (_: SessionExpired) { model.cloudSessionExpired(repo) }
            catch (e: Exception) {
                if (CloudCode.from(e) == CloudCode.PlatformManaged) model.refreshCloudWorkspace()
                failed = true
            } finally { busy = false }
        }
    }
    CloudForm(model, "API Key", close, valid, busy, ::save) {
        val options = keyProviders.map { (id, name) -> if ('-' in id) model.t("自定义 · ", "Custom · ") + name else name }
        CloudMenu(model.t("厂商", "Provider"), options.getOrNull(keyProviders.keys.indexOf(provider)), "cloud-provider", options) {
            provider = keyProviders.keys.elementAt(it); secret = ""; url = ""; variant = ""
        }
        LinearInput(alias, { alias = it }, Modifier.fillMaxWidth().testTag("cloud-alias"), singleLine = true,
            placeholder = { Text(model.t("别名", "Alias")) })
        if (custom) LinearInput(url, { url = it; secret = "" }, Modifier.fillMaxWidth(), singleLine = true,
            placeholder = { Text("HTTPS Base URL") }, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false))
        LinearInput(variant, { variant = it }, Modifier.fillMaxWidth().testTag("cloud-key-model"), singleLine = true,
            placeholder = { Text(model.t("模型 ID", "Model ID")) }, keyboardOptions = KeyboardOptions(autoCorrectEnabled = false))
        LinearInput(secret, { secret = it }, Modifier.fillMaxWidth().testTag("cloud-key"), singleLine = true,
            placeholder = { Text(if (needKey) "API Key" else model.t("留空保留原密钥", "Leave blank to keep existing key")) },
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
            visualTransformation = PasswordVisualTransformation())
        if (failed) Text(model.t("请检查账号、模型和密钥。", "Check the account, model and key."), color = linear.danger)
    }
}
