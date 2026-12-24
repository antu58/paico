package com.paico.mobile

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Surface
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.DialogProperties

@Composable
internal fun HostOption(label: String, subtitle: String, icon: @Composable () -> Unit, divider: Boolean = true, open: () -> Unit) {
    if (divider) ProfileDivider(icon = true)
    Row(Modifier.fillMaxWidth().clickable(role = Role.Button, onClick = open).padding(16.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Box(Modifier.size(20.dp), contentAlignment = Alignment.Center) { icon() }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(label, color = linear.ink, fontWeight = FontWeight.Medium)
            Text(subtitle, color = linear.secondary, style = MaterialTheme.typography.bodySmall)
        }
        LinearChevronRight()
    }
}

@Composable
internal fun HostAccessGuide(
    english: Boolean, sync: HostSync, refreshing: Boolean, refreshFailed: Boolean, refresh: () -> Unit,
    extensions: HostExtensions = HostExtensions(), guided: Boolean = true, close: () -> Unit
) = key(sync) {
    fun t(zh: String, en: String) = if (english) en else zh
    var server by remember { mutableStateOf<Boolean?>(null) }
    val title = when (server) {
        true -> t("接入自建 Server", "Connect a server")
        false -> t("接入自己的电脑", "Connect your computer")
        null -> if (guided) t("派派在哪里运行？", "Where will your Pai run?") else t("添加设备", "Add device")
    }
    fun back() { if (server == null) close() else server = null }
    KeyboardDismissDialog(onDismissRequest = ::back, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Surface(Modifier.padding(16.dp).widthIn(max = 480.dp).fillMaxWidth(),
            color = linear.floating, shape = LinearTokens.floating) {
            Column {
                Row(Modifier.fillMaxWidth().padding(start = if (server == null) 20.dp else 4.dp, end = 8.dp, top = 6.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    if (server != null) LinearIconAction("‹", t("返回", "Back"), ::back)
                    Text(title, Modifier.weight(1f).semantics { heading() }, color = linear.ink,
                        style = MaterialTheme.typography.titleMedium)
                    LinearTextButton(close) { Text(if (guided) t("暂不", "Not now") else t("关闭", "Close")) }
                }
                key(server) {
                    Column(Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState())
                        .padding(start = 16.dp, end = 16.dp, bottom = 16.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        val attached = sync.baseline?.nodes?.values.orEmpty().filter { it.attached && it.owned }
                        val hint = when {
                            refreshFailed && sync.deviceDisplay == null -> t("无法获取设备状态", "Couldn’t check device status")
                            sync.awaitingAcquisition -> t("正在接入设备…", "Connecting your device…")
                            !guided -> null
                            attached.isEmpty() -> t("接入一台设备后，就能创建第一位派派。", "Connect a device to create your first Pai.")
                            sync.deviceDisplay == null -> t("正在确认设备状态…", "Checking device status…")
                            attached.none { it.online } -> t("设备已接入，等待上线。", "Device connected. Waiting for it to come online.")
                            else -> t("设备已接入，请在设备上登录并启用支持对话的智能体。", "Device connected. Sign in to a chat-capable agent there and enable it.")
                        }
                        if (hint != null) Text(hint, Modifier.padding(horizontal = 4.dp), color = linear.secondary,
                            style = MaterialTheme.typography.bodyMedium)
                        if (server == null) {
                            ProfileCard {
                                HostOption(t("自己的电脑", "Your computer"), t("Mac 或 Windows 桌面端", "Mac or Windows desktop app"),
                                    icon = { DeviceIcon("desktop") }, divider = false) { sync.cancelAcquisition(); server = false }
                                HostOption(t("自建 Server", "Your own server"), t("服务器、NAS 或家用主机", "Server, NAS or home computer"),
                                    icon = { DeviceIcon("server") }) { sync.cancelAcquisition(); server = true }
                                extensions.Acquisition(HostSlot.Acquire, sync, refresh)
                            }
                        } else {
                            HostSteps(english, server == true)
                        }
                        if (refreshFailed && sync.deviceDisplay == null) LinearSecondaryButton(refresh, enabled = !refreshing) { Text(t("重试", "Retry")) }
                    }
                }
            }
        }
    }
}

@Composable
private fun HostSteps(english: Boolean, server: Boolean) {
    fun t(zh: String, en: String) = if (english) en else zh
    val steps = if (server) listOf(
        t("在 Linux、Mac 或 Windows 主机上安装匹配的 Server 套件，登录同一账号。", "Install the matching Server kit on Linux, Mac or Windows and sign in with the same account."),
        t("配置并启动 Server 服务，让它保持在线。", "Configure and start the Server service and keep it online."),
        t("在主机上安装、登录并启用支持对话的智能体，再回到设备页确认主机已上线。", "Install, sign in to and enable a chat-capable agent there, then check that the server is online in Devices.")
    ) else listOf(
        t("在电脑上前往派派协作官网下载 Mac 或 Windows 桌面端。", "Download the Mac or Windows desktop app from the PaiCo website."),
        t("登录同一个派派协作账号，电脑会自动接入。", "Sign in with the same PaiCo account to connect automatically."),
        t("在内置工具箱启用支持对话的智能体，并登录智能体账号。", "Enable a chat-capable agent in the built-in toolbox and sign in to it.")
    )
    ProfileCard {
        steps.forEachIndexed { index, step ->
            if (index > 0) ProfileDivider()
            Row(Modifier.fillMaxWidth().padding(16.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                Text((index + 1).toString(), color = linear.secondary)
                Text(step, color = linear.ink)
            }
        }
    }
}
