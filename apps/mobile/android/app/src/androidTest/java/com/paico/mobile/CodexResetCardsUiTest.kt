package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class CodexResetCardsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()
    private fun tag(name: String) = compose.onNodeWithTag(name)
    private fun text(name: String) = compose.onNodeWithText(name)
    private fun open(endpoint: Endpoint): AppModel {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(Appearance.light); model.enterPreview(endpoint) }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        tag("node-row-demo-mac").performScrollTo().performClick()
        return model
    }

    @Test fun defaultCodexMenuAndResetCardBothThemes() {
        val preview = PreviewEndpoint(false)
        var reads = 0
        val writes = mutableListOf<JsonObject>()
        val model = open(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.endsWith("/reset-credits")) { assertEquals("GET", method); reads++ }
                if (path.endsWith("/consume")) {
                    assertEquals("POST", method)
                    writes.add(requireNotNull(body))
                    preview.request(path, method, body)
                    // Successful exchange, but the device couldn't read the balance back.
                    return json("outcome" to "reset")
                }
                return preview.request(path, method, body)
            }
        })
        for ((lang, theme) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark)) {
            val en = lang == Language.en
            fun t(zh: String, enText: String) = if (en) enText else zh
            compose.runOnIdle { model.changeLanguage(lang); model.changeAppearance(theme) }
            tag("agent-menu-codex").performScrollTo().performClick()
            text(t("设为默认", "Set as default")).assertDoesNotExist()
            val menu = text(t("查看重置卡", "View reset cards")).assertIsDisplayed()
            captureUxScreenshot("codex-default-menu-${lang.name}-${theme.name}")
            menu.performClick()
            tag("reset-cards-dialog").assertIsDisplayed()
            compose.onAllNodes(isSelectable() and hasAnyAncestor(hasTestTag("reset-cards-dialog")))[1].performClick().assertIsSelected()
            captureUxScreenshot("codex-reset-cards-${lang.name}-${theme.name}")
            tag("use-card").performClick()
            text(t("使用 1 张重置卡？", "Use one reset card?")).assertIsDisplayed()
            captureUxScreenshot("codex-confirm-${lang.name}")
            text(t("取消", "Cancel")).performClick()
            compose.runOnIdle { assertTrue(writes.isEmpty()); assertEquals(if (en) 2 else 1, reads) }
            if (!en) tag("reset-close").performClick()
            else {
                tag("use-card").performClick()
                text("Confirm use").performClick()
                text("Codex quota reset").assertIsDisplayed()
                tag("reset-cards-dialog").assertDoesNotExist()
                captureUxScreenshot("codex-reset-toast")
                assertEquals("preview-card-2", writes.single().str("credit_id"))
                assertTrue(writes.single().str("idempotency_key").isNotBlank())
            }
        }
        compose.waitUntil(10_000) {
            model.workspace.nodes.first { it.node_id == "demo-mac" }.agents.first { it.engine == "codex" }.quota?.windows?.all { it.used_percent == 0.0 } == true
        }
    }

    @Test fun accountChangeDropsConfirmation() {
        var subject = "preview"
        var writes = 0
        val preview = PreviewEndpoint(false)
        val model = open(object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.endsWith("/consume")) writes++
                return preview.request(path, method, body).also {
                    if (path == "/api/me") it.asJsonObject.addProperty("subject", subject)
                }
            }
        })
        tag("agent-menu-codex").performScrollTo().performClick()
        text("查看重置卡").performClick()
        tag("use-card").performClick()
        text("确认使用").assertIsDisplayed()
        compose.runOnIdle { subject = "other"; model.refresh() }
        compose.waitUntil(10_000) { !model.busy && model.workspace.account?.subject == subject }
        text("确认使用").assertDoesNotExist()
        tag("reset-cards-dialog").assertDoesNotExist()
        assertEquals(0, writes)
    }

    @Test fun maintenanceRequiresARealVersion() {
        open(PreviewEndpoint(false, managedProbes = listOf(
            AgentProbe("codex", true, true, status = "update_available", version = "3.0", latest_version = "3.0", managed = true),
            AgentProbe("claude", true, true, status = "update_available", version = "1.4", managed = true),
            AgentProbe("agy", true, false, reason = "integrity", status = "broken", managed = true))))
        text("重装").assertDoesNotExist()
        for (engine in listOf("codex", "claude")) {
            tag("cli-menu-$engine").performScrollTo().performClick()
            compose.onNodeWithText("更新 ", substring = true).assertIsNotEnabled()
            androidx.test.espresso.Espresso.pressBack()
        }
        tag("cli-menu-agy").performScrollTo().performClick()
        text("重装").assertIsDisplayed()
        captureUxScreenshot("managed-reinstall")
    }

    @Test fun managedCountOnlyTimeoutRequiresRead() {
        val preview = PreviewEndpoint(false, managedProbes = listOf(
            AgentProbe("codex", true, true, status = "update_available", version = "0.176.0", latest_version = "0.179.0", managed = true)))
        val attempts = mutableListOf<String>()
        var reads = 0
        open(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.endsWith("/reset-credits")) {
                    reads++
                    return json("available_count" to 1, "credits" to null)
                }
                if (path.endsWith("/consume")) {
                    assertTrue(requireNotNull(body).get("credit_id").isJsonNull)
                    attempts.add(body.str("idempotency_key"))
                    if (attempts.size == 1) throw ApiFailure(504, json("code" to "CODEX_RESET_TIMEOUT"))
                    return json("outcome" to "noCredit", "available_count" to 0, "credits" to null)
                }
                val result = preview.request(path, method, body)
                if (path.startsWith("/api/v1/workspace?")) {
                    val node = result.asJsonObject.rows("nodes").first { it.str("node_id") == "demo-mac" }
                    node.rows("agents").first { it.str("engine") == "codex" }.addProperty("thinking", "xhigh")
                }
                return result
            }
        })
        compose.onNodeWithText("极高", substring = true).performScrollTo().assertIsDisplayed()
        text("更新 Codex").assertDoesNotExist()
        tag("cli-menu-codex").performScrollTo().performClick()
        text("更新 Codex").assertIsDisplayed()
        text("卸载").assertIsDisplayed()
        captureUxScreenshot("managed-menu")
        text("查看重置卡").performClick()
        text("1 张").assertIsDisplayed()
        compose.onAllNodes(isSelectable() and hasAnyAncestor(hasTestTag("reset-cards-dialog"))).assertCountEquals(0)
        captureUxScreenshot("managed-count")
        tag("use-card").performClick()
        text("确认使用").performClick()
        tag("use-card").assertDoesNotExist()
        captureUxScreenshot("managed-timeout")
        text("重新查看").performClick()
        tag("use-card").assertIsEnabled()
        assertEquals(1, attempts.size)
        assertEquals(2, reads)
        tag("use-card").performClick()
        text("确认使用").performClick()
        tag("use-card").assertIsNotEnabled()
        assertEquals(2, attempts.size)
        assertEquals(attempts.first(), attempts.last())
        captureUxScreenshot("managed-empty")
    }
}
