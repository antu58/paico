package com.paico.mobile

import androidx.compose.foundation.border
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun HostClient.slot(slot: HostSlot) {
    key(sync) { extensions.resolve(slot, sync)?.invoke() }
}

@Composable
internal fun HostRoot(model: AppModel, client: HostClient) = key(client.sync.account) {
    val sync = client.sync
    val known = sync.baseline
    if (sync.awaitingAcquisition) {
        val operation = sync.acquisitionId
        LaunchedEffect(operation) {
            kotlinx.coroutines.delay(HostSync.ACQUISITION_MS)
            if (sync.acquisitionId == operation) sync.cancelAcquisition()
        }
    }
    val en = model.display.english()
    when {
        known?.onboarding?.stage == HostStage.host_required ->
            HostAccessGuide(en, client.sync, client.refreshing, client.failed, model::refreshHosts,
                extensions = client.extensions, logout = model::logout)
        known == null && model.workspace.bots.isEmpty() ->
            HostWaitPage(en, if (client.refreshing) HostWait.Loading else HostWait.Failed, client.refreshing, model::logout, model::refreshHosts)
        else -> Column {
            if (client.failed) LinearTextButton(model::refreshHosts, Modifier.statusBarsPadding().fillMaxWidth(), enabled = !client.refreshing) {
                Text(model.t("无法确认设备状态，点按重试", "Couldn’t check devices. Tap to retry."))
            }
            AppShell(model)
        }
    }
}

private fun HostNode.label(model: AppModel) =
    if (deviceType == "cloud" && displayName == id) model.t("云电脑", "Cloud Computer") else displayName

@Composable
internal fun HostFirst(model: AppModel, client: HostClient) {
    val en = model.display.english()
    val snapshot = client.sync.baseline
    val setup = snapshot?.onboarding
    val targets = snapshot?.firstTargets.orEmpty()
    val selected = client.firstHost?.takeIf { it in targets } ?: targets.singleOrNull()
    val host = selected?.let { snapshot?.nodes?.get(it) }
    when {
        client.first == FirstState.Checking -> HostPage(model.t("正在确认创建结果", "Checking creation status"), en, null) {
            if (client.failed) LinearSecondaryButton(model::refreshHosts, enabled = !client.refreshing) {
                Text(model.t("重试确认", "Retry confirmation"))
            } else LinearProgressBar()
        }
        client.first == FirstState.Sending && host == null -> HostPage(model.t("正在创建…", "Creating…"), en, null) { LinearProgressBar() }
        snapshot == null || setup == null || !setup.canCreateFirst || targets.isEmpty() -> {
            val configured = snapshot?.nodes?.values.orEmpty().filter { it.configured && it.online }
            val wait = when {
                snapshot == null -> if (client.refreshing) HostWait.Loading else HostWait.Failed
                configured.isEmpty() -> HostWait.Offline
                configured.all { it.allAgentsDisabled } -> HostWait.Disabled
                else -> HostWait.Configuring
            }
            HostWaitPage(en, wait, client.refreshing, refresh = model::refreshHosts)
        }
        host == null -> HostPage(model.t("选择派派所在的设备", "Choose a device for your Pai"), en, null) {
            targets.forEach { id ->
                LinearSecondaryButton({ client.sync.cancelAcquisition(); client.firstHost = id }, Modifier.fillMaxWidth()) { Text(snapshot.nodes.getValue(id).label(model)) }
            }
        }
        else -> FirstPaiForm(en, client.sync.account.userId, host.id, host.label(model), client,
            avatar = { enabled -> FirstAvatar(model, client, enabled) },
            initialName = client.firstName, rememberName = { client.firstName = it },
            change = if (targets.size > 1) ({ client.sync.cancelAcquisition(); client.firstHost = null }) else null) { model.createFirst(host.id, it) }
    }
}

@Composable
internal fun HostLabel(model: AppModel, id: String, modifier: Modifier = Modifier) {
    val sync = model.hosts?.sync ?: return
    if (sync.baseline?.bots?.containsKey(id) != true) return
    val live = sync.current?.bots?.get(id)
    val status = when {
        live == null -> model.t("确认中…", "Checking…")
        !live.hostOnline -> model.t("离线", "Offline")
        !live.online -> model.t("暂不可用", "Unavailable")
        else -> model.t("在线", "Online")
    }
    Box(modifier.size(7.dp)
        .then(if (live == null) Modifier.border(1.dp, linear.muted, CircleShape)
              else Modifier.background(if (live.online) linear.success else linear.muted, CircleShape))
        .semantics { contentDescription = status })
}

@Composable
internal fun HostInfo(model: AppModel, client: HostClient, botId: String, memory: () -> Unit) {
    val snapshot = client.sync.baseline ?: return
    val pai = snapshot.bots[botId] ?: return
    val host = snapshot.nodes.getValue(pai.hostId)
    Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(horizontal = 16.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(model.t("工作电脑", "Computer"))
        Text(host.label(model), Modifier.weight(1f), color = linear.secondary, textAlign = TextAlign.End)
    }
    if (client.sync.current == null) return
    ProfileDivider()
    if (client.sync.memoryLease(botId, null) != null) {
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("host-memory")
            .clickable(role = Role.Button, onClick = memory).padding(horizontal = 16.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Text(model.t("长期记忆", "Long-term memory"), Modifier.weight(1f))
            LinearChevronRight()
        }
        ProfileDivider()
    }
    if (pai.availability == PaiAvailability.moving) return
    if (host.owned && (host.hasModels || pai.hasChatModel)) {
        HostModels(model, client, host, pai)
        ProfileDivider()
        return
    }
    val choices = host.chatChoices
    if (choices.isEmpty()) return
    var editing by remember(client, pai.id, pai.epoch, host.revision) { mutableStateOf(false) }
    val effective = pai.effectiveChat
    val active = choices.find { it.engine == effective?.engine }
    val value = if (active == null || effective == null) model.t("重新选择", "Choose again")
        else effective.summary(host, model.display.english())
    LinearTextButton({ editing = true }, Modifier.heightIn(min = 48.dp).testTag("host-chat")) {
        Text(model.t("对话模型 · $value", "Chat model · $value"), maxLines = 2, overflow = TextOverflow.Ellipsis)
    }
    ProfileDivider()
    if (editing) {
        var draft by remember { mutableStateOf(pai.chat) }
        val chosen = draft
        val models = host.probes.singleOrNull { it.engine == chosen?.engine }?.models.orEmpty()
        val levels = models.singleOrNull { it.id == chosen?.model }?.supported_thinking_levels.orEmpty()
        val follow = model.t("跟随设备", "Device default")
        val inherit = model.t("跟随智能体", "Agent default")
        val valid = chosen == null || chosen.validIn(host)
        LinearDialog(onDismissRequest = { editing = false }, title = { Text(model.t("对话模型", "Chat model")) },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Choice(model.t("智能体", "Agent"), chosen?.engine.orEmpty(),
                        listOf("" to follow) + choices.map { it.engine to it.name.ifBlank { it.engine } },
                        { engine -> draft = if (engine.isBlank()) null else HostChat(engine, "", "", null) })
                    if (chosen != null && choices.any { it.engine == chosen.engine }) {
                        Choice(model.t("模型", "Model"), chosen.model,
                            listOf("" to inherit) + models.map { it.id to it.name.ifBlank { it.id } },
                            { draft = chosen.copy(model = it, thinking = "") })
                        if (levels.isNotEmpty()) Choice(model.t("思考", "Thinking"), chosen.thinking,
                            listOf("" to model.t("选择强度", "Choose effort")) +
                                thinkingOptions(model.display.english()).filter { it.first in levels },
                            { draft = chosen.copy(thinking = it) }, optionEnabled = { it.isNotEmpty() })
                    }
                }
            }, confirmButton = {
                LinearPrimaryButton({
                    editing = false
                    model.saveHostChat(snapshot, botId, chosen)
                }, enabled = valid && chosen != pai.chat) { Text(model.t("保存", "Save")) }
            }, dismissButton = {
                LinearTextButton({ editing = false }) { Text(model.t("取消", "Cancel")) }
            })
    }
}
