package com.paico.mobile

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ensureActive

internal fun formatTokenUsage(value: Long): String {
    if (value < 1_000) return value.toString()
    val millions = value >= 999_950
    val step = if (millions) 100_000L else 100L
    val tenths = value / step + if (value % step >= step / 2) 1 else 0
    return "${tenths / 10}.${tenths % 10}" + if (millions) "M" else "K"
}

internal fun tokenUsageLabel(value: Long) = Modifier.semantics { contentDescription = value.toString() }

internal data class TokenUsage(val total_tokens: Long?, val bots: List<Group>, val nodes: List<Group>) {
    data class Group(val name: String, val total_tokens: Long, val models: List<Model>)
    data class Model(val model: String, val series: String, val total_tokens: Long)
}

@Composable
internal fun TokenUsageEntry(model: AppModel, open: () -> Unit) {
    ProfileUsageGroup {
        val phone = LocalPhoneProfileHome.current
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("usage-entry").clickable(onClick = open)
            .padding(horizontal = 15.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            val ink = linear.secondary
            Canvas(Modifier.size(20.dp)) {
                val u = size.width / 20
                for ((index, y) in listOf(10, 3, 7).withIndex()) {
                    val x = (4 + index * 6) * u
                    drawLine(ink, Offset(x, y * u), Offset(x, 17 * u), 3 * u)
                }
            }
            Text(if (phone) model.t("Token 用量", "Token usage") else model.t("Token 统计", "Token Usage"),
                Modifier.weight(1f), style = if (phone) LinearTokens.body else MaterialTheme.typography.titleSmall, color = linear.ink)
            LinearChevronRight(color = linear.secondary, size = 14.dp)
        }
    }
}

@Composable
internal fun TokenUsageScreen(model: AppModel, back: () -> Unit) {
    BackHandler(onBack = back)
    val t = model::t
    val owner = model.workspace.account?.user_id ?: return
    var days by remember(owner) { mutableIntStateOf(1) }
    var data by remember(owner, days) { mutableStateOf<TokenUsage?>(null) }
    var failed by remember(owner, days) { mutableStateOf(false) }
    LaunchedEffect(owner, days, model.usageRefresh, model.foreground, model.toolNetworkAvailable) {
        if (!model.foreground || !model.toolNetworkAvailable) return@LaunchedEffect
        failed = false
        try {
            val result = recoverMobileRead { model.tokenUsage(days) }
            coroutineContext.ensureActive()
            data = result
        } catch (e: CancellationException) { throw e }
        catch (_: Exception) { failed = data == null }
    }
    Column(Modifier.fillMaxSize().background(ProfileStyle.canvas), horizontalAlignment = Alignment.CenterHorizontally) {
        PageTopBar(model, t("Token 统计", "Token Usage"), back, containerColor = ProfileStyle.canvas)
        Column(Modifier.widthIn(max = 560.dp).fillMaxWidth().verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(18.dp), horizontalAlignment = Alignment.CenterHorizontally) {
            Row(Modifier.fillMaxWidth().background(ProfileStyle.card, RoundedCornerShape(12.dp)).padding(3.dp)) {
                for (n in listOf(1, 7, 30)) {
                    Box(Modifier.weight(1f).heightIn(min = 48.dp).clip(RoundedCornerShape(9.dp))
                        .background(if (days == n) linear.selectionBg else Color.Transparent)
                        .selectable(selected = days == n) { days = n }, contentAlignment = Alignment.Center) {
                        Text(if (n == 1) t("今日", "Today") else t("$n 日", "$n days"), color = linear.ink)
                    }
                }
            }
            val usage = data
            when {
                failed -> Text(t("暂时无法加载", "Usage unavailable"), color = linear.secondary)
                usage == null -> CircularProgressIndicator()
                usage.total_tokens == null -> Text(t("暂无 Token 用量记录", "No token usage reported"), color = linear.secondary)
                else -> {
                    Column(horizontalAlignment = Alignment.CenterHorizontally) {
                        Text(t("总消耗", "Total tokens"), color = linear.secondary)
                        Text(formatTokenUsage(usage.total_tokens), tokenUsageLabel(usage.total_tokens), style = MaterialTheme.typography.headlineLarge,
                            fontWeight = FontWeight.Bold, color = linear.ink)
                    }
                    UsageSection(t("派派", "Pais"), usage.bots)
                    UsageSection(t("工作节点设备", "Execution devices"), usage.nodes)
                }
            }
        }
    }
}

@Composable
private fun UsageSection(title: String, groups: List<TokenUsage.Group>) {
    if (groups.isEmpty()) return
    ProfileCard(title) {
        groups.forEachIndexed { index, group ->
            if (index > 0) ProfileDivider()
            Column(Modifier.padding(15.dp), verticalArrangement = Arrangement.spacedBy(7.dp)) {
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Text(group.name, Modifier.weight(1f), fontWeight = FontWeight.SemiBold, color = linear.ink)
                    Text(formatTokenUsage(group.total_tokens), tokenUsageLabel(group.total_tokens), fontWeight = FontWeight.SemiBold, color = linear.ink)
                }
                for (item in group.models) {
                    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(item.model.ifEmpty { item.series }, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
                        Text(formatTokenUsage(item.total_tokens), tokenUsageLabel(item.total_tokens), style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
                    }
                }
            }
        }
    }
}
