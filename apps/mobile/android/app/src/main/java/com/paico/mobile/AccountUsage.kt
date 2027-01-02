package com.paico.mobile

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import java.text.NumberFormat
import java.util.Locale
import kotlinx.coroutines.*

internal data class UsageAllowance(val used: Long, val limit: Long?) {
    init { require(used >= 0 && (limit == null || limit >= 0)) }
}

internal data class PeriodUsage(val chat: Long, val execution: Long, val models: Map<String, Long>) {
    val total = Math.addExact(chat, execution)
    init {
        require(chat >= 0 && execution >= 0)
        require(models.all { (name, count) -> name.isNotBlank() && count >= 0 })
        require(models.values.fold(0L, Math::addExact) == total)
    }
}

// One per account, login, revision and period. Switching tabs leaves pending reads alive.
internal class UsageRead<T> {
    var result by mutableStateOf<Result<T?>?>(null)
        private set
    private var job: Job? = null
    private var confirmed: Long? = null

    fun pause() {
        job?.cancel()
        job = null
    }

    fun load(scope: CoroutineScope, canRead: () -> Boolean, revision: Long = 0, read: suspend () -> T?) {
        if (confirmed == revision || job != null || !scope.isActive || !canRead()) return
        job = scope.launch(start = CoroutineStart.UNDISPATCHED) {
            try {
                val value = recoverMobileRead {
                    if (!canRead()) throw CancellationException()
                    read()
                }
                ensureActive()
                if (canRead()) {
                    confirmed = revision
                    result = Result.success(value)
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (canRead() && result == null) result = Result.failure(e)
            }
        }
    }
}

// Owned by the login, not the settings screen. Publish revocation even while off screen.
internal class AccountUsageStore(private val parent: CoroutineScope) {
    class Session(val owner: HostAccount, val revision: Long, val scope: CoroutineScope) {
        val summary = UsageRead<UsageAllowance>()
        val periods = listOf(1, 7, 30).associateWith { UsageRead<PeriodUsage>() }
    }

    var session by mutableStateOf<Session?>(null)
        private set

    fun update(owner: HostAccount?, revision: Long = 0) {
        if (session?.owner == owner && session?.revision == revision) return
        session?.scope?.cancel()
        session = owner?.let { Session(it, revision, CoroutineScope(parent.coroutineContext + Job(parent.coroutineContext[Job]))) }
    }
}

@Composable
internal fun AccountUsageCard(
    model: AppModel, store: AccountUsageStore, canRead: () -> Boolean,
    allowance: suspend () -> UsageAllowance?, usage: suspend (Int) -> PeriodUsage?
) {
    val session = store.session ?: return
    key(session.owner) {
        val en = model.display.english()
        val numbers = remember(en) { NumberFormat.getIntegerInstance(if (en) Locale.US else Locale.CHINA) }
        var days by remember { mutableStateOf<Int?>(null) }
        val selected = days
        val title = model.t("Token 用量", "Token usage")
        val live = canRead()
        with(session) {
            val detail = periods[selected]
            val active = live && model.foreground && model.toolNetworkAvailable
            val revision = model.usageRefresh
            DisposableEffect(session, active, revision) {
                if (active) summary.load(scope, canRead, revision, allowance)
                onDispose { summary.pause() }
            }
            DisposableEffect(session, active, revision, selected != null) {
                onDispose { periods.values.forEach { it.pause() } }
            }
            LaunchedEffect(detail, active, revision) {
                if (active && selected != null) detail?.load(scope, canRead, revision) { usage(selected) }
            }
            val value = summary.result?.getOrNull()
            fun caption(exact: Boolean = false) = if (value == null) status(model, summary.result, live) else {
                val used = if (exact) numbers.format(value.used) else formatTokenUsage(value.used)
                model.t("累计已用 $used", "All-time used $used") +
                    (value.limit?.let { model.t(" / 额度 ", " / Limit ") + numbers.format(it) } ?: "")
            }
            val phone = LocalPhoneProfileHome.current
            ProfileUsageGroup {
                Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("account-usage").clickable(role = Role.Button) { days = 1 }
                    .padding(horizontal = 15.dp, vertical = if (phone) 6.dp else 12.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    val ink = linear.secondary
                    Canvas(Modifier.size(20.dp)) {
                        val u = size.width / 20
                        listOf(11, 4, 8).forEachIndexed { i, y ->
                            val x = (4 + 6 * i) * u
                            drawLine(ink, Offset(x, y * u), Offset(x, 16 * u), 2.5f * u, StrokeCap.Round)
                        }
                    }
                    if (phone) {
                        Text(title, Modifier.weight(1f), style = LinearTokens.body, color = linear.ink)
                    } else Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(title, style = MaterialTheme.typography.titleSmall, color = linear.ink)
                        BoxWithConstraints {
                            // Reserve a typical summary even when the content is a short status.
                            val style = MaterialTheme.typography.bodySmall
                            val template = model.t("累计已用 # / 额度 #,###,###", "All-time used # / Limit #,###,###")
                            val lines = rememberTextMeasurer().measure(template, style, constraints = constraints).lineCount
                            Text(caption(), Modifier.semantics { contentDescription = caption(true) }, style = style, color = linear.secondary, minLines = lines)
                        }
                    }
                    LinearChevronRight(color = linear.secondary, size = 14.dp)
                }
            }
            if (selected != null && detail != null) {
                UsageSheet(model, title, selected, detail.result, live, summary = {
                    if (phone) Text(caption(), Modifier.semantics { contentDescription = caption(true) },
                        style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
                }) { days = it }
            }
        }
    }
}

private fun status(model: AppModel, result: Result<*>?, live: Boolean) = when {
    result?.isFailure == true -> model.t("用量暂时不可用", "Usage unavailable")
    result != null -> model.t("暂无用量记录", "No usage recorded")
    !live -> model.t("等待连接…", "Waiting for connection…")
    else -> model.t("加载中…", "Loading…")
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun UsageSheet(
    model: AppModel, title: String, days: Int,
    result: Result<PeriodUsage?>?, live: Boolean, summary: @Composable () -> Unit, select: (Int?) -> Unit
) {
    val t = model::t
    ModalBottomSheet(onDismissRequest = { select(null) }, containerColor = linear.floating,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)) {
        LinearSheetTopBar(model, title, "account-usage-sheet") { select(null) }
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(18.dp)) {
            summary()
            Row(Modifier.fillMaxWidth().selectableGroup().background(linear.panel, RoundedCornerShape(12.dp)).padding(3.dp)) {
                for (n in listOf(1, 7, 30)) {
                    Box(Modifier.weight(1f).heightIn(min = 48.dp).clip(RoundedCornerShape(9.dp))
                        .background(if (days == n) linear.selectionBg else Color.Transparent)
                        .selectable(selected = days == n, role = Role.Tab) { select(n) }, contentAlignment = Alignment.Center) {
                        Text(if (n == 1) t("今日", "Today") else t("近 $n 天", "Last $n days"),
                            color = linear.ink, style = MaterialTheme.typography.bodyMedium)
                    }
                }
            }
            val data = result?.getOrNull()
            if (data == null) Text(status(model, result, live), color = linear.secondary)
            else {
                Column {
                    Text(t("周期总量", "Period total"), color = linear.secondary)
                    Text(formatTokenUsage(data.total), tokenUsageLabel(data.total), style = MaterialTheme.typography.headlineLarge,
                        fontWeight = FontWeight.Bold, color = linear.ink)
                }
                Column {
                    UsageLine(t("对话", "Chat"), data.chat)
                    HorizontalDivider(color = ProfileStyle.separator)
                    UsageLine(t("执行", "Execution"), data.execution)
                }
                if (data.models.isNotEmpty()) Column {
                    Text(t("按模型", "By model"), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                    data.models.entries.forEachIndexed { index, (name, count) ->
                        if (index > 0) HorizontalDivider(color = ProfileStyle.separator)
                        UsageLine(name, count)
                    }
                }
            }
        }
    }
}

@Composable
private fun UsageLine(label: String, value: Long) {
    FlowRow(Modifier.fillMaxWidth().padding(vertical = 12.dp),
        horizontalArrangement = Arrangement.SpaceBetween) {
        Text(label, Modifier.padding(end = 12.dp), color = linear.ink)
        Text(formatTokenUsage(value), tokenUsageLabel(value), color = linear.ink, fontWeight = FontWeight.Medium)
    }
}
