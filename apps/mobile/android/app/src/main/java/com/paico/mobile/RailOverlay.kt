package com.paico.mobile

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.focusable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.input.pointer.PointerType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.DialogProperties
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

internal fun railMenuWidth(dual: WorkspaceFold?, railWidth: Dp) = dual?.let { minOf(248.dp, it.start - railWidth - 8.dp) } ?: 248.dp

// The two anchors and the menu share one handoff timer. A diagonal movement
// from the avatar to the first item can briefly pass over the bell.
internal class RailMenus(private val model: AppModel, private val scope: CoroutineScope) {
    private var handoff: Job? = null
    private val bell = FocusRequester()
    private val avatar = FocusRequester()

    fun cancelHandoff() { handoff?.cancel() }

    fun open(page: Page) {
        handoff?.cancel()
        model.railMenu = page
    }

    fun close() {
        handoff?.cancel()
        val anchor = if (model.notificationOpen) bell else avatar
        model.railMenu = null
        anchor.requestFocus()
        val id = model.viewedConversation
        if (model.page == Page.Bots && id.isNotBlank() && model.book.sessions.any { it.id == id && it.unread })
            model.viewConversation(id)
    }

    fun anchor(page: Page) = hover(page).focusRequester(if (page == Page.Notifications) bell else avatar)

    fun hover(page: Page?) = Modifier.pointerInput(this, page) {
        awaitPointerEventScope {
            while (true) {
                val event = awaitPointerEvent()
                if (event.changes.firstOrNull()?.type != PointerType.Mouse) continue
                when {
                    event.type == PointerEventType.Enter && page != null -> {
                        handoff?.cancel()
                        if (model.railMenu == null) open(page)
                        else if (model.railMenu != page) handoff = scope.launch {
                            delay(140)
                            model.railMenu = page
                        }
                    }
                    event.type == (if (page == null) PointerEventType.Enter else PointerEventType.Exit) -> {
                        handoff?.cancel()
                        handoff = scope.launch {
                            delay(320)
                            if (model.railMenu != null) close()
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun RailAvatar(model: AppModel, menus: RailMenus) {
    UserAvatar(model, size = 34.dp, tagPrefix = "tablet-rail-avatar",
        modifier = menus.anchor(Page.Me).size(48.dp).testTag("tablet-user-menu-trigger")
            .clickable(role = Role.Button) { menus.open(Page.Me) }
            .semantics { contentDescription = pageTitle(model, Page.Me) }.padding(7.dp))
}

@Composable
internal fun RailOverlay(model: AppModel, menu: Page, menus: RailMenus, pane: PaddingValues, dual: WorkspaceFold?, railWidth: Dp) {
    val news = menu == Page.Notifications
    val pending = model.notificationCenter.pending
    val update = model.appUpdate
    var entry by rememberSaveable(model.topics, model.pushNavigationVersion, menu) { mutableStateOf<String?>(null) }
    val selected = entry
    if (selected != null) {
        when {
            news -> {
                val notice = pending.firstOrNull { it.id == selected }
                if (notice == null && !(selected == "update" && update != null)) {
                    LaunchedEffect(Unit) { menus.close() }
                } else RailDialog("notification-dialog", menus::close) {
                    Column(Modifier.fillMaxWidth()) {
                        LinearSheetTopBar(model, pageTitle(model, menu), "notification-top-bar", close = menus::close)
                        ErrorBanner(model)
                        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState())) {
                            if (notice != null) NotificationBody(model, notice)
                            else UpdateCard(model, expanded = true)
                        }
                    }
                }
            }
            selected == TabletUserAction.Account.name -> AccountCenter(model, true, close = menus::close)
            else -> TabletSettingsDialog(model, menus::close)
        }
        return
    }
    DisposableEffect(menus) { onDispose(menus::cancelHandoff) }
    BackHandler(onBack = menus::close)
    val focus = remember { FocusRequester() }
    LaunchedEffect(menu) { focus.requestFocus() }
    val outside = menus.hover(null).pointerInput(menus) { detectTapGestures { menus.close() } }
    Box(Modifier.fillMaxSize().safeDrawingPadding().padding(pane)) {
        Box(Modifier.fillMaxSize().padding(start = railWidth).testTag("rail-menu-outside").then(outside))
        Box(Modifier.width(railWidth).fillMaxHeight().padding(bottom = 112.dp).then(outside))
        Surface(
            Modifier.align(Alignment.BottomStart)
                .padding(start = railWidth, top = 8.dp, bottom = if (news) 64.dp else 10.dp)
                .width(if (news) railMenuWidth(dual, railWidth) else minOf(168.dp, railMenuWidth(dual, railWidth)))
                .heightIn(max = 480.dp)
                .then(menus.hover(menu))
                .onPreviewKeyEvent {
                    if (it.key == Key.Escape && it.type == KeyEventType.KeyDown) { menus.close(); true } else false
                }
                .focusRequester(focus).focusable().focusGroup(),
            shape = LinearTokens.floating, color = linear.floating, border = linearFloatingBorder,
            shadowElevation = if (linear.dark) 12.dp else 8.dp
        ) {
            LazyColumn(Modifier.testTag(if (news) "notification-center" else "tablet-user-menu"),
                contentPadding = PaddingValues(6.dp)) {
                if (news) {
                    if (pending.isEmpty() && update == null) item {
                        RiverEmpty(model, River.Drift, model.t("暂无待处理通知", "No pending notifications"),
                            Modifier.height(224.dp).focusable())
                    }
                    if (update != null) item {
                        LinearDropdownItem(update.title(model.display.english()), { entry = "update" },
                            Modifier.testTag("notice-update"))
                    }
                    items(pending, key = { it.id }) { row ->
                        LinearDropdownItem(row.title(model.display.english()), { entry = row.id },
                            Modifier.testTag("notice-entry-${row.id}"), subtitle = row.message(model.display.english()))
                    }
                } else {
                    items(tabletUserActions) { action ->
                        val label = when (action) {
                            TabletUserAction.Account -> model.t("账号", "Account")
                            TabletUserAction.Settings -> model.t("设置", "Settings")
                        }
                        LinearDropdownItem(label, { entry = action.name }, Modifier.testTag("tablet-user-${action.name}"))
                    }
                }
            }
        }
    }
}

@Composable
internal fun RailDialog(
    tag: String, close: () -> Unit, maxWidth: Dp = 608.dp,
    shape: Shape = LinearTokens.floating, content: @Composable () -> Unit
) {
    KeyboardDismissDialog(onDismissRequest = close, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Surface(
            Modifier.padding(LocalDialogPane.current ?: PaddingValues()).padding(vertical = 12.dp)
                .widthIn(max = maxWidth).fillMaxWidth(.92f).heightIn(max = 600.dp).testTag(tag),
            shape = shape, color = linear.floating, border = linearFloatingBorder,
            shadowElevation = if (linear.dark) 16.dp else 10.dp,
            content = content
        )
    }
}
