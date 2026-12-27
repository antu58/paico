package com.paico.mobile

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

internal val HostNode.registrationEngines get() =
    if (owned && attached && online && physical(deviceType) && capabilities.configureAgents && capabilities.registerModels)
        agents.filter { it.enabled }.map { it.engine } else emptyList()

// A missing channel can be rescanned. A known built-in channel cannot be overwritten by typing its key.
internal fun List<ModelOption>.customSource(source: Pair<String, String?>) = none { it.source == source && !it.custom_provider }
internal fun validProviderName(name: String) = name.isNotBlank() && name.codePointCount(0, name.length) <= 60 &&
    name.none { it.isISOControl() || it == '\u2028' || it == '\u2029' }
// Keep registration IDs consistent with protocol.ValidAgentModelID.
private val modelId = Regex("[A-Za-z0-9_][A-Za-z0-9_.:/+@-]{0,199}")
internal fun validModelKey(id: String) = modelId.matches(id) && ".." !in id && "://" !in id && !id.startsWith(":/", 1)
internal fun validProviderKey(id: String) = '/' !in id && validModelKey(id)

internal fun ModelOption.readback(sent: ModelSelection) =
    ModelSelection(provider, model, thinking ?: sent.thinking, speed ?: sent.speed, engine)

internal fun modelRegistrationError(code: String?, en: Boolean): String {
    fun t(zh: String, english: String) = if (en) english else zh
    return when (code) {
        "HOST_MODEL_UNSUPPORTED" -> t("这台设备不支持登记模型", "This device doesn’t support model registration")
        "HOST_MODEL_UNAVAILABLE" -> t("渠道、模型或档位不可用", "Channel, model or level unavailable")
        "HOST_FORBIDDEN" -> t("没有登记权限", "You don’t have permission to register models")
        "HOST_NOT_FOUND" -> t("找不到设备", "Device not found")
        "HOST_MANAGED" -> t("托管设备不能登记模型", "Managed devices can’t register models")
        "PAI_HOST_OFFLINE" -> t("设备已离线", "Device offline")
        "INVALID_INPUT" -> t("请检查渠道、名称和模型", "Check the channel, name and model")
        else -> t("登记失败，请重试", "Couldn’t register the model. Try again.")
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun RegisterModel(en: Boolean, catalog: List<ModelOption>, engines: List<String>, revision: String,
                           deviceType: String, register: suspend (ModelSelection, String) -> ModelOption) {
    fun t(zh: String, english: String) = if (en) english else zh
    var open by remember { mutableStateOf(false) }
    var receipt by remember { mutableStateOf<ModelPresentation?>(null) }
    val title = t("登记模型", "Register model")
    LinearTextButton({ open = true }, Modifier.heightIn(min = 48.dp).testTag("model-register")) { Text(title) }
    receipt?.let { value ->
        ModalBottomSheet(onDismissRequest = { receipt = null }, containerColor = linear.floating) {
            Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                Row(Modifier.fillMaxWidth().testTag("model-readback").semantics(mergeDescendants = true) {}) {
                    ModelValue(t("已登记", "Registered"), value, "", chevron = false)
                }
                LinearPrimaryButton({ receipt = null }, Modifier.fillMaxWidth().testTag("model-register-done")) {
                    Text(t("完成", "Done"))
                }
            }
        }
    }
    if (!open) return
    val channels = catalog.filter { it.engine in engines && catalog.customSource(it.source) }.distinctBy { it.source }
    var channel by remember { mutableStateOf<Pair<String, String?>?>(null) }
    var draft by remember { mutableStateOf(ModelSelection("", "")) }
    var name by remember { mutableStateOf("") }
    var manual by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    val original = remember { Triple(revision, engines, catalog) }
    if (!busy && original != Triple(revision, engines, catalog)) {
        LaunchedEffect(Unit) { open = false }
        return
    }
    var error by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val models = catalog.filter { it.source == draft.source }
    val active = models.option(draft)
    val custom = catalog.customSource(draft.source)
    val valid = draft.engine in engines && validProviderKey(draft.provider) && validProviderName(name) &&
        validModelKey(draft.model) && custom && active?.accepts(draft) != false
    ModalBottomSheet(onDismissRequest = { if (!busy) open = false }, sheetGesturesEnabled = !busy,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true), containerColor = linear.floating) {
        Column(Modifier.imePadding().padding(horizontal = 20.dp).padding(bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(title, style = MaterialTheme.typography.titleLarge)
            Column(Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(8.dp)) {
                ModelField(t("智能体", "Agent"), "agent", draft.engine, engines, null, !busy,
                    { agentLabel(it) ?: it }, mark = ::engineMark) { engine ->
                    if (draft.engine != engine) {
                        channel = null
                        draft = ModelSelection("", "", engine = engine)
                        name = ""
                        manual = false
                        error = null
                    }
                }
                if (draft.engine != null) ModelField(t("来源", "Source"), "channel", channel,
                    channels.filter { it.engine == draft.engine }.map { it.source } + listOf("" to draft.engine),
                    null, !busy, { key -> channels.find { it.source == key }?.vendor ?: t("新渠道", "New channel") }) { key ->
                    channel = key
                    draft = ModelSelection(key.first, "", engine = key.second)
                    name = channels.find { it.source == key }?.vendor.orEmpty()
                    manual = key.first.isEmpty()
                    error = null
                }
                if (channel?.first?.isEmpty() == true) {
                    LinearInput(draft.provider, { draft = ModelSelection(it.trim(), "", engine = draft.engine); error = null },
                        Modifier.fillMaxWidth().testTag("model-provider-key"), enabled = !busy, singleLine = true,
                        label = { Text(t("渠道键", "Channel key")) })
                }
                if (channel != null) {
                    LinearInput(name, { name = it; error = null }, Modifier.fillMaxWidth().testTag("model-public-name"),
                        enabled = !busy, singleLine = true, label = { Text(t("公开名称", "Display name")) })
                    if (manual) {
                        LinearInput(draft.model, { draft = draft.copy(model = it.trim(), thinking = null, speed = models.find { row -> row.model == it.trim() }?.initialSpeed()); error = null },
                            Modifier.fillMaxWidth().testTag("model-identifier"), enabled = !busy, singleLine = true,
                            label = { Text(t("模型 ID", "Model ID")) })
                    } else ModelField(t("模型", "Model"), "name", draft.model.takeIf { it.isNotEmpty() },
                        models.map { it.model } + "", null, !busy,
                        { id -> models.find { it.model == id }?.title ?: t("其他模型", "Other model") },
                        mark = { id -> models.find { it.model == id }?.brand }) {
                        manual = it.isEmpty()
                        draft = draft.copy(model = it, thinking = null, speed = models.first { row -> row.model == it }.initialSpeed())
                        error = null
                    }
                    if (custom && active != null) ModelLevels(en, active, draft, !busy) { draft = it; error = null }
                }
                val issue = when {
                    !custom -> "HOST_MODEL_UNAVAILABLE"
                    name.isNotEmpty() && !validProviderName(name) -> "INVALID_INPUT"
                    else -> error
                }
                if (issue != null) Text(modelRegistrationError(issue, en), color = linear.danger)
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                LinearTextButton({ open = false }, Modifier.heightIn(min = 48.dp), enabled = !busy) { Text(t("取消", "Cancel")) }
                LinearPrimaryButton({
                    if (busy || !valid) return@LinearPrimaryButton
                    busy = true
                    scope.launch {
                        try {
                            val result = register(draft, name)
                            receipt = result.readback(draft).presentation(listOf(result), en, deviceType)
                            open = false
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            error = (e as? ApiFailure)?.body?.str("code").orEmpty()
                        } finally { busy = false }
                    }
                }, Modifier.weight(1f).heightIn(min = 48.dp).testTag("model-register-confirm"), enabled = valid && !busy) {
                    Text(t("保存", "Save"))
                }
            }
        }
    }
}
