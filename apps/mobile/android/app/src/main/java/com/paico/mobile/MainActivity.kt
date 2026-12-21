@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.paico.mobile

import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.lazy.LazyColumn
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTagsAsResourceId
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.DpOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.DialogProperties
import androidx.lifecycle.ViewModelProvider
import kotlinx.coroutines.delay

internal enum class AuthUiState(val tag: String) {
    Restoring("skiff-auth-state-restoring"),
    RestoreRequired("skiff-auth-state-restore-required"),
    SignedIn("skiff-auth-state-signed-in"),
    SignedOut("skiff-auth-state-signed-out")
}

internal fun authUiState(loading: Boolean, signedIn: Boolean, retryRestore: Boolean = false) = when {
    loading -> AuthUiState.Restoring
    signedIn -> AuthUiState.SignedIn
    retryRestore -> AuthUiState.RestoreRequired
    else -> AuthUiState.SignedOut
}

/** Tags are visible to Compose tests and UI Automator without adding screen text. */
@OptIn(androidx.compose.ui.ExperimentalComposeUiApi::class)
@Composable
internal fun AuthStateContent(model: AppModel) {
    if (model.updateRequired) {
        Box(Modifier.fillMaxSize().background(linear.canvas).safeDrawingPadding().verticalScroll(rememberScrollState()),
            contentAlignment = Alignment.Center) {
            UpdateCard(model, Modifier.widthIn(max = 420.dp).padding(16.dp))
        }
        return
    }
    Box(
        Modifier.fillMaxSize().dismissKeyboardOnBlankTap().testTag(authUiState(model.loading, model.signedIn, model.retryRestore).tag)
            .semantics { testTagsAsResourceId = true }
    ) {
        if (model.loading) Box(Modifier.fillMaxSize().background(linear.canvas), contentAlignment = Alignment.Center) {
            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp)) {
                BrandIcon(Modifier.size(52.dp))
                CircularProgressIndicator(Modifier.size(22.dp), strokeWidth = 2.dp, color = LinearTokens.accent)
            }
        }
        else if (model.signedIn) {
            if (model.workspace.cloudSetup?.needsSetup == true) CloudPanel(model, onboarding = true)
            else AppShell(model)
        }
        else LoginScreen(model)
    }
}

class MainActivity : ComponentActivity() {
    private lateinit var model: AppModel
    private val notificationPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) {}

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // A force-stopped update can be opened through a legacy alias before migration.
        restoreDefaultLauncherEntry(this)
        model = ViewModelProvider(this)[AppModel::class.java]
        com.paico.networkbase.push.NotificationHelper.ensureNotificationChannels(this)
        if (savedInstanceState == null) handlePushIntent(intent)
        setContent {
            LaunchedEffect(model.page, model.taskDetail, model.globalSearchOpen) { model.renewView() }
            LaunchedEffect(model.signedIn, model.preview) {
                if (model.signedIn && !model.preview && Build.VERSION.SDK_INT >= 33 &&
                    checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) != android.content.pm.PackageManager.PERMISSION_GRANTED) {
                    val prefs = model.storage.settings()
                    if (!prefs.getBoolean("notification_permission_requested", false)) {
                        prefs.edit().putBoolean("notification_permission_requested", true).apply()
                        notificationPermission.launch(android.Manifest.permission.POST_NOTIFICATIONS)
                    }
                }
            }
            val dark = model.display.dark(isSystemInDarkTheme())
            SideEffect {
                val bars = if (dark) SystemBarStyle.dark(android.graphics.Color.TRANSPARENT)
                else SystemBarStyle.light(android.graphics.Color.TRANSPARENT, android.graphics.Color.TRANSPARENT)
                enableEdgeToEdge(statusBarStyle = bars, navigationBarStyle = bars)
            }
            LinearTheme(dark) {
                NotificationToastHost(this@MainActivity, model) { AuthStateContent(model) }
                if (!model.preview && !BuildConfig.UI_TEST_STORAGE) {
                    LaunchedEffect(model.betaUpdates) { model.watchUpdates() }
                }
            }
        }
    }

    override fun onNewIntent(intent: android.content.Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handlePushIntent(intent)
    }

    private fun handlePushIntent(intent: android.content.Intent?) {
        if (intent?.action == UPDATE_ACTION) {
            model.notificationOpen = true
            return
        }
        val payload = com.paico.networkbase.push.NotificationHelper.parseIntent(intent)
        val link = payload?.deepLink?.takeIf { it.isNotBlank() }
            ?: intent?.getStringExtra("deepLink")?.takeIf { it.isNotBlank() }
        link?.let(model::receivePushLink)
    }

    private var networkManager: android.net.ConnectivityManager? = null
    private var lastNetwork: android.net.Network? = null
    private var validated = false
    private var lastRecoveryNetwork: android.net.Network? = null
    private var lastRecoveryAt = 0L

    private fun recoverNetwork(network: android.net.Network) {
        if (!::model.isInitialized || !lifecycle.currentState.isAtLeast(androidx.lifecycle.Lifecycle.State.RESUMED)) return
        val now = android.os.SystemClock.elapsedRealtime()
        if (lastRecoveryNetwork == network && now - lastRecoveryAt < 500) return
        lastRecoveryNetwork = network; lastRecoveryAt = now
        model.reconnectRealtime()
    }

    private val networkCallback = object : android.net.ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: android.net.Network) {
            runOnUiThread {
                if (lastNetwork != network) {
                    lastNetwork = network; validated = false
                    if (::model.isInitialized) model.setToolNetworkAvailable(true)
                    recoverNetwork(network)
                }
            }
        }
        override fun onCapabilitiesChanged(network: android.net.Network, capabilities: android.net.NetworkCapabilities) {
            val online = capabilities.hasCapability(android.net.NetworkCapabilities.NET_CAPABILITY_VALIDATED)
            runOnUiThread {
                val recovered = online && (!validated || lastNetwork != network)
                lastNetwork = network
                validated = online
                if (recovered) recoverNetwork(network)
            }
        }
        override fun onLost(network: android.net.Network) {
            runOnUiThread {
                if (lastNetwork == network) {
                    lastNetwork = null; validated = false; lastRecoveryNetwork = null
                    if (::model.isInitialized) model.setToolNetworkAvailable(false)
                }
            }
        }
    }

    override fun onStart() {
        super.onStart()
        val manager = getSystemService(android.net.ConnectivityManager::class.java)
        lastNetwork = manager.activeNetwork
        if (::model.isInitialized) model.setToolNetworkAvailable(lastNetwork != null)
        validated = manager.getNetworkCapabilities(lastNetwork)?.hasCapability(android.net.NetworkCapabilities.NET_CAPABILITY_VALIDATED) == true
        runCatching { manager.registerDefaultNetworkCallback(networkCallback) }.onSuccess { networkManager = manager }
    }
    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (::model.isInitialized) model.setWindowFocused(hasFocus)
    }
    override fun onResume() { super.onResume(); if (::model.isInitialized) {
        model.setWindowFocused(hasWindowFocus())
        model.setActive(true)
    } }
    override fun onPause() { if (::model.isInitialized) model.setActive(false); super.onPause() }
    override fun onStop() {
        networkManager?.let { runCatching { it.unregisterNetworkCallback(networkCallback) } }
        networkManager = null
        super.onStop()
    }
}

fun pageTitle(model: AppModel, page: Page) = when (page) {
    Page.Bots -> model.t("对话", "Chats")
    Page.Tasks -> model.t("任务", "Tasks")
    Page.Projects -> model.t("项目", "Projects")
    Page.Skills -> model.t("技能", "Skills")
    Page.Nodes -> model.t("设备", "Devices")
    Page.Search -> model.t("搜索", "Search")
    Page.Me -> model.t("我的", "Me")
    Page.Privacy -> model.t("隐私政策", "Privacy policy")
    Page.Schedules -> model.t("定时任务", "Schedules")
}

@Composable
fun PageGlyph(page: Page, size: Dp = 19.dp, tint: Color = LocalContentColor.current) {
    Canvas(Modifier.size(size)) {
        val s = this.size.width / 24f
        val stroke = (if (page == Page.Tasks || page == Page.Schedules) 1.8f else 1.65f) * s
        fun p(x: Float, y: Float) = Offset(x * s, y * s)
        fun line(x: Float, y: Float, x2: Float, y2: Float) = drawLine(tint, p(x, y), p(x2, y2), stroke, StrokeCap.Round)
        fun rect(x: Float, y: Float, w: Float, h: Float, r: Float = 2.4f) = drawRoundRect(
            tint, p(x, y), Size(w * s, h * s), CornerRadius(r * s), style = Stroke(stroke)
        )
        when (page) {
            Page.Bots -> {
                val path = Path().apply {
                    moveTo(4 * s, 5 * s); lineTo(20 * s, 5 * s); lineTo(20 * s, 16.5f * s)
                    lineTo(9.5f * s, 16.5f * s); lineTo(4.5f * s, 20.5f * s); close()
                }
                drawPath(path, tint, style = Stroke(stroke, join = StrokeJoin.Round, cap = StrokeCap.Round))
                line(8f, 9.5f, 16f, 9.5f)
                line(8f, 13f, 13f, 13f)
            }
            Page.Tasks -> {
                rect(8.2f, 2.8f, 7.6f, 3f, 1.2f)
                val board = Path().apply {
                    moveTo(8.2f*s, 4.5f*s)
                    lineTo(5.8f*s, 4.5f*s)
                    quadraticTo(3.3f*s, 4.5f*s, 3.3f*s, 7*s)
                    lineTo(3.3f*s, 18.5f*s)
                    quadraticTo(3.3f*s, 21*s, 5.8f*s, 21*s)
                    lineTo(18.2f*s, 21*s)
                    quadraticTo(20.7f*s, 21*s, 20.7f*s, 18.5f*s)
                    lineTo(20.7f*s, 7*s)
                    quadraticTo(20.7f*s, 4.5f*s, 18.2f*s, 4.5f*s)
                    lineTo(15.8f*s, 4.5f*s)
                }
                drawPath(board, tint, style = Stroke(stroke, cap = StrokeCap.Round))
                line(8f, 11.2f, 16f, 11.2f)
                line(8f, 15.6f, 13.5f, 15.6f)
            }
            Page.Projects -> {
                val path = Path().apply {
                    moveTo(3 * s, 7 * s); lineTo(3 * s, 5 * s); lineTo(9.5f * s, 5 * s)
                    lineTo(12 * s, 7.5f * s); lineTo(21 * s, 7.5f * s); lineTo(21 * s, 19 * s)
                    lineTo(3 * s, 19 * s); close()
                }
                drawPath(path, tint, style = Stroke(stroke, join = StrokeJoin.Round, cap = StrokeCap.Round))
            }
            Page.Skills -> {
                val top = Path().apply {
                    moveTo(12 * s, 2.5f * s); lineTo(20.5f * s, 7.2f * s)
                    lineTo(12 * s, 12 * s); lineTo(3.5f * s, 7.2f * s); close()
                }
                drawPath(top, tint, style = Stroke(stroke, join = StrokeJoin.Round))
                line(3.5f, 12f, 12f, 16.8f); line(12f, 16.8f, 20.5f, 12f)
                line(3.5f, 16.6f, 12f, 21.4f); line(12f, 21.4f, 20.5f, 16.6f)
            }
            Page.Nodes -> {
                rect(3f, 3.5f, 18f, 12.5f, 2.2f)
                line(12f, 16f, 12f, 20f)
                line(7.5f, 20f, 16.5f, 20f)
            }
            Page.Search -> {
                drawCircle(tint, 6.8f * s, p(10.5f, 10.5f), style = Stroke(stroke))
                line(15.6f, 15.6f, 20.5f, 20.5f)
            }
            Page.Privacy -> {
                rect(5f, 3f, 14f, 18f, 2.2f)
                line(8.5f, 8.5f, 15.5f, 8.5f)
                line(8.5f, 12.5f, 15.5f, 12.5f)
                line(8.5f, 16.5f, 12.5f, 16.5f)
            }
            Page.Schedules -> {
                drawArc(tint, 180f, -315f, false, p(3.6f, 3.6f), Size(16.8f*s, 16.8f*s), style = Stroke(stroke, cap = StrokeCap.Round))
                line(6f, 6.1f, 3.5f, 8.5f)
                line(3.5f, 4.2f, 3.5f, 8.5f)
                line(3.5f, 8.5f, 7.8f, 8.5f)
                line(12f, 7.8f, 12f, 12.3f)
                line(12f, 12.3f, 15f, 14f)
            }
            Page.Me -> {
                drawCircle(tint, 3.8f * s, p(12f, 7.5f), style = Stroke(stroke))
                drawArc(tint, 185f, 170f, false, p(4.5f, 13.5f), Size(15 * s, 11 * s), style = Stroke(stroke, cap = StrokeCap.Round))
            }
        }
    }
}

internal val primaryPages = listOf(Page.Bots, Page.Tasks, Page.Nodes, Page.Search, Page.Me)
internal val railPages = listOf(Page.Bots, Page.Tasks, Page.Projects, Page.Skills, Page.Nodes, Page.Me)
internal fun showBottomNavigation(wide: Boolean, page: Page, detail: Boolean) =
    !wide && page in primaryPages && !detail

internal val LocalWide = compositionLocalOf { false }
private val LocalDetailVisibility = compositionLocalOf<(Boolean) -> Unit> { {} }

@Composable
internal fun ReportDetailVisibility(detail: Boolean) {
    val report = LocalDetailVisibility.current
    SideEffect { report(detail) }
}

@Composable
internal fun PageTopBar(
    model: AppModel, title: String, back: (() -> Unit)? = null,
    bell: Boolean = back == null, containerColor: Color = linear.canvas, actions: @Composable RowScope.() -> Unit = {}
) {
    LinearTopBar(
        title = { Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis) },
        containerColor = containerColor,
        windowInsets = WindowInsets(0, 0, 0, 0),
        navigationIcon = { if (back != null) LinearIconAction("‹", model.t("返回", "Back"), back) },
        actions = {
            actions()
            if (bell && !LocalWide.current) NotificationBell(model)
        }
    )
}

@Composable
internal fun AppShell(model: AppModel, fold: WorkspaceFold? = workspaceFold()) {
    val holder = rememberSaveableStateHolder()
    val current = model.page
    var detail by remember(current) { mutableStateOf(false) }
    BoxWithConstraints(
        Modifier.fillMaxSize().background(linear.canvas)
            .windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Top + WindowInsetsSides.Horizontal))
    ) {
        val hinge = fold?.takeIf {
            val extent = if (it.vertical) maxWidth else maxHeight
            it.start > 0.dp && it.end < extent
        }
        val dual = hinge?.takeIf {
            current == Page.Bots && it.vertical && it.start >= 300.dp && maxWidth - it.end >= 320.dp
        }
        // A single pane must stay on one side, including in tabletop posture.
        val safePane = when {
            hinge == null || dual != null -> PaddingValues()
            !hinge.vertical -> if (hinge.start >= maxHeight - hinge.end) PaddingValues(bottom = maxHeight - hinge.start)
                else PaddingValues(top = hinge.end)
            hinge.start >= maxWidth - hinge.end -> PaddingValues(end = maxWidth - hinge.start)
            else -> PaddingValues(start = hinge.end)
        }
        val windowWidth = maxWidth - safePane.calculateLeftPadding(LayoutDirection.Ltr) - safePane.calculateRightPadding(LayoutDirection.Ltr)
        val windowHeight = maxHeight - safePane.calculateTopPadding() - safePane.calculateBottomPadding()
        val wide = dual != null || (windowWidth >= 600.dp && windowHeight >= 480.dp)
        LaunchedEffect(wide, current) {
            if (wide && current == Page.Search) model.page = Page.Bots
        }
        var userDialog by rememberSaveable(model.pushNavigationVersion) { mutableStateOf<TabletUserAction?>(null) }
        BackHandler(current !in (if (wide) railPages else primaryPages)) {
            model.page = if (current == Page.Schedules) Page.Tasks else Page.Me
        }
        val showBottomNav = model.taskDetail == null && showBottomNavigation(wide, current, detail)
        Scaffold(
            modifier = Modifier.padding(safePane),
            containerColor = linear.canvas,
            contentWindowInsets = if (wide || showBottomNav) WindowInsets(0, 0, 0, 0) else WindowInsets.navigationBars,
            bottomBar = {
                if (showBottomNav) {
                    SkiffMobileBottomNav(model, current) { model.page = it }
                }
            }
        ) { padding ->
            Box(Modifier.fillMaxSize().padding(padding).consumeWindowInsets(padding)) {
                Row(Modifier.fillMaxSize()) {
                    if (wide) {
                        SkiffWebRail(
                            model = model,
                            current = current,
                            onSelect = { model.page = it },
                            onUserAction = { userDialog = it }
                        )
                    }
                    Column(
                        Modifier.weight(1f).fillMaxHeight().background(linear.canvas)
                            .then(if (wide) Modifier.windowInsetsPadding(WindowInsets.navigationBars) else Modifier)
                    ) {
                        if (model.busy && !model.quietAction) LinearProgressBar()
                        ErrorBanner(model)
                        Box(Modifier.weight(1f)) {
                            CompositionLocalProvider(LocalWide provides wide, LocalDetailVisibility provides { detail = it }) {
                                holder.SaveableStateProvider(current.name) {
                                    when (current) {
                                        Page.Bots -> BotScreen(model, wide, dual)
                                        Page.Tasks -> AllProjectTasksScreen(model)
                                        Page.Projects -> ProjectScreen(model, wide, windowWidth)
                                        Page.Skills -> SkillScreen(model, wide)
                                        Page.Nodes -> NodeScreen(model, wide)
                                        Page.Search -> GlobalSearchScreen(model, wide)
                                        Page.Me -> MeScreen(model, wide)
                                        Page.Privacy -> PrivacyScreen(model, wide)
                                        Page.Schedules -> ScheduleScreen(model, wide)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
        model.taskDetail?.let { initial ->
            val live = model.workspace.activeTaskRows.find { it.id == initial.id }
            val close = { model.taskDetail = null }
            BackHandler { close() }
            LaunchedEffect(current, live?.active) {
                if (initial.active != (live != null)) close()
            }
            Surface(Modifier.fillMaxSize().testTag("task-detail"), color = linear.canvas) {
                Column(Modifier.fillMaxSize().navigationBarsPadding()) {
                    PageTopBar(model, initial.code, back = close)
                    LazyColumn(Modifier.widthIn(max = 760.dp).fillMaxWidth().align(Alignment.CenterHorizontally),
                        contentPadding = PaddingValues(12.dp)) {
                        item { ProjectTaskCard(model, live ?: initial, linear.canvas, model::openSourceConversation, detail = true) }
                    }
                }
            }
        }
        when (userDialog) {
            TabletUserAction.Account -> AccountCenter(model, true) { userDialog = null }
            TabletUserAction.Settings -> TabletSettingsDialog(model) { userDialog = null }
            TabletUserAction.SignOut -> SignOutConfirmation(model) { userDialog = null }
            null -> Unit
        }
    }
    if (model.notificationOpen) NotificationSheet(model)
    if (model.globalSearchOpen) GlobalSearchDialog(model)
    model.referenceWarning?.let { pending ->
        LinearDialog(
            onDismissRequest = { model.resolveSkillDelete(false) },
            title = { Text(model.t("确认解除引用并删除？", "Detach and delete?")) },
            text = {
                Text(
                    model.t("以下派派仍在使用该技能：", "These Pais still use this skill:") + "\n" +
                        pending.second.joinToString("\n") + "\n" +
                        model.t("确认后从派派中移除并删除技能。", "Confirm to remove the skill from Pais and delete it.")
                )
            },
            confirmButton = { LinearDangerButton(onClick = { model.resolveSkillDelete(true) }) { Text(model.t("确认删除", "Delete")) } },
            dismissButton = { LinearTextButton(onClick = { model.resolveSkillDelete(false) }) { Text(model.t("取消", "Cancel")) } }
        )
    }
}

internal val RailWidth = 56.dp
@Composable
private fun SkiffWebRail(
    model: AppModel,
    current: Page,
    onSelect: (Page) -> Unit,
    onUserAction: (TabletUserAction) -> Unit
) {
    val unreadChats = model.book.sessions.count { it.unread || it.needsYou }
    Column(
        Modifier.width(RailWidth).fillMaxHeight()
            .background(Brush.verticalGradient(listOf(linear.railTop, linear.railBottom)))
            .windowInsetsPadding(WindowInsets.navigationBars)
            .padding(bottom = 10.dp),
        horizontalAlignment = Alignment.CenterHorizontally
    ) {
        Box(
            Modifier.size(width = RailWidth, height = 52.dp)
                .clickable(role = Role.Button) { onSelect(Page.Bots) }
                .semantics { contentDescription = model.t("派派协作", "PaiCo") },
            contentAlignment = Alignment.Center
        ) {
            BrandIcon(Modifier.size(28.dp))
        }
        Spacer(Modifier.height(4.dp))
        GlobalSearchAction(model, compact = true)
        Spacer(Modifier.height(4.dp))
        Column(
            Modifier.weight(1f).verticalScroll(rememberScrollState()),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(4.dp)
        ) {
            railPages.filterNot { it == Page.Me }.forEach { page ->
                val selected = current == page
                val title = pageTitle(model, page)
                Box(
                    Modifier.size(48.dp)
                        .clip(LinearTokens.md)
                        .testTag("rail-${page.name}")
                        .selectable(selected = selected, role = Role.Tab, onClick = { onSelect(page) })
                        .semantics { contentDescription = title },
                    contentAlignment = Alignment.Center
                ) {
                    if (selected) Box(Modifier.size(40.dp).background(linear.composerSendBg, RoundedCornerShape(10.dp)))
                    PageGlyph(page, size = 20.dp, tint = if (selected) Color.White else linear.muted)
                    if (page == Page.Bots && unreadChats > 0) {
                        Box(
                            Modifier.align(Alignment.TopEnd).padding(top = 6.dp, end = 6.dp)
                                .size(7.dp).clip(CircleShape)
                                .background(linear.unreadDot)
                                .border(1.dp, linear.navigation, CircleShape)
                        )
                    }
                }
            }
        }
        Spacer(Modifier.height(6.dp))
        if (current != Page.Bots || model.workspace.bots.none { it.id == model.selection.bot }) {
            NotificationBell(model, compact = true)
            Spacer(Modifier.height(6.dp))
        }
        TabletUserMenu(model, current, onUserAction)
    }
}

/** Clean Skiff mobile bottom bar (no bulky Material 3 pill indicators). */
@Composable
private fun SkiffMobileBottomNav(model: AppModel, current: Page, onSelect: (Page) -> Unit) {
    val unreadChats = model.book.sessions.count { it.unread || it.needsYou }
    Column(
        Modifier.fillMaxWidth().background(linear.navigation)
            .windowInsetsPadding(WindowInsets.navigationBars)
            .testTag("primary-bottom-nav")
    ) {
        HorizontalDivider(color = linear.border)
        Row(
            Modifier.fillMaxWidth().heightIn(min = 60.dp).padding(horizontal = 4.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            primaryPages.forEach { page ->
                val selected = current == page
                val tint = if (selected) linear.link else linear.secondary
                Column(
                    Modifier.weight(1f).heightIn(min = 60.dp)
                        .clip(LinearTokens.md)
                        .testTag("nav-${page.name}")
                        .selectable(selected = selected, role = Role.Tab, onClick = { onSelect(page) })
                        .padding(vertical = 6.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(3.dp, Alignment.CenterVertically)
                ) {
                    Box(contentAlignment = Alignment.Center) {
                        PageGlyph(page, size = 22.dp, tint = tint)
                        if (page == Page.Bots && unreadChats > 0) {
                            Box(
                                Modifier.align(Alignment.TopEnd).offset(x = 5.dp, y = (-2).dp)
                                    .size(7.dp).clip(CircleShape)
                                    .background(linear.unreadDot)
                                    .border(1.dp, linear.navigation, CircleShape)
                            )
                        }
                    }
                    Text(
                        pageTitle(model, page),
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.labelSmall.copy(
                            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal
                        ),
                        color = tint
                    )
                }
            }
        }
    }
}

@Composable
fun ErrorBanner(model: AppModel, phoneLogin: Boolean = false) {
    model.error?.let { e ->
        Surface(
            color = linear.dangerSurface,
            modifier = Modifier.fillMaxWidth().then(
                if (model.signedIn) Modifier.padding(horizontal = 12.dp, vertical = 6.dp) else Modifier
            ),
            shape = LinearTokens.md,
            border = BorderStroke(1.dp, linear.danger.copy(alpha = 0.28f)), tonalElevation = 0.dp
        ) {
            Row(Modifier.padding(horizontal = 12.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                val message = if (phoneLogin) loginErrorText(e, model.display.english(), phone = true)
                    else null
                Text(message ?: model.errorText(e), Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = linear.danger)
                LinearTextButton(onClick = model::clearError) { Text(model.t("关闭", "Dismiss")) }
            }
        }
    }
}

/** Keep the sign-in form centered and scrollable above the keyboard. */
@Composable
fun LoginScreen(model: AppModel) {
    var email by rememberSaveable { mutableStateOf("") }
    var phoneLogin by rememberSaveable { mutableStateOf(false) }
    var phone by rememberSaveable { mutableStateOf("") }
    var phoneRegion by rememberSaveable { mutableStateOf(DEFAULT_PHONE_REGION) }
    var invalidPhone by rememberSaveable { mutableStateOf(false) }
    var code by rememberSaveable { mutableStateOf("") }
    var languageMenu by remember { mutableStateOf(false) }
    var clearLogin by remember { mutableStateOf(false) }
    var remaining by remember { mutableIntStateOf(0) }
    LaunchedEffect(model.resendAt) {
        do {
            remaining = ((model.resendAt - System.currentTimeMillis() + 999) / 1000).toInt().coerceAtLeast(0)
            delay(1000)
        } while (remaining > 0)
    }
    val identifier = if (phoneLogin) normalizePhoneNumber(phone, phoneRegion).orEmpty() else email.trim().lowercase()
    val codeRequested = identifier.isNotBlank() && model.challengeIdentifier == identifier
    val verificationLimited = (model.error as? ApiFailure)?.status == 429 && remaining > 0
    fun clearCode() {
        code = ""
        invalidPhone = false
        model.clearLoginInput()
    }
    Column(
        Modifier.fillMaxSize().background(linear.canvas)
            .windowInsetsPadding(WindowInsets.safeDrawing)
    ) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
            horizontalArrangement = Arrangement.End,
            verticalAlignment = Alignment.CenterVertically
        ) {
            Box {
                Surface(
                    shape = LinearTokens.md,
                    color = Color.Transparent,
                    border = linearBorder,
                    tonalElevation = 0.dp
                ) {
                    Row(
                        Modifier.heightIn(min = 44.dp)
                            .clickable(enabled = !model.busy) { languageMenu = true }
                            .padding(horizontal = 10.dp, vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        LanguageGlyph(color = linear.secondary, size = 15.dp)
                        Text(model.t("语言", "Language"), style = MaterialTheme.typography.bodySmall, color = linear.ink)
                        LinearChevronDown(color = linear.secondary, size = 11.dp)
                    }
                }
                LinearDropdownMenu(languageMenu, { languageMenu = false }) {
                    languageOptions(model).forEach { (language, name) ->
                        LinearDropdownItem(
                            text = name,
                            selected = model.display.language == language,
                            onClick = { model.changeLanguage(language); languageMenu = false }
                        )
                    }
                }
            }
        }
        BoxWithConstraints(
            Modifier.weight(1f).fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 24.dp, vertical = 16.dp),
            contentAlignment = Alignment.Center
        ) {
            val framed = maxWidth >= 460.dp
            Surface(
                modifier = Modifier.widthIn(max = 420.dp).fillMaxWidth(),
                shape = LinearTokens.xl,
                color = if (framed) linear.navigation else linear.canvas,
                border = if (framed) linearBorder else null,
                tonalElevation = 0.dp
            ) {
                Column(
                    Modifier.fillMaxWidth().padding(if (framed) 28.dp else 0.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(24.dp)
                ) {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(12.dp)
                    ) {
                        BrandIcon(Modifier.size(56.dp))
                        Text(model.t("派派协作", "PaiCo"), style = MaterialTheme.typography.headlineLarge, color = linear.ink)
                    }
                    if (model.appUpdate != null) UpdateCard(model)
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(14.dp)) {
                        if (model.retryRestore) {
                            LinearPrimaryButton(model::restore, enabled = !model.busy, modifier = Modifier.fillMaxWidth()) {
                                Text(model.t("重试恢复会话", "Retry session restore"))
                            }
                            LinearTextButton({ clearLogin = true }, enabled = !model.busy, modifier = Modifier.fillMaxWidth()) {
                                Text(model.t("清除本机登录", "Clear local sign-in"))
                            }
                        } else {
                            LinearTextButton(
                                onClick = { phoneLogin = !phoneLogin; clearCode() },
                                modifier = Modifier.align(Alignment.CenterHorizontally),
                                colors = ButtonDefaults.textButtonColors(contentColor = linear.link),
                                enabled = !model.busy
                            ) {
                                Text(if (phoneLogin) model.t("邮箱登录", "Sign in with email")
                                     else model.t("手机号登录", "Sign in with phone"))
                            }
                            if (phoneLogin) PhoneNumberField(
                                model, phone, phoneRegion,
                                onChange = { number, region -> phone = number; phoneRegion = region; clearCode() },
                                enabled = !model.busy,
                                label = model.t("手机号", "Phone number"),
                                isError = invalidPhone
                            ) else LinearInput(
                                value = email,
                                onValueChange = { email = it; clearCode() },
                                modifier = Modifier.fillMaxWidth(),
                                enabled = !model.busy,
                                label = { Text(model.t("邮箱", "Email")) },
                                placeholder = { Text("you@example.com") },
                                singleLine = true,
                                containerColor = linear.canvas,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Email)
                            )
                            if (invalidPhone) {
                                Text(model.t("请输入有效的手机号。", "Enter a valid phone number."),
                                    style = MaterialTheme.typography.bodySmall, color = linear.danger)
                            }
                            Row(
                                Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.Bottom
                            ) {
                                LinearInput(
                                    value = code,
                                    onValueChange = { code = it.filter { digit -> digit in '0'..'9' }.take(6) },
                                    modifier = Modifier.weight(1f),
                                    enabled = !model.busy && codeRequested,
                                    label = { Text(model.t("验证码", "Code")) },
                                    placeholder = { Text(model.t("六位验证码", "Six-digit code")) },
                                    singleLine = true,
                                    containerColor = linear.canvas,
                                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.NumberPassword),
                                    visualTransformation = PasswordVisualTransformation()
                                )
                                LinearSecondaryButton(
                                    onClick = {
                                        if (identifier.isEmpty()) invalidPhone = true
                                        else { code = ""; model.sendCode(identifier) }
                                    },
                                    enabled = !model.busy && remaining == 0 &&
                                        if (phoneLogin) phone.isNotBlank() else identifier.contains("@") && !identifier.contains(" "),
                                    modifier = Modifier.heightIn(min = 48.dp),
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp)
                                ) {
                                    Text(
                                        if (remaining > 0) model.t("重新发送", "Resend") + " (${remaining}s)"
                                        else model.t("发送验证码", "Send code"),
                                        maxLines = 1,
                                        style = MaterialTheme.typography.bodySmall.copy(fontWeight = FontWeight.Medium)
                                    )
                                }
                            }
                            if (codeRequested && model.error == null) {
                                Text(
                                    if (phoneLogin) model.t(
                                        "若该手机号已开通账号，请查收短信验证码。",
                                        "If this phone number has an active account, check your SMS for a code."
                                    ) else model.t(
                                        "若该邮箱已开通账号，验证码将发送至邮箱，请查收。",
                                        "If this email has an active account, a verification code has been sent."
                                    ),
                                    style = MaterialTheme.typography.bodySmall,
                                    color = linear.success
                                )
                            }
                            ErrorBanner(model, phoneLogin)
                            LinearPrimaryButton(
                                onClick = { model.login(identifier, code) },
                                enabled = !model.busy && codeRequested && !verificationLimited && code.length == 6,
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp)
                            ) {
                                Text(model.t("登录", "Sign in"))
                            }
                        }
                        if (model.busy) LinearProgressBar()
                    }
                }
            }
        }
    }
    if (clearLogin) Confirm(
        model, model.t("清除本机登录？", "Clear local sign-in?"),
        model.t("需要重新登录。", "You will need to sign in again."), { clearLogin = false }, model::logout
    )
}

@Composable
fun Field(
    value: String, change: (String) -> Unit, label: String, lines: Int = 1,
    keyboard: KeyboardType = KeyboardType.Text, secret: Boolean = false, enabled: Boolean = true,
    modifier: Modifier = Modifier.fillMaxWidth()
) {
    LinearInput(
        value, change, modifier = modifier, singleLine = lines == 1,
        minLines = lines, maxLines = if (lines == 1) 1 else lines + 3,
        label = { Text(label) }, enabled = enabled,
        keyboardOptions = KeyboardOptions(keyboardType = keyboard),
        visualTransformation = if (secret) PasswordVisualTransformation() else VisualTransformation.None
    )
}

@Composable
fun <T> Choice(
    label: String, value: T, options: List<Pair<T, String>>, change: (T) -> Unit,
    enabled: Boolean = true, optionEnabled: (T) -> Boolean = { true }
) {
    var expanded by remember { mutableStateOf(false) }
    val currentLabel = options.find { it.first == value }?.second ?: "—"
    Box(Modifier.fillMaxWidth()) {
        Surface(
            modifier = Modifier.fillMaxWidth(),
            shape = LinearTokens.md,
            color = if (linear.dark) linear.panel else linear.canvas,
            border = linearBorder,
            tonalElevation = 0.dp
        ) {
            Row(
                Modifier.fillMaxWidth().heightIn(min = 48.dp)
                    .clickable(enabled = enabled && options.isNotEmpty()) { expanded = true }
                    .padding(horizontal = 12.dp, vertical = 9.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                Text(
                    "$label: $currentLabel",
                    Modifier.weight(1f),
                    style = MaterialTheme.typography.bodyMedium,
                    color = if (enabled) linear.ink else linear.weak,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
                LinearChevronDown(color = linear.secondary, size = 12.dp)
            }
        }
        LinearDropdownMenu(expanded, { expanded = false }, modifier = Modifier.heightIn(max = 360.dp)) {
            options.forEach { (key, name) ->
                LinearDropdownItem(
                    text = name,
                    enabled = optionEnabled(key),
                    selected = key == value,
                    onClick = { change(key); expanded = false }
                )
            }
        }
    }
}

@Composable
fun Heading(title: String, subtitle: String? = null, action: @Composable (() -> Unit)? = null) {
    Row(
        Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp)
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(title, style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold), color = linear.ink)
            subtitle?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = linear.secondary) }
        }
        action?.invoke()
    }
}

@Composable
fun EmptyState(text: String, modifier: Modifier = Modifier) {
    Box(modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
        Text(
            text,
            style = MaterialTheme.typography.bodySmall.copy(lineBreak = androidx.compose.ui.text.style.LineBreak.Heading),
            color = linear.secondary,
            textAlign = androidx.compose.ui.text.style.TextAlign.Center
        )
    }
}

/** A compact empty section inside a card or scrolling form, rather than a full page. */
@Composable
internal fun SectionEmptyState(text: String, modifier: Modifier = Modifier) {
    Box(
        modifier.fillMaxWidth().heightIn(min = 56.dp).padding(8.dp),
        contentAlignment = Alignment.Center
    ) {
        Text(
            text,
            style = MaterialTheme.typography.bodySmall.copy(lineBreak = androidx.compose.ui.text.style.LineBreak.Heading),
            color = linear.secondary,
            textAlign = androidx.compose.ui.text.style.TextAlign.Center
        )
    }
}

/** Keep the whole group centered when it fits, but allow scrolling on short viewports. */
@Composable
internal fun CenteredEmptyContent(
    modifier: Modifier = Modifier, contentTag: String,
    padding: PaddingValues = PaddingValues(24.dp),
    content: @Composable () -> Unit
) {
    BoxWithConstraints(modifier.fillMaxSize()) {
        val viewportHeight = maxHeight
        Box(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState())
                .heightIn(min = viewportHeight).padding(padding),
            contentAlignment = Alignment.Center
        ) {
            Column(
                Modifier.testTag(contentTag),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(12.dp),
                content = { content() }
            )
        }
    }
}

@Composable
fun Panel(content: @Composable ColumnScope.() -> Unit) {
    Surface(
        shape = LinearTokens.lg,
        border = linearBorder,
        color = linear.panel,
        tonalElevation = 0.dp,
        modifier = Modifier.fillMaxWidth()
    ) {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp), content = content)
    }
}

@Composable
fun FormDialog(
    model: AppModel, title: String, close: () -> Unit, valid: Boolean = true,
    saveLabel: String = model.t("保存", "Save"), save: () -> Unit,
    toastFeedback: Boolean = false,
    content: @Composable ColumnScope.() -> Unit
) {
    var submitted by remember { mutableStateOf<Long?>(null) }
    var failure by remember { mutableStateOf<Throwable?>(null) }
    val completion = model.completionFor(submitted)
    LaunchedEffect(submitted, completion) {
        if (submitted != null && completion != null && completion.id == submitted) {
            submitted = null
            if (completion.failure == null) close()
            else if (!toastFeedback) {
                failure = completion.failure
                if (model.error === completion.failure) model.clearError()
            }
        }
    }
    val submitting = submitted != null
    LinearFormPage(
        model = model, dismissEnabled = !submitting,
        onDismissRequest = { if (!submitting) close() },
        title = { Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis) },
        confirmButton = {
            TextButton(
                enabled = valid && !model.busy && !submitting,
                onClick = {
                    if (!model.busy && submitted == null) {
                        failure = null
                        val prior = model.actionId
                        save()
                        if (model.actionId != prior) submitted = model.actionId
                        else close()
                    }
                }
            ) { Text(if (submitting) model.t("提交中…", "Submitting…") else saveLabel) }
        },
        text = {
            failure?.let { Text(model.errorText(it), color = linear.danger, style = MaterialTheme.typography.bodySmall) }
            content()
        }
    )
}

@Composable
internal fun LinearFormPage(
    model: AppModel, dismissEnabled: Boolean,
    onDismissRequest: () -> Unit,
    title: @Composable () -> Unit,
    text: @Composable ColumnScope.() -> Unit,
    confirmButton: @Composable () -> Unit
) {
    KeyboardDismissDialog(
        onDismissRequest = onDismissRequest,
        properties = DialogProperties(usePlatformDefaultWidth = false)
    ) {
        Surface(Modifier.widthIn(max = 600.dp).fillMaxSize(), color = linear.canvas) {
            Column(Modifier.imePadding()) {
                LinearTopBar(
                    tag = "form-top-bar",
                    title = title,
                    navigationIcon = {
                        LinearIconAction("×", model.t("取消", "Cancel"), enabled = dismissEnabled, onClick = onDismissRequest)
                    },
                    actions = { confirmButton() }
                )
                Column(
                    Modifier.fillMaxWidth().weight(1f).verticalScroll(rememberScrollState()).padding(20.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                    content = text
                )
            }
        }
    }
}

@Composable
fun Confirm(model: AppModel, title: String, text: String, close: () -> Unit, action: () -> Unit) {
    LinearDialog(
        onDismissRequest = close,
        title = { Text(title) },
        text = { Text(text) },
        confirmButton = { LinearPrimaryButton(onClick = { action(); close() }, enabled = !model.busy) { Text(model.t("确认", "Confirm")) } },
        dismissButton = { LinearTextButton(onClick = close) { Text(model.t("取消", "Cancel")) } }
    )
}

private fun languageOptions(model: AppModel) =
    listOf(Language.system to model.t("跟随系统", "System"), Language.zh to "简体中文", Language.en to "English")

@Composable
internal fun BrandIcon(modifier: Modifier) {
    val dark = linear.dark
    Image(
        painter = painterResource(if (dark) R.drawable.ic_skiff_dark else R.drawable.ic_skiff_light),
        contentDescription = null,
        modifier = modifier.testTag(if (dark) "brand-icon-dark" else "brand-icon-light")
    )
}

@Composable
private fun ProfilePreferences(model: AppModel, title: String) {
    ProfileCard(title) {
        ProfileChoice(model.t("语言", "Language"), model.display.language, languageOptions(model), model::changeLanguage) {
            LanguageGlyph(size = 18.dp)
        }
        ProfileDivider(icon = true)
        val profile = model.workspace.profile
        val zone = profile?.preferred_timezone.orEmpty()
        val fallback = model.t("默认", "Default") + (profile?.default_timezone?.let { " · $it" } ?: "")
        val zones = remember(zone, fallback) {
            val options = linkedSetOf("UTC", "America/Los_Angeles", "Asia/Shanghai")
            if (zone.isNotBlank()) options.add(zone)
            options.addAll(java.time.ZoneId.getAvailableZoneIds().sorted())
            listOf("" to fallback) + options.map { it to it.replace('_', ' ') }
        }
        ProfileChoice(model.t("时区", "Time zone"), zone, zones, model::changeTimezone) { TimeZoneGlyph() }
        ProfileDivider(icon = true)
        ProfileChoice(model.t("外观", "Appearance"), model.display.appearance, listOf(
            Appearance.system to model.t("跟随系统", "System"),
            Appearance.light to model.t("浅色", "Light"),
            Appearance.dark to model.t("深色", "Dark")
        ), model::changeAppearance) { AppearanceGlyph() }
        ProfileDivider(icon = true)
        UploadTargetSetting(model)
        ProfileDivider(icon = true)
        Row(Modifier.fillMaxWidth().padding(horizontal = 15.dp), verticalAlignment = Alignment.CenterVertically) {
            val label = model.t("接收测试版更新", "Receive beta updates")
            val tint = linear.secondary
            Canvas(Modifier.size(20.dp)) {
                val u = size.width / 20
                drawCircle(tint, 8*u, style = Stroke(1.5f*u))
                drawLine(tint, Offset(10*u, 6*u), Offset(10*u, 14*u), 1.5f*u, StrokeCap.Round)
                for (x in listOf(7, 13)) drawLine(tint, Offset(x*u, 11*u), Offset(10*u, 14*u), 1.5f*u, StrokeCap.Round)
            }
            Text(label, Modifier.weight(1f).padding(start = 12.dp), color = linear.ink, style = MaterialTheme.typography.bodyMedium)
            LinearSwitch(model.betaUpdates, model::changeBetaUpdates, Modifier.size(48.dp).semantics { contentDescription = label })
        }
    }
}

@Composable
private fun MeEntry(model: AppModel, title: String, page: Page) {
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(LinearTokens.md)
            .testTag("me-entry-${page.name}").clickable { model.page = page }
            .padding(horizontal = 15.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        PageGlyph(page, size = 20.dp, tint = linear.secondary)
        Text(title, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium, color = linear.ink)
        LinearChevronRight(color = linear.secondary, size = 14.dp)
    }
}

internal enum class TabletUserAction { Account, Settings, SignOut }
internal val tabletUserActions = listOf(TabletUserAction.Account, TabletUserAction.Settings, TabletUserAction.SignOut)
internal enum class TabletSettingsPage {
    General, Privacy;
    fun back() = if (this == Privacy) General else null
}

@Composable
private fun TabletUserMenu(model: AppModel, page: Page, onAction: (TabletUserAction) -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    val email = model.workspace.account?.email.orEmpty()
    val initial = email.firstOrNull()?.uppercase() ?: "S"
    val selected = page == Page.Me || page !in railPages
    Box {
        UserAvatar(
            model = model,
            size = 34.dp,
            selected = selected,
            fallbackInitial = initial,
            tagPrefix = "tablet-rail-avatar",
            modifier = Modifier
                .testTag("tablet-user-menu-trigger")
                .clickable(role = Role.Button) { expanded = true }
                .semantics { contentDescription = pageTitle(model, Page.Me) }
        )
        LinearDropdownMenu(
            expanded, { expanded = false },
            modifier = Modifier.width(248.dp).testTag("tablet-user-menu"),
            offset = DpOffset(8.dp, 0.dp)
        ) {
            Row(
                Modifier.fillMaxWidth().clip(LinearTokens.md)
                    .clickable { expanded = false; model.page = Page.Me }
                    .padding(horizontal = 10.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                UserAvatar(
                    model = model,
                    size = 34.dp,
                    fallbackInitial = initial,
                    tagPrefix = "tablet-menu-avatar"
                )
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                    Text(email.ifBlank { pageTitle(model, Page.Me) }, style = MaterialTheme.typography.bodySmall.copy(fontWeight = FontWeight.Medium),
                        color = linear.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Text(pageTitle(model, Page.Me), color = linear.secondary, style = MaterialTheme.typography.labelSmall)
                }
            }
            HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
            tabletUserActions.forEach { action ->
                val label = when (action) {
                    TabletUserAction.Account -> model.t("账号中心", "Account center")
                    TabletUserAction.Settings -> model.t("设置", "Settings")
                    TabletUserAction.SignOut -> if (model.preview) model.t("退出预览", "Exit preview") else model.t("退出登录", "Sign out")
                }
                if (action == TabletUserAction.SignOut) HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
                LinearDropdownItem(
                    text = label,
                    danger = action == TabletUserAction.SignOut,
                    enabled = action != TabletUserAction.SignOut || !model.busy,
                    modifier = Modifier.testTag("tablet-user-${action.name}"),
                    onClick = { expanded = false; onAction(action) }
                )
            }
        }
    }
}

@Composable
private fun SignOutConfirmation(model: AppModel, close: () -> Unit) {
    Confirm(
        model, model.t("退出当前会话？", "Sign out?"),
        model.t("本机登录和会话界面将被清除。", "Local sign-in and conversation view will be cleared."),
        close, model::logout
    )
}

@Composable
internal fun TabletSettingsDialog(model: AppModel, close: () -> Unit) {
    var page by rememberSaveable { mutableStateOf(TabletSettingsPage.General) }
    var usageOpen by remember { mutableStateOf(false) }
    var mcpOpen by remember { mutableStateOf(false) }
    var secretsOpen by remember { mutableStateOf(false) }
    var engineOpen by rememberSaveable { mutableStateOf(false) }
    var accountOpen by rememberSaveable { mutableStateOf(false) }
    if (accountOpen) AccountCenter(model, true) { accountOpen = false }
    val privacy = page == TabletSettingsPage.Privacy
    fun back() {
        if (usageOpen) { usageOpen = false; return }
        if (mcpOpen) { mcpOpen = false; return }
        if (secretsOpen) { secretsOpen = false; return }
        if (engineOpen) { engineOpen = false; return }
        val previous = page.back()
        if (previous == null) close() else page = previous
    }
    KeyboardDismissDialog(onDismissRequest = ::back, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Surface(
            Modifier.widthIn(max = 608.dp).fillMaxWidth(0.92f).heightIn(max = 600.dp)
                .testTag("tablet-settings-dialog"),
            shape = LinearTokens.floating,
            color = linear.floating,
            border = linearFloatingBorder,
            shadowElevation = if (linear.dark) 16.dp else 10.dp,
            tonalElevation = 0.dp
        ) {
            if (usageOpen) TokenUsageScreen(model, ::back)
            else if (mcpOpen) McpScreen(model, Modifier.fillMaxWidth(), ::back)
            else if (secretsOpen) SecretsScreen(model, ::back)
            else if (engineOpen) NodeScreen(model, wide = false) { engineOpen = false }
            else Column(Modifier.fillMaxWidth().background(if (privacy) linear.floating else ProfileStyle.canvas)) {
                LinearTopBar(
                    title = { Text(if (privacy) pageTitle(model, Page.Privacy) else model.t("设置", "Settings")) },
                    containerColor = if (privacy) linear.floating else ProfileStyle.canvas,
                    navigationIcon = {
                        if (privacy) LinearIconAction("‹", model.t("返回设置", "Back to settings"), ::back)
                        else LinearIconAction("×", model.t("关闭设置", "Close settings"), close)
                    }
                )
                Column(
                    Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState()).padding(20.dp),
                    verticalArrangement = Arrangement.spacedBy(14.dp)
                ) {
                    if (privacy) PrivacyPolicyContent(model)
                    else {
                        ProfileHero(model) { accountOpen = true }
                        PaiEngineEntry(model) { engineOpen = true }
                        TokenUsageEntry(model) { usageOpen = true }
                        ProfileCard(model.t("扩展", "Extensions")) {
                            SecretsEntry(model) { secretsOpen = true }
                            ProfileDivider(icon = true)
                            McpEntry(model) { mcpOpen = true }
                        }
                        ProfilePreferences(model, model.t("通用", "General"))
                        ProfileCard(model.t("关于", "About")) {
                            Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).clickable { page = TabletSettingsPage.Privacy }
                                .testTag("tablet-settings-privacy").padding(horizontal = 15.dp),
                                verticalAlignment = Alignment.CenterVertically) {
                                PageGlyph(Page.Privacy, size = 20.dp, tint = linear.secondary)
                                Spacer(Modifier.width(12.dp))
                                Text(pageTitle(model, Page.Privacy), Modifier.weight(1f), color = linear.ink)
                                LinearChevronRight(color = linear.secondary, size = 14.dp)
                            }
                            ProfileDivider(icon = true)
                            AppVersionRow(model)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun AppVersionRow(model: AppModel) {
    Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(horizontal = 15.dp), horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically) {
        val tint = linear.secondary
        Canvas(Modifier.size(20.dp)) {
            val u = size.width / 20
            drawCircle(tint, 8*u, style = Stroke(1.5f*u))
            drawCircle(tint, u, Offset(10*u, 6.5f*u))
            drawLine(tint, Offset(10*u, 10*u), Offset(10*u, 14*u), 1.5f*u, StrokeCap.Round)
        }
        Spacer(Modifier.width(12.dp))
        Text(model.t("版本", "Version"), Modifier.weight(1f), color = linear.ink, style = MaterialTheme.typography.bodyMedium)
        Text("${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})", color = linear.secondary, style = LinearTokens.mono)
    }
}

@Composable
internal fun UploadTargetSetting(model: AppModel) {
    var expanded by remember { mutableStateOf(false) }
    val id = model.workspace.defaultUploadNodeId
    val nodes = model.workspace.nodes.filter { it.isUploadComputer }.distinctBy { it.node_id }
    val cloud = model.t("个人云空间", "Personal Cloud Space")
    fun label(node: Node) = "${node.displayName} · " + if (node.online) model.t("在线", "Online") else model.t("离线", "Offline")
    val selected = if (id == CLOUD_UPLOAD_TARGET) cloud else nodes.find { it.node_id == id }?.let(::label)
        ?: model.t("设备不可用", "Device unavailable")
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Box {
            ProfileOption(model.t("文件默认保存位置", "Default Save Location"), selected,
                Modifier.clickable(enabled = !model.busy) { expanded = true }.testTag("upload-target-picker")) {
                val tint = linear.secondary
                Canvas(Modifier.size(18.dp)) {
                    val u = size.width / 18
                    fun line(x: Int, y: Int, endX: Int, endY: Int) =
                        drawLine(tint, Offset(x*u, y*u), Offset(endX*u, endY*u), 1.5f*u, StrokeCap.Round)
                    line(2, 11, 2, 16); line(2, 16, 16, 16); line(16, 16, 16, 11)
                    line(9, 2, 9, 12); line(5, 6, 9, 2); line(9, 2, 13, 6)
                }
            }
            LinearDropdownMenu(expanded = expanded, onDismissRequest = { expanded = false }) {
                (listOf(CLOUD_UPLOAD_TARGET to cloud) + nodes.map { it.node_id to label(it) }).forEach { (target, name) ->
                    LinearDropdownItem(text = name, selected = target == id,
                        modifier = Modifier.testTag("upload-target-$target"),
                        onClick = { expanded = false; model.changeUploadTarget(target) })
                }
            }
        }
        model.uploadPreferenceError?.let { Text(it, color = linear.danger, style = MaterialTheme.typography.bodySmall) }
    }
}

@Composable
private fun PaiEngineEntry(model: AppModel, open: () -> Unit) {
    ProfileCard {
        Column(Modifier.fillMaxWidth().testTag("pai-engine").clickable(onClick = open)) {
            PaiEngineHeader(model)
            HorizontalDivider(Modifier.padding(horizontal = 15.dp), color = ProfileStyle.separator)
            Box(Modifier.padding(horizontal = 15.dp, vertical = 12.dp)) { CloudStorageUsage(model) }
        }
    }
}

@Composable
private fun PaiEngineHeader(model: AppModel) {
    val setup = model.workspace.cloudSetup
    val count = setup?.loggedInCount ?: 0
    val signedIn = if (count > 0) model.t("已登录 ${count} 个", "$count signed in") else null
    val summary = if (setup?.userManagedModels == false) model.t("平台统一配置", "Managed by the platform") else signedIn.orEmpty()
    Row(Modifier.fillMaxWidth().heightIn(min = 48.dp)
        .padding(horizontal = 15.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        val tint = linear.secondary
        Canvas(Modifier.size(20.dp)) {
            val u = size.width / 20
            drawRoundRect(tint, Offset(4*u,4*u), Size(12*u,12*u), CornerRadius(2*u), style = Stroke(1.5f*u))
            drawRect(tint, Offset(8*u,8*u), Size(4*u,4*u), style = Stroke(1.5f*u))
            for (i in listOf(7, 13)) for (edge in listOf(4, 16)) {
                val end = if (edge == 4) 1 else 19
                drawLine(tint, Offset(i*u,edge*u), Offset(i*u,end*u), 1.5f*u)
                drawLine(tint, Offset(edge*u,i*u), Offset(end*u,i*u), 1.5f*u)
            }
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(model.t("派派引擎", "Pai Engine"), style = MaterialTheme.typography.titleSmall, color = linear.ink)
            Text(summary.ifBlank { model.t("点击配置引擎", "Set up Pai Engine") }, color = linear.secondary,
                style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        LinearChevronRight(color = linear.secondary, size = 14.dp)
    }
}

@Composable
fun MeScreen(model: AppModel, wide: Boolean = false) {
    var usageOpen by remember { mutableStateOf(false) }
    if (usageOpen) {
        ReportDetailVisibility(true)
        TokenUsageScreen(model) { usageOpen = false }
        return
    }
    var mcpOpen by remember { mutableStateOf(false) }
    var secretsOpen by remember { mutableStateOf(false) }
    if (mcpOpen) {
        ReportDetailVisibility(true)
        McpScreen(model) { mcpOpen = false }
        return
    }
    if (secretsOpen) {
        ReportDetailVisibility(true)
        SecretsScreen(model) { secretsOpen = false }
        return
    }
    var accountOpen by rememberSaveable { mutableStateOf(false) }
    var engineOpen by rememberSaveable { mutableStateOf(false) }
    if (engineOpen) {
        NodeScreen(model, wide = false) { engineOpen = false }
        return
    }
    ReportDetailVisibility(accountOpen && !wide)
    if (accountOpen && !wide) {
        BackHandler { accountOpen = false }
        AccountCenter(model, false) { accountOpen = false }
        return
    }
    if (accountOpen) AccountCenter(model, true) { accountOpen = false }
    var logout by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxSize().background(ProfileStyle.canvas)) {
        PageTopBar(model, pageTitle(model, Page.Me), containerColor = ProfileStyle.canvas)
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.TopCenter) {
            Column(
                Modifier.widthIn(max = 560.dp).fillMaxHeight().fillMaxWidth()
                    .verticalScroll(rememberScrollState()).padding(horizontal = 15.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(16.dp)
            ) {
                ProfileHero(model) { accountOpen = true }
                PaiEngineEntry(model) { engineOpen = true }
                TokenUsageEntry(model) { usageOpen = true }
                ProfileCard(model.t("扩展", "Extensions")) {
                    if (!wide) {
                        MeEntry(model, pageTitle(model, Page.Projects), Page.Projects)
                        ProfileDivider(icon = true)
                    }
                    MeEntry(model, pageTitle(model, Page.Skills), Page.Skills)
                    ProfileDivider(icon = true)
                    SecretsEntry(model) { secretsOpen = true }
                    ProfileDivider(icon = true)
                    McpEntry(model) { mcpOpen = true }
                }
                if (!wide) ProfilePreferences(model, model.t("偏好设置", "Preferences"))
                ProfileCard(model.t("关于", "About")) {
                    MeEntry(model, pageTitle(model, Page.Privacy), Page.Privacy)
                    ProfileDivider(icon = true)
                    AppVersionRow(model)
                }
                ProfileCard {
                    LinearTextButton(
                        onClick = { logout = true }, enabled = !model.busy,
                        modifier = Modifier.fillMaxWidth().height(48.dp).testTag("me-signout"),
                        colors = ButtonDefaults.textButtonColors(contentColor = ProfileStyle.danger)
                    ) {
                        Text(if (model.preview) model.t("退出预览", "Exit preview") else model.t("退出登录", "Sign out"))
                    }
                }
                Spacer(Modifier.height(8.dp))
            }
        }
    }
    if (logout) SignOutConfirmation(model) { logout = false }
}

@Composable
internal fun PrivacyScreen(model: AppModel, wide: Boolean) {
    Column(Modifier.fillMaxSize().background(linear.canvas)) {
        PageTopBar(model, pageTitle(model, Page.Privacy), back = { model.page = Page.Me }, bell = wide)
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.TopCenter) {
            PrivacyPolicyContent(
                model,
                Modifier.widthIn(max = 720.dp).fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp)
            )
        }
    }
}

@Composable
private fun PrivacyPolicyContent(model: AppModel, modifier: Modifier = Modifier) {
    Column(modifier, verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Text(model.t("派派协作隐私政策", "PaiCo privacy policy"), style = MaterialTheme.typography.headlineSmall)
        val sections = listOf(
            model.t("账号与工作区", "Account and workspace") to model.t(
                "登录时使用邮箱和身份验证信息。派派协作在工作区中保存你创建的派派、会话、项目、技能和上传的附件，以提供跨端同步与协作。",
                "Your email and authentication information are used to sign in. PaiCo stores Pais, conversations, projects, skills and uploaded attachments in your workspace to provide synchronization and collaboration."
            ),
            model.t("设备与权限", "Devices and permissions") to model.t(
                "注册用于识别你的设备。通知权限用于接收提醒；照片和文件访问仅在你主动选择附件或接收目录时使用。你可以在系统设置中管理权限。",
                "Registration identifies your devices. Notification permission enables alerts. Photo and file access is used when you select attachments or a receiving folder. Manage permissions in system settings."
            ),
            model.t("模型与连接器", "Models and connectors") to model.t(
                "请求可能发送至你选择的模型、设备或配置的第三方连接器，以完成任务。第三方服务适用其自身的隐私政策。",
                "Requests may be sent to your selected model, device or configured third-party connector to complete tasks. Third-party services have their own privacy policies."
            ),
            model.t("数据管理", "Managing data") to model.t(
                "你可以在工作区查看、修改和删除会话、附件、派派及其他数据，也可以解除连接器绑定。退出登录会移除本机登录凭据；删除云端内容须在工作区执行。",
                "You can view, edit and delete conversations, attachments, Pais and other workspace data, and remove Pai connectors. Signing out removes local sign-in credentials; cloud content is deleted in the workspace."
            ),
            model.t("安全与隐私请求", "Security and privacy requests") to model.t(
                "请仅连接可信的设备和服务，避免在会话或附件中提交不必要的敏感信息。有关数据访问、更正、删除或隐私问题，请联系你的工作区服务运营方。",
                "Connect only trusted devices and services, and avoid sharing unnecessary sensitive information in conversations or attachments. For data access, correction, deletion or privacy questions, contact your workspace service operator."
            )
        )
        sections.forEach { (title, body) ->
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(title, style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold), color = linear.ink)
                Text(body, color = linear.secondary, style = MaterialTheme.typography.bodyMedium)
            }
        }
    }
}
