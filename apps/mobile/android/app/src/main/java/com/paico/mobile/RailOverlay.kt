package com.paico.mobile

import android.os.Build
import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.ui.draw.clip
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.*
import androidx.compose.ui.graphics.layer.drawLayer
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import kotlin.math.roundToInt

internal val RailDetailInset = 48.dp

// Mask the blurred layer, leaving the right side of the live workspace untouched.
@Composable
internal fun Modifier.railBackdrop(menu: Page?, detail: Boolean): Modifier {
    if (menu == null) return this
    val background = linear.canvas
    val layer = if (Build.VERSION.SDK_INT >= 31) rememberGraphicsLayer() else null
    val paint = remember { Paint() }
    return clearAndSetSemantics {}.focusProperties { canFocus = false }.drawWithContent {
        if (!detail || layer == null) drawContent()
        if (layer != null) {
            layer.record { this@drawWithContent.drawContent() }
            layer.renderEffect = BlurEffect(16.dp.toPx(), 16.dp.toPx(), TileMode.Clamp)
        }
        if (detail) {
            if (layer != null) drawLayer(layer)
            drawRect(background.copy(alpha = if (layer != null) .82f else .97f))
        } else {
            val width = maxOf(360.dp.toPx(), size.width * .42f)
            drawContext.canvas.saveLayer(Rect(0f, 0f, width, size.height), paint)
            if (layer != null) drawLayer(layer)
            drawRect(background.copy(alpha = if (layer != null) .80f else .98f))
            drawRect(Brush.horizontalGradient(0f to Color.Black, .58f to Color.Black, 1f to Color.Transparent,
                endX = width), blendMode = BlendMode.DstIn)
            drawContext.canvas.restore()
        }
    }
}

@Composable
internal fun RailAvatar(model: AppModel) {
    UserAvatar(model, size = 34.dp, fallbackInitial = model.workspaceAccount?.email?.firstOrNull()?.uppercase(),
        tagPrefix = "tablet-rail-avatar", modifier = Modifier.size(48.dp).testTag("tablet-user-menu-trigger")
            .clickable(role = Role.Button) { model.railMenu = Page.Me }
            .semantics { contentDescription = pageTitle(model, Page.Me) }.padding(7.dp))
}

@Composable
internal fun RailOverlay(model: AppModel, menu: Page, entry: String?, pane: PaddingValues, fold: WorkspaceFold?, select: (String?) -> Unit) {
    val news = menu == Page.Notifications
    val pending = model.notificationCenter.pending
    val update = model.appUpdate
    val notice = pending.firstOrNull { it.id == entry }
    val detail = entry != null
    var signOut by remember { mutableStateOf(false) }
    fun close() {
        model.railMenu = null
        // A delivery while covered must stay unread until the conversation is visible again.
        val id = model.viewedConversation
        if (model.page == Page.Bots && id.isNotBlank() && model.book.sessions.any { it.id == id && it.unread })
            model.viewConversation(id)
    }
    BackHandler(onBack = ::close)
    LaunchedEffect(entry, pending, update) {
        if (news && detail && notice == null && !(entry == "update" && update != null)) select(null)
    }
    val focus = remember { FocusRequester() }
    LaunchedEffect(menu, detail) { focus.requestFocus() }
    Box(Modifier.fillMaxSize().onPreviewKeyEvent {
        if (it.key == Key.Escape && it.type == KeyEventType.KeyDown) { close(); true } else false
    }) {
        Box(Modifier.fillMaxSize().testTag("rail-overlay-blank")
            .pointerInput(detail) { detectTapGestures { if (!detail) close() } })
        BoxWithConstraints(Modifier.fillMaxSize().safeDrawingPadding().then(if (fold == null) Modifier.padding(pane) else Modifier)) {
            val menuWidth = minOf((maxWidth * .26f).coerceIn(178.dp, 272.dp), (fold?.start ?: maxWidth) - RailWidth - 32.dp)
            val detailStart = fold?.let { it.end + 8.dp } ?: (RailDetailInset + menuWidth + 16.dp)
            val left by animateFloatAsState(if (detail) 1f else 0f, tween(205), label = "rail left")
            val up by animateFloatAsState(if (detail) 1f else 0f, tween(360, 205), label = "rail up")
            if (detail) {
                LinearIconAction("‹", if (!news && entry == TabletUserAction.Settings.name) model.t("关闭设置", "Close settings")
                    else model.t("返回工作台", "Back to workspace"),
                    Modifier.focusRequester(focus).testTag("rail-overlay-back"), onClick = ::close)
                Column(Modifier.fillMaxSize().padding(start = detailStart, top = RailDetailInset, end = 16.dp, bottom = 20.dp)
                    .clip(LinearTokens.xxl)) {
                    ErrorBanner(model)
                    if (news) {
                        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState())) {
                            if (notice != null) NotificationBody(model, notice)
                            else if (update != null) UpdateCard(model, expanded = true)
                        }
                    } else when (entry) {
                        TabletUserAction.Account.name -> AccountCenter(model, false)
                        Page.Me.name, TabletUserAction.Settings.name -> key(entry) {
                            TabletSettingsDialog(model, profileOnly = entry == Page.Me.name, close = ::close)
                        }
                    }
                }
            } else Column(Modifier.width(RailWidth).align(Alignment.BottomStart).padding(bottom = 10.dp),
                horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                val dismiss = @Composable {
                    LinearIconAction("×", model.t("关闭", "Close"),
                        Modifier.focusRequester(focus).testTag("rail-overlay-close"), onClick = ::close)
                }
                if (news) dismiss() else NotificationBell(model)
                if (news) RailAvatar(model) else dismiss()
            }
            var height by remember { mutableIntStateOf(0) }
            val available = maxHeight
            key(menu) {
                LazyColumn(Modifier.width(menuWidth).heightIn(max = (available - RailDetailInset - 20.dp).coerceAtLeast(48.dp))
                    .onSizeChanged { height = it.height }.offset {
                        val start = (RailWidth + 24.dp).toPx()
                        val bottom = (available - 20.dp).toPx() - height
                        IntOffset((start + (RailDetailInset.toPx() - start) * left).roundToInt(),
                            (bottom + (RailDetailInset.toPx() - bottom) * up).roundToInt())
                    }.testTag(if (news) "notification-center" else "tablet-user-menu")) {
                    if (news) {
                        if (pending.isEmpty() && update == null) item {
                            Text(model.t("暂无待处理通知", "No pending notifications"),
                                Modifier.padding(vertical = 14.dp), color = linear.secondary)
                        }
                        if (update != null) item {
                            RailEntry(update.title(model.display.english()), "notice-update", entry == "update") { select("update") }
                        }
                        items(pending, key = { it.id }) { row ->
                            RailEntry(row.title(model.display.english()), "notice-entry-${row.id}", row.id == entry,
                                subtitle = row.message(model.display.english())) { select(row.id) }
                        }
                    } else {
                        item {
                            RailEntry(pageTitle(model, Page.Me), "tablet-user-profile", entry == Page.Me.name) {
                                select(Page.Me.name)
                            }
                        }
                        items(tabletUserActions) { item ->
                            val label = when (item) {
                                TabletUserAction.Account -> model.t("账号中心", "Account center")
                                TabletUserAction.Settings -> model.t("设置", "Settings")
                                TabletUserAction.SignOut -> if (model.preview) model.t("退出预览", "Exit preview") else model.t("退出登录", "Sign out")
                            }
                            RailEntry(label, "tablet-user-${item.name}", entry == item.name,
                                enabled = item != TabletUserAction.SignOut || !model.busy) {
                                if (item == TabletUserAction.SignOut) signOut = true else select(item.name)
                            }
                        }
                    }
                }
            }
        }
    }
    if (signOut) SignOutConfirmation(model) { signOut = false }
}

@Composable
private fun RailEntry(title: String, tag: String, active: Boolean, subtitle: String = "", enabled: Boolean = true, open: () -> Unit) {
    Column(Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag(tag)
        .semantics { selected = active }.clickable(enabled = enabled, role = Role.Button, onClick = open)
        .padding(vertical = 8.dp), verticalArrangement = Arrangement.Center) {
        Text(title, maxLines = 2, overflow = TextOverflow.Ellipsis,
            color = if (active) linear.ink else linear.muted,
            fontWeight = if (active) FontWeight.Bold else FontWeight.Medium)
        if (subtitle.isNotBlank()) Text(subtitle, maxLines = 1, overflow = TextOverflow.Ellipsis,
            style = MaterialTheme.typography.bodySmall, color = linear.secondary)
    }
}
