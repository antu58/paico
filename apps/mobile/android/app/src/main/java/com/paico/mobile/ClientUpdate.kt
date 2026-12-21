package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp

internal val Node.updating get() = online && update_status in setOf("checking", "downloading", "verifying", "draining", "installing")
internal val Node.supportsUpdate get() = isPhysical && owned == true && device_type == "desktop" && node_update?.self_update == true
internal val Node.canUpdateClient get() = supportsUpdate && online && !updating && agent_probes.none { it.running }
internal val Node.hasClientUpdate get() = canUpdateClient && node_update?.compatibility == "update_available" && update_status == null && node_update.result.isNullOrBlank()

internal fun Node.updateMessage(model: AppModel): String? {
    if (!online) return null
    return when (update_status ?: node_update?.result) {
        "checking" -> model.t("正在检查更新", "Checking for updates")
        "downloading" -> model.t("正在下载更新", "Downloading update")
        "verifying" -> model.t("正在校验更新包", "Verifying update")
        "draining" -> model.t("等待任务和文件传输结束后更新", "Waiting for tasks and transfers to finish")
        "installing" -> model.t("正在安装更新", "Installing update")
        "current" -> model.t("已是最新版本", "Up to date")
        "updated" -> model.t("客户端已更新", "Client updated")
        "failed" -> model.t("更新失败，请重试", "Update failed. Try again.")
        "rolled_back" -> model.t("上次更新未完成，已恢复原版本", "Update incomplete. The previous version was restored.")
        else -> null
    }
}

@Composable
internal fun BoxScope.UpdateDot() {
    Box(Modifier.align(Alignment.TopEnd).padding(top = 10.dp, end = 10.dp).size(7.dp)
        .background(LinearTokens.accent, LinearTokens.pill).testTag("update-dot"))
}

@Composable
internal fun ClientUpdateSheet(model: AppModel, node: Node, close: () -> Unit) {
    CloudSheet(model, model.t("客户端更新", "Client update"), close, closeTag = "update-close") {
        Column(Modifier.fillMaxWidth().background(linear.panel, LinearTokens.lg).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Column(Modifier.weight(1f)) {
                    Text(model.nodeDisplayName(node), style = MaterialTheme.typography.titleMedium, color = linear.ink)
                    Text(if (node.device_type == "desktop") model.t("派派协作桌面端", "PaiCo desktop") else model.t("无头客户端", "Headless client"),
                        style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                }
                Text(node.node_update?.client_version?.takeIf { it.isNotBlank() } ?: model.t("版本未知", "Version unknown"),
                    style = MaterialTheme.typography.bodyMedium, color = linear.ink)
            }
            if (node.supportsUpdate) {
                HorizontalDivider(color = linear.floatingDivider)
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(model.t("自动更新", "Automatic updates"), Modifier.weight(1f), color = linear.ink)
                    LinearSwitch(checked = node.auto_update, onCheckedChange = { model.autoUpdate(node, it) },
                        enabled = !model.busy && !node.updating, modifier = Modifier.testTag("node-auto-update"))
                }
            }
        }
        val status = node.updateMessage(model)
        val note = when {
            !node.supportsUpdate -> model.t("此设备不支持远程更新，请在电脑上手动更新。", "Remote update is unavailable. Update manually on the computer.")
            !node.online -> model.t("电脑上线后即可检查更新。", "Reconnect this computer to check for updates.")
            node.updating -> model.t("可以先关闭此面板，更新会继续。", "You can close this panel while the update continues.")
            !node.canUpdateClient -> model.t("请等待智能体维护完成。", "Wait for agent maintenance to finish.")
            else -> model.t("如有新版本，将在电脑空闲时更新。只重启应用，不重启电脑。",
                "Updates install when idle. Only the app restarts, not the computer.")
        }
        if (status != null && !node.updating) Text(status, color = linear.ink)
        Text(note, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
        if (node.supportsUpdate) LinearPrimaryButton({ model.updateClient(node) }, Modifier.fillMaxWidth().testTag("check-update"),
            enabled = !model.busy && node.canUpdateClient) {
            Text(if (node.updating && status != null) status else model.t("检查并更新", "Check and update"))
        }
    }
}
