package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class ManageAgentsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun managedCLI() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.zh)
            model.changeAppearance(Appearance.light)
            model.enterPreview(PreviewEndpoint(false, managedProbes = listOf(
                AgentProbe("codex", true, true, status = "update_available", version = "0.176.0", latest_version = "0.179.0", managed = true),
                AgentProbe("claude", true, false, status = "needs_login", version = "2.1.353", managed = true),
                AgentProbe("agy", false, false, status = "not_installed", managed = true),
                AgentProbe("pi-agent", false, false, status = "not_installed", managed = true),
                AgentProbe("opencode", false, false, status = "not_installed", managed = true),
                AgentProbe("qwen", false, false, status = "not_installed", managed = true),
                AgentProbe("kimi", false, false, status = "not_installed", managed = true),
                AgentProbe("gemini", false, false, status = "not_installed", managed = true, progress = CLIProgress("install", 32, 100))
            )))
        }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        compose.onNodeWithTag("node-row-demo-mac").performScrollTo().performClick()
        val menu = compose.onNodeWithTag("cli-menu-codex")
        menu.performScrollTo().performClick()
        compose.onNodeWithText("启用").assertDoesNotExist()
        compose.onNodeWithText("退出登录").assertExists()
        captureUxScreenshot("cli-zh-disable")
        compose.onNodeWithText("禁用").performClick()
        compose.waitUntil(10_000) { !model.busy && model.workspace.nodes.first { it.node_id == "demo-mac" }.detailCLIs.none { it.engine == "codex" } }
        menu.assertDoesNotExist()
        compose.onNodeWithTag("manage-agents").performScrollTo().performClick()
        menu.performScrollTo().performClick()
        compose.onNodeWithText("禁用").assertDoesNotExist()
        captureUxScreenshot("cli-zh-enable")
        compose.onNode(hasText("启用") and hasAnyAncestor(isPopup())).performClick()
        compose.waitUntil(10_000) { !model.busy && model.workspace.nodes.first { it.node_id == "demo-mac" }.detailCLIs.any { it.engine == "codex" } }
        compose.onNodeWithText("完成").performClick()
        menu.performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("登录").assertExists()
        compose.onNodeWithTag("agent-switch-claude").assertDoesNotExist()
        compose.onNodeWithTag("agent-switch-codex").assertDoesNotExist()
        compose.onNodeWithText("正在启用 32%").assertExists()
        compose.onNodeWithText("取消").performScrollTo()
        compose.waitForIdle()
        captureUxScreenshot("cli-zh-light")
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark) }
        menu.performScrollTo().performClick()
        compose.onNodeWithText("Disable").assertIsDisplayed()
        compose.onNodeWithText("Enable").assertDoesNotExist()
        captureUxScreenshot("cli-en-disable")
        androidx.test.espresso.Espresso.pressBack()
        compose.onNodeWithText("Enabling 32%").assertExists()
        compose.onNodeWithText("Cancel").performScrollTo()
        compose.waitForIdle()
        captureUxScreenshot("cli-en-dark")
        compose.onNodeWithTag("cli-menu-claude").performScrollTo().performClick()
        compose.onNodeWithText("Uninstall").performClick()
        compose.onNodeWithText("Confirm").performClick()
        compose.waitUntil(10_000) { model.workspace.nodes.first { it.node_id == "demo-mac" }.agent_probes.first { it.engine == "claude" }.found.not() }
    }

    @Test fun chineseLight() = verify(Language.zh, Appearance.light)
    @Test fun englishDark() = verify(Language.en, Appearance.dark)

    private fun verify(language: Language, theme: Appearance) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun t(zh: String, en: String) = if (language == Language.en) en else zh
        fun tag(value: String) = compose.onNodeWithTag(value)
        fun ready(predicate: () -> Boolean = { true }) =
            compose.waitUntil(10_000) { !model.busy && predicate() }
        fun shot(scene: String) {
            compose.waitForIdle()
            captureUxScreenshot("manage-agents-${language.name}-${theme.name}-$scene")
        }
        fun select(id: String) = tag("node-row-$id").performScrollTo().performClick()
        fun back() {
            if (compose.onAllNodesWithContentDescription(t("返回", "Back")).fetchSemanticsNodes().isNotEmpty())
                compose.onNodeWithContentDescription(t("返回", "Back")).performClick()
        }
        fun open() = tag("manage-agents").performScrollTo().assertIsDisplayed().performClick()
        fun done() = compose.onNodeWithText(t("完成", "Done")).performClick()
        fun mac() = model.workspace.nodes.first { it.node_id == "demo-mac" }

        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(theme) }
        compose.enterPreviewIfSignedOut(model)
        ready { model.preview }
        compose.runOnIdle { model.page = Page.Nodes }

        tag("node-row-cloud").assertDoesNotExist()
        select("demo-ios")
        tag("manage-agents").assertDoesNotExist()
        back()
        select("demo-mac")
        tag("manage-agents").performScrollTo().assertIsDisplayed()
        shot("node")
        open()
        assertEquals(mac().agent_probes.count { it.state == AgentAvailability.Available }, compose.onAllNodesWithText(t("可用", "Available")).fetchSemanticsNodes().size)
        compose.onNodeWithText(t("请先在本机登录", "Sign in on this device first")).assertIsDisplayed()
        compose.onAllNodesWithText(t("未检测到", "Not detected")).onFirst().assertIsDisplayed()
        tag("agent-switch-claude").assertIsOff().assertIsNotEnabled()
        tag("agent-switch-zcode").assertIsOff().assertIsNotEnabled()
        val codex = tag("agent-switch-codex")
        codex.assertIsOn().assertIsEnabled()
        shot("online")
        val rescan = compose.onNodeWithText(t("重新扫描", "Rescan"))
        rescan.assertIsEnabled().performClick()
        ready { mac().agent_probes.size == externalAgents.size }
        for (engine in listOf("copilot", "cursor", "kimi")) {
            tag("agent-switch-$engine").performScrollTo().assertIsEnabled().assertIsOff().performClick()
            ready { mac().externalAgent(engine)?.enabled == true }
            tag("agent-switch-$engine").assertIsOn()
        }
        shot("enabled")
        codex.performScrollTo().assertIsOn()
        codex.performClick()
        ready { mac().externalAgent("codex")?.enabled == false }
        codex.assertIsOff().assertIsEnabled()
        done()
        tag("agent-card-codex").assertDoesNotExist()
        val cursor = requireNotNull(mac().externalAgent("cursor"))
        tag("agent-menu-${cursor.id}").performScrollTo().performClick()
        compose.onNodeWithText(t("模型设置", "Model")).performClick()
        compose.onNodeWithText(t("模型: auto", "Model: auto")).assertIsDisplayed()
        compose.onNodeWithText(t("思考:", "Thinking:"), substring = true).assertDoesNotExist()
        shot("cursor-model")
        compose.onNodeWithText(t("保存", "Save")).assertIsEnabled().performClick()
        ready { mac().externalAgent("cursor")?.let { it.model == "auto" && it.thinking == "" } == true }
        open()
        codex.assertIsOff().performClick()
        ready { mac().externalAgent("codex")?.enabled == true }
        codex.assertIsOn()
        done()
        tag("agent-card-codex").performScrollTo().assertIsDisplayed()
        back()

        select("demo-linux")
        open()
        compose.onNodeWithText(t("设备离线，无法扫描或启用智能体。", "Device offline. Rescan and enabling are unavailable.")).assertIsDisplayed()
        compose.onNodeWithText(t("可用", "Available")).assertIsDisplayed()
        tag("agent-switch-codex").assertIsOff().assertIsNotEnabled()
        rescan.assertIsNotEnabled()
        shot("offline")
        done()
    }
}
