package com.paico.mobile

import android.app.DownloadManager
import android.content.Intent
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun UpdatesEntry(model: AppModel, open: () -> Unit) {
    Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).clickable(onClick = open)
        .testTag("settings-updates").padding(horizontal = 15.dp), verticalAlignment = Alignment.CenterVertically) {
        val tint = linear.secondary
        Canvas(Modifier.size(20.dp)) {
            val u = size.width / 20
            drawCircle(tint, 8*u, style = Stroke(1.5f*u))
            drawLine(tint, Offset(10*u, 6*u), Offset(10*u, 14*u), 1.5f*u, StrokeCap.Round)
            for (x in listOf(7, 13)) drawLine(tint, Offset(x*u, 11*u), Offset(10*u, 14*u), 1.5f*u, StrokeCap.Round)
        }
        Text(model.t("更新", "Updates"), Modifier.weight(1f).padding(start = 12.dp),
            color = linear.ink, style = MaterialTheme.typography.bodyMedium)
        LinearChevronRight(color = linear.secondary, size = 14.dp)
    }
}

@Composable
internal fun UpdatesScreen(model: AppModel, back: () -> Unit) {
    BackHandler(onBack = back)
    val t = model::t
    val busy = model.apkDownload.busy || model.openingUpdate
    val checking = model.updateCheck == UpdateCheck.Checking
    val failed = model.updateCheck == UpdateCheck.Failed
    Column(Modifier.fillMaxSize().background(ProfileStyle.canvas), horizontalAlignment = Alignment.CenterHorizontally) {
        PageTopBar(model, t("更新", "Updates"), back, containerColor = ProfileStyle.canvas)
        Column(Modifier.widthIn(max = 560.dp).fillMaxWidth().verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp)) {
            ProfileCard {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(t("当前版本", "Current version"), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                    Text("${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})",
                        color = linear.ink, style = MaterialTheme.typography.titleLarge)
                    if (checking) LinearProgressBar()
                    if (model.updateCheck == UpdateCheck.Current) Text(t("已是最新版本", "Up to date"), color = linear.secondary)
                    if (failed) Text(if (model.appUpdate == null) t("检查更新失败", "Could not check for updates")
                        else t("部分通道检查失败", "Some channels could not be checked"), color = linear.danger)
                    LinearSecondaryButton({ model.checkUpdate(manual = true) }, Modifier.fillMaxWidth().testTag("updates-check"),
                        enabled = !busy && !checking) {
                        Text(when {
                            checking -> t("正在检查更新…", "Checking for updates…")
                            failed -> t("重试", "Retry")
                            else -> t("检查更新", "Check for updates")
                        })
                    }
                    if (failed && model.appUpdate == null) UpdateWebsite(model)
                }
                ProfileDivider()
                Row(Modifier.padding(horizontal = 15.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    val label = t("接收 Beta 版更新", "Receive Beta Updates")
                    Text(label, Modifier.weight(1f), color = linear.ink, style = MaterialTheme.typography.bodyMedium)
                    LinearSwitch(model.betaUpdates, model::changeBetaUpdates, Modifier.size(48.dp)
                        .semantics { contentDescription = label }, enabled = !busy)
                }
            }
            if (model.appUpdate != null) ProfileCard { UpdateCard(model, expanded = true) }
        }
    }
}

@Composable
internal fun UpdateCard(model: AppModel, modifier: Modifier = Modifier, expanded: Boolean = false) {
    val update = model.appUpdate
    val required = model.updateRequired
    val download = model.apkDownload
    val t = model::t
    val ready = !model.openingUpdate && !download.busy && model.updateCheck != UpdateCheck.Checking
    Column(modifier.fillMaxWidth().padding(if (expanded) 16.dp else 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (required) Text(t("当前版本过旧，请先更新", "Update required to continue"),
            style = MaterialTheme.typography.titleLarge, color = linear.ink)
        if (update != null) {
            Text(update.title(model.display.english()), style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold, color = linear.ink)
            if (update.notes.isNotBlank()) Text(update.notes, style = MaterialTheme.typography.bodyMedium,
                maxLines = if (expanded || required) Int.MAX_VALUE else 3, overflow = TextOverflow.Ellipsis, color = linear.secondary)
            if (download.failed) Text(t("下载或验证失败", "Download or verification failed"), color = linear.danger)
            if (model.linkFailed) Text(t("无法打开更新链接", "Could not open the update link"), color = linear.danger)
            when {
                download.progress != null -> {
                    val p = download.progress
                    Text(if (p == 100) t("正在验证更新…", "Verifying update…") else t("正在下载 $p%", "Downloading $p%"),
                        color = linear.secondary)
                    LinearProgressIndicator(progress = { p / 100f }, modifier = Modifier.fillMaxWidth(),
                        color = LinearTokens.accent, trackColor = linear.border)
                }
                download.saved != null -> {
                    val context = LocalContext.current
                    Text(t("已保存到 ${download.saved}", "Saved to ${download.saved}"), color = linear.secondary)
                    LinearSecondaryButton({
                        runCatching { context.startActivity(Intent(DownloadManager.ACTION_VIEW_DOWNLOADS)) }
                            .onFailure { model.linkFailed = true }
                    }) { Text(t("打开下载列表", "Open downloads")) }
                }
                update.apk != null -> LinearPrimaryButton({ model.downloadApk(update) },
                    Modifier.fillMaxWidth().heightIn(min = 48.dp), enabled = ready) {
                    Text(if (download.failed) t("重试下载", "Retry download") else t("下载更新", "Download update"))
                }
                update.updateURL(model.gateway, required) != null -> LinearSecondaryButton(
                    { model.openUpdate(update, website = false) }, enabled = ready) {
                    Text(if (model.linkFailed) t("重试", "Retry") else t("前往更新", "Update"))
                }
            }
            if (!required && !expanded && !download.busy)
                LinearTextButton(onClick = model::dismissUpdate, enabled = ready) { Text(t("忽略", "Dismiss")) }
        }
        if (required || download.failed || model.linkFailed) UpdateWebsite(model)
    }
}

@Composable
private fun UpdateWebsite(model: AppModel) {
    val update = model.appUpdate
    if (model.gateway.downloadPage != null)
        LinearTextButton({ model.openUpdate(update, website = true) }, enabled = !model.openingUpdate && !model.apkDownload.busy) {
            Text(model.t("打开官网下载页", "Open download page"))
        }
}
