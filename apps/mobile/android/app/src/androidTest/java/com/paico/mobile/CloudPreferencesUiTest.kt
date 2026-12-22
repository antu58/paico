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
        waitForTag("cloud-agents")
    }

    @Test fun phonePaiInformation() {
        org.junit.Assume.assumeTrue(compose.activity.resources.configuration.screenWidthDp < 600)
        enter(CloudPreviewMode.Pool, Language.zh, Appearance.light)
        val state = model
        compose.runOnIdle { state.openChat("bot-2", "s-5") }
        compose.openChatMemberDetails("详情")
        compose.onNodeWithText("信息").performClick()
        tag("cloud-override").assertTextContains("Google · gemini-pro").assertTextContains("思考强度　中")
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
        tag("cloud-inherit").assertDoesNotExist()
        tag("thinking-medium").assertIsSelected()
        tag("cloud-save").assertIsNotEnabled()
        click("thinking-high")
        click("thinking-high")
        tag("thinking-high").assertIsSelected()
        captureUxScreenshot("691-pai-model")
        click("cloud-source")
        tag("cloud-source-key_studio").assertIsDisplayed()
        captureUxScreenshot("691-pai-source")
        androidx.test.platform.app.InstrumentationRegistry.getInstrumentation()
            .sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_BACK)
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("cloud-source-key_studio").fetchSemanticsNodes().isEmpty() }
        tag("thinking-high").assertIsSelected()
        click("cloud-save")
        compose.waitUntil(8_000) { state.workspace.bots.first { it.id == "bot-1" }.chat?.thinking == "high" }
        tag("cloud-override").performScrollTo().assertTextContains("Google · gemini-pro").assertTextContains("Thinking effort  High")
    }

    @Test fun separateSavedAccountAndModel() {
        val fixture = enter(CloudPreviewMode.Pool, Language.zh, Appearance.light)
        val repo = Repository(fixture, "sample@example.invalid")
        fixture.modelResponse = { id -> json("id" to id, "models" to listOf("shared", "tiny", "mini", "large", "other").map {
            json("id" to it, "thinking" to listOf("high", "low", "off"),
                "chat_thinking" to CloudThinking("auto", "high"), "exec_thinking" to CloudThinking("provider_default", ""))
        }) }
        openCloud()
        tag("cloud-chat").assertDoesNotExist()
        waitForTag("cloud-edit-oauth_google")
        tag("cloud-edit-oauth_google").assertTextContains("gemini-pro")
        captureUxScreenshot("698-exec")
        click("cloud-edit-key_studio")
        tag("cloud-source").assertDoesNotExist()
        click("cloud-model-key_studio-shared")
        tag("cloud-save").assertIsNotEnabled()
        click("thinking-off")
        captureUxScreenshot("691-key-draft")
        click("cloud-close")
        tag("cloud-edit-oauth_google").assertTextContains("gemini-pro")
        click("cloud-edit-oauth_openai-codex")
        tag("cloud-search").performTextInput("sha")
        tag("cloud-model-oauth_openai-codex-mini").assertDoesNotExist()
        click("cloud-model-oauth_openai-codex-shared")
        tag("cloud-save").assertIsNotEnabled()
        tag("thinking-high").assertIsNotSelected()
        click("thinking-off")
        compose.onNodeWithTag("cloud-search").performImeAction()
        tag("cloud-source").assertDoesNotExist()
        click("cloud-save")
        compose.waitUntil(8_000) { compose.onAllNodesWithText("shared").fetchSemanticsNodes().isNotEmpty() &&
            compose.onAllNodesWithTag("cloud-save").fetchSemanticsNodes().isEmpty() }
        tag("cloud-edit-oauth_openai-codex").assertTextContains("shared").assertTextContains("关闭", substring = true)
        kotlinx.coroutines.runBlocking {
            val result = repo.executionAgents()
            check(result.primary == "oauth_google")
            check(result.agents.single { it.id == "oauth_openai-codex" }.effective.selection ==
                CloudSelection("oauth_openai-codex", "shared", "off"))
        }
    }

    @Test fun failedExecutionSaveRequiresExplicitRetryAndLeavesChatAlone() {
        val fixture = enter(CloudPreviewMode.Managed, Language.en, Appearance.dark)
        var attempts = 0
        fixture.beforeCloudSave = { if (++attempts == 1) throw java.io.IOException() }
        openCloud()
        click("cloud-edit-oauth_google")
        click("cloud-model-oauth_google-gemini-pro")
        click("thinking-high")
        click("cloud-model-oauth_google-gemini-fast")
        compose.onNodeWithText("Not adjustable").assertIsDisplayed()
        click("cloud-save")
        tag("cloud-save").assertIsEnabled()
        compose.runOnIdle { check(attempts == 1) }
        click("cloud-save")
        waitForTag("cloud-edit-oauth_google")
        tag("cloud-edit-oauth_google").assertTextContains("gemini-fast")
        tag("cloud-edit-oauth_google").assertTextContains("Not adjustable", substring = true)
        compose.runOnIdle { check(attempts == 2) }
        kotlinx.coroutines.runBlocking {
            val data = Repository(fixture, "preview").cloudAgents()
            check(data.exec == CloudSelection("oauth_google", "gemini-fast") && data.chat?.model == "gemini-pro")
        }
    }

    @Test fun noRecommendationOrModels() {
        enter(CloudPreviewMode.Empty, Language.zh, Appearance.light)
        openCloud()
        compose.onNodeWithText("暂无可用智能体").assertIsDisplayed()
        tag("cloud-save").assertDoesNotExist()
    }

    @Test fun invalidSelectionRequiresNewChoice() {
        val fixture = enter(CloudPreviewMode.Managed, Language.zh, Appearance.dark)
        kotlinx.coroutines.runBlocking { Repository(fixture, "sample").saveCloud(CloudSelection("oauth_google", "removed")) }
        openCloud()
        tag("cloud-edit-oauth_google").assertTextContains("需重新选择", substring = true).performClick()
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
        click("cloud-edit-oauth_google")
        tag("cloud-save").assertIsNotEnabled()
        gate.complete(Unit)
        compose.onNodeWithText("重试").performClick()
        compose.onNodeWithText("暂无可用模型").assertExists()
        compose.onNodeWithText("刷新").performClick()
        click("cloud-model-oauth_google-gemini-fast")
        val save = kotlinx.coroutines.CompletableDeferred<Unit>()
        fixture.beforeCloudSave = { save.await() }
        click("cloud-save")
        listOf("cloud-model-oauth_google-gemini-pro", "cloud-save").forEach { tag(it).assertIsNotEnabled() }
        save.complete(Unit)
        waitForTag("cloud-edit-oauth_google")
        tag("cloud-edit-oauth_google").assertTextContains("gemini-fast").performClick()
        waitForTag("cloud-model-oauth_google-gemini-fast")
        compose.runOnIdle { check(reads == 3) }
    }

    @Test fun cachedSummaryRequiresVerificationAndProtectsDraft() {
        var reads = 0
        var saves = 0
        var state = "ready"
        enter(CloudPreviewMode.Managed, Language.zh, Appearance.light) { fixture ->
            object : Endpoint by fixture {
                override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                    if (path == "/api/v1/cloud/preferences") saves++
                    val result = fixture.request(path, method, body)
                    if (path == "/api/v1/cloud/agents?view=execution") {
                        reads++
                        result.asJsonObject.getAsJsonArray("agents")[0].asJsonObject.addProperty("status", state)
                    }
                    return result
                }
            }
        }
        openCloud()
        click("cloud-edit-oauth_google")
        click("cloud-close")
        click("cloud-edit-oauth_google")
        click("thinking-high")
        fun event(status: String) = compose.runOnIdle {
            state = status
            model.cloudRepository!!.cloudDirectory.invalidate()
        }
        compose.runOnIdle { check(reads == 1 && saves == 0) }
        event("unverified")
        tag("cloud-save").assertIsNotEnabled()
        compose.onNodeWithText("保留编辑").assertExists()
        event("invalid")
        tag("thinking-high").assertIsSelected()
        tag("cloud-save").assertIsNotEnabled()
        compose.onNodeWithText("保留编辑").performClick()
        tag("cloud-save").assertIsEnabled()
        click("cloud-close")
        tag("cloud-edit-oauth_google").assertTextContains("需重新选择", substring = true)
        compose.runOnIdle { check(saves == 0) }
    }

    @Test fun revokedSourceRefreshesOnceWithoutResubmitting() {
        var reads = 0
        var queries = 0
        enter(CloudPreviewMode.Pool, Language.en, Appearance.dark) { fixture ->
            object : Endpoint by fixture {
                override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                    check(path != "/api/v1/cloud/preferences")
                    if (path.contains("cloud/agents?account_id=")) {
                        queries++
                        throw CloudFailure(CloudCode.AgentMissing)
                    }
                    if (path.endsWith("?view=execution") && ++reads > 1)
                        return json("agents" to emptyList<String>(), "all_disabled" to false)
                    return fixture.request(path, method, body)
                }
            }
        }
        openCloud()
        click("cloud-edit-oauth_google")
        compose.waitUntil(5_000) { reads == 2 }
        tag("cloud-save").assertIsNotEnabled()
        click("cloud-close")
        compose.onNodeWithText("No agents available").assertExists()
        compose.runOnIdle { check(queries == 1 && reads == 2) }
    }

    @Test fun unknownCapabilitiesCannotBeSubmitted() {
        val fixture = enter(CloudPreviewMode.Managed, Language.zh, Appearance.light)
        fixture.modelResponse = { id -> json("id" to id, "models" to listOf(json(
            "id" to "gemini-pro", "thinking" to listOf("high"), "exec_thinking" to CloudThinking("unknown", "")
        ))) }
        openCloud()
        click("cloud-edit-oauth_google")
        tag("cloud-thinking").assertTextContains("暂时未知")
        tag("cloud-save").assertIsNotEnabled()
        fixture.modelResponse = { null }
        compose.onNodeWithText("重试").performClick()
        tag("thinking-low").assertIsSelected()
        click("cloud-close")
    }
}
