@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.skiff.mobile

import androidx.compose.animation.AnimatedContent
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
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.google.gson.JsonObject
import kotlinx.coroutines.delay
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

data class UserNotification(
    val id: String, val kind: String, val title: String, val titleEn: String,
    val message: String, val messageEn: String, val errorCode: String,
    val resourceType: String, val resourceId: String, val resourceName: String,
    val retryAction: String, val retryPayload: JsonObject, val status: String, val attempts: Int,
    val createdAt: String, val updatedAt: String, val resolvedAt: String
) {
    val canRetry get() = retryAction.isNotBlank()
    fun title(english: Boolean) = if (english) titleEn.ifBlank { title } else title.ifBlank { titleEn }
    fun message(english: Boolean) = if (english) messageEn.ifBlank { message } else message.ifBlank { messageEn }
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
                                val durationMillis: Long = 2800L) {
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
                copy(
                    pending = pending.filterNot { it.id == payload.str("resolved_notification_id") },
                    terminalIds = terminalIds + listOf(payload.str("resolved_notification_id")).filter(String::isNotBlank),
                    completedTransferIds = if (transferId.isBlank()) completedTransferIds else completedTransferIds + transferId,
                    toasts = if (duplicate) toasts else toasts + ToastNotice(
                        event.id, payload.str("title"), payload.str("title_en"), payload.str("message"), payload.str("message_en"),
                        payload.str("duration_ms").toLongOrNull()?.takeIf { it > 0 } ?: 2800L
                    )
                )
            }
            else -> this
        }
    }
    fun consumeToast(id: String) = copy(toasts = toasts.filterNot { it.id == id })
}

@Composable
internal fun NotificationBell(model: AppModel, compact: Boolean = false) {
    val color = linear.secondary
    Box(
        Modifier.size(if (compact) 36.dp else 38.dp)
            .clip(LinearTokens.md)
            .testTag("notification-bell")
            .clickable(role = Role.Button) { model.notificationOpen = true }
            .semantics { contentDescription = model.t("通知", "Notifications") },
        contentAlignment = Alignment.Center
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
            if (model.notificationCenter.hasPending) {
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
        shape = RoundedCornerShape(topStart = 16.dp, topEnd = 16.dp)
    ) {
        Column(
            Modifier.fillMaxWidth().heightIn(max = 540.dp).padding(horizontal = 16.dp)
                .testTag("notification-center"),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text(model.t("通知", "Notifications"), style = MaterialTheme.typography.titleLarge)
            ErrorBanner(model)
            if (model.notificationCenter.toasts.isNotEmpty()) NotificationToast(model, Modifier.align(Alignment.CenterHorizontally))
            val rows = model.notificationCenter.pending
            if (rows.isEmpty()) EmptyState(model.t("暂无待处理通知", "No pending notifications"), Modifier.height(130.dp))
            else LazyColumn(
                Modifier.heightIn(max = 430.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
                contentPadding = PaddingValues(bottom = 18.dp)
            ) {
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
                                    modifier = Modifier.height(36.dp).testTag("notification-retry-${row.id}"),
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
internal fun NotificationToast(model: AppModel, modifier: Modifier = Modifier) {
    val toast = model.notificationCenter.toasts.firstOrNull()
    LaunchedEffect(toast?.id) {
        if (toast != null) { delay(toast.durationMillis); model.consumeToast(toast.id) }
    }
    AnimatedContent(
        targetState = toast, modifier = modifier,
        transitionSpec = { fadeIn(tween(160)) togetherWith fadeOut(tween(180)) },
        label = "Notification toast"
    ) { notice ->
        if (notice != null) Surface(
            Modifier.padding(12.dp).widthIn(max = 420.dp).testTag("notification-toast"),
            shape = LinearTokens.floating,
            color = linear.floating,
            border = linearFloatingBorder,
            shadowElevation = if (linear.dark) 12.dp else 8.dp,
            tonalElevation = 0.dp
        ) {
            Row(
                Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text("✓", color = linear.success, style = MaterialTheme.typography.titleMedium)
                Column(Modifier.weight(1f, fill = false)) {
                    Text(notice.title(model.display.english()), style = MaterialTheme.typography.titleSmall, color = linear.ink)
                    val message = notice.message(model.display.english())
                    if (message.isNotBlank() && message != notice.title(model.display.english())) {
                        Text(message, style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                    }
                }
            }
        }
    }
}
