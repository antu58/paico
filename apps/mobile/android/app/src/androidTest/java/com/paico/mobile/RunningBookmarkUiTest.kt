package com.paico.mobile

import android.content.pm.ActivityInfo
import android.content.res.Configuration
import android.view.WindowInsets
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

internal fun androidx.compose.ui.test.junit4.AndroidComposeTestRule<*, MainActivity>.waitForChatKeyboard() {
    val view = activity.window.decorView
    val input = onNodeWithTag("composer-input")
    var last = androidx.compose.ui.geometry.Rect.Zero
    var since = 0L
    waitUntil(5_000) {
        val bounds = input.fetchSemanticsNode().boundsInWindow
        val now = android.os.SystemClock.uptimeMillis()
        val inset = view.rootWindowInsets.getInsets(WindowInsets.Type.ime()).bottom
        if (bounds != last || inset == 0 || bounds.bottom > view.height - inset + 1) since = now
        last = bounds
        now - since >= 250
    }
}

@RunWith(AndroidJUnit4::class)
class RunningBookmarkUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun lightEnglish() = verify(Appearance.light, Language.en)
    @Test fun darkChinese() = verify(Appearance.dark, Language.zh)

    @Test fun runningSummaries() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val dark = InstrumentationRegistry.getArguments().getString("theme") == "dark"
        val longTask = if (dark) "ExhibitionCatalogue".repeat(12) else "整理展览目录\n\n" + "核对每幅作品的名称、编号和展厅位置。".repeat(10)
        val fixture = PreviewEndpoint(false)
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?) =
                fixture.request(path, method, body).also { response ->
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        response.asJsonObject.rows("workers").filter { it.str("session_id") == "s-3" }.forEach {
                            it.addProperty("task", longTask)
                            if (it.str("id") == "w-queued") it.addProperty("log_summary", "整理目录")
                        }
                    }
                }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(if (dark) Appearance.dark else Appearance.light) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-3") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-3" && !model.busy }
        compose.onNodeWithTag("chat-activity").performClick()
        val row = compose.onNodeWithTag("device-demo-mac")
        val stop = compose.onNodeWithTag("stop-device-demo-mac")
        val layouts = mutableListOf<TextLayoutResult>()
        row.performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
        val title = layouts.first()
        captureUxScreenshot("summaries")
        assertEquals(1, title.lineCount)
        assertFalse(title.layoutInput.text.text.contains(longTask.takeLast(24)))
        row.assertIsDisplayed()
        compose.onNodeWithTag("device-demo-linux").assertTextContains("Linux")
        assertEquals(row.fetchSemanticsNode().boundsInRoot.center.y, stop.fetchSemanticsNode().boundsInRoot.center.y, 1f)
        stop.assertWidthIsAtLeast(48.dp).assertHeightIsAtLeast(48.dp).performClick()
        compose.onNodeWithTag("confirm-activity-stop").performClick()
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("stop-device-demo-mac").fetchSemanticsNodes().isEmpty() }
        compose.onNodeWithTag("stop-device-demo-linux").assertIsDisplayed()
        androidx.test.espresso.Espresso.pressBack()
    }

    @Test fun rotatePhoneSheet() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-3") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-3" && !model.busy }
        compose.onNodeWithTag("chat-activity").performClick()
        val original = compose.activity.requestedOrientation
        try {
            compose.activity.requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_LANDSCAPE
            compose.waitUntil(10_000) { compose.activity.resources.configuration.orientation == Configuration.ORIENTATION_LANDSCAPE }
            compose.onNodeWithTag("chat-activity").assertIsDisplayed()
            compose.onNodeWithTag("stop-device-demo-mac").performScrollTo().assertIsDisplayed()
            captureUxScreenshot("running-landscape")
        } finally {
            compose.activity.requestedOrientation = original
        }
    }

    private fun verify(appearance: Appearance, language: Language) {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrumentation.targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        fun open(id: String, bot: String = "bot-1") {
            compose.runOnIdle { model.openChat(bot, id) }
            compose.waitUntil(10_000) { model.viewedConversation == id && !model.busy }
        }
        val name = "mobile-ux-${appearance.name}-${language.name}"
        val bookmark = compose.onNodeWithTag("chat-activity")
        val sheet = compose.onNodeWithTag("stop-device-demo-mac")
        val input = compose.onNodeWithTag("composer-input")
        fun imeVisible() = compose.activity.window.decorView.rootWindowInsets?.isVisible(WindowInsets.Type.ime()) == true
        fun shot(scene: String) = captureUxScreenshot("$name-$scene")

        open("s-1")
        bookmark.assertDoesNotExist()
        open("s-5", "bot-2")
        bookmark.assertDoesNotExist()
        open("s-3")
        val label = if (language == Language.en) "2 devices at work" else "2 台设备在工作"
        bookmark.assertIsDisplayed().assertTextEquals(if (language == Language.en) "In progress" else "进行中").performClick()
        compose.onNodeWithText(label).assertIsDisplayed()
        sheet.assertIsDisplayed()
        compose.onNodeWithTag("stop-device-demo-linux").assertIsDisplayed()
        shot("panel")
        androidx.test.espresso.Espresso.pressBack()
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("stop-device-demo-mac").fetchSemanticsNodes().isEmpty() }
        sheet.assertDoesNotExist()
        open("s-1")
        sheet.assertDoesNotExist()
        bookmark.assertDoesNotExist()

        open("s-3")
        input.performTouchInput { click() }.performTextInput("Check")
        compose.waitUntil(5_000) { imeVisible() }
        input.assertIsFocused()
        shot("keyboard")
        bookmark.performClick()
        sheet.assertIsDisplayed()
        androidx.test.espresso.Espresso.pressBack()
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("chat-panel").fetchSemanticsNodes().isEmpty() }
        sheet.assertDoesNotExist()
        input.assertIsFocused().assertTextContains("Check")
        val longDraft = "Check the latest revision. 请保留未发送的草稿。\n".repeat(6)
        input.performTextReplacement(longDraft)
        input.assertTextContains(longDraft).assertIsFocused()
        compose.waitForIdle()
        shot("long-draft")
        val keyboardTop = compose.runOnIdle {
            val view = compose.activity.window.decorView
            view.height - view.rootWindowInsets.getInsets(WindowInsets.Type.ime()).bottom
        }
        compose.onNodeWithTag("chat-history").assertHeightIsAtLeast(72.dp)
        val send = compose.onNodeWithTag("composer-send").assertIsDisplayed().assertIsEnabled()
        for (control in listOf(input, send)) {
            assertTrue(control.fetchSemanticsNode().boundsInWindow.bottom <= keyboardTop + 1f)
        }
        input.performTextReplacement("Check")
        compose.waitForChatKeyboard()
        compose.onNodeWithTag("chat-history").performTouchInput { click(Offset(9.dp.toPx(), height * 0.7f)) }
        compose.waitUntil(5_000) { !imeVisible() }
        input.assertIsNotFocused().assertTextContains("Check")
        shot("keyboard-dismissed")

        input.performTouchInput { click() }
        compose.waitUntil(5_000) { imeVisible() }
        compose.onNodeWithTag("composer-send").assertIsEnabled().performTouchInput { click() }
        compose.waitUntil(10_000) {
            model.book.sessions.single { it.id == "s-3" }.messages.count { it.text == "Check" } == 1
        }
        open("s-1")
        fun event(kind: String, seq: Int, text: String = "") = WorkspaceEvent(
            seq.toString(), "chat.stream.$kind", "s-1", json("session_id" to "s-1", "bot_id" to "bot-1",
                "turn_id" to "ux-turn", "seq" to seq, "delta" to text), "session")
        compose.runOnIdle { model.receiveLiveStream(event("start", 0)) }
        compose.onNodeWithTag("chat-thinking").assertIsDisplayed()
        compose.onNodeWithTag("runtime-reply").assertDoesNotExist()
        compose.onNodeWithTag("stop-ux-turn").assertIsDisplayed()
        bookmark.assertDoesNotExist()
        shot("thinking")
        compose.runOnIdle { model.receiveLiveStream(event("delta", 1, "First token")) }
        compose.onNodeWithText("First token").assertIsDisplayed()
        compose.onNodeWithTag("chat-thinking").assertDoesNotExist()
        shot("first-token")
    }
}
