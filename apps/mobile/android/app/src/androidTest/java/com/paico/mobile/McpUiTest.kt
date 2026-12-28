package com.paico.mobile

import android.view.WindowInsets
import android.view.inspector.WindowInspector
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.delay
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import java.util.UUID

class McpUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun lightChinese() = verify(Language.zh, Appearance.light)
    @Test fun darkEnglish() = verify(Language.en, Appearance.dark)

    @Test fun retryEmptyDarkEnglish() = verify(Language.en, Appearance.dark, "empty")
    @Test fun retryEmptyLightChinese() = verify(Language.zh, Appearance.light, "empty")
    @Test fun addFormDarkEnglish() = verify(Language.en, Appearance.dark, "form")

    private fun verify(language: Language, appearance: Appearance, only: String? = null) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(language == Language.en)
        var loads = 0
        var refreshes = 0
        var creates = 0
        var patches = 0
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (!path.startsWith("/api/v1/mcp-servers")) return preview.request(path, method, body)
                when {
                    method == "GET" && ++loads == 1 -> throw java.io.IOException()
                    path.endsWith("/refresh") && ++refreshes == 1 ->
                        throw ApiFailure(502, json("code" to "MCP_UNSAFE_RESPONSE", "message" to "upstream"))
                    method == "POST" && !path.endsWith("/refresh") -> {
                        if (++creates == 1) throw ApiFailure(502, json("code" to "MCP_REMOTE_ERROR"))
                        assertTrue(body!!.getAsJsonObject("headers").has("Authorization"))
                        delay(350)
                    }
                    method == "PATCH" -> when (++patches) {
                        1 -> assertEquals(0, body!!.getAsJsonObject("headers").size())
                        2 -> throw ApiFailure(409, json("code" to "VERSION_CONFLICT"))
                        3 -> throw java.net.SocketTimeoutException()
                    }
                }
                return preview.request(path, method, body).also {
                    if (it.isJsonObject && method != "DELETE" && refreshes < 2) {
                        val description = model.t("查看指定城市今天和未来几天的气温、降水和风速。", "Check temperature, rainfall and wind for the city. ")
                        it.asJsonObject.add("tools", gson.toJsonTree(listOf(McpServer.Tool("forecast", description.repeat(8)))))
                    }
                }
            }
        }
        fun node(tag: String) = compose.onNodeWithTag("mcp-$tag", useUnmergedTree = true)
        fun await(tag: String) {
            compose.waitUntil(8_000) { compose.onAllNodesWithTag("mcp-$tag", useUnmergedTree = true)
                .fetchSemanticsNodes(atLeastOneRootRequired = false).isNotEmpty() }
        }
        fun click(tag: String) { await(tag); node(tag).performClick() }
        fun visible(tag: String): SemanticsNodeInteraction {
            await(tag)
            val target = node(tag)
            var previous: androidx.compose.ui.geometry.Rect? = null
            compose.waitUntil(8_000) {
                val item = target.fetchSemanticsNode()
                val rect = item.boundsInWindow
                val stable = rect == previous
                previous = rect
                stable && rect.height >= item.size.height - 1 && rect.width >= item.size.width - 1 && target.isDisplayed()
            }
            return target.assertIsEnabled().assertIsDisplayed()
        }
        fun waitForKeyboard() {
            compose.waitUntil(8_000) {
                WindowInspector.getGlobalWindowViews().any {
                    it.hasWindowFocus() && it.rootWindowInsets?.isVisible(WindowInsets.Type.ime()) == true
                }
            }
        }
        fun shot(name: String) {
            compose.waitForIdle()
            captureUxScreenshot("mcp611-${language.name}-$name")
        }
        compose.startPostLoginFlow {
            compose.runOnIdle {
                model.changeLanguage(language)
                model.changeAppearance(appearance)
                model.enterPreview(endpoint)
            }
        }
        compose.waitUntil(10_000) { !model.busy }
        val wide = compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty()
        if (!wide) compose.onNodeWithTag("nav-Me").performClick()
        val entry = compose.onNodeWithTag(if (wide) "rail-Mcp" else "me-entry-Mcp")
        if (!wide) entry.performScrollTo()
        entry.assertIsDisplayed()
        if (only == null) shot("entry")
        assertEquals(0, loads)
        val empty = compose.onNodeWithText(model.t("暂无 MCP 服务", "No MCP servers yet"))
        entry.performClick()
        await("error")
        empty.assertDoesNotExist()
        node("add").assertIsNotEnabled()
        if (only == null) shot("failure")
        click("retry")
        visible("add")
        empty.assertIsDisplayed()
        node("name").assertDoesNotExist()
        assertEquals(2, loads)
        compose.onNodeWithTag("river-Crossing", useUnmergedTree = true).assertIsDisplayed()
        if (wide) compose.onNodeWithTag("river-Drift", useUnmergedTree = true).assertIsDisplayed()
        if (only != "form") shot("empty")
        if (only == "empty") return
        click("add")
        visible("add-header")
        visible("name")
        node("save").assertIsNotEnabled()
        shot("form")
        if (only == "form") return
        node("name").performTextInput(model.t("天气", "Weather"))
        node("url").performTouchInput { click(center) }
        waitForKeyboard()
        node("url").performTextInput("https://weather.example.org/mcp")
        shot("address")
        node("add-header").performScrollTo().performClick()
        node("value-0").performTextInput(UUID.randomUUID().toString())
        click("save")
        await("error")
        node("save").assertIsNotEnabled()
        node("value-0").performTextInput(UUID.randomUUID().toString())
        // Two activations before recomposition must still issue just one request.
        node("save").performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.OnClick) { it(); it() }
        await("refresh")
        assertEquals(2, creates)
        compose.onNodeWithText("forecast").assertIsDisplayed()
        shot("tools")
        click("expand")
        click("expand")
        click("refresh")
        await("stale")
        compose.onNodeWithText("forecast").assertExists()
        compose.onNodeWithText("upstream", substring = true).assertDoesNotExist()
        shot("stale")
        click("refresh")
        compose.onNodeWithText(model.t("暂无工具", "No tools")).assertExists()
        click("more")
        click("edit")
        await("mode")
        node("save").assertIsNotEnabled()
        shot("edit")
        click("mode")
        click("Replace")
        node("save").assertIsNotEnabled()
        compose.onNodeWithContentDescription(model.t("移除认证头", "Remove header")).assertDoesNotExist()
        node("value-0").performScrollTo().performTouchInput { click(center) }
        node("value-0").assertIsFocused().performTextInput(UUID.randomUUID().toString())
        waitForKeyboard()
        node("add-header").performScrollTo()
        val add = visible("add-header")
        val rowWidth = node("value-0").fetchSemanticsNode().size.width
        assertEquals(rowWidth, add.fetchSemanticsNode().size.width)
        add.performTouchInput { click(Offset(width * 0.9f, centerY)) }
        visible("value-1")
        visible("key-1").performTouchInput { click(center) }
        node("key-1").assertIsFocused().performTextInput("Host")
        node("key-1").assertTextContains("Host")
        node("save").assertIsNotEnabled()
        node("value-1").performTextInput(UUID.randomUUID().toString())
        click("save")
        await("error")
        assertEquals(0, patches)
        node("url").performTextReplacement("https://forecast.example.org")
        node("value-0").assertDoesNotExist()
        node("save").assertIsNotEnabled()
        node("mode").performScrollTo().performClick()
        click("Clear")
        compose.onNodeWithText(model.t("确认", "Confirm")).performClick()
        click("save")
        compose.onNodeWithText("https://forecast.example.org").assertExists()
        if (wide) {
            visible("row")
            click("add")
            visible("name").assertTextEquals("")
            compose.onNodeWithContentDescription(model.t("取消", "Cancel")).performClick()
            await("refresh")
        } else compose.onNodeWithContentDescription(model.t("返回", "Back")).performClick()
        click("enabled")
        await("retry")
        node("enabled").assertIsOn()
        click("retry")
        click("enabled")
        await("error")
        node("enabled").assertIsOn()
        click("enabled")
        node("enabled").assertIsOff()
        shot("list")
        click("row")
        click("more")
        click("delete")
        await("cancel")
        shot("delete")
        click("cancel")
        click("more")
        click("delete")
        click("confirm")
        visible("add")
        empty.assertIsDisplayed()
        if (wide) compose.onNodeWithTag("rail-Skills").performClick()
        else compose.onNodeWithContentDescription(model.t("返回", "Back")).performClick()
        if (!wide) entry.performScrollTo()
        entry.performClick()
        visible("add")
        empty.assertIsDisplayed()
    }
}
