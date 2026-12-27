package com.paico.mobile

import android.annotation.SuppressLint
import android.os.Handler
import android.os.Looper
import android.webkit.JavascriptInterface
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import androidx.core.view.doOnLayout
import com.google.gson.JsonParser
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import okio.ByteString.Companion.toByteString
import java.io.ByteArrayInputStream
import java.time.Duration
import java.time.Instant
import java.util.Base64

internal enum class NodeAction { Terminal, Desktop }

internal enum class NodeDetailSection { DeviceInfo, Storage, Models, Agents, ThirdPartyTools, Secrets }

internal fun nodeDetailSections(node: Node, details: HostNode? = null): List<NodeDetailSection> = buildList {
    add(NodeDetailSection.DeviceInfo)
    if (node.hasDeviceStorage) add(NodeDetailSection.Storage)
    if (details != null && (details.hasModels || (details.deviceType == "desktop" && details.registrationEngines.isNotEmpty()) ||
            details.effectiveChatModel != null || details.effectiveWorkerModel != null)) add(NodeDetailSection.Models)
    if (node.isCloud || !node.isTemporary && node.supports_agents) add(NodeDetailSection.Agents)
    if (!node.isCloud && node.showsDeviceTools) add(NodeDetailSection.ThirdPartyTools)
    if (node.isPhysical && node.device_type in setOf("desktop", "server")) add(NodeDetailSection.Secrets)
}

internal enum class NodeDetailAction { Update, SendFile, ReceiveFolder, ResetReceiveFolder, ConnectionSettings, Terminal, Desktop, Rename, Delete }

internal fun nodeDetailActions(
    node: Node, hasOperations: Boolean, localNode: String?,
    hasCustomReceiveFolder: Boolean = false
): List<NodeDetailAction> = buildList {
    if (node.isTemporary) return@buildList
    if (node.isPhysical && node.owned == true && node.device_type in setOf("desktop", "server")) add(NodeDetailAction.Update)
    if (hasOperations && !node.isCloud) {
        if (node.canTransfer) {
            if (node.node_id == localNode) {
                add(NodeDetailAction.ReceiveFolder)
                if (hasCustomReceiveFolder) add(NodeDetailAction.ResetReceiveFolder)
                add(NodeDetailAction.ConnectionSettings)
            } else add(NodeDetailAction.SendFile)
        }
        if (node.device_type !in setOf("ios", "android")) {
            if (node.canTerminal) add(NodeDetailAction.Terminal)
            if (node.canDesktop) add(NodeDetailAction.Desktop)
        }
    }
    if (node.canRename) add(NodeDetailAction.Rename)
    if (node.owned == true && !node.isCloud) add(NodeDetailAction.Delete)
}

private fun moreDescription(model: AppModel, update: Boolean) =
    if (update) model.t("更多操作，有可用更新", "More actions, update available") else model.t("更多操作", "More actions")

@Composable
internal fun NodeMoreMenu(
    model: AppModel, node: Node, ops: NodeOperations?, modifier: Modifier = Modifier,
    quick: Boolean = false, onAction: (NodeDetailAction) -> Unit
) {
    val client = model.hosts
    val host = client?.sync?.baseline?.nodes?.get(node.node_id)
    val authorized = client == null || client.sync.current?.nodes?.containsKey(node.node_id) == true
    if (client != null && (host?.owned != true || node.isCloud)) return
    val actions = nodeDetailActions(node, ops != null, ops?.localNode, ops?.tree != null).filter {
        if (client != null && it == NodeDetailAction.Update && (host?.selfUpdate != true || !host.online || node.device_type != "desktop")) return@filter false
        !quick || it == NodeDetailAction.SendFile || it == NodeDetailAction.Terminal ||
            it == NodeDetailAction.Rename || it == NodeDetailAction.Delete
    }
    if (actions.isEmpty()) return
    var expanded by remember(node.node_id) { mutableStateOf(false) }
    val hasUpdate = !quick && node.hasClientUpdate && NodeDetailAction.Update in actions
    Box(modifier) {
        LinearIconAction(
            glyph = "⋯",
            description = moreDescription(model, hasUpdate),
            onClick = { if (authorized) expanded = true },
            enabled = client == null || client.sync.deviceDisplay?.nodes?.containsKey(node.node_id) == true,
            modifier = Modifier.testTag(if (quick) "node-quick-" + node.node_id else "node-more-menu")
        )
        if (hasUpdate) UpdateDot()
        LinearDropdownMenu(expanded, onDismissRequest = { expanded = false }) {
            actions.forEachIndexed { index, action ->
                if (index > 0 && action == (if (quick) NodeDetailAction.Rename else NodeDetailAction.Delete)) {
                    HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
                }
                val label = when (action) {
                    NodeDetailAction.Update -> model.t("客户端更新", "Client update")
                    NodeDetailAction.SendFile -> if (quick) model.t("发文件", "Send file") else model.t("发送文件", "Send file")
                    NodeDetailAction.ReceiveFolder -> model.t("选择接收目录", "Receive folder")
                    NodeDetailAction.ResetReceiveFolder -> model.t("恢复默认接收目录", "Reset receive folder")
                    NodeDetailAction.ConnectionSettings -> model.t("连接设置", "Connection settings")
                    NodeDetailAction.Terminal -> if (quick) model.t("打开 SSH", "Open SSH") else model.t("开启终端", "Open terminal")
                    NodeDetailAction.Desktop -> model.t("远程桌面", "Remote desktop")
                    NodeDetailAction.Rename -> if (quick) model.t("重命名", "Rename") else model.t("修改设备名称", "Rename device")
                    NodeDetailAction.Delete -> if (quick) model.t("移除设备", "Remove device") else model.t("删除设备", "Delete device")
                }
                val enabled = when (action) {
                    NodeDetailAction.SendFile -> ops != null && (ops.connected || (quick && ops.demo)) && !ops.uploading
                    NodeDetailAction.ConnectionSettings -> ops != null && !ops.demo && ops.records.isEmpty() && !ops.uploading
                    NodeDetailAction.Rename -> !model.busy
                    NodeDetailAction.Delete -> !model.busy && model.workspace.canDeleteNode(node) &&
                        (!quick || model.workspace.workers.none { it.node_id == node.node_id && it.active })
                    else -> true
                }
                val subtitle = if (action == NodeDetailAction.ReceiveFolder) {
                    ops?.tree?.let { android.net.Uri.parse(it).lastPathSegment } ?: "Downloads/Skiff"
                } else if (action == NodeDetailAction.Update && hasUpdate) model.t("有更新", "Update available") else null
                LinearDropdownItem(
                    text = label,
                    subtitle = subtitle,
                    danger = action == NodeDetailAction.Delete,
                    enabled = enabled,
                    modifier = Modifier.testTag(if (action == NodeDetailAction.Delete) "delete-device" else "node-action-${action.name}"),
                    onClick = { if (authorized) { expanded = false; onAction(action) } }
                )
            }
        }
    }
}

@Composable
internal fun DeviceAddAction(label: String, tag: String, enabled: Boolean = true, onClick: () -> Unit) {
    IconButton(
        onClick = onClick,
        modifier = Modifier.padding(end = 12.dp).size(48.dp)
            .testTag(tag)
            .semantics { contentDescription = label }, enabled = enabled
    ) {
        Surface(
            Modifier.size(24.dp),
            shape = LinearTokens.pill,
            color = Color.Transparent,
            border = BorderStroke(1.dp, linear.strongBorder),
            tonalElevation = 0.dp
        ) {
            val color = linear.secondary
            Canvas(Modifier.padding(6.dp)) {
                drawLine(color, Offset(0f, size.height / 2), Offset(size.width, size.height / 2), 1.4.dp.toPx(), StrokeCap.Round)
                drawLine(color, Offset(size.width / 2, 0f), Offset(size.width / 2, size.height), 1.4.dp.toPx(), StrokeCap.Round)
            }
        }
    }
}

@Composable
internal fun NodeTypeIcon(node: Node, modifier: Modifier = Modifier.size(22.dp), color: Color = linear.secondary) {
    DeviceIcon(if (node.isCloud) "cloud" else node.device_type, modifier, color)
}

@Composable
internal fun DeviceIcon(type: String, modifier: Modifier = Modifier.size(20.dp), color: Color = linear.ink) {
    Canvas(modifier) {
        val s = size.width / 24
        fun point(x: Float, y: Float) = Offset(x * s, y * s)
        fun rect(x: Float, y: Float, w: Float, h: Float, r: Float = 1.8f) =
            drawRoundRect(color, point(x, y), Size(w * s, h * s), CornerRadius(r * s), style = Stroke(1.6f * s))
        fun line(x: Float, y: Float, a: Float, b: Float) =
            drawLine(color, point(x, y), point(a, b), strokeWidth = 1.6f * s, cap = StrokeCap.Round)
        when (type) {
            "cloud" -> {
                val cloud = Path().apply {
                    moveTo(7f * s, 19f * s)
                    cubicTo(0.5f * s, 19f * s, 0.5f * s, 9.4f * s, 6.3f * s, 9.1f * s)
                    cubicTo(7.6f * s, 2f * s, 18.1f * s, 2.8f * s, 18.6f * s, 10.2f * s)
                    cubicTo(24f * s, 11.4f * s, 22.8f * s, 19f * s, 17.7f * s, 19f * s)
                    close()
                }
                drawPath(cloud, color, style = Stroke(1.6f * s))
            }
            "browser" -> {
                drawCircle(color, 9.5f * s, point(12f, 12f), style = Stroke(1.6f * s))
                line(2.5f, 12f, 21.5f, 12f)
                drawOval(color, point(7f, 2.5f), Size(10 * s, 19 * s), style = Stroke(1.3f * s))
            }
            "desktop" -> {
                rect(2.5f, 3.5f, 19f, 13f); line(12f, 16.5f, 12f, 20.5f); line(7.5f, 20.5f, 16.5f, 20.5f)
            }
            "server" -> repeat(3) { i -> rect(3f, 2.5f + i * 6.8f, 18f, 4.8f); drawCircle(color, s, point(6f, 4.9f + i * 6.8f)) }
            "tablet" -> {
                rect(4f, 2f, 16f, 20f, 2.5f); line(10f, 19.5f, 14f, 19.5f)
            }
            "ios" -> {
                rect(6f, 1.5f, 12f, 21f, 3f); line(10f, 4.5f, 14f, 4.5f); line(10f, 19.5f, 14f, 19.5f)
            }
            else -> {
                rect(5f, 5f, 14f, 16.5f); line(7f, 5f, 4.5f, 1.5f); line(17f, 5f, 19.5f, 1.5f)
                drawCircle(color, s, point(9.5f, 10f)); drawCircle(color, s, point(14.5f, 10f))
            }
        }
    }
}

internal fun capabilityLabels(node: Node, english: Boolean): List<String> = buildList {
    if (node.isTemporary) return@buildList
    if (node.supports_file_transfer) add(if (english) "File transfer" else "文件传输")
    if (node.device_type !in setOf("ios", "android")) {
        if (node.supports_terminal) add(if (english) "Terminal" else "终端")
        if (node.supports_remote_desktop) add(if (english) "Remote desktop" else "远程桌面")
        if (node.supports_agents) add(if (english) "Agents" else "智能体")
    }
}

@Composable
internal fun AgentQuotaLine(agent: NodeAgent, english: Boolean) {
    if (agent.enabled && agent.quota != null) QuotaLine(agent.id, agent.quota, english)
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun QuotaLine(id: String, quota: AgentQuota, english: Boolean) {
    var now by remember(quota) { mutableStateOf(Instant.now()) }
    LaunchedEffect(quota) {
        while (true) {
            val current = Instant.now()
            now = current
            val next = quota.nextChange(current) ?: break
            delay(Duration.between(current, next).toMillis().coerceAtLeast(1))
        }
    }
    val groups = quota.remainingWindows(english, now).byGroup()
    if (groups.isEmpty()) return
    val sharedLabel = quota.sharedQuotaLabel(english)
    var details by remember(id) { mutableStateOf(false) }
    val showDetails = { details = true }
    Box(Modifier.fillMaxWidth()) {
        Column(
            Modifier.fillMaxWidth().testTag("agent-quota-$id")
                .combinedClickable(
                    onClick = showDetails, onLongClick = showDetails,
                    onLongClickLabel = if (english) "Remaining usage" else "剩余用量"
                ),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            groups.forEach { (group, windows) ->
                key(group) {
                    Column(
                        Modifier.fillMaxWidth().testTag("quota-group-$group"),
                        verticalArrangement = Arrangement.spacedBy(if (group.isEmpty()) 8.dp else 6.dp)
                    ) {
                        if (group.isNotEmpty()) QuotaGroupHeading(group, Modifier.fillMaxWidth())
                        windows.forEachIndexed { index, window ->
                            key(index, window.label) { AgentQuotaRow(window, english, sharedLabel, showDetails) }
                        }
                    }
                }
            }
        }
        LinearDropdownMenu(
            expanded = details, onDismissRequest = { details = false },
            modifier = Modifier.widthIn(max = 320.dp).testTag("quota-details-$id")
        ) {
            sharedLabel?.let {
                QuotaGroupHeading(it, Modifier.padding(horizontal = 12.dp, vertical = 4.dp), compact = false)
            }
            groups.entries.forEachIndexed { index, (group, windows) ->
                if (index > 0) HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
                if (group.isNotEmpty()) QuotaGroupHeading(group, Modifier.padding(horizontal = 12.dp, vertical = 4.dp), compact = false)
                windows.forEach { window ->
                    LinearDropdownItem(text = window.description, onClick = { details = false })
                }
            }
        }
    }
}

@Composable
private fun QuotaGroupHeading(group: String, modifier: Modifier = Modifier, compact: Boolean = true) {
    Text(
        group, modifier = modifier,
        style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.Medium),
        color = linear.secondary, maxLines = if (compact) 1 else Int.MAX_VALUE,
        softWrap = !compact, overflow = TextOverflow.Ellipsis
    )
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun AgentQuotaRow(window: RemainingQuotaWindow, english: Boolean, sharedLabel: String?, showDetails: () -> Unit) {
    val type = MaterialTheme.typography.labelMedium.copy(fontFeatureSettings = "tnum")
    Row(
        Modifier.fillMaxWidth().combinedClickable(
            onClick = showDetails, onLongClick = showDetails,
            onLongClickLabel = if (english) "Remaining usage" else "剩余用量"
        ).semantics {
            contentDescription = listOfNotNull(sharedLabel, window.group.takeIf(String::isNotEmpty), window.description).joinToString(" · ")
        }.testTag("quota-window-${window.label}"),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.Top
    ) {
        Text(
            window.label, modifier = Modifier.width(30.dp), style = type, color = linear.secondary,
            maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis
        )
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Box(Modifier.fillMaxWidth().height(18.dp).testTag("quota-progress-${window.label}"), contentAlignment = Alignment.CenterStart) {
                LinearProgressIndicator(
                    progress = { window.fraction },
                    modifier = Modifier.fillMaxWidth().height(6.dp).clip(LinearTokens.pill),
                    gapSize = 0.dp, drawStopIndicator = {}, strokeCap = StrokeCap.Round,
                    color = if (window.low) linear.warning else linear.success,
                    trackColor = linear.strongBorder
                )
            }
            window.resetText?.let {
                Text(
                    it, modifier = Modifier.testTag("quota-reset-${window.label}"),
                    style = MaterialTheme.typography.labelSmall, color = linear.secondary,
                    maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis
                )
            }
        }
        Text(
            window.percent, modifier = Modifier.width(42.dp), style = type, color = linear.ink,
            textAlign = TextAlign.End, maxLines = 1, softWrap = false
        )
    }
}

@Composable
private fun AgentBadge(label: String, highlighted: Boolean = false) {
    Surface(
        shape = LinearTokens.xs,
        color = if (highlighted) LinearTokens.accent.copy(alpha = 0.12f) else linear.raised,
        tonalElevation = 0.dp
    ) {
        Text(
            label, Modifier.testTag("agent-badge").padding(horizontal = 6.dp, vertical = 1.dp),
            style = MaterialTheme.typography.labelSmall,
            color = if (highlighted) linear.link else linear.secondary,
            maxLines = 1, softWrap = false
        )
    }
}

@Composable
internal fun VersionLabel(name: String, version: String) {
    Text("$name · $version", Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
        style = MaterialTheme.typography.labelMedium, color = linear.secondary)
}

@Composable
internal fun ManagedCLIRow(model: AppModel, node: Node, probe: AgentProbe, login: () -> Unit,
                           edit: ((NodeAgent) -> Unit)? = null, reset: (NodeAgent) -> Unit) {
    val engine = probe.engine
    val name = externalAgents.first { it.first == engine }.second
    val agent = node.externalAgent(engine)
    val legacy = model.hosts?.sync?.baseline?.nodes?.get(node.node_id)?.hasModels != true
    val current = legacy && node.default_worker_engine == engine
    val available = node.online && node.owned == true && !model.busy && !node.updating &&
        model.displaysOwned(node)
    val enabled = available && model.authorized(node)
    val canUpdate = available && node.node_update?.compatibility != "update_required" && !probe.running
    val hasUpdate = canUpdate && probe.updatable && probe.latest_version.isNotBlank() && probe.latest_version != probe.version
    var menu by remember(engine) { mutableStateOf(false) }
    var confirm by remember(engine) { mutableStateOf(false) }
    val progress = probe.progress
    val status = when (progress?.error?.ifEmpty { null } ?: probe.reason) {
        "checking" -> model.t("检查中…", "Checking…")
        "unsupported" -> model.t("不支持此系统", "Unsupported platform")
        "network" -> model.t("下载失败，请检查网络", "Download failed. Check your connection.")
        "integrity" -> model.t("文件校验失败", "File verification failed")
        "auth_check" -> model.t("登录检查失败", "Sign-in check failed")
        "busy" -> model.t("正在使用", "In use")
        "storage" -> model.t("请检查磁盘空间和权限", "Check disk space and permissions")
        "" -> when {
            probe.status == "update_required" -> model.t("需更新", "Update required")
            probe.ready -> ""
            probe.found -> model.t("需登录", "Sign-in required")
            else -> model.t("未启用", "Not enabled")
        }
        else -> model.t("工具自检失败", "Self-test failed")
    }
    val label = if (progress != null && probe.running) {
        val title = when (progress.action) {
            "logout" -> model.t("正在退出", "Signing out")
            "uninstall" -> model.t("卸载中", "Uninstalling")
            "update" -> model.t("更新中", "Updating")
            else -> model.t("正在启用", "Enabling")
        }
        title + when {
            progress.total > 0 -> " ${progress.bytes * 100 / progress.total}%"
            progress.bytes > 0 -> " ${progress.bytes / 1048576} MB"
            else -> "…"
        }
    } else status
    Column(Modifier.fillMaxWidth().padding(horizontal = if (edit == null) 0.dp else 12.dp, vertical = 8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.heightIn(min = 48.dp)) {
            ServiceIcon(engineMark(engine), Modifier.padding(end = 8.dp))
            Column(Modifier.weight(1f)) {
                Text(name, style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.SemiBold), color = linear.ink)
                if (label.isNotBlank()) Text(label, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                if (probe.ready && agent?.enabled == true && edit != null) {
                    val thinking = agent.thinking?.takeIf { it.isNotBlank() }?.let { thinkingLabel(it, model.display.english()) }
                    val detail = listOfNotNull(agent.model?.takeIf { it.isNotBlank() }, thinking,
                        model.t("默认执行", "Default").takeIf { current }).joinToString(" · ")
                    if (detail.isNotBlank()) Text(detail, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                }
            }
            when (probe.primaryAction) {
                "cancel" -> LinearTextButton({ if (enabled) model.manageCLI(node, engine, "cancel") }, enabled = available) { Text(model.t("取消", "Cancel")) }
                "login" -> LinearTextButton({ if (enabled) login() }, enabled = available && node.canTerminal, modifier = Modifier.testTag("agent-login-$engine")) { Text(model.t("登录", "Sign in")) }
                "install" -> if (!probe.found) LinearTextButton({ if (enabled) model.manageCLI(node, engine, "install") }, enabled = available) {
                    Text(model.t("启用", "Enable"))
                }
            }
            if (probe.found && !probe.running) Box {
                LinearIconAction(glyph = "⋯", description = moreDescription(model, hasUpdate), onClick = { menu = true },
                    modifier = Modifier.testTag("cli-menu-$engine"))
                if (hasUpdate) UpdateDot()
                LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                    if (probe.version.isNotBlank()) VersionLabel(name, probe.version)
                    if (probe.primaryAction == "toggle") {
                        val activate = agent?.enabled != true
                        LinearDropdownItem(text = if (activate) model.t("启用", "Enable") else model.t("禁用", "Disable"),
                            enabled = available && node.canSetExternalAgent(engine, activate),
                            onClick = { if (!enabled) return@LinearDropdownItem; menu = false; model.toggleAgent(node, engine, activate) })
                    }
                    if (probe.primaryAction == "install") LinearDropdownItem(text = model.t("重装", "Reinstall"), enabled = available,
                        onClick = { if (!enabled) return@LinearDropdownItem; menu = false; model.manageCLI(node, engine, "install") })
                    if (probe.updatable) LinearDropdownItem(text = model.t("更新 $name", "Update $name"), enabled = available && hasUpdate,
                        subtitle = when {
                            !node.online -> model.t("电脑上线后可更新", "Reconnect to update")
                            node.node_update?.compatibility == "update_required" -> model.t("请先更新客户端", "Update the client first")
                            hasUpdate -> model.t("可更新至 ${probe.latest_version}", "Available · ${probe.latest_version}")
                            else -> null
                        }, onClick = { if (!enabled) return@LinearDropdownItem; menu = false; model.manageCLI(node, engine, "update") })

                    if (probe.ready && agent != null && edit != null) {
                        LinearDropdownItem(text = model.t("模型设置", "Model"), enabled = available, onClick = { if (!enabled) return@LinearDropdownItem; menu = false; edit(agent) })
                    }
                    if (engine == "codex") LinearDropdownItem(text = model.t("查看重置卡", "View reset cards"),
                        enabled = available && probe.ready && agent != null && node.canViewCards(agent),
                        onClick = { if (!enabled) return@LinearDropdownItem; menu = false; agent?.let(reset) })
                    if (legacy && (current || probe.ready && agent?.enabled == true)) LinearDropdownItem(
                        enabled = available, text = if (current) model.t("取消默认", "Clear default") else model.t("设为默认", "Set as default"),
                        onClick = { if (!enabled) return@LinearDropdownItem; menu = false; model.setDefaultWorker(node, if (current) null else engine) })
                    HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
                    if (probe.ready) LinearDropdownItem(text = model.t("退出登录", "Sign out"), enabled = available,
                        onClick = { if (!enabled) return@LinearDropdownItem; menu = false; model.manageCLI(node, engine, "logout") })
                    LinearDropdownItem(text = model.t("卸载", "Uninstall"), enabled = available, danger = true, onClick = { if (!enabled) return@LinearDropdownItem; menu = false; confirm = true })
                }
            }
        }
        if (probe.ready && agent?.enabled == true && edit != null) AgentQuotaLine(agent, model.display.english())
    }
    if (confirm && available) Confirm(model, model.t("卸载 $name？", "Uninstall $name?"),
        model.t("只移除托管程序，保留登录信息。", "Only the managed program will be removed. Your sign-in data will be kept."),
        { confirm = false }, { if (enabled) model.manageCLI(node, engine, "uninstall") })
}

@Composable
internal fun NodeAgentCard(
    agent: NodeAgent, name: String, modelName: String, thinking: String, badges: List<String>, english: Boolean,
    enabled: Boolean, menuContent: @Composable ColumnScope.(close: () -> Unit) -> Unit
) {
    var menu by remember(agent.id) { mutableStateOf(false) }
    Surface(
        Modifier.fillMaxWidth().testTag("agent-card-${agent.id}"),
        shape = LinearTokens.lg,
        border = linearBorder,
        color = linear.navigation,
        tonalElevation = 0.dp
    ) {
        Column(Modifier.padding(horizontal = 12.dp, vertical = 9.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp)
            ) {
                ServiceIcon(engineMark(agent.engine))
                Layout(modifier = Modifier.weight(1f).clipToBounds(), content = {
                    Text(
                        name, modifier = Modifier.testTag("agent-name-${agent.id}"),
                        style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.SemiBold),
                        color = linear.ink, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis
                    )
                    Row(Modifier.testTag("agent-model-${agent.id}"), verticalAlignment = Alignment.CenterVertically) {
                        Text(
                            modelName, Modifier.weight(1f, fill = false), style = MaterialTheme.typography.bodySmall,
                            color = linear.secondary, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis
                        )
                        if (thinking.isNotEmpty()) Text(" · $thinking", style = MaterialTheme.typography.bodySmall, color = linear.secondary, maxLines = 1, softWrap = false)
                    }
                    badges.forEach { badge ->
                        AgentBadge(badge, highlighted = badge in setOf("默认执行", "Default"))
                    }
                }) { measurables, constraints ->
                    val gap = 6.dp.roundToPx()
                    val loose = constraints.copy(minWidth = 0, minHeight = 0)
                    val pills = measurables.drop(2).map { it.measure(loose) }
                    val textSpace = (constraints.maxWidth - pills.sumOf { it.width } - gap * (measurables.size - 1)).coerceAtLeast(0)
                    val modelWidth = measurables[1].maxIntrinsicWidth(Constraints.Infinity)
                    val nameLimit = maxOf((textSpace * 0.38f).toInt(), textSpace - modelWidth)
                    val nameText = measurables[0].measure(loose.copy(maxWidth = nameLimit))
                    val modelText = measurables[1].measure(loose.copy(maxWidth = (textSpace - nameText.width).coerceAtLeast(0)))
                    val children = listOf(nameText, modelText) + pills
                    val height = children.maxOf { it.height }.coerceIn(constraints.minHeight, constraints.maxHeight)
                    layout(constraints.maxWidth, height) {
                        var left = 0
                        children.forEach { child ->
                            child.placeRelative(left, (height - child.height) / 2)
                            left += child.width + gap
                        }
                    }
                }
                Box {
                    LinearIconAction(
                        glyph = "⋯",
                        description = if (english) "More actions" else "更多操作",
                        onClick = { menu = true },
                        enabled = enabled,
                        modifier = Modifier.testTag("agent-menu-${agent.id}")
                    )
                    LinearDropdownMenu(expanded = menu && enabled, onDismissRequest = { menu = false }) {
                        menuContent { menu = false }
                    }
                }
            }
            AgentQuotaLine(agent, english)
        }
    }
}

@Composable
internal fun NodeActionScreen(model: AppModel, ops: NodeOperations, node: Node, action: NodeAction, wide: Boolean, close: () -> Unit) {
    Column(Modifier.fillMaxSize().background(linear.canvas)) {
        val title = when (action) {
            NodeAction.Terminal -> model.t("终端", "Terminal")
            NodeAction.Desktop -> model.t("远程桌面", "Remote desktop")
        }
        PageTopBar(model, title, back = close) {
            LinearTextButton(onClick = close) { Text(model.t("断开", "Disconnect")) }
        }
        Column(Modifier.fillMaxSize().padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            if (!model.foreground) {
                LaunchedEffect(Unit) { close() }
            } else when (action) {
                NodeAction.Terminal -> TerminalPanel(model, ops.remote, node, null)
                NodeAction.Desktop -> DesktopPanel(model, ops, node)
            }
        }
    }
}

internal fun NodeOperations.activeTransfersFor(node: Node) = records.filter { row ->
    row.active && (node.node_id == localNode || row.target_node_id == node.node_id || row.source_node_id == node.node_id)
}
internal fun NodeOperations.transferIssuesFor(node: Node) = issues.filter { node.node_id == localNode || it.nodeId == node.node_id }

@Composable
internal fun TransferPanel(
    model: AppModel, records: List<TransferRecord>, issues: List<TransferIssue>,
    localNode: String, cancel: (String) -> Unit, dismiss: (String) -> Unit
) {
    if (records.isEmpty() && issues.isEmpty()) return
    Panel { TransferContent(model, records, issues, localNode, cancel, dismiss) }
}

@Composable
internal fun TransferContent(
    model: AppModel, records: List<TransferRecord>, issues: List<TransferIssue>,
    localNode: String, cancel: (String) -> Unit, dismiss: (String) -> Unit
) {
    if (records.isEmpty() && issues.isEmpty()) return
    Heading(model.t("文件传输", "File transfer"))
    records.forEach { row ->
        val incoming = row.target_node_id == localNode
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                Text(
                    (if (incoming) model.t("↓ 接收 · ", "↓ Receiving · ") else model.t("↑ 发送 · ", "↑ Sending · ")) + row.file_name,
                    maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodyMedium
                )
                Text(
                    transferStage(row, model.display.english()),
                    style = MaterialTheme.typography.labelSmall, color = linear.secondary,
                    modifier = Modifier.testTag("transfer-stage-${row.id}")
                )
            }
            LinearTextButton(onClick = { cancel(row.id) }) { Text(model.t("取消", "Cancel")) }
        }
        if (row.status == "connecting") LinearProgressBar()
        else LinearProgressIndicator(
            progress = { row.fraction }, modifier = Modifier.fillMaxWidth().height(3.dp).clip(LinearTokens.pill),
            gapSize = 0.dp, drawStopIndicator = {}, color = LinearTokens.accent, trackColor = linear.selected
        )
    }
    issues.forEach { issue ->
        Row(
            Modifier.fillMaxWidth().testTag("transfer-issue-${issue.nodeId}"),
            verticalAlignment = Alignment.Top, horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                Text(
                    model.t("传输失败", "Transfer failed") + if (issue.fileName.isBlank()) "" else " · ${issue.fileName}",
                    color = linear.danger, style = MaterialTheme.typography.titleSmall
                )
                Text(issue.reason(model.display.english()), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
            }
            LinearIconAction("×", model.t("关闭失败提示", "Dismiss failure")) { dismiss(issue.nodeId) }
        }
    }
}

@Composable
internal fun ManagedLoginDialog(model: AppModel, remote: DeviceApi?, node: Node, engine: String, close: () -> Unit) {
    val name = externalAgents.first { it.first == engine }.second
    if (node.agent_probes.any { it.engine == engine && it.ready }) {
        LaunchedEffect(Unit) {
            close()
            model.showOperationToast("$name 登录成功", "Signed in to $name")
        }
        return
    }
    LinearDialog(
        modifier = Modifier.width(authorizationDialogWidth),
        onDismissRequest = {},
        title = {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                ServiceIcon(engineMark(engine))
                Text(model.t("登录 $name", "Sign in to $name"))
            }
        },
        text = { Column { TerminalPanel(model, remote, node, engine) } },
        confirmButton = {},
        dismissButton = {
            LinearSecondaryButton(style = SecondaryStyle.Ghost, onClick = close, modifier = Modifier.testTag("agent-login-close")) {
                Text(model.t("取消登录", "Cancel sign-in"))
            }
        },
        properties = DialogProperties(
            dismissOnClickOutside = false, dismissOnBackPress = false,
            usePlatformDefaultWidth = LocalDialogPane.current == null,
            securePolicy = if (model.preview) SecureFlagPolicy.Inherit else SecureFlagPolicy.SecureOn)
    )
}

// A null error means the socket ended without a terminal_close frame.
internal fun terminalEnd(status: String, login: Boolean, error: String?): String = when {
    status == "confirming" || status == "failed" -> status
    error == null || error.isNotBlank() -> "failed"
    login -> "confirming"
    else -> "closed"
}

@Composable
private fun ColumnScope.TerminalPanel(model: AppModel, remote: DeviceApi?, node: Node, login: String?) {
    val demo = remote == null && model.preview
    val demoPrefix = model.t("【预览】", "[Preview] ")
    var connected by remember { mutableStateOf(demo) }
    var loginCode by remember { mutableStateOf<String?>(null) }
    var status by remember { mutableStateOf(if (demo) "open" else "connecting") }
    var output by remember { mutableStateOf(if (demo && login == null) demoPrefix + "PaiCo> " else "") }
    var input by remember { mutableStateOf("") }
    var socket by remember { mutableStateOf<WebSocket?>(null) }
    val handler = remember { Handler(Looper.getMainLooper()) }
    val alive = remember { java.util.concurrent.atomic.AtomicBoolean(true) }
    val buffer = remember { TerminalOutput() }
    var challenge by remember { mutableStateOf<ManagedLoginChallenge?>(null) }
    fun append(bytes: ByteArray) {
        output = (output + buffer.accept(bytes)).takeLast(64_000)
        if (login != null) managedLoginChallenge(login, output)?.let { challenge = it }
    }
    LaunchedEffect(Unit) {
        if (demo && login == "codex") {
            val sample = "\r\nWelcome to Codex [v\u001b[90m0.180.0\u001b[0m]\r\n\u001b[90mOpenAI's command-line coding agent\u001b[0m\r\n\r\nFollow these steps to sign in with ChatGPT using device code authorization:\r\n\r\n1. Open this link in your browser and sign in to your account\r\n   \u001b[94mhttps://auth.openai.com/\r\ncodex/device\u001b[0m\r\n\r\n2. Enter this one-time code \u001b[90m(expires in 15 minutes)\u001b[0m\r\n   \u001b[94mDEMO-\r\n12345\u001b[0m\r\n\r\n\u001b[90mContinue only if you started this login in Codex. If a website or another person gave you this code, cancel.\u001b[0m\r\n\r\n"
            sample.chunked(7).forEach { append(it.toByteArray()) }
        }
        if (!demo) {
            try {
                val api = requireNotNull(remote)
                val ticket = api.ticket(node.node_id, "terminal")
                socket = api.socket(node.node_id, "terminal", ticket, object : WebSocketListener() {
                    override fun onOpen(webSocket: WebSocket, response: Response) {
                        webSocket.send(TerminalProtocol.resize(24, 80))
                        handler.post { if (alive.get()) { connected = true; status = "open" } }
                    }
                    override fun onMessage(webSocket: WebSocket, text: String) {
                        val frame = runCatching { JsonParser.parseString(text).asJsonObject }.getOrNull() ?: return
                        handler.post {
                            if (alive.get()) {
                                if (frame.str("type") == "terminal_close") {
                                    if (login != null && loginCode == null) loginCode = frame.str("error")
                                    connected = false
                                    status = terminalEnd(status, login != null, frame.str("error"))
                                } else runCatching { TerminalProtocol.output(frame)?.let { append(it) } }
                            }
                        }
                    }
                    override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                        webSocket.close(1000, null)
                        handler.post {
                            if (alive.get()) {
                                connected = false
                                status = terminalEnd(status, login != null, if (login == null && code == 1000) "" else null)
                            }
                        }
                    }
                    override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                        handler.post { if (alive.get()) { connected = false; status = terminalEnd(status, login != null, null) } }
                    }
                }, login)
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { status = "failed" }
        }
    }
    DisposableEffect(Unit) {
        onDispose { alive.set(false); socket?.send(TerminalProtocol.close()); socket?.close(1000, null) }
    }
    fun send(text: String) {
        if (demo) append((if (text == "\u0003") "^C\n" + demoPrefix + "PaiCo> " else text.replace('\r', '\n') + demoPrefix + model.t("未执行真实命令", "No real command executed") + "\nPaiCo> ").toByteArray())
        else if (socket?.send(TerminalProtocol.input(text)) != true) { connected = false; status = "failed" }
    }
    var interactive by remember { mutableStateOf(false) }
    if (login != null) {
        val ended = status == "failed" || status == "closed"
        val live = model.foreground && model.deviceToolsOnline(node) && model.authorized(node)
        var confirming by remember { mutableStateOf(false) }
        LaunchedEffect(model.foreground) { if (!model.foreground && connected) confirming = true }
        if (!interactive || status == "confirming" || ended || !live || challenge?.code != null) {
            val uri = LocalUriHandler.current
            var browserFailed by remember { mutableStateOf(false) }
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                val details = challenge
                when {
                    ended -> Text(loginResult(loginCode ?: "login_disconnected", !model.display.english()), color = linear.danger)
                    !live -> ToolProgress(model.t("等待重新连接…", "Waiting to reconnect…"))
                    status == "confirming" -> ToolProgress(model.t("正在确认授权…", "Confirming authorization…"))
                    details == null -> ToolProgress(model.t("正在获取授权码…", "Getting an authorization code…"))
                    else -> {
                        val name = externalAgents.first { it.first == login }.second
                        AuthorizationActions(model, name, details.code, "agent-login", model.t("打开浏览器登录", "Sign in via browser"),
                            confirming = confirming, copy = { model.copyText(it, login) }) {
                            if (!model.preview) browserFailed = runCatching { uri.openUri(details.url) }.isFailure
                        }
                        if (browserFailed) Text(model.t("无法打开浏览器。", "Couldn’t open the browser."), color = linear.danger)
                    }
                }
                if (live && !ended && login != "codex" && details?.code == null && connected)
                    TextButton({ interactive = true }) { Text(model.t("继续交互登录", "Continue interactive sign-in")) }
            }
            return
        }
    }
    LinearStatus(
        when (status) {
            "open" -> model.t("已连接", "Connected")
            "connecting" -> model.t("正在连接…", "Connecting…")
            "closed" -> model.t("连接已关闭", "Disconnected")
            else -> model.t("连接失败：检查设备在线状态和终端能力。", "Connection failed. Check the device and terminal capability.")
        },
        color = when (status) {
            "open" -> linear.success
            "failed" -> linear.danger
            else -> linear.secondary
        },
        dot = true
    )
    val scroll = rememberScrollState()
    LaunchedEffect(output) { scroll.scrollTo(scroll.maxValue) }
    Surface(
        Modifier.weight(1f).fillMaxWidth(),
        color = LinearTokens.terminalCanvas, contentColor = LinearTokens.terminalInk,
        shape = LinearTokens.md, border = BorderStroke(1.dp, LinearTokens.terminalBorder), tonalElevation = 0.dp
    ) {
        SelectionContainer(Modifier.fillMaxSize()) {
            Column(Modifier.fillMaxSize().verticalScroll(scroll).padding(12.dp)) {
                Text(output, style = LinearTokens.mono, color = LinearTokens.terminalInk)
            }
        }
    }
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        LinearSecondaryButton(onClick = { send("\u0003") }, enabled = connected) { Text("Ctrl+C", style = LinearTokens.mono) }
        LinearSecondaryButton(onClick = { buffer.clear(); output = "" }) { Text(model.t("清屏", "Clear")) }
    }
    Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        LinearInput(
            value = input, onValueChange = { input = it.take(8192) },
            placeholder = { Text(model.t("命令", "Command")) }, singleLine = true,
            modifier = Modifier.weight(1f), enabled = connected, textStyle = LinearTokens.mono
        )
        LinearPrimaryButton(onClick = { send(input + "\r"); input = "" }, enabled = connected) { Text(model.t("发送", "Send")) }
    }
}

internal fun loginResult(code: String, chinese: Boolean): String = when (code) {
    "" -> if (chinese) "登录会话已结束，请查看智能体状态。" else "Sign-in session ended. Check the agent status."
    "login_forbidden" -> if (chinese) "提供商拒绝访问（HTTP 403）。" else "The provider denied access (HTTP 403)."
    "login_timeout" -> if (chinese) "登录超时，请重试。" else "Sign-in timed out. Try again."
    "login_cancelled" -> if (chinese) "登录已取消。" else "Sign-in cancelled."
    "login_start_failed" -> if (chinese) "无法启动登录进程。" else "Could not start sign-in."
    "login_unavailable" -> if (chinese) "智能体暂不可用。" else "Agent unavailable."
    "login_disconnected" -> if (chinese) "登录连接已断开，请重试。" else "Sign-in disconnected. Try again."
    else -> if (chinese) "登录失败，请重试。" else "Sign-in failed. Try again."
}

internal data class ManagedLoginChallenge(val url: String, val code: String? = null)

internal fun managedLoginChallenge(engine: String, output: String): ManagedLoginChallenge? {
    val fields = output.takeLast(16384).split(Regex("""[\s<>"']+"""))
    val device = if (engine == "codex") "https://auth.openai.com/codex/device" else githubAuthorizationPage
    val pattern = Regex("[A-Z0-9]{4}-[A-Z0-9]{4,5}")
    val tokens = fields + fields.zipWithNext { a, b -> a + b }
    val code = tokens.firstOrNull { it.matches(pattern) }
    if (engine == "codex") return if (device in tokens && code != null) ManagedLoginChallenge(device, code) else null
    for (raw in fields.asReversed()) {
        if (!raw.startsWith("https://")) continue
        if (raw == device && code != null) return ManagedLoginChallenge(device, code)
        val url = runCatching { java.net.URI(raw) }.getOrNull() ?: continue
        if (url.userInfo != null || url.port != -1 || url.host == null) continue
        val query = url.rawQuery?.split("&")?.associate { it.substringBefore("=") to it.substringAfter("=", "") }.orEmpty()
        if (url.host + url.path in setOf("claude.ai/oauth/authorize", "console.anthropic.com/oauth/authorize", "platform.claude.com/oauth/authorize",
                "accounts.google.com/o/oauth2/v2/auth", "accounts.google.com/o/oauth2/auth", "auth.openai.com/oauth/authorize", "github.com/login/oauth/authorize")
            && "client_id" in query && "redirect_uri" in query) return ManagedLoginChallenge(raw)
        if (url.host in setOf("chat.qwen.ai", "www.kimi.com", "kimi.com") && url.path in setOf("/authorize", "/device")) {
            val value = query["user_code"] ?: code ?: continue
            if (value.matches(Regex("[A-Z0-9-]{6,12}"))) return ManagedLoginChallenge(raw, value)
        }
    }
    return null
}

/** Split UTF-8 sequences may arrive in different terminal frames. Strip ANSI controls for the compact text view. */
internal class TerminalOutput {
    private var pending = byteArrayOf()
    private var control = 0
    fun clear() { pending = byteArrayOf(); control = 0 }
    fun accept(bytes: ByteArray): String {
        val all = pending + bytes
        var cut = all.size
        var start = cut - 1
        while (start >= 0 && (all[start].toInt() and 0xC0) == 0x80) start--
        if (start >= 0) {
            val first = all[start].toInt() and 0xFF
            val size = when (first) { in 0xC2..0xDF -> 2; in 0xE0..0xEF -> 3; in 0xF0..0xF4 -> 4; else -> 1 }
            if (cut - start < size) cut = start
        }
        pending = all.copyOfRange(cut, all.size)
        return buildString {
            for (c in String(all, 0, cut, Charsets.UTF_8)) {
                when (control) {
                    1 -> control = when (c) { '[' -> 2; ']' -> 3; else -> 0 }
                    2 -> if (c in '@'..'~') control = 0
                    3 -> if (c == '\u0007') control = 0 else if (c == '\u001b') control = 4
                    4 -> control = if (c == '\\') 0 else 3
                    else -> when (c) {
                        '\u001b' -> control = 1
                        '\r' -> Unit
                        '\b' -> if (isNotEmpty()) deleteCharAt(lastIndex)
                        '\n', '\t' -> append(c)
                        else -> if (!c.isISOControl()) append(c)
                    }
                }
            }
        }
    }
}

private const val DESKTOP_ORIGIN = "https://skiff-desktop.invalid"

private class DesktopBridge(private val view: WebView, private val startSocket: () -> Unit) {
    private val main = Handler(Looper.getMainLooper())
    @Volatile private var open = true
    @Volatile var socket: WebSocket? = null
    private var started = false
    @JavascriptInterface fun start() {
        main.post { if (open && !started) { started = true; startSocket() } }
    }
    @JavascriptInterface fun send(data: String) {
        if (!open || data.length > 90_000) return
        runCatching {
            val bytes = Base64.getDecoder().decode(data)
            if (bytes.size <= 64 * 1024) socket?.send(bytes.toByteString())
        }
    }
    @JavascriptInterface fun disconnect() { socket?.close(1000, null) }
    fun event(kind: String, data: String = "") {
        main.post {
            if (open) view.evaluateJavascript("window.skiffEvent(${gson.toJson(kind)},${gson.toJson(data)})", null)
        }
    }
    fun dispose() {
        open = false
        socket?.close(1000, null)
        socket = null
        view.removeJavascriptInterface("SkiffBridge")
        view.stopLoading()
        view.destroy()
    }
}

@SuppressLint("SetJavaScriptEnabled")
@Composable
private fun ColumnScope.DesktopPanel(model: AppModel, ops: NodeOperations, node: Node) {
    val scope = rememberCoroutineScope()
    val english = model.display.english()
    val dark = linear.dark
    var bridge by remember { mutableStateOf<DesktopBridge?>(null) }
    AndroidView(
        modifier = Modifier.weight(1f).fillMaxWidth().clip(LinearTokens.md).border(linearBorder, LinearTokens.md),
        factory = { context ->
            WebView(context).apply {
                setBackgroundColor(if (dark) android.graphics.Color.rgb(8, 9, 10) else android.graphics.Color.WHITE)
                settings.javaScriptEnabled = true
                settings.allowFileAccess = false
                settings.allowContentAccess = false
                settings.blockNetworkLoads = true
                settings.domStorageEnabled = false
                settings.javaScriptCanOpenWindowsAutomatically = false
                webViewClient = object : WebViewClient() {
                    override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true
                    override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse {
                        val uri = request.url
                        val path = uri.path.orEmpty().removePrefix("/")
                        if (uri.scheme == "https" && uri.host == "skiff-desktop.invalid" &&
                            path.matches(Regex("[A-Za-z0-9_./-]+")) && !path.contains("..")) {
                            val mime = when {
                                path.endsWith(".js") -> "text/javascript"
                                path.endsWith(".html") -> "text/html"
                                path.endsWith(".css") -> "text/css"
                                else -> "application/octet-stream"
                            }
                            try { return WebResourceResponse(mime, "UTF-8", context.assets.open("desktop/$path")) }
                            catch (_: Exception) {}
                        }
                        return WebResourceResponse("text/plain", "UTF-8", 404, "Not Found", emptyMap(), ByteArrayInputStream(byteArrayOf()))
                    }
                }
                lateinit var local: DesktopBridge
                local = DesktopBridge(this) {
                    if (!ops.demo) scope.launch {
                        try {
                            val api = requireNotNull(ops.remote)
                            val ticket = api.ticket(node.node_id, "desktop")
                            local.socket = api.socket(node.node_id, "desktop", ticket, object : WebSocketListener() {
                                override fun onOpen(webSocket: WebSocket, response: Response) { local.event("open") }
                                override fun onMessage(webSocket: WebSocket, bytes: ByteString) { local.event("data", bytes.base64()) }
                                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                                    webSocket.close(1000, null)
                                    local.event(if (code == 1000) "close" else "error")
                                }
                                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { local.event("error") }
                            })
                        } catch (e: CancellationException) { throw e }
                        catch (_: Exception) { local.event("error") }
                    }
                }
                bridge = local
                addJavascriptInterface(local, "SkiffBridge")
                doOnLayout {
                    loadUrl("$DESKTOP_ORIGIN/index.html?lang=${if (english) "en" else "zh"}&dark=$dark&demo=${ops.demo}")
                }
            }
        }
    )
    DisposableEffect(Unit) { onDispose { bridge?.dispose() } }
}
