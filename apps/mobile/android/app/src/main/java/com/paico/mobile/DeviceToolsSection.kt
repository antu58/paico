package com.paico.mobile

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.PersistableBundle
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
    DisposableEffect(presentation) {
        model.attachDeviceTools(presentation, node.node_id)
        onDispose { controller.detach(presentation) }
    }
    @Composable fun toolCard(content: @Composable () -> Unit) {
        Surface(Modifier.fillMaxWidth(), shape = if (node.isCloud) ProfileStyle.shape else LinearTokens.lg,
            color = if (node.isCloud) ProfileStyle.card else linear.panel,
            border = if (node.isCloud) null else linearBorder, content = content)
    }
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Box(Modifier.testTag("device-tools-heading")) { Heading(model.t("第三方工具", "Third-Party Tools")) }
        if (node.tools.isEmpty()) toolCard {
            Box(Modifier.heightIn(min = 64.dp).padding(12.dp), contentAlignment = Alignment.Center) {
                Text(model.t("暂时无法获取工具状态", "Tool status unavailable"), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
            }
        }
        node.tools.forEach { tool ->
            toolCard {
                Row(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    PlugIcon()
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(if (tool.id == "github") "GitHub" else tool.name.ifBlank { model.t("未知工具", "Unknown tool") },
                            style = MaterialTheme.typography.bodyMedium, color = linear.ink, fontWeight = FontWeight.Medium,
                            maxLines = 1, overflow = TextOverflow.Ellipsis)
                        val label = when (tool.state) {
                            DeviceTool.State.LoggedIn -> tool.account_label.trim().takeIf { it.isNotEmpty() }?.let { "@$it" }
                                ?: model.t("已登录", "Signed in")
                            DeviceTool.State.LoggedOut -> model.t("未登录", "Signed out")
                            DeviceTool.State.NotInstalled -> if (tool.id == "github") model.t("未安装 · 请安装 GitHub CLI (gh)",
                                "Not installed · Install GitHub CLI (gh)") else model.t("未安装", "Not installed")
                            DeviceTool.State.Unknown -> model.t("状态未知", "Status unknown")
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
                }
            }
        }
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

@Composable private fun DeviceToolDialog(model: AppModel, controller: DeviceToolsController, id: Any, disconnect: Boolean) {
    val context = LocalContext.current
    var localError by remember { mutableStateOf<String?>(null) }
    val code = controller.code.takeIf { model.foreground }
    LaunchedEffect(code) { localError = null }
    val error = controller.failure
    LinearDialog(
        onDismissRequest = { if (!controller.disconnecting) controller.close(id) },
        title = { Text(if (disconnect) model.t("断开 GitHub？", "Disconnect GitHub?") else model.t("登录 GitHub", "Sign in to GitHub")) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (disconnect) Text(model.t("仅在此设备上退出 GitHub。", "This signs out of GitHub on this device only."))
                if (error != null) Text(error.message(model::t), color = linear.danger)
                else if (!disconnect && code != null) {
                    Text(model.t("复制设备码，在 GitHub 授权页输入后返回。", "Copy the code, enter it on GitHub, then return here."))
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(code, Modifier.align(Alignment.CenterVertically).testTag("device-tool-code"),
                            style = MaterialTheme.typography.titleLarge.copy(fontFamily = FontFamily.Monospace), color = linear.ink)
                        LinearSecondaryButton(style = SecondaryStyle.Ghost, onClick = {
                            controller.copyCode(id) { value ->
                                val copied = copyDeviceCode(context, value)
                                localError = if (copied) null else model.t("无法复制设备码。", "Couldn’t copy the code.")
                                copied
                            }
                        }, modifier = Modifier.testTag("device-tool-copy")) {
                            Text(if (controller.copied) model.t("已复制", "Copied") else model.t("复制设备码", "Copy code"))
                        }
                    }
                    LinearPrimaryButton(onClick = {
                        controller.openAuthorization(id, model.preview) {
                            val intent = Intent(Intent.ACTION_VIEW, Uri.parse(githubAuthorizationPage)).addCategory(Intent.CATEGORY_BROWSABLE)
                            // Ask Android's default browser to open the fixed HTTPS page, not an in-app WebView.
                            intent.selector = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_APP_BROWSER)
                            if (runCatching { context.startActivity(intent) }.isFailure) {
                                localError = model.t("无法打开浏览器。", "Couldn’t open the browser.")
                            }
                        }
                    }, modifier = Modifier.testTag("device-tool-authorize")) { Text(model.t("前往 GitHub 授权", "Continue to GitHub")) }
                    ToolProgress(model.t("等待授权…", "Waiting for authorization…"))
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
                Text(if (disconnect) model.t("取消", "Cancel") else model.t("关闭", "Close"))
            }
        },
        securePolicy = if (!model.preview && !disconnect) SecureFlagPolicy.SecureOn else SecureFlagPolicy.Inherit
    )
}

@Composable private fun ToolProgress(label: String) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 1.5.dp, color = linear.muted)
        Text(label, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
    }
}

private fun copyDeviceCode(context: Context, value: String): Boolean = runCatching {
    val clip = ClipData.newPlainText("GitHub", value)
    clip.description.extras = PersistableBundle().apply {
        putBoolean("android.content.extra.IS_SENSITIVE", true)
    }
    context.getSystemService(ClipboardManager::class.java).setPrimaryClip(clip)
}.isSuccess
