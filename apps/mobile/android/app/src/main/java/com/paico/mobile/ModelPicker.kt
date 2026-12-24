package com.paico.mobile

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch

internal data class ModelSelection(
    val provider: String, val model: String, val thinking: String? = null, val speed: String? = null, val engine: String? = null
) {
    val source get() = provider to engine
    // Match the effective ID. Agy and Copilot can serve several model families.
    val brand: Int? get() {
        val id = model.lowercase()
        val parts = if (provider == "openrouter") id.split('/') else listOf(provider, id)
        if (parts.size != 2) return null
        val (source, name) = parts
        val multi = provider in listOf("github-copilot", "copilot", "cursor", "opencode") ||
            (provider == "google" && (engine == null || engine == "agy"))
        fun matches(pattern: String, vararg sources: String) =
            (multi || source in sources) && Regex(pattern + "(?:[.:-][a-z0-9._:-]+)?").matches(name)
        return when {
            source == "anthropic" && name in listOf("opus", "sonnet", "haiku") -> R.drawable.ic_claude
            matches("(?:gpt-(?:[0-9]+o?|oss)|o[134])", "openai", "openai-codex") -> R.drawable.ic_openai
            matches("claude-(?:[0-9]+|opus|sonnet|haiku|fable)", "anthropic") -> R.drawable.ic_claude
            matches("gemini-(?:[0-9]+|pro|flash)", "google") -> R.drawable.ic_gemini
            matches("deepseek-(?:chat|reasoner|coder|[vr][0-9]+)", "deepseek") -> R.drawable.ic_deepseek
            matches("qwen(?:[0-9]+|-(?:coder|plus|max|turbo))", "alibaba", "qwen") -> R.drawable.ic_qwen
            matches("kimi-(?:k[0-9]+|for-coding)", "moonshot", "moonshotai", "kimi-coding") -> R.drawable.ic_kimi
            matches("grok-(?:[0-9]+|code)", "xai", "x-ai") -> R.drawable.ic_grok
            matches("minimax-m[0-9]+", "minimax") -> R.drawable.ic_minimax
            else -> null
        }
    }

    fun showsFastIcon(speeds: List<String>?) = speed == "fast" && speeds?.contains("fast") != false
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

internal fun levelLabel(value: String, en: Boolean) = when (value) {
    "fast" -> if (en) "Fast" else "快速"
    "priority", "standard", "default", "normal" -> if (en) "Standard" else "标准"
    "flex" -> if (en) "Flex" else "弹性"
    "batch" -> if (en) "Batch" else "批量"
    "turbo" -> if (en) "Turbo" else "极速"
    "none" -> if (en) "None" else "无"
    "auto" -> if (en) "Auto" else "自动"
    else -> thinkingLabel(value, en).takeUnless { it == "—" } ?: if (en) "Other" else "其他"
}

internal data class EffectiveModel(val value: ModelSelection, val inheritedFrom: String?) {
    fun summary(en: Boolean) = value.summary(emptyList(), en)
}

private fun ModelSelection.summary(options: List<ModelOption>, en: Boolean): String {
    val selected = options.option(this)
    return listOfNotNull(selected?.vendor ?: provider, selected?.tool ?: engine,
        selected?.title ?: model, thinking?.let { levelLabel(it, en) }, speed?.let { levelLabel(it, en) }).joinToString(" · ")
}

@Composable
internal fun RowScope.ModelValue(value: ModelSelection?, item: ModelOption?, en: Boolean, summary: String) {
    val muted = linear.secondary
    Row(Modifier.weight(1f).clearAndSetSemantics { contentDescription = summary },
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.End) {
        if (value == null) {
            Text(summary, color = muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            return@Row
        }
        val brand = remember(value) { value.brand }
        if (brand != null) {
            Icon(painterResource(brand), null, Modifier.size(16.dp), tint = muted)
        } else Canvas(Modifier.size(16.dp)) {
            scale(size.width / 24f, pivot = Offset.Zero) {
                drawPath(Path().apply {
                    moveTo(12f, 2f); lineTo(21f, 7f); lineTo(21f, 17f); lineTo(12f, 22f)
                    lineTo(3f, 17f); lineTo(3f, 7f); close()
                    moveTo(3f, 7f); lineTo(12f, 12f); lineTo(21f, 7f)
                    moveTo(12f, 12f); lineTo(12f, 22f)
                }, muted, style = Stroke(1.8f))
            }
        }
        Spacer(Modifier.width(8.dp))
        Text(item?.title ?: value.model, Modifier.weight(1f, fill = false), color = linear.ink,
            maxLines = 1, overflow = TextOverflow.Ellipsis)
        value.thinking?.let { Text(levelLabel(it, en), Modifier.padding(start = 5.dp), color = muted, maxLines = 1) }
        if (value.showsFastIcon(item?.speed_levels)) {
            Spacer(Modifier.width(5.dp))
            Canvas(Modifier.size(15.dp).testTag("model-fast")) {
                scale(size.width / 24f, pivot = Offset.Zero) {
                    drawPath(Path().apply {
                        moveTo(14f, 1f); lineTo(3f, 14f); lineTo(11f, 14f)
                        lineTo(9f, 23f); lineTo(21f, 10f); lineTo(13f, 10f); close()
                    }, Color(0xFFE9A51A))
                }
            }
        }
    }
}

@Composable
internal fun HostModels(model: AppModel, client: HostClient, host: HostNode, pai: HostPai? = null) {
    val english = model.display.english()
    val live = client.sync.deviceDisplay?.nodes?.get(host.id) == host && host.owned && host.attached &&
        (pai == null || client.sync.deviceDisplay?.bots?.get(pai.id) == pai)
    key(client, host.id, pai?.id, pai?.epoch) {
        if (pai != null) {
            ModelRow(english, host.modelCatalog?.forUse(false), pai.chatModel, host.online, false,
                pai = true, default = host.effectiveChatModel?.value ?: host.defaultChatModel,
                effective = pai.effectiveChatModel, revision = host.revision, loading = !live,
                failed = client.failed && !live, allowed = live && client.canEditModel(host, pai)) { value ->
                try {
                    client.saveModel(host, pai, value)
                } finally {
                    if (model.hosts === client) model.refreshHosts()
                }
            }
        } else {
            val writer = client.writeDefault
            ModelDefaults(english, host.modelCatalog, host.defaultChatModel, host.defaultWorkerModel, host.online,
                revision = host.revision, loading = !live, failed = client.failed && !live,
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
    effective: EffectiveModel? = null, pai: Boolean = false, default: ModelSelection? = null, revision: String = "",
    loading: Boolean = false, failed: Boolean = false, allowed: Boolean = true,
    save: (suspend (ModelSelection?) -> Unit)?
) {
    fun t(zh: String, english: String) = if (en) english else zh
    val options = catalog.orEmpty()
    val title = when {
        pai -> t("对话模型", "Chat model")
        worker -> t("默认执行", "Default execution")
        else -> t("默认对话", "Default chat")
    }
    val current = effective?.value ?: if (pai && catalog != null && options.option(value) == null) default else value ?: default
    val item = options.option(current)
    val initial = if (pai && catalog?.isEmpty() == true) null else current?.copy(
        thinking = current.thinking.takeUnless { item?.thinking_levels?.isEmpty() == true },
        speed = current.speed.takeUnless { item?.speed_levels?.isEmpty() == true })
    val empty = t("没有可用模型", "No models available")
    val summary = initial?.summary(options, en) ?: if (pai && catalog?.isEmpty() == true) empty else t("未设置", "Not set")
    var open by remember { mutableStateOf(false) }
    Row(Modifier.fillMaxWidth().testTag(if (pai) "host-chat" else if (worker) "model-worker" else "model-chat")
        .clickable(role = Role.Button) { open = true }.heightIn(min = 48.dp).padding(horizontal = 16.dp, vertical = 8.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(title, color = linear.ink, maxLines = 1)
        ModelValue(initial, item, en, summary)
        LinearChevronRight()
    }
    if (!open) return
    val original = remember { initial }
    val saved = remember { value }
    val version = remember { revision }
    val initialOptions = remember { catalog }
    var draft by remember { mutableStateOf(initial) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<Int?>(null) }
    val scope = rememberCoroutineScope()
    val selected = draft
    val active = options.option(selected)
    val valid = selected != null && active?.accepts(selected) == true
    val blocked = when {
        loading -> if (catalog == null) t("正在加载…", "Loading…") else null
        failed -> t("无法加载模型", "Couldn’t load models")
        !online -> t("电脑已离线", "Computer offline")
        catalog?.isEmpty() == true -> empty
        !allowed || error == 403 -> t("没有修改权限", "You can’t edit this setting")
        version != revision || value != saved || initial != original || initialOptions != catalog || error in listOf(409, 412) ->
            t("设置已变化，请重新打开", "Settings changed. Reopen to continue.")
        catalog == null -> t("无法加载模型", "Couldn’t load models")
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
                            selected.thinking, active.thinking_levels, selected.thinking?.let { levelLabel(it, en) }, !busy, { levelLabel(it, en) to null }) {
                            draft = selected.copy(thinking = it)
                        }
                        if (active.speed_levels.isNotEmpty()) ModelField(t("速度", "Speed"), "speed",
                            selected.speed, active.speed_levels, selected.speed?.let { levelLabel(it, en) }, !busy, { levelLabel(it, en) to null }) {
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
