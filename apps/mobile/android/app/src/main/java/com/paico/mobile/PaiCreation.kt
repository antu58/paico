package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.google.gson.JsonObject
import java.util.UUID
import kotlinx.coroutines.delay

/** Owned by a single login. Retrying an uncertain submission reuses the exact key. */
internal class PaiDraft {
    var name by mutableStateOf("")
    var purpose by mutableStateOf("")
    var avatar by mutableStateOf("")
    var device by mutableStateOf<String?>(null)
    private var sent: JsonObject? = null
    private var key = ""

    fun request(host: String): JsonObject {
        require(validPaiName(name) && purpose.isNotBlank() && validHostNodeId(host))
        val input = json("host_node_id" to host, "name" to name.trim(), "purpose" to purpose.trim())
        if (avatar.isNotEmpty()) input.addProperty("avatar", avatar)
        if (sent != input) {
            sent = input.deepCopy()
            key = UUID.randomUUID().toString()
        }
        return input.apply { addProperty("idempotency_key", key) }
    }

    fun reset() {
        sent = null
        name = ""
        purpose = ""
        avatar = ""
        device = null
    }
}

private data class DeviceChoice(val id: String, val name: String, val available: Boolean, val hasAgent: Boolean)

@Composable
internal fun PaiForm(model: AppModel, guided: Boolean = false, close: () -> Unit) {
    val draft = model.activeRepository?.paiDraft ?: return
    val client = model.hosts
    var adding by remember { mutableStateOf(false) }
    if (adding && client != null) {
        HostAccessGuide(model.display.english(), client.sync, client.refreshing, client.failed, model::refreshHosts,
            client.extensions, guided = false) {
            client.sync.cancelAcquisition()
            adding = false
        }
        LaunchedEffect(client.sync.current) {
            if (client.sync.current?.creationDevices?.any { it.canCreate } == true) adding = false
        }
        return
    }
    val devices = if (model.preview) model.workspace.nodes.filter { it.showsDeviceTools }
        .sortedByDescending { it.isCloud }.map {
            val configured = it.isCloud || it.engines.isNotEmpty()
            DeviceChoice(it.node_id, model.nodeDisplayName(it), configured && it.online, configured)
        } else client?.sync?.baseline?.creationDevices.orEmpty().map {
            DeviceChoice(it.id, it.label(model), it.canCreate, it.hasAgent)
        }
    val live = model.preview || client?.sync?.deviceDisplay != null
    val selected = devices.find { it.id == draft.device && it.available } ?: devices.firstOrNull { it.available }
    var warning by remember { mutableStateOf(false) }
    val valid = validPaiName(draft.name) && draft.purpose.isNotBlank() && selected != null &&
        (model.preview || client?.sync?.deviceDisplay?.nodes?.get(selected.id)?.canCreate == true)
    FormDialog(model, model.t("新建派派", "New Pai"), close, valid,
        saveLabel = model.t("创建", "Create"), save = { model.createMember(requireNotNull(selected).id, guided) },
        allowDismissWhileSaving = guided) {
        Box(Modifier.align(Alignment.CenterHorizontally)) { FirstAvatar(model, draft, !model.busy) }
        LinearInput(draft.name, { draft.name = it }, Modifier.fillMaxWidth().testTag("pai-name"),
            enabled = !model.busy, singleLine = true, label = { Text(model.t("派派名称", "Pai name")) })
        if (draft.name.isNotBlank() && !validPaiName(draft.name))
            Text(model.t("名称最多 60 个字符", "Use up to 60 characters"), color = linear.danger)
        LinearInput(draft.purpose, { draft.purpose = it }, Modifier.fillMaxWidth().testTag("pai-purpose"),
            enabled = !model.busy, minLines = 3, maxLines = 7,
            label = { Text(model.t("你需要它做什么", "What do you need it to do?")) })
        Text(model.t("所属设备", "Device"), style = MaterialTheme.typography.titleSmall)
        Column(Modifier.fillMaxWidth().background(linear.panel, ProfileStyle.shape)) {
            devices.forEachIndexed { index, device ->
                if (index > 0) ProfileDivider()
                Row(Modifier.fillMaxWidth().testTag("pai-device-${device.id}")
                    .selectable(device == selected, enabled = !model.busy && live && (device.available || !guided && !device.hasAgent),
                        role = Role.RadioButton) {
                        if (device.available) draft.device = device.id else warning = true
                    }.heightIn(min = 52.dp).padding(horizontal = 14.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(device.name, Modifier.weight(1f), maxLines = 2, overflow = TextOverflow.Ellipsis)
                    when {
                        !device.hasAgent -> Text(model.t("⚠ 未配置", "⚠ No agent"), color = linear.warning)
                        !device.available -> Text(model.t("不可用", "Unavailable"), color = linear.muted)
                        else -> RadioButton(device == selected, onClick = null)
                    }
                }
            }
        }
        if (!live || selected == null) {
            Text(when {
                client?.failed == true -> model.t("无法获取设备状态", "Couldn’t check device status")
                !live -> model.t("正在确认设备状态…", "Checking device status…")
                else -> model.t("暂无可用设备", "No available devices")
            }, color = linear.secondary)
            if (client != null && !guided) LinearTextButton({ adding = true }, enabled = !model.busy) {
                Text(model.t("添加设备", "Add device"))
            }
        }
    }
    if (warning) LinearDialog(onDismissRequest = { warning = false },
        title = { Text(model.t("请先启用智能体", "Enable an agent first")) },
        text = { Text(model.t("该设备尚未配置可用智能体，请先前往设备页启用后再选择",
            "This device has no available agent. Enable one in Devices before selecting it.")) },
        confirmButton = { LinearTextButton({ warning = false }) { Text(model.t("知道了", "OK")) } }, dismissButton = {})
}

@Composable
internal fun PaiSetup(model: AppModel, client: HostClient, id: String) {
    if (client.waitingFor == id) ObservePaiSetup(model, client, id)
    val member = model.workspaceBots.find { it.id == id }
    val pai = client.failedSetup(id)
    CenteredEmptyContent(Modifier.testTag("pai-setup"), contentTag = "pai-setup-content") {
        Avatar(model, member, size = 56.dp, variant = AvatarVariant.Circle)
        if (member != null) Text(model.memberName(member), style = MaterialTheme.typography.titleLarge,
            textAlign = TextAlign.Center)
        if (pai != null && member != null && member.deletingAt.isEmpty()) {
            var confirm by remember(member.name) { mutableStateOf(false) }
            Text(model.t("配置失败", "Setup failed"), color = linear.danger)
            Text(when (val error = pai.setupError?.trim()) {
                "HOST_AGENT_UNAVAILABLE", "AGENT_UNAVAILABLE" ->
                    model.t("请先在设备页启用可用智能体。", "Enable an available agent in Devices.")
                "PAI_HOST_OFFLINE", "NODE_OFFLINE" ->
                    model.t("设备已离线，请在设备上线后重试。", "The device is offline. Try again when it reconnects.")
                else -> error?.takeIf { message -> message.length in 1..240 && message.none(Char::isISOControl) &&
                    message.any { it.isLowerCase() || it.code > 127 } } ?:
                    model.t("请检查设备和智能体是否可用，然后重试。", "Check the device and agent, then try again.")
            }, Modifier.widthIn(max = 420.dp), textAlign = TextAlign.Center, color = linear.secondary)
            LinearSecondaryButton({ if (client.sync.current?.bots?.get(id) == pai) model.retrySetup(pai.id) }, enabled = !model.busy &&
                client.sync.deviceDisplay?.nodes?.get(pai.hostId)?.canCreate == true) {
                Text(model.t("重试初始化", "Retry setup"))
            }
            LinearTextButton({ confirm = true }, enabled = !model.busy,
                colors = ButtonDefaults.textButtonColors(contentColor = linear.danger)) {
                Text(model.t("删除派派", "Delete Pai"))
            }
            if (confirm) DeleteMemberDialog(model, member, close = { confirm = false }, deleted = { confirm = false })
        } else {
            CircularProgressIndicator(Modifier.size(26.dp), strokeWidth = 2.dp)
            Text(if (client.sync.deviceDisplay?.bots?.get(id) == null) model.t("正在确认配置状态…", "Checking setup…")
                else model.t("正在配置派派…", "Setting up your Pai…"), textAlign = TextAlign.Center, color = linear.secondary)
        }
    }
}

@Composable
private fun ObservePaiSetup(model: AppModel, client: HostClient, id: String) {
    val live = client.sync.current
    val pai = client.sync.baseline?.bots?.get(id)
    fun dismiss() { client.waitingFor = null }
    var observed by remember(id) { mutableStateOf(pai != null) }
    LaunchedEffect(id, live, model.workspace.bots) {
        if (model.hosts !== client || client.waitingFor != id || live == null || live.cursor != model.workspace.cursor) return@LaunchedEffect
        if (pai == null) {
            if (observed) dismiss()
            return@LaunchedEffect
        }
        observed = true
        if (live.bots[id]?.setupStatus == "ready" && model.workspace.bots.any { it.id == id && it.deletingAt.isEmpty() }) {
            dismiss()
            model.openChat(id, live.onboarding.firstSessionId?.takeIf { session ->
                model.book.sessions.any { it.id == session && it.botId == id }
            }.orEmpty())
        }
    }
    LaunchedEffect(id, pai?.setupStatus) {
        if (pai?.setupStatus != "failed") {
            delay(30_000)
            if (client.waitingFor == id) {
                dismiss()
                model.showOperationToast("稍后可在对话列表查看配置状态", "Check setup later in Chats.")
            }
        }
    }
}
