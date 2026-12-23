package com.paico.mobile

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

@Composable
internal fun HostPage(
    title: String, english: Boolean, back: (() -> Unit)?,
    icon: @Composable () -> Unit = { BrandIcon(Modifier.size(56.dp)) },
    content: @Composable () -> Unit
) {
    Column(Modifier.fillMaxSize().background(ProfileStyle.canvas).safeDrawingPadding()) {
        if (back != null) {
            BackHandler(onBack = back)
            LinearTopBar(
                title = { Text(title) }, containerColor = ProfileStyle.canvas,
                navigationIcon = { LinearIconAction("‹", if (english) "Back" else "返回", back) }
            )
        }
        Column(
            Modifier.weight(1f).align(Alignment.CenterHorizontally).widthIn(max = 520.dp).fillMaxWidth()
                .verticalScroll(rememberScrollState()).padding(20.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp, if (back == null) Alignment.CenterVertically else Alignment.Top),
            horizontalAlignment = Alignment.CenterHorizontally
        ) {
            if (back == null) {
                icon()
                Text(title, Modifier.semantics { heading() }, color = linear.ink,
                    style = MaterialTheme.typography.titleLarge, textAlign = TextAlign.Center)
            }
            content()
        }
    }
}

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
    extensions: HostExtensions = HostExtensions(), logout: (() -> Unit)? = null
) = key(sync) {
    fun t(zh: String, en: String) = if (english) en else zh
    var server by remember { mutableStateOf<Boolean?>(null) }
    val title = when (server) {
        true -> t("接入自建 Server", "Connect a server")
        false -> t("接入自己的电脑", "Connect your computer")
        null -> t("派派在哪里运行？", "Where will your Pai run?")
    }
    val goBack: (() -> Unit)? = if (server == null) null else ({ server = null })
    key(server) {
        HostPage(title, english, goBack) {
            if (server == null) {
                val attached = sync.baseline?.nodes?.values.orEmpty().filter { it.attached }
                val hint = when {
                    attached.isEmpty() -> t("接入一台设备，就能在这里与派派对话。", "Connect a device to chat with your Pai here.")
                    attached.none { it.online } -> t("设备已接入，等待上线。", "Device connected. Waiting for it to come online.")
                    else -> t("设备已接入，请在设备上登录并启用支持对话的智能体。", "Device connected. Sign in to a chat-capable agent there and enable it.")
                }
                Text(hint, color = linear.secondary, textAlign = TextAlign.Center)
                ProfileCard {
                    HostOption(t("自己的电脑", "Your computer"), t("Mac 或 Windows 桌面端", "Mac or Windows desktop app"),
                        icon = { DeviceIcon("desktop") }, divider = false) { sync.cancelAcquisition(); server = false }
                    HostOption(t("自建 Server", "Your own server"), t("服务器、NAS 或家用主机", "Server, NAS or home computer"),
                        icon = { DeviceIcon("server") }) { sync.cancelAcquisition(); server = true }
                    extensions.Acquisition(HostSlot.Acquire, sync, refresh)
                }
            } else {
                val steps = if (server == true) listOf(
                    t("在 Linux、Mac 或 Windows 主机上安装匹配的 Server 套件，登录同一账号。", "Install the matching Server kit on Linux, Mac or Windows and sign in with the same account."),
                    t("在本机配置中选择 Server，保留固定的设备 ID 和专用数据目录。", "Select Server in the local configuration. Keep the same device ID and dedicated data folder."),
                    t("用系统服务运行 node-runner -config <本机配置路径>，允许 HTTPS 和 WSS 出站连接。", "Run node-runner -config <local config path> as a service. Allow outbound HTTPS and WSS."),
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
            if (refreshFailed && !refreshing) Text(t("刷新失败，请重试。", "Couldn’t refresh. Try again."),
                Modifier.semantics { liveRegion = LiveRegionMode.Polite }, color = linear.danger)
            HostRefresh(english, refreshing, refresh)
            if (logout != null && server == null) LinearTextButton(logout) { Text(t("退出登录", "Sign out")) }
        }
    }
}

@Composable
private fun HostRefresh(english: Boolean, refreshing: Boolean, refresh: () -> Unit) {
    LinearSecondaryButton(refresh, enabled = !refreshing) {
        Text(if (refreshing) {
            if (english) "Refreshing…" else "正在刷新…"
        } else if (english) "Refresh status" else "刷新状态")
    }
}

internal enum class HostWait { Loading, Failed, Offline, Configuring, Disabled }

@Composable
internal fun HostWaitPage(
    english: Boolean, state: HostWait, refreshing: Boolean, logout: (() -> Unit)? = null, refresh: () -> Unit
) {
    fun t(zh: String, en: String) = if (english) en else zh
    val title = when (state) {
        HostWait.Loading -> t("正在确认设备状态…", "Checking device status…")
        HostWait.Failed -> t("无法获取设备状态", "Couldn’t check device status")
        HostWait.Offline -> t("等待设备上线", "Waiting for your device to come online")
        HostWait.Configuring -> t("设备已接入，等待智能体就绪", "Device connected. Waiting for an agent.")
        HostWait.Disabled -> t("所有智能体都已停用", "All agents are disabled")
    }
    HostPage(title, english, null) {
        if (state == HostWait.Loading) {
            LinearProgressBar()
        } else {
            if (state == HostWait.Disabled || state == HostWait.Configuring) {
                Text(t("请在已接入的电脑或服务器上登录并启用支持对话的智能体。", "Sign in to a chat-capable agent on the host and enable it."),
                    color = linear.secondary, textAlign = TextAlign.Center)
            }
            HostRefresh(english, refreshing, refresh)
            if (logout != null) LinearTextButton(logout) { Text(t("退出登录", "Sign out")) }
        }
    }
}

/** Success stays locked until navigation. Resolve ambiguous outcomes before reporting a failure. */
@Composable
internal fun FirstPaiForm(
    english: Boolean, accountScope: String, hostId: String, hostName: String,
    client: HostClient? = null, change: (() -> Unit)? = null,
    avatar: @Composable (Boolean) -> Unit = { BrandIcon(Modifier.size(56.dp)) },
    initialName: String = "", rememberName: (String) -> Unit = {}, create: suspend (String) -> Unit
) = key(accountScope, hostId) {
    fun t(zh: String, en: String) = if (english) en else zh
    var name by remember { mutableStateOf(initialName) }
    var pending by remember { mutableStateOf(false) }
    val submitting = if (client == null) pending else client.first == FirstState.Sending || client.first == FirstState.Checking
    var failed by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    HostPage(t("给你的第一个派派取名", "Name your first Pai"), english, null, icon = { avatar(!submitting) }) {
        Text(t("$hostName 已就绪 · 全能助理", "$hostName is ready · General assistant"), color = linear.secondary,
            textAlign = TextAlign.Center)
        if (change != null) LinearTextButton(change, enabled = !submitting) { Text(t("更换设备", "Change device")) }
        LinearInput(name, { name = it; rememberName(it); failed = false }, enabled = !submitting, singleLine = true,
            label = { Text(t("派派名称", "Pai name")) }, placeholder = { Text(t("输入名字", "Enter a name")) },
            containerColor = ProfileStyle.card)
        if (client?.first == FirstState.AgentUnavailable)
            Text(t("请在这台设备上登录并启用支持对话的智能体。", "Sign in to a chat-capable agent on this device and enable it."), color = linear.danger)
        if (failed || client?.first == FirstState.Rejected) Text(t("未能创建派派，请重试。", "Couldn’t create your Pai. Try again."),
            Modifier.semantics { liveRegion = LiveRegionMode.Polite }, color = linear.danger)
        LinearPrimaryButton({
            val value = name.trim()
            if (!pending && !submitting && validPaiName(value)) {
                pending = true
                failed = false
                scope.launch {
                    try {
                        create(value)
                        if (client != null) pending = false // The session now owns the in-flight state.
                    } catch (e: CancellationException) {
                        throw e
                    } catch (_: Exception) {
                        failed = true
                        pending = false
                    }
                }
            }
        }, Modifier.fillMaxWidth().heightIn(min = 48.dp), enabled = !submitting && validPaiName(name)) {
            Text(if (submitting) t("正在创建…", "Creating…") else t("创建派派", "Create Pai"))
        }
    }
}
