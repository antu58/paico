package com.skiff.mobile

import android.content.Intent
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.DialogProperties

@Composable
internal fun AppUpdateSettingsRows(model: AppModel) {
    val updates = model.updates
    Row(Modifier.fillMaxWidth().padding(horizontal = 4.dp, vertical = 4.dp),
        horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
        Text(model.t("版本", "Version"), color = linear.ink, style = MaterialTheme.typography.bodyMedium)
        Text(updates.version.name, color = linear.secondary, style = LinearTokens.mono)
    }
    Row(Modifier.fillMaxWidth().heightIn(min = 44.dp).clip(LinearTokens.md)
        .clickable(enabled = !updates.checking) { updates.check() }
        .testTag("check-app-update").padding(horizontal = 4.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Text(model.t("检查更新", "Check for updates"), Modifier.weight(1f), color = linear.ink,
            style = MaterialTheme.typography.bodyMedium)
        if (updates.checking) CircularProgressIndicator(Modifier.size(16.dp), color = linear.secondary, strokeWidth = 2.dp)
        else LinearChevronRight(color = linear.secondary, size = 14.dp)
    }
}

@Composable
internal fun AppUpdatePresentation(model: AppModel) {
    val updates = model.updates
    val context = LocalContext.current
    fun install() {
        val file = updates.verifiedFile ?: return
        runCatching { context.installUpdate(file) }.onFailure { updates.openFailed() }
    }
    val settings = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        if (context.packageManager.canRequestPackageInstalls()) install()
    }
    fun requestInstall() {
        if (context.packageManager.canRequestPackageInstalls()) install()
        else runCatching { settings.launch(context.unknownAppsSettings()) }.onFailure { updates.openFailed() }
    }
    LaunchedEffect(updates, updates.verifiedFile) {
        if (updates.consumeInstallRequest()) requestInstall()
    }
    val release = updates.release
    val issue = updates.issue
    if (release != null || updates.isCurrent || issue != null) {
        val required = updates.required
        val progress = updates.progress
        val close = { if (release != null) updates.dismiss() else updates.closeNotice() }
        KeyboardDismissDialog(onDismissRequest = close,
            properties = DialogProperties(dismissOnBackPress = !required && progress == null,
                dismissOnClickOutside = !required && progress == null)) {
            Surface(Modifier.widthIn(max = 440.dp).fillMaxWidth().testTag("app-update-dialog"),
                shape = LinearTokens.floating, color = linear.floating, border = linearFloatingBorder,
                shadowElevation = if (linear.dark) 16.dp else 10.dp, tonalElevation = 0.dp) {
                Column(Modifier.verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
                    Text(when {
                        required -> model.t("需要更新", "Update required")
                        release != null -> model.t("发现新版本", "Update available")
                        updates.isCurrent -> model.t("已是最新版本", "You're up to date")
                        else -> model.t("检查更新失败", "Couldn't check for updates")
                    }, color = linear.ink, style = MaterialTheme.typography.titleLarge)
                    if (release != null) {
                        Text("${release.version} (${release.build_number})", color = linear.secondary, style = LinearTokens.mono)
                        if (required) Text(model.t("请更新后继续使用。", "Update to continue using PaiCo."), color = linear.ink)
                        if (release.release_notes.isNotBlank()) {
                            Text(release.release_notes, Modifier.heightIn(max = 200.dp).verticalScroll(rememberScrollState()),
                                color = linear.ink, style = MaterialTheme.typography.bodyMedium)
                        }
                    }
                    if (issue != null) Text(when (issue) {
                        UpdateIssue.CheckFailed -> model.t("暂时无法检查更新，请稍后重试。", "Couldn't check for updates. Try again later.")
                        UpdateIssue.DownloadFailed -> model.t("下载失败，请重试。", "Download failed. Try again.")
                        UpdateIssue.Integrity -> model.t("安装包校验失败，已删除损坏文件。", "Verification failed. The damaged file was deleted.")
                        UpdateIssue.Unavailable -> model.t("暂无可用的安装包或更新链接。", "No compatible package or update link is available.")
                        UpdateIssue.OpenFailed -> model.t("无法打开更新，请重试。", "Couldn't open the update. Try again.")
                    }, color = linear.danger, style = MaterialTheme.typography.bodyMedium)
                    if (progress != null) {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            LinearProgressIndicator(progress = { progress / 100f }, Modifier.weight(1f),
                                color = LinearTokens.accent, trackColor = linear.border)
                            Text("$progress%", style = LinearTokens.mono, color = linear.secondary)
                        }
                        LinearSecondaryButton(updates::cancelDownload, Modifier.fillMaxWidth().testTag("cancel-app-update")) {
                            Text(model.t("取消下载", "Cancel download"))
                        }
                    } else {
                        if (release != null) {
                            if (updates.apk != null) {
                                val ready = updates.verifiedFile != null
                                LinearPrimaryButton(onClick = { if (ready) requestInstall() else updates.download() },
                                    modifier = Modifier.fillMaxWidth().testTag("perform-app-update")) {
                                    Text(if (ready) model.t("安装更新", "Install update") else model.t("下载更新", "Download update"))
                                }
                            } else if (release.externalURL != null) {
                                LinearPrimaryButton(onClick = {
                                    runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(release.externalURL))) }
                                        .onFailure { updates.openFailed() }
                                }, modifier = Modifier.fillMaxWidth().testTag("perform-app-update")) {
                                    Text(model.t("前往更新", "Open update"))
                                }
                            } else {
                                LinearPrimaryButton(onClick = { updates.check(retry = true) },
                                    modifier = Modifier.fillMaxWidth(), enabled = !updates.checking) {
                                    Text(if (updates.checking) model.t("检查中…", "Checking…") else model.t("重试", "Retry"))
                                }
                            }
                            if (!required) LinearSecondaryButton(close, Modifier.fillMaxWidth().testTag("dismiss-app-update")) {
                                Text(model.t("稍后", "Later"))
                            }
                        } else {
                            LinearPrimaryButton(close, Modifier.fillMaxWidth().testTag("dismiss-app-update")) {
                                Text(model.t("知道了", "OK"))
                            }
                        }
                    }
                }
            }
        }
    }
}
