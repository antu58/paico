package com.paico.mobile

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.SecureFlagPolicy

@Composable
internal fun DeviceToolsSection(model: AppModel, node: Node) {
    val presentation = remember(model.workspace.account?.subject, model.workspace.account?.user_id, node.node_id) { Any() }
    val controller = model.deviceTools
    val enabled = model.deviceToolsOnline(node) && !controller.disconnecting
    val addLabel = model.t("添加第三方工具", "Add third-party tool")
    val candidates = node.tools.filter { it.manageable && !it.added }
    val added = node.tools.filter { it.added }
    var picker by remember(presentation) { mutableStateOf(false) }
    var removal by remember(presentation) { mutableStateOf<DeviceTool?>(null) }
    DisposableEffect(presentation) {
        model.attachDeviceTools(presentation, node.node_id)
        onDispose { controller.detach(presentation) }
    }
    @Composable fun toolCard(content: @Composable () -> Unit) {
        Surface(Modifier.fillMaxWidth(), shape = LinearTokens.lg, color = linear.panel,
            border = linearBorder, content = content)
    }
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Box(Modifier.testTag("device-tools-heading")) {
            DeviceHelpHeading(model, node, model.t("第三方工具", "Third-Party Tools"),
                model.t("第三方工具使用说明", "About third-party tools"),
                model.t("第三方工具有什么用？", "What do third-party tools do?"),
                model.t("连接后，派派可以在这台电脑上按你授权的范围使用 GitHub 等第三方服务。", "Once connected, Pai can use services like GitHub on this computer within the permissions you grant.")) {
                if (node.tools.any { it.manageable }) DeviceAddAction(addLabel, "device-tool-add", enabled) { picker = true }
            }
        }
        if (added.isEmpty()) toolCard {
            Column(Modifier.heightIn(min = 72.dp).padding(12.dp).testTag("device-tools-empty"),
                verticalArrangement = Arrangement.spacedBy(5.dp, Alignment.CenterVertically), horizontalAlignment = Alignment.CenterHorizontally) {
                Text(model.t("暂无第三方工具", "No third-party tools"), style = MaterialTheme.typography.bodyMedium)
                if (candidates.isNotEmpty()) Text(model.t("点按右上角 + 添加第三方工具", "Tap + at the top right to add a third-party tool"),
                    color = linear.secondary, style = MaterialTheme.typography.bodySmall)
            }
        }
        added.forEach { tool ->
            toolCard {
                Row(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (tool.id == "github") EngineBrand(tool.id) else PlugIcon()
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(if (tool.id == "github") "GitHub" else tool.name.ifBlank { model.t("未知工具", "Unknown tool") },
                            style = MaterialTheme.typography.bodyMedium, color = linear.ink, fontWeight = FontWeight.Medium,
                            maxLines = 1, overflow = TextOverflow.Ellipsis)
                        val label = when (tool.state) {
                            DeviceTool.State.LoggedIn -> tool.account_label.trim().takeIf { it.isNotEmpty() }?.let { "@$it" }
                                ?: model.t("已登录", "Signed in")
                            DeviceTool.State.LoggedOut -> model.t("未登录", "Signed out")
                            else -> when (tool.status) {
                                "installing" -> model.t("安装中…", "Installing…")
                                "install_failed" -> model.t("安装失败", "Installation failed")
                                else -> model.t("状态未知", "Status unknown")
                            }
                        }
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                            if (tool.state == DeviceTool.State.LoggedIn) {
                                val green = linear.success
                                Canvas(Modifier.size(6.dp)) { drawCircle(green) }
                            }
                            Text(label, Modifier.testTag(if (tool.id == "github") "device-tool-github-status" else "device-tool-status"),
                                color = linear.secondary, style = MaterialTheme.typography.bodySmall,
                                maxLines = 2, overflow = TextOverflow.Ellipsis)
                        }
                    }
                    if (model.deviceToolsOnline(node) && (tool.canDisconnect || tool.canSignIn)) {
                        LinearSecondaryButton(style = if (tool.canDisconnect) SecondaryStyle.Ghost else SecondaryStyle.Subtle,
                            onClick = { controller.begin(presentation, tool) },
                            modifier = Modifier.testTag(if (tool.canDisconnect) "device-tool-disconnect" else "device-tool-sign-in")) {
                            Text(if (tool.canDisconnect) model.t("断开", "Disconnect") else model.t("远程登录", "Remote sign in"))
                        }
                    }
                    if (tool.status == "install_failed") TextButton({ controller.manage(presentation, tool, true) }, enabled = enabled) {
                        Text(model.t("重试", "Retry"))
                    }
                    if (model.deviceToolsOnline(node) && tool.manageable && tool.status != "installing") Box {
                        var open by remember(presentation, tool.id) { mutableStateOf(false) }
                        LinearIconAction("⋯", model.t("更多", "More"), onClick = { open = true }, enabled = enabled,
                            modifier = Modifier.testTag("device-tool-more"))
                        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
                            DropdownMenuItem({ Text(model.t("移除", "Remove"), color = linear.danger) },
                                { open = false; removal = tool }, Modifier.testTag("device-tool-remove"))
                        }
                    }
                }
            }
        }
        if (controller.dialog == null) controller.failure?.let { Text(it.message(model::t), color = linear.danger) }
    }
    if (picker) LinearDialog(onDismissRequest = { picker = false }, title = { Text(addLabel) }, text = {
        Column {
            if (candidates.isEmpty()) Text(model.t("暂无可添加的工具", "No tools to add"))
            candidates.forEach { tool ->
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    EngineBrand(tool.id)
                    Text(tool.name, Modifier.weight(1f))
                    TextButton({ picker = false; controller.manage(presentation, tool, true) },
                        Modifier.testTag("device-tool-install"), enabled = enabled) { Text(model.t("添加", "Add")) }
                }
            }
        }
    }, confirmButton = {}, dismissButton = { TextButton({ picker = false }) { Text(model.t("关闭", "Close")) } })
    removal?.let { tool ->
        LinearDialog(onDismissRequest = { removal = null }, title = { Text(model.t("移除工具？", "Remove tool?")) },
            text = { Text(model.t("将断开此设备上的连接并移除工具。", "This disconnects and removes the tool on this device.")) },
            confirmButton = { TextButton({ removal = null; controller.manage(presentation, tool, false) },
                Modifier.testTag("device-tool-remove-confirm"), enabled = enabled) { Text(model.t("移除", "Remove"), color = linear.danger) } },
            dismissButton = { TextButton({ removal = null }) { Text(model.t("取消", "Cancel")) } })
    }
    if (controller.presentation === presentation) controller.dialog?.let {
        DeviceToolDialog(model, controller, presentation, it == DeviceToolsController.Dialog.Disconnect)
    }
}

@Composable private fun PlugIcon() {
    val ink = linear.muted
    Canvas(Modifier.size(18.dp)) {
        fun line(x1: Float, y1: Float, x2: Float, y2: Float) {
            drawLine(ink, Offset(size.width * x1, size.height * y1), Offset(size.width * x2, size.height * y2),
                strokeWidth = 1.5.dp.toPx(), cap = androidx.compose.ui.graphics.StrokeCap.Round)
        }
        line(.36f, .15f, .36f, .37f); line(.64f, .15f, .64f, .37f)
        line(.23f, .37f, .77f, .37f); line(.28f, .39f, .28f, .57f); line(.72f, .39f, .72f, .57f)
        line(.28f, .57f, .5f, .73f); line(.72f, .57f, .5f, .73f); line(.5f, .73f, .5f, .91f)
    }
}

internal val authorizationDialogWidth = 368.dp

@Composable private fun DeviceToolDialog(model: AppModel, controller: DeviceToolsController, id: Any, disconnect: Boolean) {
    val context = LocalContext.current
    var localError by remember { mutableStateOf<String?>(null) }
    val code = controller.code.takeIf { model.foreground }
    LaunchedEffect(code) { localError = null }
    val error = controller.failure
    LinearDialog(
        modifier = if (disconnect) Modifier else Modifier.width(authorizationDialogWidth),
        onDismissRequest = { if (disconnect && !controller.disconnecting) controller.close(id) },
        title = {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                EngineBrand("github")
                Text(if (disconnect) model.t("断开 GitHub？", "Disconnect GitHub?") else model.t("登录 GitHub", "Sign in to GitHub"))
            }
        },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (disconnect) Text(model.t("仅在此设备上退出 GitHub。", "This signs out of GitHub on this device only."))
                if (error != null) Text(error.message(model::t), color = linear.danger)
                else if (!disconnect && code != null) {
                    AuthorizationActions(model, "GitHub", code, "device-tool", model.t("前往 GitHub 授权", "Continue to GitHub"),
                        copy = { controller.copyCode(id) { model.copyText(it, "GitHub") } }) {
                        controller.openAuthorization(id, model.preview) {
                            val intent = Intent(Intent.ACTION_VIEW, Uri.parse(githubAuthorizationPage)).addCategory(Intent.CATEGORY_BROWSABLE)
                            // Ask Android's default browser to open the fixed HTTPS page, not an in-app WebView.
                            intent.selector = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_APP_BROWSER)
                            if (runCatching { context.startActivity(intent) }.isFailure) {
                                localError = model.t("无法打开浏览器。", "Couldn’t open the browser.")
                            }
                        }
                    }
                } else if (!disconnect) ToolProgress(model.t("正在获取授权码…", "Getting an authorization code…"))
                localError?.let { Text(it, color = linear.danger) }
            }
        },
        confirmButton = {
            if (disconnect) LinearDangerButton(onClick = { controller.confirmDisconnect(id) },
                modifier = Modifier.testTag("device-tool-disconnect-confirm"), enabled = !controller.disconnecting) {
                Text(model.t("断开", "Disconnect"))
            }
            else if (error != null) LinearSecondaryButton(onClick = { controller.retry(id) }) { Text(model.t("重试", "Try again")) }
        },
        dismissButton = {
            LinearSecondaryButton(style = SecondaryStyle.Ghost, onClick = { controller.close(id) }, modifier = Modifier.testTag("device-tool-close"), enabled = !controller.disconnecting) {
                Text(if (disconnect) model.t("取消", "Cancel") else model.t("取消登录", "Cancel sign-in"))
            }
        },
        properties = androidx.compose.ui.window.DialogProperties(
            dismissOnClickOutside = disconnect, dismissOnBackPress = disconnect,
            usePlatformDefaultWidth = LocalDialogPane.current == null,
            securePolicy = if (!model.preview && !disconnect) SecureFlagPolicy.SecureOn else SecureFlagPolicy.Inherit)
    )
}

@Composable
internal fun AuthorizationActions(
    model: AppModel, name: String, code: String?, tag: String, action: String, copy: (String) -> Unit, open: () -> Unit
) {
    val scale = LocalDensity.current.fontScale.coerceAtLeast(1f)
    if (code != null) {
        Text(model.t("复制设备码，在 $name 授权页输入后返回。", "Copy the code, enter it on $name, then return here."))
        FlowRow(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(code, Modifier.align(Alignment.CenterVertically).widthIn(min = 102.dp * scale).testTag("$tag-code"),
                style = MaterialTheme.typography.titleLarge.copy(fontFamily = FontFamily.Monospace), color = linear.ink)
            LinearSecondaryButton(style = SecondaryStyle.Ghost, onClick = { copy(code) }, modifier = Modifier.testTag("$tag-copy")) {
                Text(model.t("复制设备码", "Copy code"))
            }
        }
    } else Text(model.t("在浏览器中完成登录后返回。", "Sign in using your browser, then return here."))
    LinearPrimaryButton(onClick = open, modifier = Modifier.widthIn(min = 152.dp * scale).testTag("$tag-authorize")) {
        Text(action)
    }
    ToolProgress(model.t("等待授权…", "Waiting for authorization…"))
}

@Composable internal fun ToolProgress(label: String) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 1.5.dp, color = linear.muted)
        Text(label, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
    }
}
