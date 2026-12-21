package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class CloudPreferencesUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    private val model get() = ViewModelProvider(compose.activity)[AppModel::class.java]
    private fun waitForTag(tag: String) = compose.waitUntil(8_000) {
        compose.onAllNodesWithTag(tag, useUnmergedTree = true).fetchSemanticsNodes(atLeastOneRootRequired = false).isNotEmpty()
    }
    private fun enter(mode: CloudPreviewMode, language: Language, appearance: Appearance,
                      wrap: (PreviewEndpoint) -> Endpoint = { it }): PreviewEndpoint {
        val state = model
        val preview = PreviewEndpoint(language == Language.en, cloudMode = mode)
        compose.waitUntil(10_000) { !state.loading && !state.busy }
        compose.runOnIdle {
            state.changeLanguage(language)
            state.changeAppearance(appearance)
            state.enterPreview(wrap(preview))
        }
        compose.waitUntil(10_000) { state.signedIn && state.preview && !state.busy }
        return preview
    }
    private fun openCloud() {
        val state = model
        compose.runOnIdle { state.page = Page.Me }
        waitForTag("pai-engine")
        compose.onNodeWithTag("pai-engine").performScrollTo().performClick()
    }

    @Test fun paiOverride665() {
        enter(CloudPreviewMode.Pool, Language.en, Appearance.dark)
        val state = model
        compose.runOnIdle { state.openChat("bot-1", "s-1") }
        compose.openChatMemberDetails("Details")
        compose.onNodeWithText("Info").performClick()
        fun tag(id: String) = compose.onNodeWithTag(id)
        fun select(id: String, option: String) {
            tag(id).performScrollTo().performClick()
            compose.onNode(hasText(option) and hasAnyAncestor(isPopup())).performScrollTo().performClick()
        }
        tag("cloud-override").performScrollTo().performClick()
        select("cloud-account", "Google")
        select("cloud-model", "gemini-pro")
        select("cloud-thinking", "high")
        captureUxScreenshot("665-pai-model")
        tag("cloud-save").performClick()
        tag("cloud-override").performScrollTo().assertTextContains("gemini-pro")
        captureUxScreenshot("665-pai")
        tag("cloud-override").performClick()
        compose.onNodeWithText("Follow default").performScrollTo().performClick()
        tag("cloud-save").performClick()
        tag("cloud-override").assertTextContains("Follow default")
    }

    @Test fun separateSavedAccountAndModel() {
        val alias = "Studio"
        val fixture = enter(CloudPreviewMode.Pool, Language.zh, Appearance.light)
        val repo = Repository(fixture, "sample@example.invalid")
        kotlinx.coroutines.runBlocking {
            val id = "key_studio"
            repo.saveCloud(CloudSelection(id, "shared"))
            repo.saveCloud(CloudSelection(id, "secondary"), exec = true)
        }
        fixture.modelResponse = { id -> json("id" to id, "models" to listOf(json("id" to "shared"), json("id" to "secondary"))) }
        fun tag(id: String) = compose.onNodeWithTag(id)
        fun select(id: String, option: String) {
            tag(id).performScrollTo().performClick()
            compose.onNode(hasText(option) and hasAnyAncestor(isPopup())).performScrollTo().performClick()
        }
        fun shot(id: String) { compose.waitForIdle(); captureUxScreenshot("663-$id") }
        openCloud()
        waitForTag("cloud-exec")
        tag("cloud-chat").assertTextContains(alias).assertTextContains("shared")
        tag("cloud-exec").assertTextContains(alias).assertTextContains("secondary")
        shot("defaults")
        listOf("cloud-add", "cloud-key-add", "agent-quota-oauth_google", "agent-quota-cloud-agy", "agent-quota-cloud-codex").forEach { tag(it).assertDoesNotExist() }
        tag("device-tool-disconnect").performScrollTo().assertIsDisplayed()
        shot("defaults-bottom")
        tag("cloud-exec").performScrollTo().performClick()
        select("cloud-account", "Google")
        select("cloud-model", "shared")
        tag("cloud-close").performClick()
        tag("cloud-exec").assertTextContains(alias).assertTextContains("secondary")
        tag("cloud-exec").performScrollTo().performClick()
        tag("cloud-account").performClick()
        shot("picker")
        compose.onNode(hasText("ChatGPT") and hasAnyAncestor(isPopup())).performClick()
        select("cloud-model", "shared")
        tag("cloud-save").performClick()
        compose.waitUntil(8000) { compose.onAllNodesWithTag("cloud-save").fetchSemanticsNodes().isEmpty() }
        tag("cloud-chat").assertTextContains(alias).assertTextContains("shared")
        tag("cloud-exec").assertTextContains("ChatGPT").assertTextContains("shared")
        compose.runOnIdle { model.changeAppearance(Appearance.dark); model.changeLanguage(Language.en) }
        shot("defaults-switched")
        tag("device-tool-disconnect").performScrollTo().assertIsDisplayed()
        shot("defaults-dark-bottom")
    }

    @Test fun failedExecutionSaveRequiresExplicitRetryAndLeavesChatAlone() {
        val fixture = enter(CloudPreviewMode.Managed, Language.en, Appearance.dark)
        var attempts = 0
        fixture.beforeCloudSave = { if (++attempts == 1) throw java.io.IOException() }
        openCloud()
        fun tag(id: String) = compose.onNodeWithTag(id)
        fun choose(field: String, value: String) {
            tag(field).performClick()
            compose.onNode(hasText(value) and hasAnyAncestor(isPopup())).performClick()
        }
        waitForTag("cloud-exec")
        tag("cloud-exec").performScrollTo().performClick()
        tag("cloud-account").assertTextContains("Google").assertIsNotEnabled()
        choose("cloud-model", "gemini-pro")
        choose("cloud-thinking", "high")
        choose("cloud-model", "gemini-fast")
        tag("cloud-thinking").assertExists().assertIsNotEnabled()
        tag("cloud-save").performClick()
        tag("cloud-save").assertIsEnabled()
        compose.runOnIdle { check(attempts == 1) }
        tag("cloud-save").performClick()
        compose.waitUntil(8_000) { compose.onAllNodesWithTag("cloud-save").fetchSemanticsNodes().isEmpty() }
        tag("cloud-exec").assertTextContains("gemini-fast")
        tag("cloud-chat").assertTextContains("gemini-pro")
        compose.runOnIdle { check(attempts == 2) }
    }

    @Test fun modelLoadingRetryAndReopen() {
        fun tag(name: String) = compose.onNodeWithTag(name)
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            val fixture = enter(CloudPreviewMode.Managed, Language.zh, theme)
            val gate = kotlinx.coroutines.CompletableDeferred<Unit>()
            var reads = 0
            fixture.modelResponse = { id ->
                when (++reads) {
                    1 -> { gate.await(); throw java.io.IOException() }
                    2 -> json("id" to id, "models" to emptyList<String>())
                    else -> null
                }
            }
            fun shot(scene: String) { compose.waitForIdle(); captureUxScreenshot("picker-$theme-$scene") }
            openCloud()
            waitForTag("cloud-chat")
            tag("cloud-chat").performScrollTo().performClick()
            waitForTag("cloud-model")
            tag("cloud-model").assertTextContains("gemini-pro").assertIsNotEnabled()
            tag("cloud-save").assertIsNotEnabled()
            shot("loading")
            gate.complete(Unit)
            compose.onNodeWithText("模型加载失败").assertExists()
            shot("failed")
            compose.onNodeWithText("重试").performClick()
            compose.onNodeWithText("暂无可用模型").assertExists()
            shot("empty")
            compose.onNodeWithText("刷新").performClick()
            tag("cloud-model").performClick()
            compose.onNode(hasText("选择模型") and hasAnyAncestor(isPopup())).assertDoesNotExist()
            shot("menu")
            compose.onNode(hasText("gemini-fast") and hasAnyAncestor(isPopup())).performClick()
            tag("cloud-thinking").assertTextContains("不支持").assertIsNotEnabled()
            shot("unsupported")
            val save = kotlinx.coroutines.CompletableDeferred<Unit>()
            fixture.beforeCloudSave = { save.await() }
            tag("cloud-save").performClick()
            listOf("cloud-account", "cloud-model", "cloud-save").forEach { tag(it).assertIsNotEnabled() }
            save.complete(Unit)
            compose.waitUntil(8_000) { compose.onAllNodesWithTag("cloud-save").fetchSemanticsNodes().isEmpty() }
            tag("cloud-chat").performScrollTo().performClick()
            tag("cloud-model").assertTextContains("gemini-fast")
            compose.runOnIdle { check(reads == 3) }
            androidx.test.espresso.Espresso.pressBack()
            compose.waitUntil(8_000) { compose.onAllNodesWithTag("cloud-save").fetchSemanticsNodes().isEmpty() }
            androidx.test.espresso.Espresso.pressBack()
            waitForTag("pai-engine")
        }
    }

}
