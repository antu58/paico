package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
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

    private fun tag(id: String) = compose.onNodeWithTag(id)
    private fun click(id: String) {
        waitForTag(id)
        tag(id).performClick()
    }
    private fun openCloud() {
        val state = model
        compose.runOnIdle { state.page = Page.Nodes }
        click("node-row-cloud")
        waitForTag("cloud-exec")
    }

    @Test fun phonePaiInformation() {
        org.junit.Assume.assumeTrue(compose.activity.resources.configuration.screenWidthDp < 600)
        enter(CloudPreviewMode.Pool, Language.zh, Appearance.light)
        val state = model
        compose.runOnIdle { state.openChat("bot-2", "s-5") }
        compose.openChatMemberDetails("详情")
        compose.onNodeWithText("信息").performClick()
        tag("cloud-override").assertTextContains("跟随平台推荐")
        compose.onNodeWithText("此派派").assertDoesNotExist()
        compose.onNodeWithText("暂无技能").assertDoesNotExist()
        compose.onNodeWithText("参与的项目  1").assertIsDisplayed()
        captureUxScreenshot("682-empty")
        compose.onNodeWithText("会话").performClick()
        compose.onNodeWithTag("cloud-override").assertDoesNotExist()
        compose.onNodeWithText("信息").performClick()
        compose.onNodeWithTag("add-connector").performClick()
        tag("add-webhook").assertIsDisplayed().performClick()
        tag("connector-name").assertIsDisplayed()
        captureUxScreenshot("pai-connector")
        compose.onNodeWithContentDescription("取消").performClick()
        tag("add-member-skills").performClick()
        tag("member-skill-picker").assertIsDisplayed()
        captureUxScreenshot("pai-skills")
        compose.onNodeWithContentDescription("关闭").performClick()
        compose.onNodeWithText("P-003").performScrollTo().performClick()
        waitForTag("project-detail-p-1")
        captureUxScreenshot("pai-project")
    }

    @Test fun paiOverride665() {
        enter(CloudPreviewMode.Pool, Language.en, Appearance.dark)
        val state = model
        compose.runOnIdle { state.openChat("bot-1", "s-1") }
        compose.openChatMemberDetails("Details")
        compose.onNodeWithText("Info").performClick()
        tag("cloud-override").performScrollTo().assertIsDisplayed()
        captureUxScreenshot("pai-information-en-dark")
        tag("cloud-override").performClick()
        click("cloud-model-oauth_google-gemini-pro")
        click("thinking-high")
        captureUxScreenshot("686-pai-model")
        click("cloud-save")
        compose.waitUntil(8_000) { state.workspace.bots.first { it.id == "bot-1" }.chat?.thinking == "high" }
        tag("cloud-override").performScrollTo().assertTextContains("gemini-pro").performClick()
        click("cloud-inherit")
        click("cloud-save")
        compose.waitUntil(8_000) { state.workspace.bots.first { it.id == "bot-1" }.chat == null }
        tag("cloud-override").assertTextContains("Follow platform recommendation")
    }

    @Test fun separateSavedAccountAndModel() {
        val fixture = enter(CloudPreviewMode.Pool, Language.zh, Appearance.light)
        val repo = Repository(fixture, "sample@example.invalid")
        fixture.modelResponse = { id -> json("id" to id, "models" to listOf(json("id" to "shared"))) }
        openCloud()
        tag("cloud-chat").assertDoesNotExist()
        tag("cloud-exec").assertTextContains("跟随平台推荐")
        click("cloud-exec")
        click("cloud-model-key_studio-shared")
        click("cloud-close")
        tag("cloud-exec").assertTextContains("跟随平台推荐")
        click("cloud-exec")
        click("cloud-model-oauth_openai-codex-shared")
        click("cloud-save")
        waitForTag("cloud-exec")
        tag("cloud-exec").assertTextContains("shared")
        kotlinx.coroutines.runBlocking { check(repo.cloudAgents().exec?.account_id == "oauth_openai-codex") }
        click("cloud-exec")
        click("cloud-inherit")
        click("cloud-save")
        waitForTag("cloud-exec")
        tag("cloud-exec").assertTextContains("跟随平台推荐")
    }

    @Test fun failedExecutionSaveRequiresExplicitRetryAndLeavesChatAlone() {
        val fixture = enter(CloudPreviewMode.Managed, Language.en, Appearance.dark)
        var attempts = 0
        fixture.beforeCloudSave = { if (++attempts == 1) throw java.io.IOException() }
        openCloud()
        click("cloud-exec")
        click("cloud-model-oauth_google-gemini-pro")
        click("thinking-high")
        click("cloud-model-oauth_google-gemini-fast")
        compose.onNodeWithText("Not supported").assertIsDisplayed()
        click("cloud-save")
        tag("cloud-save").assertIsEnabled()
        compose.runOnIdle { check(attempts == 1) }
        click("cloud-save")
        waitForTag("cloud-exec")
        tag("cloud-exec").assertTextContains("gemini-fast")
        tag("exec-thinking").assertHasNoClickAction()
        compose.onNodeWithText("Not supported").assertIsDisplayed()
        compose.runOnIdle { check(attempts == 2) }
        kotlinx.coroutines.runBlocking {
            val data = Repository(fixture, "preview").cloudAgents()
            check(data.exec == CloudSelection("oauth_google", "gemini-fast") && data.chat?.model == "gemini-pro")
        }
    }

    @Test fun noRecommendationOrModels() {
        enter(CloudPreviewMode.Empty, Language.zh, Appearance.light)
        openCloud()
        tag("cloud-exec").assertTextContains("暂无推荐").performClick()
        compose.onNodeWithText("暂无可用模型").assertIsDisplayed()
        click("cloud-close")
    }

    @Test fun invalidSelectionRequiresNewChoice() {
        val fixture = enter(CloudPreviewMode.Managed, Language.zh, Appearance.dark)
        kotlinx.coroutines.runBlocking { Repository(fixture, "sample").saveCloud(CloudSelection("oauth_google", "removed")) }
        openCloud()
        tag("cloud-exec").assertTextContains("需重新选择").performClick()
        tag("cloud-save").assertIsNotEnabled()
        click("cloud-model-oauth_google-gemini-pro")
        tag("cloud-save").assertIsEnabled()
    }

    @Test fun modelLoadingRetryAndReopen() {
        val fixture = enter(CloudPreviewMode.Managed, Language.zh, Appearance.light)
        val gate = kotlinx.coroutines.CompletableDeferred<Unit>()
        var reads = 0
        fixture.modelResponse = { id ->
            when (++reads) {
                1 -> { gate.await(); throw java.io.IOException() }
                2 -> json("id" to id, "models" to emptyList<String>())
                else -> null
            }
        }
        openCloud()
        click("cloud-exec")
        tag("cloud-save").assertIsNotEnabled()
        gate.complete(Unit)
        compose.onNodeWithText("重试").performClick()
        compose.onNodeWithText("暂无可用模型").assertExists()
        compose.onNodeWithText("刷新").performClick()
        click("cloud-model-oauth_google-gemini-fast")
        val save = kotlinx.coroutines.CompletableDeferred<Unit>()
        fixture.beforeCloudSave = { save.await() }
        click("cloud-save")
        listOf("cloud-inherit", "cloud-model-oauth_google-gemini-pro", "cloud-save").forEach { tag(it).assertIsNotEnabled() }
        save.complete(Unit)
        waitForTag("cloud-exec")
        tag("cloud-exec").assertTextContains("gemini-fast").performClick()
        waitForTag("cloud-model-oauth_google-gemini-fast")
        compose.runOnIdle { check(reads == 5) }
    }
}
