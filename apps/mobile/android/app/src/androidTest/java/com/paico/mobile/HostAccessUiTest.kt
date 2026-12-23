package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.runtime.*
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.dp
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

/** Use the isolated APK and screenshot steps in README.md, selecting HostAccessUiTest. */
class HostAccessUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    @Composable
    private fun Theme(dark: Boolean, content: @Composable () -> Unit) {
        SideEffect {
            val bars = compose.activity.window.insetsController
            val light = android.view.WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS
            bars?.setSystemBarsAppearance(if (dark) 0 else light, light)
        }
        LinearTheme(dark, content)
    }

    private fun text(value: String) = compose.onNodeWithText(value)
    private fun shot(scene: String) {
        compose.waitForIdle()
        captureUxScreenshot("host-$scene")
    }

    @Test fun guideAndRefresh() {
        var refreshing by mutableStateOf(false)
        var failed by mutableStateOf(false)
        var english by mutableStateOf(false)
        compose.setContent {
            Theme(dark = english) {
                val sync = remember(english) { host(if (english) "B" else "A") }
                HostAccessGuide(english, sync, refreshing, failed,
                    refresh = { refreshing = true })
            }
        }
        text("自己的电脑").assertHeightIsAtLeast(48.dp)
        shot("choices")
        text("自己的电脑").performClick()
        text("接入自己的电脑").assertIsDisplayed()
        shot("desktop")
        compose.onNodeWithContentDescription("返回").performClick()
        text("自建 Server").performClick()
        text("刷新状态").assertDoesNotExist()
        compose.runOnIdle { failed = true }
        text("重试").performScrollTo().performClick()
        text("重试").assertIsNotEnabled()
        compose.runOnIdle { refreshing = false }
        compose.runOnIdle { english = true; failed = false }
        text("Where will your Pai run?").assertIsDisplayed()
        text("Your own server").performClick()
        text("Connect a server").assertIsDisplayed()
        shot("server")
    }

    @Test fun waiting() {
        var state by mutableStateOf(HostWait.Loading)
        var checks = 0
        compose.setContent {
            Theme(dark = false) {
                HostWaitPage(false, state, refreshing = false) { checks++ }
            }
        }
        text("正在确认设备状态…").assertIsDisplayed()
        text("刷新状态").assertDoesNotExist()
        for ((reason, label) in listOf(HostWait.Failed to "无法获取设备状态", HostWait.Offline to "等待设备上线",
            HostWait.Configuring to "设备已接入，等待智能体就绪", HostWait.Disabled to "所有智能体都已停用")) {
            compose.runOnIdle { state = reason }
            text(label).assertIsDisplayed()
            text("创建派派").assertDoesNotExist()
            text("刷新状态").assertDoesNotExist()
            if (reason == HostWait.Failed) text("重试").performClick() else text("重试").assertDoesNotExist()
        }
        compose.runOnIdle { assertEquals(1, checks) }
        shot("disabled")
    }

    private fun host(owner: String) = HostSync(HostAccount("test", owner, 1)).apply {
        foreground(true)
        connectionReady(true)
    }

    private val first = "a".repeat(32)
    private val second = "b".repeat(32)

    private fun HostSync.update(online: Boolean, moved: Boolean = false, grant: Boolean = false) {
        val host = if (moved) "nas" else "studio"
        val node = json("node_id" to host, "name" to if (moved) "Home NAS" else "Studio PC",
            "device_type" to "server", "host_protocol" to 1, "owned" to true, "host_attached" to true,
            "host_configured" to true, "host_ready" to false, "host_revision" to host, "online" to online,
            "all_agents_disabled" to true, "capabilities" to json("memory_read" to true))
        val bots = listOf(first, second).map {
            json("id" to it, "name" to "Orbit", "kind" to if (it == first) "secretary" else "member",
                "host_node_id" to host, "host_epoch" to if (moved) 2 else 1, "host_online" to online,
                "availability" to if (online) "agent_unavailable" else "host_offline", "online" to false,
                "chat" to null, "effective_chat" to null)
        }
        val onboarding = json("stage" to "complete", "ever_configured" to true, "setup_host_node_id" to host,
            "configured_host_node_ids" to listOf(host), "ready_host_node_ids" to emptyList<String>(),
            "first_bot_id" to first, "first_session_id" to null, "can_create_first" to false,
            "extensions" to json("host_acquisition" to grant))
        assertEquals(HostResult.Applied, finish(begin()!!, json("host_schema_version" to 1,
            "cursor" to "opaque", "onboarding" to onboarding, "nodes" to listOf(node), "bots" to bots)))
    }

    @Test fun extensionRequiresLiveGrant() {
        val sync = host("A").apply { update(true) }
        val extensions = HostExtensions(acquisition = mapOf(HostSlot.Acquire to {
            HostOption("Sample", "Details", { DeviceIcon("desktop") }) {}
        }))
        compose.setContent {
            Theme(dark = false) { HostAccessGuide(false, sync, false, false, {}, extensions = extensions) }
        }
        text("Sample").assertDoesNotExist()
        compose.runOnIdle { sync.update(true, grant = true) }
        text("Sample").assertIsDisplayed().assertHasClickAction().assertHeightIsAtLeast(48.dp)
        val server = text("自建 Server").getUnclippedBoundsInRoot()
        val third = text("Sample").getUnclippedBoundsInRoot()
        assertEquals(server.left, third.left)
        assertEquals(server.right, third.right)
        check(third.top > server.bottom)
        compose.runOnIdle { sync.event(WorkspaceEvent("1", "profile.updated", "", json())) }
        text("Sample").assertDoesNotExist()
    }

    @Test fun memorySummaryRequiresLivePermission() {
        val sync = host("A").apply { update(false) }
        val client = HostClient(sync, PreviewEndpoint(false),
            HostExtensions(memorySummary = { json("updated_at" to null) }))
        compose.setContent {
            Theme(false) { MemorySummaryRow(false, client, sync.baseline!!.bots.getValue(first)) }
        }
        text("设备离线").assertIsDisplayed()
        compose.runOnIdle { sync.update(true) }
        text("暂无").assertIsDisplayed()
        compose.onNodeWithTag("host-memory").assertHasNoClickAction()
        compose.runOnIdle { sync.connectionReady(false) }
        text("暂无").assertDoesNotExist()
        text("确认中…").assertIsDisplayed()
    }
}
