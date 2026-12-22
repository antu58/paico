package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.runtime.*
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.dp
import androidx.test.espresso.Espresso
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.withContext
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
        var devices by mutableStateOf(false)
        compose.setContent {
            Theme(dark = devices) {
                HostAccessGuide(devices, if (devices) "b" else "a", refreshing, failed,
                    refresh = { refreshing = true }, back = if (devices) ({ devices = false }) else null)
            }
        }
        text("自己的电脑").assertHeightIsAtLeast(48.dp)
        shot("choices")
        text("自己的电脑").performClick()
        text("接入自己的电脑").assertIsDisplayed()
        shot("desktop")
        compose.onNodeWithContentDescription("返回").performClick()
        text("自建 Server").performClick()
        text("刷新状态").performScrollTo().performClick()
        text("正在刷新…").assertIsNotEnabled()
        compose.runOnIdle { refreshing = false; failed = true }
        text("刷新失败，请重试。").assertExists()
        compose.runOnIdle { devices = true; failed = false }
        text("Add device").assertIsDisplayed()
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
            text("刷新状态").performClick()
        }
        compose.runOnIdle { assertEquals(4, checks) }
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

    @Test fun privateRead() {
        var account by mutableStateOf("A")
        var pai by mutableStateOf("first")
        var host by mutableStateOf("Studio PC")
        var online by mutableStateOf<Boolean?>(false)
        var generation by mutableLongStateOf(0L)
        var reads = 0
        val gate = CompletableDeferred<String>()
        compose.setContent {
            val en = account == "B"
            Theme(dark = en) {
                PaiHostMemory(en, account, pai, host, host, online, generation, back = {}) {
                    when (++reads) {
                        1 -> withContext(NonCancellable) { gate.await() }
                        2 -> "先写结论"
                        3 -> error("private diagnostic")
                        4 -> ""
                        5 -> "fresh"
                        else -> "new generation"
                    }
                }
            }
        }
        text("所在电脑离线，暂无法查看本机记忆。").assertIsDisplayed()
        compose.runOnIdle { assertEquals(0, reads); online = true }
        compose.runOnIdle { assertEquals(1, reads); host = "Home NAS" }
        text("先写结论").assertIsDisplayed()
        compose.runOnIdle { gate.complete("stale host") }
        text("stale host").assertDoesNotExist()
        text("来自 Home NAS").assertIsDisplayed()
        shot("memory")
        compose.runOnIdle { online = null }
        text("先写结论").assertDoesNotExist()
        compose.runOnIdle { online = true }
        text("private diagnostic").assertDoesNotExist()
        text("重试").performClick()
        text("还没有长期记忆。").assertIsDisplayed()
        compose.runOnIdle { pai = "second" }
        text("fresh").assertIsDisplayed()
        compose.runOnIdle { account = "B" }
        text("fresh").assertDoesNotExist()
        text("new generation").assertIsDisplayed()
        compose.runOnIdle { generation++ }
        compose.runOnIdle { assertEquals(7, reads); online = false }
        text("new generation").assertDoesNotExist()
        text("Offline").assertIsDisplayed()
        shot("offline")
    }
}
