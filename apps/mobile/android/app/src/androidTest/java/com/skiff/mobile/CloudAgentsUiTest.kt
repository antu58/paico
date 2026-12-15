package com.skiff.mobile

import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.text.TextLayoutResult
import androidx.lifecycle.ViewModelProvider
import androidx.test.espresso.Espresso.pressBack
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class CloudAgentsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun switchLight() = switchAgent(Appearance.light)
    @Test fun switchDark() = switchAgent(Appearance.dark)

    private fun switchAgent(theme: Appearance) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun tag(id: String) = compose.onNodeWithTag("cloud-$id")
        fun choose(role: String, name: String) {
            tag("$role-engine").performClick()
            compose.onNode(hasText(name) and hasAnyAncestor(isPopup()), useUnmergedTree = true).performClick()
        }
        fun shot(state: String) {
            compose.mainClock.advanceTimeBy(500)
            compose.waitForIdle()
            captureUxScreenshot("android-${theme.name}-$state")
        }
        val save = kotlinx.coroutines.CompletableDeferred<Unit>()
        val fail = kotlinx.coroutines.CompletableDeferred<Unit>()
        val preview = PreviewEndpoint(false, cloudMode = CloudPreviewMode.Managed)
        var writes = 0
        preview.beforeCloudSave = {
            when (++writes) {
                1 -> save.await()
                2 -> { fail.await(); throw java.io.IOException() }
            }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.zh)
            model.changeAppearance(theme)
            model.enterPreview(preview)
        }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        compose.onNodeWithTag("node-row-cloud").performScrollTo().performClick()
        compose.waitUntil(8_000) { compose.onAllNodesWithTag("cloud-chat-model").fetchSemanticsNodes().isNotEmpty() }
        tag("exec-thinking").performScrollTo()
        val fields = listOf("chat-engine", "chat-model", "chat-thinking")
        fun heights() = fields.map { tag(it).fetchSemanticsNode().size.height }
        val baseline = heights()
        tag("chat-model").assertTextContains("Swift")
        shot("before")
        choose("chat", "Claude Code")
        tag("chat-engine").assertTextContains("Claude Code")
        fields.forEach { tag(it).assertIsNotEnabled() }
        fields.drop(1).forEach { tag(it).assertTextContains("加载中…") }
        compose.onNodeWithText("Swift").assertDoesNotExist()
        tag("exec-model").assertIsEnabled().assertTextContains("Pro")
        assertEquals(baseline, heights())
        shot("loading")
        save.complete(Unit)
        compose.waitUntil(8_000) { model.workspace.cloudSetup?.chat?.engine == "claude" }
        tag("chat-model").assertIsEnabled().assertTextContains("Sonnet")
        tag("chat-thinking").assertIsEnabled().assertTextContains("低")
        assertEquals(baseline, heights())
        shot("ready")
        choose("chat", "Codex")
        tag("chat-model").assertTextContains("加载中…")
        fail.complete(Unit)
        compose.waitUntil(8_000) { compose.onAllNodesWithText("模型保存失败，请重试。").fetchSemanticsNodes().isNotEmpty() }
        tag("chat-engine").assertIsEnabled().assertTextContains("Claude Code")
        tag("chat-model").assertIsEnabled().assertTextContains("Sonnet")
        tag("chat-thinking").assertIsEnabled().assertTextContains("低")
        shot("rollback")
        assertEquals(2, writes)
    }

    @Test fun addCopilotToManagedCloudWithoutChangingChatOrDeviceDefault() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun tag(id: String) = compose.onNodeWithTag(id)
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.zh)
            model.changeAppearance(Appearance.light)
            model.enterPreview(PreviewEndpoint(false, cloudMode = CloudPreviewMode.Managed))
        }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        val chat = model.workspace.cloudSetup?.chat
        val worker = model.workspace.nodes.single { it.isCloud }.default_worker_engine
        compose.runOnIdle { model.page = Page.Nodes }
        tag("node-row-cloud").performScrollTo().performClick()
        compose.waitUntil(8_000) { compose.onAllNodesWithTag("cloud-add-agent").fetchSemanticsNodes().isNotEmpty() }
        tag("cloud-add-agent").performScrollTo().performClick()
        tag("cloud-engine-copilot").performScrollTo().performClick()
        compose.waitUntil(8_000) { compose.onAllNodesWithTag("cloud-copy-code").fetchSemanticsNodes().isNotEmpty() }
        tag("cloud-callback").assertDoesNotExist()
        captureUxScreenshot("cloud-copilot-zh-light")
        compose.waitUntil(12_000) { model.workspace.cloudSetup?.loggedInCount == 3 }
        tag("cloud-exec-engine").performScrollTo().performClick()
        compose.onNode(hasText("GitHub Copilot CLI") and hasAnyAncestor(isPopup()), useUnmergedTree = true).performClick()
        compose.waitUntil(8_000) { model.workspace.cloudSetup?.exec == CloudSelection("copilot", "auto", "") }
        tag("cloud-exec-thinking").assertIsNotEnabled()
        tag("cloud-chat-thinking").assertExists()
        assertEquals(chat, model.workspace.cloudSetup?.chat)
        assertEquals(worker, model.workspace.nodes.single { it.isCloud }.default_worker_engine)
        captureUxScreenshot("cloud-copilot-exec-zh-light")
    }

    @Test fun cloudSharedQuotaAndPreferencesInBothLanguagesAndThemes() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrumentation.targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
        fun text(value: String) = compose.onNodeWithText(value)
        fun option(value: String) = compose.onNode(hasText(value) and hasAnyAncestor(isPopup()), useUnmergedTree = true)
        fun inside(scope: String, matcher: SemanticsMatcher) =
            compose.onNode(matcher and hasAnyAncestor(hasTestTag(scope)), useUnmergedTree = true)
        fun cloud() = model.workspace.nodes.single { it.isCloud }
        fun agy() = cloud().agents.single { it.engine == "agy" }
        fun singleLine(node: SemanticsNodeInteraction) {
            val layouts = mutableListOf<TextLayoutResult>()
            node.assertIsDisplayed().performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
            assertEquals(1, layouts.single().lineCount)
            assertFalse(layouts.single().isLineEllipsized(0))
        }
        fun bounds(node: SemanticsNodeInteraction) = node.fetchSemanticsNode().boundsInRoot
        fun openMenu(id: String) = tag("agent-menu-$id").performScrollTo().performClick()
        val card = "agent-card-cloud-agy"
        val quota = "agent-quota-cloud-agy"
        val popup = "quota-details-cloud-agy"
        val groups = listOf("Gemini Models", "Claude and GPT models")
        tag("node-row-cloud").performScrollTo().performClick()
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        if (wide) tag("node-row-cloud").assertIsDisplayed() else tag("node-row-cloud").assertDoesNotExist()

        for (lang in listOf(Language.zh, Language.en)) for (theme in listOf(Appearance.light, Appearance.dark)) {
            val english = lang == Language.en
            fun t(zh: String, en: String) = if (english) en else zh
            fun shot(scene: String) {
                compose.mainClock.advanceTimeBy(500)
                compose.waitForIdle()
                captureUxScreenshot("cloud-agents-${lang.name}-${theme.name}-$scene")
            }
            compose.runOnIdle { model.changeLanguage(lang); model.changeAppearance(theme) }
            tag(card).performScrollTo().assertIsDisplayed()
            tag("agent-card-cloud-codex").assertIsDisplayed()
            tag("manage-agents").assertDoesNotExist()
            tag("node-more-menu").assertIsDisplayed()
            singleLine(tag("agent-name-cloud-agy"))
            val defaultWorker = t("默认执行", "Default")
            val shared = t("共享额度", "Shared quota")
            val setModel = t("模型设置", "Model")
            val setDefault = t("设为默认", "Set as default")
            val delete = t("删除", "Delete")
            val expectedRows = listOf(Triple(groups[0], "7d", "89%"), Triple(groups[0], "5h", "96%"),
                Triple(groups[1], "7d", "100%"), Triple(groups[1], "5h", "100%"))
            val left = bounds(inside("quota-group-${groups[0]}", hasText("7d"))).left
            val progress = bounds(inside("quota-group-${groups[0]}", hasTestTag("quota-progress-7d")))
            for (group in groups) singleLine(inside(quota, hasText(group)))
            for ((group, label, value) in expectedRows) {
                val groupTag = "quota-group-$group"
                val row = hasTestTag("quota-window-$label") and hasAnyAncestor(hasTestTag(groupTag))
                val labelNode = inside(groupTag, hasText(label))
                val valueNode = compose.onNode(hasText(value) and hasAnyAncestor(row), useUnmergedTree = true)
                val progressNode = inside(groupTag, hasTestTag("quota-progress-$label"))
                singleLine(labelNode); singleLine(valueNode)
                assertEquals(left, bounds(labelNode).left, 1f)
                assertEquals(progress.left, bounds(progressNode).left, 1f)
                assertEquals(progress.right, bounds(progressNode).right, 1f)
                assertEquals(bounds(tag("agent-menu-cloud-agy")).right, bounds(valueNode).right, 1f)
                inside(groupTag, hasTestTag("quota-window-$label"))
                    .assert(hasContentDescription(shared, substring = true))
            }
            inside("agent-card-cloud-codex", hasText(defaultWorker) and hasTestTag("agent-badge")).assertIsDisplayed()
            shot("card")

            // Both tap and long press open the same complete grouped quota bubble.
            val first = inside("quota-group-${groups[0]}", hasTestTag("quota-window-7d"))
            if (english) first.performTouchInput { longClick() } else first.performClick()
            inside(popup, hasText(shared)).assertIsDisplayed()
            for (group in groups) inside(popup, hasText(group)).assertIsDisplayed()
            for ((group, label, value) in expectedRows) {
                val period = if (label == "7d") t("7天剩余", "7-day remaining:") else t("5小时剩余", "5-hour remaining:")
                inside(popup, hasText("$period $value", substring = true)).assertIsDisplayed()
            }
            shot("quota")
            pressBack()
            tag(popup).assertDoesNotExist()

            openMenu("cloud-agy")
            text(setModel).assertIsDisplayed()
            text(setDefault).assertIsDisplayed()
            text(delete).assertDoesNotExist()
            shot("menu")
            text(setDefault).performClick()
            compose.waitUntil(10_000) { !model.busy && cloud().default_worker_engine == "agy" }
            inside(card, hasText(defaultWorker) and hasTestTag("agent-badge")).assertIsDisplayed()
            inside("agent-card-cloud-codex", hasText(defaultWorker) and hasTestTag("agent-badge")).assertDoesNotExist()

            openMenu("cloud-agy")
            text(delete).assertDoesNotExist()
            text(setDefault).assertDoesNotExist()
            text(setModel).performClick()
            val modelLabel = t("模型", "Model")
            val thinkingLabel = t("思考", "Thinking")
            val old = agy().model.orEmpty().ifBlank { "gemini-3" }
            val target = if (old == "gemini-3") "claude-sonnet-4.6" else "gemini-3"
            text("$modelLabel: $old").performClick()
            option(target).assertIsDisplayed()
            option("codex/standard").assertDoesNotExist()
            option("codex/reasoning").assertDoesNotExist()
            option(target).performClick()
            // The previous value can be preserved if supported on the new model.
            compose.onNode(hasText("$thinkingLabel:", substring = true)).performClick()
            text(t("极高", "Extra High")).assertDoesNotExist()
            val chosen = if (target == "claude-sonnet-4.6") "medium" else "low"
            val chosenLabel = if (chosen == "medium") t("中", "Medium") else t("低", "Low")
            text(if (chosen == "medium") t("低", "Low") else t("中", "Medium")).assertDoesNotExist()
            text(chosenLabel).performClick()
            text("$thinkingLabel: $chosenLabel").assertIsDisplayed()
            shot("model")
            text(t("保存", "Save")).performClick()
            compose.waitUntil(10_000) { !model.busy && agy().model == target && agy().thinking == chosen }
            inside(card, hasText(target)).assertIsDisplayed()
            inside(card, hasText(" · $chosenLabel")).assertIsDisplayed()
            inside(card, hasText(defaultWorker) and hasTestTag("agent-badge")).assertIsDisplayed()
            shot("preferences")

            // Codex uses its own probe catalog and can become the default again.
            openMenu("cloud-codex")
            text(delete).assertDoesNotExist()
            text(setModel).performClick()
            text("$modelLabel: codex/standard").performClick()
            option("codex/reasoning").assertIsDisplayed()
            option("gemini-3").assertDoesNotExist()
            option("claude-sonnet-4.6").assertDoesNotExist()
            option("codex/standard").performClick()
            text(t("取消", "Cancel")).performClick()
            openMenu("cloud-codex")
            text(setDefault).performClick()
            compose.waitUntil(10_000) { !model.busy && cloud().default_worker_engine == "codex" }
            inside("agent-card-cloud-codex", hasText(defaultWorker) and hasTestTag("agent-badge")).assertIsDisplayed()
            tag("manage-agents").assertDoesNotExist()
        }
    }
}
