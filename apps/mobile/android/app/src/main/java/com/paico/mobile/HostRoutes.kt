package com.paico.mobile

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp

@Composable
internal fun HostClient.slot(slot: HostSlot) {
    key(sync) { extensions.resolve(slot, sync)?.invoke() }
}

@Composable
internal fun HostRoot(model: AppModel, client: HostClient) = key(client.sync.account) {
    val sync = client.sync
    if (sync.awaitingAcquisition) {
        val operation = sync.acquisitionId
        LaunchedEffect(operation) {
            kotlinx.coroutines.delay(HostSync.ACQUISITION_MS)
            if (sync.acquisitionId == operation) sync.cancelAcquisition()
        }
    }
    AppShell(model)
}

internal fun HostNode.label(model: AppModel) =
    if (cloud && useCloudLabel) model.t(AppEdition.cloud, AppEdition.cloudEn) else displayName

internal fun Modifier.paiStatus(model: AppModel, member: Bot): Modifier {
    val sync = model.hosts?.sync ?: return this
    val pai = sync.baseline?.bots?.get(member.id) ?: return this
    if (pai.hostId != member.host_node_id) return this
    val status = when {
        sync.isOffline(member) -> model.t("离线", "Offline")
        sync.deviceDisplay == null -> model.t("暂不可用", "Unavailable")
        !pai.online -> model.t("暂不可用", "Unavailable")
        else -> model.t("在线", "Online")
    }
    return semantics { stateDescription = status }
}

@Composable
internal fun HostInfo(model: AppModel, client: HostClient, botId: String, picker: MutableState<Boolean>) {
    val snapshot = client.sync.baseline ?: return
    val pai = snapshot.bots[botId] ?: return
    val host = snapshot.nodes.getValue(pai.hostId)
    var editing by picker
    if (!editing) {
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(horizontal = 16.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(model.t("所属设备", "Device"))
            Text(host.label(model), Modifier.weight(1f), color = linear.secondary, textAlign = TextAlign.End)
        }
        ProfileDivider()
        MemorySummaryRow(model.display.english(), client, pai)
        ProfileDivider()
    }
    if (pai.availability == PaiAvailability.moving) {
        if (editing) SideEffect { editing = false }
        return
    }
    if (host.owned && (host.hasModels || pai.hasChatModel ||
            pai.effectiveChatModel != null && host.chatChoices.isEmpty())) {
        HostModels(model, client, host, pai, picker)
        if (!editing) ProfileDivider()
        return
    }
    val choices = host.chatChoices
    if (choices.isEmpty()) {
        if (editing) SideEffect { editing = false }
        return
    }
    val effective = pai.effectiveChat
    val active = choices.find { it.engine == effective?.engine }
    val en = model.display.english()
    val selected = pai.effectiveChatModel?.value ?: effective?.takeIf { active != null && it.model.isNotBlank() }?.let {
        ModelSelection("", it.model, it.thinking.ifBlank { null }, engine = it.engine)
    }
    if (!editing) LinearTextButton({ editing = true }, Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("host-chat"),
        enabled = client.sync.deviceDisplay?.bots?.get(pai.id) == pai) {
        val legacy = host.probes.find { it.engine == selected?.engine }?.models?.find { it.id == selected?.model }
        ModelValue(model.t("对话模型", "Chat model"), selected?.presentation(host.modelCatalog.orEmpty().forUse(false, host.deviceType), en, host.deviceType, pai.effectiveChatModel,
            legacy.takeIf { pai.effectiveChatModel == null }),
            if (active == null || effective == null) model.t("重新选择", "Choose again") else effective.summary(host, en))
    }
    if (!editing) ProfileDivider()
    if (editing) {
        val version = remember { host.revision }
        val initial = effective?.copy(source = null) ?: pai.chat
        var draft by remember { mutableStateOf(initial) }
        val chosen = draft
        val models = host.probes.singleOrNull { it.engine == chosen?.engine }?.models.orEmpty()
        val levels = models.singleOrNull { it.id == chosen?.model }?.supported_thinking_levels.orEmpty()
        val inherit = model.t("跟随智能体", "Agent default")
        val valid = chosen?.validIn(host) == true
        LinearDialog(onDismissRequest = { editing = false }, title = { Text(model.t("对话模型", "Chat model")) },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    ModelField(model.t("智能体", "Agent"), "agent", chosen?.engine, choices.map { it.engine },
                        null, true, { agentLabel(it) ?: it }, mark = ::engineMark, description = ::agentLabel) {
                        if (it != chosen?.engine) draft = HostChat(it, "", "", null)
                    }
                    if (chosen != null && choices.any { it.engine == chosen.engine }) {
                        Choice(model.t("模型", "Model"), chosen.model,
                            listOf("" to inherit) + models.map { it.id to it.name.ifBlank { it.id } },
                            { draft = chosen.copy(model = it, thinking = "") }, mark = { agentModelMark(chosen.engine, it) })
                        if (levels.isNotEmpty()) Choice(model.t("思考", "Thinking"), chosen.thinking,
                            listOf("" to model.t("选择强度", "Choose effort")) +
                                declaredLevels(levels).map { it to thinkingLabel(it, en) },
                            { draft = chosen.copy(thinking = it) }, optionEnabled = { it.isNotEmpty() })
                    }
                }
            }, confirmButton = {
                LinearPrimaryButton({
                    val current = client.sync.current ?: return@LinearPrimaryButton
                    if (current.bots[pai.id] != pai) return@LinearPrimaryButton
                    editing = false
                    model.saveHostChat(current, botId, chosen)
                }, enabled = client.sync.deviceDisplay?.bots?.get(pai.id) == pai && version == host.revision && valid && chosen != initial) { Text(model.t("保存", "Save")) }
            }, dismissButton = {
                LinearTextButton({ editing = false }) { Text(model.t("取消", "Cancel")) }
            })
    }
}
