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
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.foundation.text.InlineTextContent
import androidx.compose.foundation.text.appendInlineContent
import androidx.compose.ui.text.Placeholder
import androidx.compose.ui.text.PlaceholderVerticalAlign
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.em
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch

internal data class PermissionMode(val key: String, val label: String, val labelEn: String, val default: Boolean)

internal data class ModelSelection(
    val provider: String, val model: String, val thinking: String? = null, val speed: String? = null, val engine: String? = null,
    val permission: String? = null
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
        permission?.let { addProperty("permission", it) }
    }
}

internal data class ModelOption(
    val provider: String, val provider_label: String, val model: String, val model_label: String,
    val thinking_levels: List<String>, val speed_levels: List<String>,
    val supports_chat: Boolean, val supports_worker: Boolean, val engine: String? = null,
    val thinking: String? = null, val speed: String? = null, val custom_provider: Boolean = false,
    val permissions: List<PermissionMode> = emptyList(), val agent: String? = null
) {
    val source get() = provider to engine
    val agentId get() = engine ?: agent
    val brand get() = if (custom_provider) null else ModelSelection(provider, model, engine = engine).brand
    val title get() = model_label.ifBlank { model }
    val vendor get() = provider_label.trim().ifBlank { provider }
    fun accepts(choice: ModelSelection): Boolean {
        fun matches(levels: List<String>, value: String?) =
            if (levels.isEmpty()) value == null else !value.isNullOrBlank() && value in levels
        return choice.source == source && choice.model == model &&
            matches(thinking_levels, choice.thinking) && matches(speed_levels, choice.speed) &&
            (choice.permission == null || permissions.any { it.key == choice.permission })
    }
}

internal fun List<ModelOption>.forUse(worker: Boolean, deviceType: String): List<ModelOption> {
    val local = physical(deviceType)
    if (!local && (deviceType != "cloud" || any { it.engine != null } ||
            distinctBy { it.provider to it.model }.size != size)) return emptyList()
    return filter { !it.agentId.isNullOrBlank() && (!local || !it.engine.isNullOrBlank()) && if (worker) it.supports_worker else it.supports_chat }
}

internal fun List<ModelOption>.option(value: ModelSelection?) =
    singleOrNull { it.source == value?.source && it.model == value.model }

// A server-confirmed selection remains authoritative when the catalog is partial or unavailable.
internal fun List<ModelOption>?.currentModel(value: ModelSelection?, effective: EffectiveModel?,
                                             inherited: EffectiveModel?, default: ModelSelection?): EffectiveModel? {
    fun known(choice: ModelSelection?): EffectiveModel? {
        val item = this?.option(choice ?: return null) ?: return null
        fun available(level: String?, levels: List<String>) = level == null || levels.isEmpty() || level in levels
        return if (available(choice.thinking, item.thinking_levels) && available(choice.speed, item.speed_levels))
            EffectiveModel(choice, null) else null
    }
    return effective ?: if (value != null) known(value) else inherited ?: known(default)
}

internal fun modelSpeed(value: String?) = when (value) {
    "priority" -> "fast"
    "normal", "default" -> "standard"
    "" -> null
    else -> value
}

internal fun ModelOption.initialSpeed() = "standard".takeIf { "fast" in speed_levels }

internal fun levelLabel(value: String, en: Boolean) = when (value) {
    "priority", "fast" -> if (en) "Fast" else "快速"
    "standard", "default", "normal" -> if (en) "Standard" else "标准"
    "flex" -> if (en) "Flex" else "弹性"
    "batch" -> if (en) "Batch" else "批量"
    "turbo" -> if (en) "Turbo" else "极速"
    "none" -> if (en) "None" else "无"
    "auto" -> if (en) "Auto" else "自动"
    else -> thinkingLabel(value, en)
}

internal data class EffectiveModel(
    val value: ModelSelection, val inheritedFrom: String?, val providerLabel: String? = null, val modelLabel: String? = null
) {
    fun summary(en: Boolean) = value.presentation(emptyList(), en, "cloud", this).text
}

internal fun physical(type: String) = type == "desktop" || type == "server"
internal fun agentLabel(engine: String?) = when (engine) {
    "pi-agent" -> "Pi"
    else -> externalAgents.find { it.first == engine }?.second ?: engine
}

internal data class ModelPresentation(val agent: String?, val icon: Int?, val title: String, val speed: String, val fast: Boolean) {
    val displaySpeed get() = if (speed.any { it in '\u4e00'..'\u9fff' }) speed.toList().joinToString("\u2060") else speed
    val text get() = if (fast) "$title · $speed" else title
    val spoken get() = if (agent == null) text else "$agent · $text"
}

internal fun levelText(value: String?, levels: List<String>?, fallback: String, en: Boolean) = when {
    levels?.isEmpty() == true && (fallback == "off" || value == null || value == fallback) -> levelLabel(fallback, en)
    value.isNullOrBlank() -> if (en) "Unknown" else "未知"
    levels?.contains(value) == false -> if (en) "Unavailable" else "不可用"
    fallback == "off" -> thinkingLabel(value, en)
    else -> levelLabel(value, en)
}

internal fun ModelSelection.presentation(options: List<ModelOption>, en: Boolean, deviceType: String,
                                         effective: EffectiveModel? = null, legacy: ModelCapability? = null): ModelPresentation {
    val item = options.option(this)
    val labels = effective?.takeIf { it.value.source == source && it.value.model == model }
    val vendor = labels?.providerLabel?.trim()?.takeIf { it.isNotEmpty() } ?: item?.vendor ?: provider.ifBlank { if (en) "Unknown" else "未知" }
    val title = labels?.modelLabel?.trim()?.takeIf { it.isNotEmpty() } ?: item?.title ?: legacy?.name?.ifBlank { model } ?: model
    val agent = item?.agentId ?: engine
    val ambiguous = options.any { it.agentId == agent && it.provider != provider && it.title == title }
    val effort = levelText(thinking, item?.thinking_levels ?: legacy?.supported_thinking_levels, "off", en)
    val speeds = if (legacy != null) emptyList() else item?.speed_levels
    return ModelPresentation(agentLabel(agent), agent?.let(::engineMark),
        listOfNotNull(title, vendor.takeIf { ambiguous }, effort.takeIf { thinking != item?.thinking && item?.thinking_levels?.contains(thinking) == true }).joinToString(" · "),
        levelText(speed ?: "standard", speeds, "standard", en), showsFastIcon(speeds))
}

@Composable
internal fun RowScope.ModelValue(title: String, value: ModelPresentation?, fallback: String, chevron: Boolean = true) {
    Text(title, Modifier.padding(end = 8.dp), color = linear.ink, maxLines = 1)
    if (value == null) {
        Text(fallback, Modifier.weight(1f), color = linear.secondary, textAlign = TextAlign.End,
            maxLines = 1, overflow = TextOverflow.Ellipsis)
    } else {
        val description = buildAnnotatedString {
            if (value.icon != null) { appendInlineContent("agent"); append("\u00a0") }
            append(value.title.replace(" · ", "\u00a0· "))
            if (value.fast) { append("\u00a0"); appendInlineContent("bolt") }
        }
        val slot = Placeholder(1.1.em, 1.1.em, PlaceholderVerticalAlign.TextCenter)
        Text(description, Modifier.weight(1f).clearAndSetSemantics { contentDescription = value.spoken },
            textAlign = TextAlign.End, maxLines = 1, overflow = TextOverflow.Ellipsis,
            color = linear.secondary, inlineContent = mapOf(
                "agent" to InlineTextContent(slot) { ServiceIcon(value.icon) },
                "bolt" to InlineTextContent(slot) { FastIcon() }
            ))
    }
    if (chevron) LinearChevronRight()
}

@Composable
private fun FastIcon() {
    Canvas(Modifier.size(15.dp).testTag("model-fast")) {
        scale(size.width / 24f, pivot = Offset.Zero) {
            drawPath(Path().apply {
                moveTo(14f, 1f); lineTo(3f, 14f); lineTo(11f, 14f)
                lineTo(9f, 23f); lineTo(21f, 10f); lineTo(13f, 10f); close()
            }, Color(0xFFFFBF00))
        }
    }
}

@Composable
internal fun HostModels(model: AppModel, client: HostClient, host: HostNode, pai: HostPai? = null) {
    val english = model.display.english()
    val live = client.sync.deviceDisplay?.nodes?.get(host.id) == host && host.owned && host.attached &&
        (pai == null || client.sync.deviceDisplay?.bots?.get(pai.id) == pai)
    key(client, host.id, host.deviceType, pai?.id, pai?.epoch) {
        if (pai != null) {
            ModelRow(english, host.modelCatalog?.forUse(false, host.deviceType), pai.chatModel, host.online, false,
                deviceType = host.deviceType, pai = true,
                default = host.defaultChatModel.takeIf { physical(host.deviceType) },
                inherited = host.effectiveChatModel.takeIf { physical(host.deviceType) },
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
                deviceType = host.deviceType, revision = host.revision, loading = !live, failed = client.failed && !live,
                effectiveChat = host.effectiveChatModel, effectiveWorker = host.effectiveWorkerModel,
                selectedEngine = host.defaultWorkerEngine, needsSelection = host.workerSelectionRequired,
                registrationEngines = host.registrationEngines,
                register = if (!live || client.failed || client.sync.current == null) null else { choice, name ->
                    client.registerModel(host, choice, name).also { if (model.hosts === client) model.refreshHosts() }
                },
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
    deviceType: String, registrationEngines: List<String> = emptyList(),
    selectedEngine: String? = null, needsSelection: Boolean = false,
    register: (suspend (ModelSelection, String) -> ModelOption)? = null,
    save: (suspend (worker: Boolean, value: ModelSelection) -> Unit)? = null
) {
    val canRegister = deviceType == "desktop" && online && allowWorker && !loading && !failed &&
        registrationEngines.isNotEmpty() && register != null
    var registration by remember(canRegister) { mutableStateOf(false) }
    ProfileCard {
        if (physical(deviceType)) {
            ModelRow(english, catalog?.forUse(false, deviceType), chat, online, false,
                deviceType = deviceType, revision = revision, loading = loading, failed = failed, allowed = allowChat, effective = effectiveChat,
                save = save?.let { { choice -> it(false, requireNotNull(choice)) } })
            ProfileDivider()
        }
        ModelRow(english, catalog?.forUse(true, deviceType), worker, online, true,
            deviceType = deviceType, revision = revision, loading = loading, failed = failed, allowed = allowWorker, effective = effectiveWorker,
            onRegister = if (canRegister) { { registration = true } } else null,
            selectedEngine = selectedEngine?.takeIf { physical(deviceType) }, needsSelection = needsSelection,
            save = save?.let { { choice -> it(true, requireNotNull(choice)) } })
    }
    if (registration && register != null) {
        RegisterModel(english, catalog.orEmpty(), registrationEngines, revision, deviceType, register) { registration = false }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ModelRow(
    en: Boolean, catalog: List<ModelOption>?, value: ModelSelection?, online: Boolean, worker: Boolean,
    deviceType: String, effective: EffectiveModel? = null, pai: Boolean = false, default: ModelSelection? = null, inherited: EffectiveModel? = null, revision: String = "",
    loading: Boolean = false, failed: Boolean = false, allowed: Boolean = true,
    onRegister: (() -> Unit)? = null,
    selectedEngine: String? = null, needsSelection: Boolean = false, workerEnabled: Boolean? = null,
    save: (suspend (ModelSelection?) -> Unit)?
) {
    fun t(zh: String, english: String) = if (en) english else zh
    val options = catalog.orEmpty()
    val title = when {
        pai -> t("对话模型", "Chat model")
        worker -> t("默认执行", "Default execution")
        else -> t("默认对话", "Default chat")
    }
    val resolved = catalog.currentModel(value, effective, inherited, default)
    val current = resolved?.value ?: value
    val item = options.option(current)
    val initial = current?.copy(
        thinking = current.thinking.takeUnless { it == "off" && item?.thinking_levels?.isEmpty() == true },
        speed = current.speed.takeUnless { it == "standard" && item?.speed_levels?.isEmpty() == true } ?: item?.initialSpeed())
    val empty = t("没有可用模型", "No models available")
    val unavailable = t("不可用", "Unavailable")
    val managedWorker = worker && deviceType == "cloud" && workerEnabled != null
    // The name can be offered again after the original source has been revoked.
    val sourceUnavailable = managedWorker && workerEnabled == true && value != null && effective == null
    val missing = sourceUnavailable || initial != null && catalog != null && effective == null && item?.accepts(initial) != true
    val shown = initial?.presentation(options, en, deviceType, resolved)
    val fallback = when {
        selectedEngine != null -> listOfNotNull(agentLabel(selectedEngine),
            unavailable.takeIf { catalog?.none { it.engine == selectedEngine } == true }).joinToString(" · ")
        needsSelection -> t("请选择", "Choose")
        managedWorker -> t("跟随平台默认", "Use platform default")
        catalog?.isEmpty() == true -> empty
        value != null || default != null -> t("不可用", "Unavailable")
        else -> t("未设置", "Not set")
    }
    var open by remember(deviceType) { mutableStateOf(false) }
    Row(Modifier.fillMaxWidth().testTag(if (pai) "host-chat" else if (worker) "model-worker" else "model-chat")
        .clickable(role = Role.Button) { open = true }.heightIn(min = 48.dp).padding(horizontal = 16.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically) {
        ModelValue(title, if (missing && shown != null) shown.copy(title = shown.title + " · " + unavailable, fast = false) else shown, fallback)
    }
    if (!open) return
    val original = remember { initial }
    val saved = remember { value }
    val version = remember { revision }
    val initialOptions = remember { catalog }
    val initialSwitch = remember { workerEnabled }
    val reselect = remember { sourceUnavailable }
    var draft by remember { mutableStateOf(initial.takeUnless { reselect }) }
    var reset by remember { mutableStateOf(false) }
    val resetLabel = if (physical(deviceType)) t("跟随设备默认", "Use device default") else t("跟随平台默认", "Use platform default")
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<Int?>(null) }
    val scope = rememberCoroutineScope()
    var agent by remember { mutableStateOf(item?.agentId?.takeUnless { reselect }) }
    val selected = draft
    val active = options.option(selected)
    val valid = selected != null && active?.accepts(selected) == true &&
        (if (!worker) selected.permission == null else
            selected.permission != null || original?.permission == null &&
            (active.permissions.isEmpty() || original?.engine == selected.engine && active.permissions.any { it.default }))
    val blocked = when {
        busy -> null
        loading -> if (catalog == null) t("正在加载…", "Loading…") else null
        failed -> t("无法加载模型", "Couldn’t load models")
        !online -> t("电脑已离线", "Computer offline")
        !allowed || error == 403 -> t("没有修改权限", "You can’t edit this setting")
        version != revision || value != saved || initial != original || initialOptions != catalog ||
            initialSwitch != workerEnabled || reselect != sourceUnavailable || error in listOf(409, 412) ->
            t("设置已变化，请重新打开", "Settings changed. Reopen to continue.")
        save == null -> t("暂时无法保存", "Saving unavailable")
        else -> null
    }
    val canReset = (pai || managedWorker) && saved != null && !loading && !busy && blocked == null
    val enabled = if (reset) canReset else !busy && !loading && valid && (reselect || selected != original) && blocked == null
    ModalBottomSheet(onDismissRequest = { if (!busy) open = false }, sheetGesturesEnabled = !busy,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = linear.floating, tonalElevation = 0.dp) {
        ToastDialogHost()
        Column(Modifier.padding(horizontal = 20.dp).padding(bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(title, color = linear.ink, style = MaterialTheme.typography.titleLarge)
            Column(Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState())) {
                if (!reset && options.isNotEmpty()) {
                    val agents = options.mapNotNull { it.agentId }.distinct()
                    val groups = options.filter { it.agentId == agent }.groupBy { it.provider }
                    ModelField(t("智能体", "Agent"), "agent", agent, agents, null, !busy,
                        { agentLabel(it) ?: it }, mark = ::engineMark, description = ::agentLabel) {
                        if (it != agent) { agent = it; draft = null }
                    }
                    ModelField(t("模型", "Model"), "name", active, groups.values.flatten(),
                        selected?.model, !busy, { it.title }, mark = { it.brand },
                        group = { if (groups.size > 1 && groups[it.provider]?.first() == it) it.vendor else null }) { row ->
                        if (row != active) {
                            val previous = selected ?: original
                            draft = ModelSelection(row.provider, row.model, engine = row.engine,
                                thinking = row.thinking?.takeIf { it in row.thinking_levels }, speed = row.initialSpeed(),
                                permission = previous?.permission?.takeIf { key -> worker && previous.engine == row.engine && row.permissions.any { it.key == key } })
                        }
                    }
                    if (active != null && selected != null) {
                        ModelLevels(en, active, selected, !busy) { draft = it }
                        if (worker && active.permissions.isNotEmpty()) {
                            val modes = active.permissions
                            val key = selected.permission ?: modes.find { it.default && original?.engine == selected.engine && original?.permission == null }?.key
                            ModelField(t("权限", "Permissions"), "permission", modes.find { it.key == key }, modes,
                                t("不可用", "Unavailable"), !busy, { t(it.label, it.labelEn) }) {
                                draft = selected.copy(permission = it.key)
                            }
                        }
                    }
                }
                if (onRegister != null) LinearTextButton(
                    { open = false; onRegister() }, Modifier.heightIn(min = 48.dp).testTag("model-register"), enabled = !busy
                ) { Text(t("登记模型", "Register model")) }
                val hint = blocked ?: when {
                    error != null -> t("保存失败，请重试", "Couldn’t save. Try again.")
                    reset -> resetLabel
                    catalog == null -> t("无法加载模型", "Couldn’t load models")
                    options.isEmpty() -> if (selected == null) empty else selected.model + " · " + unavailable
                    reselect && selected == null -> t("原来源不可用，请重新选择", "Source unavailable. Choose again.")
                    original != null && original == selected && !valid ->
                        t("当前选择不可用，请重新选择", "This selection is unavailable. Choose again.")
                    else -> null
                }
                if (hint != null) Text(hint, Modifier.padding(vertical = 8.dp), color = linear.secondary,
                    style = MaterialTheme.typography.bodySmall)
                if (canReset) LinearTextButton({ error = null; reset = !reset }, Modifier.testTag("model-reset")) {
                    Text(if (reset) t("保留当前选择", "Keep current choice") else resetLabel)
                }
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                LinearTextButton({ open = false }, Modifier.heightIn(min = 48.dp), enabled = !busy) {
                    Text(t("取消", "Cancel"))
                }
                LinearPrimaryButton({
                    if (busy || !enabled || save == null) return@LinearPrimaryButton
                    error = null
                    busy = true
                    scope.launch {
                        try {
                            save(if (reset) null else requireNotNull(selected))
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
internal fun ModelLevels(en: Boolean, active: ModelOption, selected: ModelSelection, enabled: Boolean, change: (ModelSelection) -> Unit) {
    if (active.thinking_levels.isNotEmpty()) ModelField(if (en) "Thinking" else "思考强度", "thinking", selected.thinking, active.thinking_levels,
        levelText(selected.thinking, active.thinking_levels, "off", en), enabled, { thinkingLabel(it, en) }) {
        change(selected.copy(thinking = it))
    } else if (selected.thinking != null) LinearTextButton({ change(selected.copy(thinking = null)) }, enabled = enabled) {
        Text(if (en) "Use model default" else "使用模型默认值")
    }
    if ("fast" !in active.speed_levels && selected.speed == "fast") LinearTextButton({ change(selected.copy(speed = null)) }, enabled = enabled) {
        Text(if (en) "Use standard speed" else "改用标准")
    }
    if ("fast" in active.speed_levels) Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Text(if (en) "Fast mode" else "快速模式", Modifier.weight(1f))
        Switch(selected.speed == "fast", { change(selected.copy(speed = if (it) "fast" else "standard")) },
            Modifier.testTag("model-speed"), enabled = enabled)
    }
    if ("fast" in active.speed_levels) Text(if (en) "Fast mode uses quota faster" else "快速模式会加快用量／额度消耗",
        style = MaterialTheme.typography.bodySmall)
}

@Composable
internal fun <T> ModelField(
    label: String, tag: String, value: T?, options: List<T>, fallback: String?, enabled: Boolean,
    display: (T) -> String, mark: (T) -> Int? = { null },
    description: (T) -> String? = { null }, fast: Boolean = false, group: (T) -> String? = { null }, change: (T) -> Unit
) {
    var expanded by remember { mutableStateOf(false) }
    val current = options.firstOrNull { it == value }?.let(display)
    fun Modifier.agent(option: T?) = option?.let(description)?.let { name ->
        semantics { contentDescription = name }
    } ?: this
    Box {
        val action = if (options.isEmpty()) Modifier.semantics(mergeDescendants = true) {}
            else Modifier.clickable(enabled = enabled, role = Role.Button) { expanded = true }
        Row(Modifier.fillMaxWidth().testTag("model-$tag").agent(value).then(action)
            .heightIn(min = 52.dp).padding(vertical = 8.dp),
            horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(label, style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
            Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.End)) {
                ServiceIcon(value?.let(mark), Modifier.size(18.dp))
                if (fast) FastIcon()
                Text(current ?: fallback?.takeIf { it.isNotBlank() } ?: "—",
                    Modifier.weight(1f, fill = false), style = MaterialTheme.typography.bodyMedium, color = linear.ink,
                    textAlign = TextAlign.End)
            }
            if (options.isNotEmpty()) LinearChevronDown()
        }
        if (options.isNotEmpty()) LinearDropdownMenu(expanded && enabled, { expanded = false }, Modifier.heightIn(max = 360.dp)) {
            options.forEachIndexed { index, option ->
                group(option)?.let { Text(it, Modifier.padding(12.dp), color = linear.secondary) }
                LinearDropdownItem(display(option), { expanded = false; change(option) }, Modifier.testTag("$tag-$index").agent(option),
                    selected = option == value,
                    leadingIcon = if (fast && option == value) ({ FastIcon() }) else mark(option)?.let { { ServiceIcon(it) } })
            }
        }
    }
}
