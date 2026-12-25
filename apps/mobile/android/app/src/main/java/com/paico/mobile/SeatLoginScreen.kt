package com.paico.mobile

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.time.Duration
import java.time.Instant

@Composable
internal fun SeatLoginScreen(model: AppModel, login: SeatLogin) = key(login) {
    val page = login.snapshot
    var choosing by remember { mutableStateOf(false) }
    var selected by remember(page) { mutableStateOf<SeatDevice?>(null) }
    var subscription by remember { mutableStateOf<Any?>(null) }
    val extension = model.seatSubscription
    val slot = subscription
    val home = page != null && page.limit < 20 && page.waiting == null && !login.cancelling
    BoxWithConstraints(Modifier.fillMaxSize().background(linear.canvas).safeDrawingPadding().padding(horizontal = 20.dp),
        contentAlignment = Alignment.Center) {
        if (home && !choosing && slot != null && extension != null) {
            fun dismiss(confirmed: Boolean) {
                if (subscription !== slot) return
                subscription = null
                if (confirmed && model.seatLogin === login && !model.signedIn) login.refresh()
            }
            BackHandler { dismiss(false) }
            Column { extension({ dismiss(false) }, { dismiss(true) }) }
            return@BoxWithConstraints
        }
        val button = Modifier.fillMaxWidth().heightIn(min = 48.dp)
        val cancel: @Composable () -> Unit = {
            LinearTextButton(login::cancel, button, enabled = !login.cancelling || login.failed) {
                Text(when {
                    !login.cancelling -> model.t("取消登录", "Cancel sign-in")
                    login.failed -> model.t("重试取消登录", "Retry cancellation")
                    else -> model.t("正在取消登录…", "Cancelling sign-in…")
                })
            }
        }
        if (home && !choosing) {
            val wide = maxWidth >= 680.dp
            val size = (if (wide) maxWidth * .46f else maxHeight - 325.dp).coerceIn(92.dp, 360.dp)
            val pitch: @Composable ColumnScope.() -> Unit = {
                SeatTitle(model.t("同时登录的设备已达上限", "Device limit reached"))
                Text(model.t("当前套餐支持 ${page.limit} 台设备同时在线。", "Your plan supports ${page.limit} devices at once."),
                    color = linear.secondary, textAlign = TextAlign.Center)
                if (extension != null) Text(
                    if (page.limit == 2) model.t("升级后可选 4 台或 20 台。", "Upgrade to use 4 or 20 devices.")
                    else model.t("升级后可同时在线 20 台。", "Upgrade to use 20 devices."),
                    color = linear.secondary, textAlign = TextAlign.Center)
            }
            val actions: @Composable ColumnScope.() -> Unit = {
                if (extension != null) LinearPrimaryButton({ subscription = Any() }, button) {
                    Text(model.t("升级套餐", "Upgrade plan"))
                }
                LinearSecondaryButton({ choosing = true }, button) {
                    Text(model.t("退出一台设备以继续", "Sign out a device to continue"))
                }
                cancel()
            }
            if (wide) Row(Modifier.widthIn(max = 950.dp).fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceEvenly) {
                SeatGraphic(size)
                Column(Modifier.widthIn(max = 340.dp).weight(1f, fill = false).verticalScroll(rememberScrollState()).padding(10.dp),
                    horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    pitch()
                    Spacer(Modifier.height(12.dp))
                    actions()
                }
            } else Column(Modifier.widthIn(max = 440.dp).fillMaxSize().padding(vertical = 8.dp),
                horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Column(Modifier.weight(1f).verticalScroll(rememberScrollState()), horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.Center) {
                    SeatGraphic(size)
                    pitch()
                }
                actions()
            }
            return@BoxWithConstraints
        }

        Column(Modifier.widthIn(max = 560.dp).fillMaxSize().padding(vertical = 8.dp), horizontalAlignment = Alignment.CenterHorizontally) {
            when {
                login.cancelling || page == null || page.waiting != null -> {
                    Column(Modifier.weight(1f).verticalScroll(rememberScrollState()), horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.Center) {
                        if (!login.failed) CircularProgressIndicator(Modifier.size(36.dp), color = linear.railActiveFg, strokeWidth = 3.dp)
                        if (login.cancelling && login.failed) SeatTitle(model.t("暂时无法取消登录", "Couldn’t cancel sign-in"))
                        else if (!login.cancelling && page?.waiting != null) {
                            SeatTitle(model.t("正在等待登录", "Waiting to sign in"))
                            Text(model.t("${page.waiting} 正在执行任务。当前任务不会中断，名额释放后将自动登录。",
                                "${page.waiting} will finish its current task without interruption. You’ll sign in automatically when it finishes."),
                                textAlign = TextAlign.Center, color = linear.secondary)
                        }
                    }
                }
                else -> {
                    BackHandler(home && !login.busy) { choosing = false }
                    Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                        if (home) Box(Modifier.align(Alignment.CenterStart).size(48.dp).clip(CircleShape)
                            .clickable(enabled = !login.busy, role = Role.Button) { choosing = false }
                            .semantics { contentDescription = model.t("返回", "Back") }.rotate(180f),
                            contentAlignment = Alignment.Center) { LinearChevronRight(linear.ink, 20.dp) }
                        Text(model.t("选择要退出的设备", "Choose a device to sign out"),
                            Modifier.padding(horizontal = if (home) 48.dp else 0.dp, vertical = 14.dp),
                            fontSize = 19.sp, fontWeight = FontWeight.Bold, color = linear.ink, textAlign = TextAlign.Center)
                    }
                    Column(Modifier.weight(1f).verticalScroll(rememberScrollState())) {
                        val (recommended, others) = page.devices.partition { it.recommended }
                        for (group in listOf(recommended, others)) {
                            if (group.isEmpty()) continue
                            val ranked = group === recommended
                            Text(if (ranked) model.t("推荐退出", "Recommended") else model.t("其他设备", "Other devices"),
                                Modifier.padding(top = 20.dp, bottom = 8.dp), color = linear.secondary, fontSize = 14.sp)
                            Column(Modifier.fillMaxWidth().clip(LinearTokens.xl).background(linear.panel)) {
                                group.forEachIndexed { index, device ->
                                    SeatDeviceRow(model, device, if (ranked) index + 1 else null, !login.busy) { selected = device }
                                }
                            }
                        }
                        if (page.devices.isEmpty()) Text(model.t("暂无可退出的设备", "No devices available to sign out"), color = linear.secondary)
                    }
                    val target = selected
                    if (target != null) {
                        val close = { selected = null }
                        LinearDialog(onDismissRequest = close, title = { Text(model.t("确认退出设备", "Sign out device?")) },
                            text = { Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                Text(target.name, fontWeight = FontWeight.SemiBold)
                                Text(if (target.busy) model.t("该设备有正在执行的任务，将在当前任务完成后自动下线。当前任务不会中断。",
                                    "This device will sign out automatically after its current task finishes. The task won’t be interrupted.")
                                else model.t("确认后，该设备将退出登录，这台设备将使用空出的名额登录。",
                                    "This device will be signed out so you can sign in here."))
                            } },
                            confirmButton = {
                                LinearPrimaryButton({ close(); login.swap(target) }) {
                                    Text(if (target.busy) model.t("等待任务完成后退出", "Sign out after task") else model.t("确认退出并登录", "Sign out and sign in"))
                                }
                            }, dismissButton = { LinearTextButton(close) { Text(model.t("取消", "Cancel")) } })
                    }
                }
            }
            if (login.failed && !login.cancelling) LinearTextButton(login::refresh, button) {
                Text(model.t("无法确认设备状态，点击重试", "Couldn’t check devices. Retry"), color = linear.danger)
            }
            if (login.busy && !login.cancelling) CircularProgressIndicator(Modifier.size(22.dp), strokeWidth = 2.dp)
            cancel()
        }
    }
}

@Composable
private fun SeatTitle(title: String) {
    Text(title, Modifier.padding(top = 16.dp, bottom = 10.dp), fontSize = 24.sp, lineHeight = 32.sp,
        fontWeight = FontWeight.Bold, color = linear.ink, textAlign = TextAlign.Center)
}

@Composable
private fun SeatDeviceRow(model: AppModel, device: SeatDevice, rank: Int?, enabled: Boolean, choose: () -> Unit) {
    Row(Modifier.fillMaxWidth().clickable(enabled && !device.draining, role = Role.Button, onClick = choose).padding(14.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Box(Modifier.size(34.dp).background(linear.selectionBg, CircleShape), contentAlignment = Alignment.Center) {
            if (rank != null) Text("$rank", color = linear.railActiveFg, fontWeight = FontWeight.Bold)
            else DeviceIcon(when (device.kind) { "web" -> "browser"; "phone" -> "ios"; else -> device.kind })
        }
        Column(Modifier.weight(1f)) {
            Text(device.name, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis, color = linear.ink)
            val kind = when (device.kind) {
                "web" -> "Web"
                "phone" -> model.t("手机", "Phone")
                "tablet" -> model.t("平板", "Tablet")
                else -> model.t("电脑", "Computer")
            }
            val status = when {
                device.draining -> model.t("正在退出", "Signing out")
                device.busy -> model.t("正在执行任务", "Running a task")
                device.connected -> model.t("在线空闲", "Online, idle")
                else -> model.t("离线，仍占名额", "Offline, still signed in")
            }
            val days = device.lastUsed?.let { Duration.between(it, Instant.now()).toDays() } ?: 0L
            val age = if (device.busy || days < 1) "" else model.t(" · $days 天未使用", " · Last used ${days}d ago")
            Text("$kind · $status$age", fontSize = 13.sp, lineHeight = 18.sp, color = if (device.busy) linear.warning else linear.secondary)
        }
        if (!device.draining) LinearChevronRight()
    }
}

@Composable
private fun SeatGraphic(width: Dp) {
    val accent = linear.railActiveFg
    val fill = linear.panel
    Box(Modifier.width(width).aspectRatio(1.25f), contentAlignment = Alignment.Center) {
        Canvas(Modifier.fillMaxSize()) {
            val radius = size.minDimension * .48f
            drawCircle(Brush.radialGradient(listOf(accent.copy(.26f), accent.copy(0f)), radius = radius), radius)
            for (r in listOf(.53f, .85f)) drawCircle(accent.copy(.24f), radius * r, style = Stroke(1.dp.toPx()))
            for (i in 0..11) {
                val angle = i * Math.PI / 6
                val point = center + Offset(kotlin.math.cos(angle).toFloat(), kotlin.math.sin(angle).toFloat()) * radius * .85f
                drawCircle(accent.copy(.45f), radius * .018f, point)
            }
        }
        BrandIcon(Modifier.size(width * .28f))
        for ((type, x, y) in listOf(Triple("desktop", -.26f, -.2f), Triple("ios", .29f, -.15f), Triple("browser", .10f, .31f))) {
            Box(Modifier.offset(width * x, width * y).size(width * .19f).background(fill, CircleShape), contentAlignment = Alignment.Center) {
                DeviceIcon(type, Modifier.size(width * .12f), accent)
            }
        }
    }
}
