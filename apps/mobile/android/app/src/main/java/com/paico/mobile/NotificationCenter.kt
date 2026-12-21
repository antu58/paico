@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.paico.mobile

import android.graphics.PixelFormat
import android.view.Gravity
import android.view.WindowManager.LayoutParams
import androidx.activity.ComponentActivity
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.MutableTransitionState
import androidx.compose.animation.core.rememberTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.ComposeView
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.setViewTreeLifecycleOwner
import androidx.savedstate.setViewTreeSavedStateRegistryOwner
import com.google.gson.JsonObject
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import kotlinx.coroutines.delay

data class UserNotification(
    val id: String, val kind: String, val title: String, val titleEn: String,
    val message: String, val messageEn: String, val errorCode: String,
    val resourceType: String, val resourceId: String, val resourceName: String,
    val retryAction: String, val retryPayload: JsonObject, val status: String, val attempts: Int,
    val createdAt: String, val updatedAt: String, val resolvedAt: String
) {
    val canRetry get() = retryAction.isNotBlank()
    fun title(english: Boolean) = if (english) titleEn.ifBlank { title } else title.ifBlank { titleEn }
    fun message(english: Boolean): String {
        val text = if (english) messageEn.ifBlank { message } else message.ifBlank { messageEn }
        return if (kind == "transfer.failed") transferFailureMessage(text, english) else text
    }
    companion object {
        fun from(row: JsonObject) = UserNotification(
            row.str("id"), row.str("kind"), row.str("title"), row.str("title_en"),
            row.str("message"), row.str("message_en"), row.str("error_code"), row.str("resource_type"),
            row.str("resource_id"), row.str("resource_name"), row.str("retry_action"),
            row.obj("retry_payload") ?: JsonObject(), row.str("status"), row.str("attempts").toIntOrNull() ?: 0,
            row.str("created_at"), row.str("updated_at"), row.str("resolved_at")
        )
    }
}

internal data class ToastNotice(val id: String, val title: String, val titleEn: String, val message: String, val messageEn: String,
                                val durationMillis: Long = 3300L, val isError: Boolean = false, val isInfo: Boolean = false,
                                val isCopy: Boolean = false) {
    fun title(english: Boolean) = if (english) titleEn.ifBlank { title } else title.ifBlank { titleEn }
    fun message(english: Boolean) = if (english) messageEn.ifBlank { message } else message.ifBlank { messageEn }
}

internal data class NotificationCenterState(
    val pending: List<UserNotification> = emptyList(),
    val toasts: List<ToastNotice> = emptyList(),
    val terminalIds: Set<String> = emptySet(),
    val completedTransferIds: Set<String> = emptySet()
) {
    val hasPending get() = pending.isNotEmpty()
    fun snapshot(rows: List<UserNotification>) = copy(
        pending = rows.filter { it.status == "pending" && it.id !in terminalIds }.sortedByDescending { it.updatedAt }
    )
    fun update(row: UserNotification): NotificationCenterState {
        if (row.id in terminalIds) return this
        val prior = pending.find { it.id == row.id }
        if (prior != null && runCatching { Instant.parse(prior.updatedAt) > Instant.parse(row.updatedAt) }
                .getOrDefault(prior.updatedAt > row.updatedAt)) return this
        return copy(terminalIds = if (row.status == "pending") terminalIds else terminalIds + row.id)
            .snapshot(pending.filterNot { it.id == row.id } + row)
    }
    fun event(event: WorkspaceEvent): NotificationCenterState {
        val payload = event.payload
        return when (event.type) {
            "notification.created", "notification.updated" -> {
                val row = UserNotification.from(payload)
                if (row.id.isBlank()) this else update(row)
            }
            "toast" -> {
                val transferId = if (payload.str("kind") == "transfer.completed")
                    payload.str("resource_id").ifBlank { event.resourceId } else ""
                val duplicate = transferId.isNotBlank() && transferId in completedTransferIds
                val failed = payload.str("kind").endsWith(".failed")
                val notice = ToastNotice(
                    event.id, payload.str("title"), payload.str("title_en"), payload.str("message"), payload.str("message_en"),
                    payload.str("duration_ms").toLongOrNull()?.takeIf { it > 0 } ?: if (failed) 4800L else 3300L,
                    isError = failed, isInfo = payload.str("kind") == "local.info"
                )
                copy(
                    pending = pending.filterNot { it.id == payload.str("resolved_notification_id") },
                    terminalIds = terminalIds + listOf(payload.str("resolved_notification_id")).filter(String::isNotBlank),
                    completedTransferIds = if (transferId.isBlank()) completedTransferIds else completedTransferIds + transferId,
                ).let { if (duplicate) it else it.showToast(notice) }
            }
            else -> this
        }
    }
    fun showToast(notice: ToastNotice): NotificationCenterState {
        if (toasts.any { it.id == notice.id }) return this
        if (notice.isCopy) return copy(toasts = listOf(notice) + toasts.filterNot { it.isCopy })
        if (notice.id.startsWith("local:")) {
            val repeated = toasts.indexOfFirst { it.id.startsWith("local:") && it.copy(id = notice.id) == notice }
            if (repeated >= 0) return copy(toasts = toasts.toMutableList().apply { set(repeated, notice) })
        }
        return copy(toasts = toasts.take(3) + notice)
    }
    fun consumeToast(id: String) = copy(toasts = toasts.filterNot { it.id == id })
}

@Composable
internal fun NotificationBell(model: AppModel, compact: Boolean = false) {
    val color = linear.secondary
    IconButton(
        onClick = { model.notificationOpen = true },
        modifier = Modifier.size(48.dp).testTag("notification-bell")
            .semantics { contentDescription = model.t("通知", "Notifications") }
    ) {
        Box(contentAlignment = Alignment.Center) {
            Canvas(Modifier.size(if (compact) 18.dp else 19.dp)) {
                val s = size.width / 24f
                val path = Path().apply {
                    moveTo(5 * s, 17 * s); lineTo(7 * s, 14 * s); lineTo(7 * s, 9 * s)
                    cubicTo(7 * s, 2.5f * s, 17 * s, 2.5f * s, 17 * s, 9 * s)
                    lineTo(17 * s, 14 * s); lineTo(19 * s, 17 * s); close()
                }
                drawPath(path, color, style = Stroke(1.65f * s, join = StrokeJoin.Round, cap = StrokeCap.Round))
                drawLine(color, Offset(10 * s, 20.2f * s), Offset(14 * s, 20.2f * s), 1.65f * s, StrokeCap.Round)
            }
            if (model.notificationCenter.hasPending || model.appUpdate != null) {
                Box(
                    Modifier.align(Alignment.TopEnd).offset(x = 2.dp, y = (-2).dp)
                        .size(7.dp).clip(CircleShape)
                        .background(linear.unreadDot)
                        .border(1.dp, if (compact) linear.navigation else linear.canvas, CircleShape)
                        .testTag("notification-pending-dot")
                )
            }
        }
    }
}

@Composable
internal fun NotificationSheet(model: AppModel) {
    ModalBottomSheet(
        onDismissRequest = { model.notificationOpen = false },
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = linear.floating,
        tonalElevation = 0.dp,
        dragHandle = { BottomSheetDefaults.DragHandle() }
    ) {
        ToastDialogHost()
        LinearSheetTopBar(model, model.t("通知", "Notifications"), "notification-top-bar") {
            model.notificationOpen = false
        }
        Column(
            Modifier.fillMaxWidth().heightIn(max = 540.dp).padding(horizontal = 16.dp)
                .testTag("notification-center"),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            ErrorBanner(model)
            val rows = model.notificationCenter.pending
            val update = model.appUpdate
            if (rows.isEmpty() && update == null) EmptyState(model.t("暂无待处理通知", "No pending notifications"), Modifier.height(130.dp))
            else LazyColumn(
                Modifier.heightIn(max = 430.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
                contentPadding = PaddingValues(bottom = 18.dp)
            ) {
                if (update != null) item { UpdateCard(model) }
                items(rows, key = { it.id }) { row ->
                    Surface(
                        shape = LinearTokens.md, border = linearBorder, color = linear.panel, tonalElevation = 0.dp,
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Column(Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text(row.title(model.display.english()), style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold), color = linear.ink)
                            Text(row.message(model.display.english()), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                            val time = runCatching {
                                DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm")
                                    .withZone(ZoneId.systemDefault()).format(Instant.parse(row.updatedAt))
                            }.getOrDefault(row.updatedAt)
                            Text(time, style = MaterialTheme.typography.labelSmall, color = linear.weak)
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.End)) {
                                LinearTextButton(
                                    onClick = { model.dismissNotification(row.id) }, enabled = !model.busy,
                                    modifier = Modifier.testTag("notification-dismiss-${row.id}")
                                ) { Text(model.t("忽略", "Dismiss")) }
                                if (row.canRetry) LinearSecondaryButton(
                                    onClick = { model.retryNotification(row.id) },
                                    enabled = !model.busy && row.id !in model.retryingNotifications,
                                    modifier = Modifier.height(48.dp).testTag("notification-retry-${row.id}"),
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp)
                                ) { Text(model.t("重试", "Retry"), style = MaterialTheme.typography.labelMedium) }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun UpdateCard(model: AppModel, modifier: Modifier = Modifier) {
    val update = model.appUpdate
    val required = model.updateRequired
    Column(modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (required) Text(model.t("当前版本过旧，请先更新", "Update required to continue"),
            style = MaterialTheme.typography.titleLarge, color = linear.ink)
        if (update != null) {
            Text(update.title(model.display.english()), style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold, color = linear.ink)
            if (update.notes.isNotBlank()) Text(update.notes, style = MaterialTheme.typography.bodySmall,
                maxLines = 3, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis, color = linear.secondary)
            Row(Modifier.fillMaxWidth(), horizontalArrangement = if (required) Arrangement.Start else Arrangement.End) {
                if (!required) LinearTextButton(onClick = model::dismissUpdate) { Text(model.t("忽略", "Dismiss")) }
                update.updateURL(model.gateway, required)?.let { url ->
                    LinearSecondaryButton(onClick = { model.openUpdate(url) }, modifier = Modifier.height(48.dp)) {
                        Text(model.t("前往更新", "Update"))
                    }
                }
            }
        }
        if (required) model.gateway.downloadPage?.let { page ->
            LinearTextButton(onClick = { model.openUpdate(page) }) { Text(model.t("打开官网下载页", "Open download page")) }
        }
    }
}

private val toastShadowPadding = 12.dp
// Only controls that need to stay clear of the floating toast observe its measured height.
internal val LocalToastHeight = staticCompositionLocalOf<State<Dp>> { mutableStateOf(0.dp) }

// Dialogs and bottom sheets create new Android windows. Reattach a visible
// toast above a newly opened window, without restarting its lifetime.
private val LocalDialogOpened = staticCompositionLocalOf<() -> Unit> { {} }

@Composable
internal fun ToastDialogHost() {
    val opened = LocalDialogOpened.current
    LaunchedEffect(Unit) { opened() }
}

@Composable
internal fun NotificationToastHost(activity: ComponentActivity, model: AppModel, content: @Composable () -> Unit) {
    var generation by remember { mutableIntStateOf(0) }
    val opened = remember { { generation += 1 } }
    val height = remember { mutableStateOf(0.dp) }
    CompositionLocalProvider(LocalDialogOpened provides opened, LocalToastHeight provides height, content = content)
    val parent = rememberCompositionContext()
    // The shadow extends outside the card. Only the card edge counts toward the 12dp gap.
    val top = with(LocalDensity.current) {
        (navigationBarHeight + 12.dp).roundToPx() - toastShadowPadding.roundToPx()
    }
    val toast = model.notificationCenter.toasts.firstOrNull()
    LaunchedEffect(toast?.id) {
        if (toast != null) { delay(toast.durationMillis); model.consumeToast(toast.id) }
    }
    val transition = remember { MutableTransitionState<ToastNotice?>(null) }
    transition.targetState = toast
    if (toast == null && transition.currentState == null) return
    // A separate Android window would otherwise consume taps even through transparent padding.
    val passThrough = (toast ?: transition.currentState)?.isCopy == true
    DisposableEffect(activity, generation, top, passThrough) {
        val view = ComposeView(activity).apply {
            setViewTreeLifecycleOwner(activity)
            setViewTreeSavedStateRegistryOwner(activity)
            setParentCompositionContext(parent)
            setContent { NotificationToast(model, transition) { height.value = it } }
        }
        val params = LayoutParams(
            LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT, LayoutParams.TYPE_APPLICATION,
            LayoutParams.FLAG_NOT_FOCUSABLE or LayoutParams.FLAG_NOT_TOUCH_MODAL, PixelFormat.TRANSLUCENT
        ).apply {
            if (passThrough) flags = flags or LayoutParams.FLAG_NOT_TOUCHABLE
            gravity = Gravity.TOP or Gravity.CENTER_HORIZONTAL
            setFitInsetsTypes(android.view.WindowInsets.Type.systemBars() or android.view.WindowInsets.Type.displayCutout())
            y = top
        }
        activity.windowManager.addView(view, params)
        onDispose {
            activity.windowManager.removeViewImmediate(view)
            height.value = 0.dp
        }
    }
}

@Composable
private fun NotificationToast(model: AppModel, state: MutableTransitionState<ToastNotice?>, onHeight: (Dp) -> Unit) {
    val density = LocalDensity.current
    rememberTransition(state, label = "Notification toast").AnimatedContent(
        contentAlignment = Alignment.TopCenter,
        transitionSpec = {
            (fadeIn(tween(160)) togetherWith fadeOut(tween(160))).using(null)
        }
    ) { notice ->
        if (notice != null) Surface(
            Modifier.padding(horizontal = 16.dp, vertical = toastShadowPadding).widthIn(max = 420.dp)
                .onSizeChanged { onHeight(with(density) { it.height.toDp() }) }
                .semantics { liveRegion = if (notice.isError) LiveRegionMode.Assertive else LiveRegionMode.Polite }
                .testTag("notification-toast"),
            shape = LinearTokens.floating,
            color = linear.floating,
            border = linearFloatingBorder,
            shadowElevation = if (linear.dark) 12.dp else 8.dp,
            tonalElevation = 0.dp
        ) {
            Row(
                Modifier.heightIn(min = 48.dp).padding(start = 13.dp, end = if (notice.isCopy) 13.dp else 4.dp),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                val tint = when {
                    notice.isError -> linear.danger
                    notice.isInfo -> linear.link
                    else -> linear.success
                }
                Canvas(Modifier.size(17.dp)) {
                    val stroke = 1.5.dp.toPx()
                    val unit = size.width / 17
                    fun line(x: Float, y: Float, toX: Float, toY: Float) =
                        drawLine(tint, Offset(x * unit, y * unit), Offset(toX * unit, toY * unit), stroke, StrokeCap.Round)
                    drawCircle(tint, radius = (size.width - stroke) / 2, style = Stroke(stroke))
                    if (notice.isError) {
                        line(8.5f, 4.5f, 8.5f, 8.8f)
                        drawCircle(tint, stroke / 2, Offset(8.5f * unit, 11.8f * unit))
                    } else if (notice.isInfo) {
                        drawCircle(tint, stroke / 2, Offset(8.5f * unit, 5f * unit))
                        line(8.5f, 8f, 8.5f, 12f)
                    } else {
                        line(5f, 8.5f, 7.4f, 10.8f)
                        line(7.4f, 10.8f, 12f, 6.3f)
                    }
                }
                Column(Modifier.weight(1f, fill = false)) {
                    Text(notice.title(model.display.english()), style = MaterialTheme.typography.titleSmall, color = linear.ink)
                    val message = notice.message(model.display.english())
                    if (message.isNotBlank() && message != notice.title(model.display.english())) {
                        Text(message, style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                    }
                }
                if (!notice.isCopy) LinearIconAction("×", model.t("关闭提示", "Dismiss toast"), onClick = { model.consumeToast(notice.id) })
            }
        }
    }
}
