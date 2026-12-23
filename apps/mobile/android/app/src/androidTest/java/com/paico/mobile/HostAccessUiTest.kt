package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.runtime.*
import com.google.gson.JsonObject
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.test.espresso.Espresso
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.withContext
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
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

    @Test fun nameOnly() {
        var account by mutableStateOf("A")
        val names = mutableListOf<String>()
        val gate = CompletableDeferred<Unit>()
        compose.setContent {
            Theme(dark = true) {
                FirstPaiForm(true, account, "id", "Studio PC") {
                    names += it
                    gate.await()
                    if (names.size == 1) error("private diagnostic")
                }
            }
        }
        val name = compose.onNode(hasSetTextAction())
        text("Enter a name").assertIsDisplayed()
        name.performTextInput("  ")
        text("Create Pai").assertIsNotEnabled()
        name.performTextReplacement("  Orbit  ")
        Espresso.closeSoftKeyboard()
        shot("name")
        text("Create Pai").performSemanticsAction(SemanticsActions.OnClick) { it(); it() }
        text("Creating…").assertIsNotEnabled()
        compose.runOnIdle { assertEquals(listOf("Orbit"), names); gate.complete(Unit) }
        text("Couldn’t create your Pai. Try again.").assertExists()
        text("private diagnostic").assertDoesNotExist()
        text("Create Pai").performClick()
        text("Creating…").assertIsNotEnabled()
        compose.runOnIdle { assertEquals(listOf("Orbit", "Orbit"), names) }
        compose.runOnIdle { account = "B" }
        text("Enter a name").assertIsDisplayed()
        text("Create Pai").assertIsNotEnabled()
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

    @Test fun privateRead() {
        var sync by mutableStateOf(host("A").apply { update(false) })
        var pai by mutableStateOf(first)
        var visible by mutableStateOf(true)
        var reads = 0
        val marker = "late-" + java.util.UUID.randomUUID()
        val gate = CompletableDeferred<String>()
        val endpoint = object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonObject {
                assertEquals("GET", method)
                assertEquals("/api/v1/bots/$pai/memory", path)
                val lease = sync.memoryLease(pai, null)!!
                val value = when (++reads) {
                    1 -> withContext(NonCancellable) { gate.await() }
                    2 -> "先写结论"
                    3 -> error("private diagnostic")
                    4 -> ""
                    5 -> marker
                    else -> "new generation"
                }
                return json("host_node_id" to lease.hostId, "host_epoch" to lease.epoch,
                    "host_revision" to lease.revision, "content" to value)
            }
        }
        compose.setContent {
            val en = sync.account.userId == "B"
            Theme(dark = en) {
                if (visible) PaiHostMemory(en, sync, pai, endpoint, back = { visible = false })
            }
        }
        text("工作电脑离线，暂时无法查看记忆").assertIsDisplayed()
        compose.runOnIdle { assertEquals(0, reads); sync.update(true) }
        compose.runOnIdle { assertEquals(1, reads); sync.update(true, moved = true) }
        text("先写结论").assertIsDisplayed()
        compose.runOnIdle { gate.complete("stale host") }
        text("stale host").assertDoesNotExist()
        text("来自 Home NAS").assertDoesNotExist()
        shot("memory")
        compose.runOnIdle { sync.connectionReady(false) }
        text("先写结论").assertDoesNotExist()
        compose.runOnIdle { sync.connectionReady(true) }
        compose.runOnIdle { assertEquals(2, reads); sync.update(true, moved = true) }
        text("private diagnostic").assertDoesNotExist()
        text("重试").performClick()
        text("还没有长期记忆。").assertIsDisplayed()
        compose.runOnIdle { pai = second }
        text(marker).assertIsDisplayed()
        compose.runOnIdle { sync.close(); sync = host("B").apply { update(true) } }
        text(marker).assertDoesNotExist()
        text("new generation").assertIsDisplayed()
        compose.runOnIdle { sync.event(WorkspaceEvent("1", "bot.memory.changed", second, json())) }
        compose.runOnIdle { assertEquals(7, reads) }
        compose.activityRule.scenario.moveToState(Lifecycle.State.STARTED)
        compose.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
        text("new generation").assertDoesNotExist()
        compose.runOnIdle { sync.foreground(true); sync.update(false) }
        text("The computer is offline. Memory is unavailable.").assertIsDisplayed()
        shot("offline")
        compose.runOnIdle { sync.update(true) }
        text("new generation").assertIsDisplayed()
        compose.onNodeWithContentDescription("Back").performClick()
        text("new generation").assertDoesNotExist()
        val context = compose.activity
        assertEquals(EXPECTED_UI_TEST_APP_ID, context.packageName)
        for (dir in listOf(context.filesDir, context.noBackupFilesDir, context.cacheDir,
            context.dataDir.resolve("shared_prefs"), context.dataDir.resolve("databases"))) {
            assertFalse(dir.walkTopDown().filter { it.isFile }.any { it.readText().contains(marker) })
        }
    }
}
