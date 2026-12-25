package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import org.junit.Rule
import org.junit.Test

class TokenUsageUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun usage() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(false)
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (!path.startsWith("/api/v1/me/token-usage?days=7&")) return preview.request(path, method, body)
                return gson.toJsonTree(TokenUsage(32054, listOf(TokenUsage.Group("Ella", 25000, listOf(
                    TokenUsage.Model("gpt-5.4", "GPT", 18000), TokenUsage.Model("gemini-3-pro", "Gemini", 7000)))),
                    listOf(TokenUsage.Group("MacBook Pro", 7054, listOf(TokenUsage.Model("claude-sonnet-4-6", "Claude", 7054))))))
            }
        }
        compose.startPostLoginFlow {
            compose.runOnIdle {
                model.changeLanguage(Language.zh)
                model.changeAppearance(Appearance.light)
                model.enterPreview(endpoint)
            }
        }
        compose.waitUntil(10_000) { !model.busy }
        if (compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty()) {
            compose.onNodeWithTag("tablet-user-menu-trigger").performClick()
            compose.onNodeWithTag("tablet-user-Settings").performClick()
        } else compose.onNodeWithTag("nav-Me").performClick()
        compose.onNodeWithTag("usage-entry").performScrollTo().performClick()
        compose.onNodeWithText("暂无 Token 用量记录").assertIsDisplayed()
        compose.onNodeWithText("7 日").performClick()
        compose.onNodeWithText("gpt-5.4").assertIsDisplayed()
        compose.onNodeWithText("claude-sonnet-4-6").performScrollTo().assertIsDisplayed()
        for (text in listOf("32.1K", "25.0K", "18.0K", "7.0K")) {
            compose.onNodeWithText(text).assertIsDisplayed()
        }
        compose.onAllNodesWithText("7.1K").assertCountEquals(2)
        captureUxScreenshot("token-usage-light")
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
        }
        compose.onNodeWithText("Execution devices").assertIsDisplayed()
        captureUxScreenshot("token-usage-dark")
        compose.onNodeWithText("30 days").performScrollTo().performClick()
        compose.onNodeWithText("No token usage reported").assertIsDisplayed()
    }
}
