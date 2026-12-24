package com.paico.mobile

import androidx.compose.foundation.clickable
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch

internal data class ModelSelection(
    val provider: String, val model: String, val thinking: String? = null, val speed: String? = null, val engine: String? = null
) {
    val source get() = provider to engine
    fun wire() = json("provider" to provider, "model" to model).apply {
        engine?.let { addProperty("engine", it) }
        thinking?.let { addProperty("thinking", it) }
        speed?.let { addProperty("speed", it) }
    }
}

internal data class ModelOption(
    val provider: String, val provider_label: String, val model: String, val model_label: String,
    val thinking_levels: List<String>, val speed_levels: List<String>,
    val supports_chat: Boolean, val supports_worker: Boolean, val engine: String? = null
) {
    val source get() = provider to engine
    val title get() = model_label.ifBlank { model }
    val vendor get() = provider_label.ifBlank { provider }
    val tool get() = engine?.let { id -> externalAgents.find { it.first == id }?.second ?: id }
    fun accepts(choice: ModelSelection): Boolean {
        fun matches(levels: List<String>, value: String?) =
            if (levels.isEmpty()) value == null else !value.isNullOrBlank() && value in levels
        return choice.source == source && choice.model == model &&
            matches(thinking_levels, choice.thinking) && matches(speed_levels, choice.speed)
    }
}

internal fun List<ModelOption>.forUse(worker: Boolean) = filter { if (worker) it.supports_worker else it.supports_chat }

private fun List<ModelOption>.option(value: ModelSelection?) =
    singleOrNull { it.source == value?.source && it.model == value.model }

private fun effort(value: String, en: Boolean) = thinkingLabel(value, en).takeUnless { it == "—" } ?: value

private fun speed(value: String, en: Boolean) = when (value) {
    "fast" -> if (en) "Fast" else "快速"
    "normal" -> if (en) "Normal" else "普通"
    "standard" -> if (en) "Standard" else "标准"
    "default" -> if (en) "Default" else "默认"
    else -> value
}

internal data class EffectiveModel(val value: ModelSelection, val inheritedFrom: String?) {
    fun summary(en: Boolean): String {
        val source = when (inheritedFrom) {
            "device" -> if (en) "Device default" else "跟随设备默认"
            "platform" -> if (en) "Platform default" else "跟随平台默认"
            else -> null
        }
        return listOfNotNull(source, value.summary(emptyList(), en)).joinToString(" · ")
    }
}

private fun ModelSelection.summary(options: List<ModelOption>, en: Boolean): String {
    val selected = options.option(this)
    return listOfNotNull(selected?.vendor ?: provider, selected?.tool ?: engine,
        selected?.title ?: model, thinking?.let { effort(it, en) }, speed?.let { speed(it, en) }).joinToString(" · ")
}

@Composable
internal fun HostModels(model: AppModel, client: HostClient, host: HostNode, pai: HostPai? = null) {
    val english = model.display.english()
    val live = client.sync.current?.nodes?.get(host.id) == host && host.owned && host.attached &&
        (pai == null || client.sync.current?.bots?.get(pai.id) == pai)
    key(client, host.id, pai?.id, pai?.epoch) {
        if (pai != null) {
            ModelRow(english, host.modelCatalog?.forUse(false), pai.chatModel, host.online, false,
                inherit = true, default = host.defaultChatModel, effective = pai.effectiveChatModel
                    ?: host.effectiveChatModel.takeIf { pai.chatModel == null }, revision = host.revision, loading = !live,
                failed = client.failed, allowed = live && client.canEditModel(host, pai)) { value ->
                try {
                    client.saveModel(host, pai, value)
                } finally {
                    if (model.hosts === client) model.refreshHosts()
                }
            }
        } else {
            val writer = client.writeDefault
            ModelDefaults(english, host.modelCatalog, host.defaultChatModel, host.defaultWorkerModel, host.online,
                revision = host.revision, loading = !live, failed = client.failed,
                effectiveChat = host.effectiveChatModel, effectiveWorker = host.effectiveWorkerModel,
                allowChat = live && host.capabilities.configureChat, allowWorker = live && host.capabilities.configureAgents,
                save = if (writer == null) null else { worker, choice ->
                    if (client.sync.current?.nodes?.get(host.id) != host || client.failed)
                        throw ApiFailure(409)
                    try { writer(host, worker, choice) }
                    finally { if (model.hosts === client) model.refreshHosts() }
                })
        }
    }
}

@Composable
internal fun ModelDefaults(
    english: Boolean, catalog: List<ModelOption>?, chat: ModelSelection?, worker: ModelSelection?, online: Boolean,
    revision: String = "", loading: Boolean = false, failed: Boolean = false,
    allowChat: Boolean = true, allowWorker: Boolean = true,
    effectiveChat: EffectiveModel? = null, effectiveWorker: EffectiveModel? = null,
    save: (suspend (worker: Boolean, value: ModelSelection) -> Unit)? = null
) {
    ProfileCard {
        ModelRow(english, catalog?.forUse(false), chat, online, false,
            revision = revision, loading = loading, failed = failed, allowed = allowChat, effective = effectiveChat,
            save = save?.let { { choice -> it(false, requireNotNull(choice)) } })
        ProfileDivider()
        ModelRow(english, catalog?.forUse(true), worker, online, true,
            revision = revision, loading = loading, failed = failed, allowed = allowWorker, effective = effectiveWorker,
            save = save?.let { { choice -> it(true, requireNotNull(choice)) } })
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ModelRow(
    en: Boolean, catalog: List<ModelOption>?, value: ModelSelection?, online: Boolean, worker: Boolean,
    effective: EffectiveModel? = null, inherit: Boolean = false, default: ModelSelection? = null, revision: String = "",
    loading: Boolean = false, failed: Boolean = false, allowed: Boolean = true,
    save: (suspend (ModelSelection?) -> Unit)?
) {
    fun t(zh: String, english: String) = if (en) english else zh
    val options = catalog.orEmpty()
    val title = when {
        inherit -> t("对话模型", "Chat model")
        worker -> t("默认执行", "Default execution")
        else -> t("默认对话", "Default chat")
    }
    val follow = t("跟随电脑默认", "Use computer default")
    val summary = effective?.summary(en) ?: value?.summary(options, en) ?: if (inherit)
        listOfNotNull(follow, default?.summary(options, en)).joinToString(" · ") else t("未设置", "Not set")
    var open by remember { mutableStateOf(false) }
    Row(Modifier.fillMaxWidth().testTag(if (inherit) "host-chat" else if (worker) "model-worker" else "model-chat")
        .clickable(role = Role.Button) { open = true }.heightIn(min = 48.dp).padding(horizontal = 15.dp, vertical = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Text(title, style = MaterialTheme.typography.bodyMedium, color = linear.ink, fontWeight = FontWeight.Medium)
            Text(summary, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
        }
        LinearChevronRight()
    }
    if (!open) return
    val original = remember { value }
    val version = remember { revision }
    val initialOptions = remember { catalog }
    var draft by remember { mutableStateOf(value) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<Int?>(null) }
    val scope = rememberCoroutineScope()
    val selected = draft
    val active = options.option(selected)
    val valid = if (selected == null) inherit else active?.accepts(selected) == true
    val blocked = when {
        loading -> if (catalog == null) t("正在加载…", "Loading…") else null
        failed -> t("无法加载模型", "Couldn’t load models")
        !online -> t("电脑已离线", "Computer offline")
        !allowed || error == 403 -> t("没有修改权限", "You can’t edit this setting")
        version != revision || value != original || initialOptions != catalog || error in listOf(409, 412) ->
            t("设置已变化，请重新打开", "Settings changed. Reopen to continue.")
        catalog == null -> t("无法加载模型", "Couldn’t load models")
        options.isEmpty() && !(inherit && original != null) -> t("暂无可用模型", "No models available")
        save == null -> t("暂时无法保存", "Saving unavailable")
        else -> null
    }
    val enabled = !busy && !loading && valid && selected != original && blocked == null
    ModalBottomSheet(onDismissRequest = { if (!busy) open = false }, sheetGesturesEnabled = !busy,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = linear.floating, tonalElevation = 0.dp) {
        ToastDialogHost()
        Column(Modifier.padding(horizontal = 20.dp).padding(bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(title, color = linear.ink, style = MaterialTheme.typography.titleLarge)
            Column(Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState())) {
                if (inherit) {
                    Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("model-inherit")
                        .selectable(selected == null, enabled = !busy, role = Role.RadioButton) { draft = null },
                        verticalAlignment = Alignment.CenterVertically) {
                        Text(follow, Modifier.weight(1f), color = linear.ink, style = MaterialTheme.typography.bodyMedium)
                        RadioButton(selected == null, onClick = null)
                    }
                }
                if (options.isNotEmpty() || selected != null) {
                    val providers = options.distinctBy { it.source }
                    val models = options.filter { it.source == selected?.source }
                    ModelField(t("供应商", "Provider"), "provider", selected?.source, providers.map { it.source },
                        selected?.provider, !busy, { key -> providers.first { it.source == key }.let {
                            it.vendor to it.tool
                        } }) { draft = ModelSelection(it.first, "", engine = it.second) }
                    ModelField(t("模型", "Model"), "name", selected?.model, models.map { it.model },
                        selected?.model, !busy, { id -> models.first { it.model == id }.title to null }) {
                        draft = selected?.copy(model = it, thinking = null, speed = null)
                    }
                    if (active != null && selected != null) {
                        if (active.thinking_levels.isNotEmpty()) ModelField(t("思考强度", "Thinking"), "thinking",
                            selected.thinking, active.thinking_levels, selected.thinking, !busy, { effort(it, en) to null }) {
                            draft = selected.copy(thinking = it)
                        }
                        if (active.speed_levels.isNotEmpty()) ModelField(t("速度", "Speed"), "speed",
                            selected.speed, active.speed_levels, selected.speed, !busy, { speed(it, en) to null }) {
                            draft = selected.copy(speed = it)
                        }
                    }
                }
                val hint = blocked ?: when {
                    error != null -> t("保存失败，请重试", "Couldn’t save. Try again.")
                    original != null && original == selected && !valid ->
                        t("当前选择不可用，请重新选择", "This selection is unavailable. Choose again.")
                    else -> null
                }
                if (hint != null) Text(hint, Modifier.padding(vertical = 8.dp), color = linear.secondary,
                    style = MaterialTheme.typography.bodySmall)
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                LinearTextButton({ open = false }, Modifier.heightIn(min = 48.dp), enabled = !busy) {
                    Text(t("取消", "Cancel"))
                }
                LinearPrimaryButton({
                    if (busy || !enabled || save == null) return@LinearPrimaryButton
                    busy = true
                    scope.launch {
                        try {
                            save(selected)
                            coroutineContext.ensureActive()
                            open = false
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            error = (e as? ApiFailure)?.status ?: 0
                        } finally { busy = false }
                    }
                }, Modifier.weight(1f).heightIn(min = 48.dp).testTag("model-save"), enabled = enabled) {
                    Text(if (busy) t("正在保存…", "Saving…") else t("保存", "Save"))
                }
            }
        }
    }
}

@Composable
private fun <T> ModelField(
    label: String, tag: String, value: T?, options: List<T>, fallback: String?, enabled: Boolean,
    display: (T) -> Pair<String, String?>, change: (T) -> Unit
) {
    var expanded by remember { mutableStateOf(false) }
    val current = options.firstOrNull { it == value }?.let(display)
    Box {
        Row(Modifier.fillMaxWidth().testTag("model-$tag").clickable(enabled = enabled && options.isNotEmpty(),
            role = Role.Button) { expanded = true }.heightIn(min = 52.dp).padding(vertical = 8.dp),
            horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(label, style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
            Text(current?.toList()?.filterNotNull()?.joinToString(" · ") ?: fallback?.takeIf { it.isNotBlank() } ?: "—",
                Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium, color = linear.ink,
                textAlign = androidx.compose.ui.text.style.TextAlign.End)
            LinearChevronDown()
        }
        LinearDropdownMenu(expanded && enabled, { expanded = false }, Modifier.heightIn(max = 360.dp)) {
            options.forEachIndexed { index, option ->
                val (title, detail) = display(option)
                LinearDropdownItem(title, { expanded = false; change(option) }, Modifier.testTag("$tag-$index"),
                    selected = option == value, subtitle = detail)
            }
        }
    }
}
