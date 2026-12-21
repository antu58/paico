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
    private fun enter(mode: CloudPreviewMode, language: Language, appearance: Appearance, expire: Boolean = false,
                      wrap: (PreviewEndpoint) -> Endpoint = { it }): PreviewEndpoint {
        val state = model
        val preview = PreviewEndpoint(language == Language.en, cloudMode = mode, expireNextLogin = expire)
        compose.waitUntil(10_000) { !state.loading && !state.busy }
        compose.runOnIdle {
            state.previewAuthorization = { it == "https://example.invalid/" }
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

    private fun enterWithQuota() = enter(CloudPreviewMode.Managed, Language.zh, Appearance.light) { preview ->
        object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                val result = preview.request(path, method, body)
                if (path == "/api/v1/cloud/agents" && method == "GET") {
                    val account = result.asJsonObject.rows("accounts").first { it.str("provider") == "google" }
                    account.add("quota", json("scope" to "user", "windows" to listOf(
                        QuotaWindow("5小时窗口", 22.0, group = "Gemini Models"),
                        QuotaWindow("7天窗口", 100.0, group = "Gemini Models"))))
                }
                return result
            }
        }
    }

    @Test fun personalQuota660() {
        enterWithQuota()
        openCloud()
        val state = model
        for ((lang, theme) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark)) {
            compose.runOnIdle {
                state.changeLanguage(lang)
                state.changeAppearance(theme)
            }
            val tag = "agent-quota-oauth_google"
            waitForTag(tag)
            compose.onNodeWithTag(tag).performScrollTo().assertIsDisplayed()
            compose.onNodeWithText("78%", useUnmergedTree = true).assertIsDisplayed()
            captureUxScreenshot("quota-660-$theme")
        }
    }

    @Test fun repeatDeviceCodeCopy() {
        val clip = TestClipboard()
        compose.runOnIdle { model.clipboard = clip }
        enter(CloudPreviewMode.Onboarding, Language.zh, Appearance.light) { fixture ->
            object : Endpoint by fixture {
                override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                    if (path.startsWith("/api/v1/cloud/agents/login/") && method == "GET")
                        kotlinx.coroutines.awaitCancellation()
                    return fixture.request(path, method, body)
                }
            }
        }
        fun tap(tag: String) = compose.onNodeWithTag(tag).performScrollTo().assertIsEnabled().performTouchInput { click() }
        waitForTag("cloud-add")
        tap("cloud-add")
        tap("cloud-login-openai-codex")
        waitForTag("cloud-device-code")
        captureUxScreenshot("copy-login")
        repeat(3) { index ->
            if (index == 1) clip.value = android.content.ClipData.newPlainText("B", "B")
            tap("cloud-copy-code")
            compose.runOnIdle {
                check(clip.text == "DEMO-CODE" && clip.writes == index + 1)
                check(clip.value!!.description.extras!!.getBoolean("android.content.extra.IS_SENSITIVE"))
            }
        }
        captureUxScreenshot("copy-login-feedback")
        val toast = compose.onNodeWithTag("notification-toast")
        val top = toast.assertIsDisplayed().fetchSemanticsNode().positionOnScreen.y
        compose.onNodeWithTag("cloud-copy-code").assertTextEquals("DEMO-CODE")
        compose.mainClock.advanceTimeBy(2100)
        tap("cloud-copy-code")
        compose.mainClock.advanceTimeBy(1800)
        toast.assertIsDisplayed()
        compose.mainClock.advanceTimeBy(1800)
        toast.assertDoesNotExist()
        compose.activityRule.scenario.moveToState(Lifecycle.State.STARTED)
        compose.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
        clip.denied = true
        tap("cloud-copy-code")
        compose.onNodeWithText("复制失败，请重试。").assertIsDisplayed()
        check(clip.writes == 4)
        clip.denied = false
        tap("cloud-copy-code")
        compose.onNodeWithText("已复制").assertIsDisplayed()
        check(clip.writes == 5)
        compose.mainClock.advanceTimeBy(58_000)
        tap("cloud-copy-code")
        compose.mainClock.advanceTimeBy(3_000)
        check(clip.text == "DEMO-CODE")
        compose.mainClock.advanceTimeBy(58_000)
        check(clip.value == null)
        tap("cloud-copy-code")
        clip.value = android.content.ClipData.newPlainText("B", "B")
        tap("cloud-help")
        tap("cloud-method-browser")
        tap("cloud-browser")
        waitForTag("cloud-callback")
        compose.onNodeWithTag("cloud-callback").performClick()
        check(clip.text == "B")
        check(top == toast.assertIsDisplayed().fetchSemanticsNode().positionOnScreen.y)
        Thread.sleep(650)
        captureUxScreenshot("copy-login-browser")
        clip.value = android.content.ClipData.newPlainText("fixture", "https://example.invalid/return?code=sample")
        compose.onNodeWithTag("cloud-paste").performClick()
        compose.onNodeWithTag("cloud-submit-callback").performScrollTo().assertIsEnabled().performClick()
        waitForTag("cloud-manage-openai-codex")
    }

    @Test fun recoverChatGPTWithOriginalCode() {
        val clip = TestClipboard()
        var starts = 0
        var opens = 0
        var offline = false
        var approved = false
        var challenge = JsonObject()
        enter(CloudPreviewMode.Managed, Language.en, Appearance.dark) { fixture ->
            object : Endpoint by fixture {
                override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                    if (path.endsWith("/login/start")) {
                        check(body?.str("method") == "device_code")
                        starts++
                        challenge = fixture.request(path, method, body).asJsonObject
                        return challenge
                    }
                    if (path.startsWith("/api/v1/cloud/agents/login/") && method == "GET") {
                        check(path.endsWith(challenge.str("session_id")))
                        if (offline) throw java.io.IOException()
                        if (!approved) return challenge
                        repeat(2) { fixture.request(path, method, body) }
                    }
                    return fixture.request(path, method, body)
                }
            }
        }
        compose.runOnIdle {
            model.clipboard = clip
            model.previewAuthorization = { check(it == "https://example.invalid/"); ++opens != 1 }
        }
        fun tap(id: String) {
            waitForTag(id)
            compose.onNodeWithTag(id).performScrollTo().performClick()
        }
        fun shot(name: String) { compose.waitForIdle(); captureUxScreenshot("663-$name") }
        openCloud()
        tap("cloud-add")
        waitForTag("cloud-login-openai-codex")
        shot("add")
        tap("cloud-login-openai-codex")
        waitForTag("cloud-copy-code")
        compose.onNodeWithTag("cloud-method-browser").assertDoesNotExist()
        shot("code")
        clip.denied = true
        tap("cloud-browser")
        check(opens == 0 && clip.writes == 0)
        shot("denied")
        clip.denied = false
        tap("cloud-copy-code")
        tap("cloud-browser")
        check(opens == 1 && clip.text == "DEMO-CODE")
        shot("address")
        tap("cloud-copy-url")
        check(clip.text == "https://example.invalid/")
        tap("cloud-copy-code")
        check(clip.text == "DEMO-CODE")
        tap("cloud-browser")
        waitForTag("cloud-waiting")
        clip.value = android.content.ClipData.newPlainText("B", "B")
        tap("cloud-browser")
        check(clip.text == "DEMO-CODE" && opens == 3)
        shot("waiting")
        tap("cloud-help")
        shot("help")
        tap("cloud-address")
        compose.onNodeWithTag("cloud-back").performClick()
        offline = true
        compose.mainClock.advanceTimeBy(7500)
        waitForTag("cloud-check")
        shot("offline")
        tap("cloud-check")
        compose.runOnIdle { offline = false; model.reconnectRealtime() }
        waitForTag("cloud-waiting")
        tap("cloud-help")
        tap("cloud-address")
        tap("cloud-copy-url")
        compose.activityRule.scenario.moveToState(Lifecycle.State.STARTED)
        approved = true
        compose.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
        waitForTag("cloud-manage-openai-codex")
        compose.onNodeWithTag("cloud-cancel-login").assertDoesNotExist()
        check(starts == 1 && clip.value == null)
        compose.mainClock.advanceTimeBy(3400)
        shot("connected")
        compose.onNodeWithTag("device-tool-disconnect").performScrollTo().assertIsDisplayed()
        shot("tools")
    }

    @Test fun replaceExpiredChatGPTCode() {
        var starts = 0
        var expire = false
        enter(CloudPreviewMode.Onboarding, Language.zh, Appearance.light) { fixture ->
            object : Endpoint by fixture {
                override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                    val result = fixture.request(path, method, body)
                    if (path.endsWith("/login/start")) {
                        starts++
                        if (starts == 1) {
                            result.asJsonObject.remove("flow")
                            result.asJsonObject.remove("auth_url")
                            result.asJsonObject.remove("user_code")
                        }
                    }
                    if (path.contains("/login/")) {
                        if (starts == 2) result.asJsonObject.addProperty("user_code", "SECOND")
                        else if (expire) result.asJsonObject.addProperty("status", "expired")
                    }
                    return result
                }
            }
        }
        fun tap(id: String) {
            waitForTag(id)
            compose.onNodeWithTag(id).performScrollTo().performClick()
        }
        tap("cloud-add")
        tap("cloud-login-openai-codex")
        compose.mainClock.advanceTimeBy(2200)
        waitForTag("cloud-copy-code")
        expire = true
        compose.mainClock.advanceTimeBy(2200)
        waitForTag("cloud-retry-login")
        compose.onNodeWithTag("cloud-copy-code").assertDoesNotExist()
        captureUxScreenshot("663-expired")
        tap("cloud-help")
        compose.onNodeWithTag("cloud-address").assertDoesNotExist()
        compose.onNodeWithTag("cloud-back").performClick()
        tap("cloud-retry-login")
        waitForTag("cloud-copy-code")
        compose.onNodeWithTag("cloud-copy-code").assertTextEquals("SECOND")
        compose.onNodeWithTag("cloud-cancel-login").performClick()
        check(starts == 2)
    }

    @Test fun onboardingAndManagementThemeLanguageMatrix() {
        fun tag(id: String) = compose.onNodeWithTag(id)
        for ((lang, theme) in listOf(Language.en to Appearance.light, Language.zh to Appearance.dark)) {
            enter(CloudPreviewMode.Onboarding, lang, theme)
            waitForTag("cloud-chat")
            loginProviders.keys.forEach { tag("cloud-login-$it").assertDoesNotExist() }
            captureUxScreenshot("cloud-accounts-$theme")
            tag("cloud-add").performClick()
            loginProviders.keys.forEach { tag("cloud-login-$it").assertExists() }
            captureUxScreenshot("cloud-add-$theme")
            tag("cloud-login-openai-codex").performScrollTo().performClick()
            waitForTag("cloud-device-code")
            tag("cloud-help").performScrollTo().performClick()
            captureUxScreenshot("cloud-methods-$theme")
            tag("cloud-method-browser").performClick()
            waitForTag("cloud-method-device_code")
            tag("cloud-method-device_code").performScrollTo().performClick()
            waitForTag("cloud-device-code")
            captureUxScreenshot("cloud-device-$theme")
            tag("cloud-cancel-login").performClick()
            tag("cloud-add").performClick()
            tag("cloud-login-anthropic").performScrollTo().performClick()
            tag("cloud-method-copy_code").performClick()
            waitForTag("cloud-callback")
            captureUxScreenshot("cloud-code-$theme")
            tag("cloud-callback").performTextInput("fixture")
            compose.activityRule.scenario.moveToState(Lifecycle.State.STARTED)
            compose.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
            tag("cloud-submit-callback").assertIsEnabled().performClick()
            compose.mainClock.advanceTimeBy(3600)
            tag("cloud-key-add").performScrollTo().performClick()
            waitForTag("cloud-key")
            captureUxScreenshot("cloud-key-$theme")
            tag("cloud-alias").performTextInput("Fixture")
            tag("cloud-key-model").performTextInput("one")
            tag("cloud-key").performTextInput("fixture")
            tag("cloud-save").performClick()
            waitForTag("cloud-chat")
            compose.mainClock.advanceTimeBy(3600)
            tag("cloud-chat").performScrollTo().performClick()
            repeat(2) {
                tag("cloud-account").performClick()
                compose.onNode(hasText("Fixture · DeepSeek") and hasAnyAncestor(isPopup())).performClick()
            }
            tag("cloud-model").performClick()
            compose.onNode(hasText("one") and hasAnyAncestor(isPopup())).performClick()
            tag("cloud-thinking").assertExists().assertIsNotEnabled()
            captureUxScreenshot("cloud-choice-$theme")
            tag("cloud-save").performClick()
            compose.waitUntil(10_000) { model.workspace.cloudSetup?.needsSetup == false }
        }
    }

    @Test fun separateSavedAccountAndModel() {
        val alias = "示例实验室 · Shared Research Account with a very long name"
        val fixture = enterWithQuota()
        val repo = Repository(fixture, "sample@example.invalid")
        kotlinx.coroutines.runBlocking {
            val id = repo.saveKey(null, json("provider" to "openai-completions", "name" to alias, "model" to "",
                "base_url" to "https://example.invalid", "api_key" to "synthetic")).str("id")
            val login = repo.startCloudLogin("oauth_openai-codex", "device_code")
            repeat(3) { repo.cloudLogin(login.id) }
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
        tag("agent-quota-oauth_google").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("78%", useUnmergedTree = true).assertIsDisplayed()
        shot("defaults-quota")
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

    @Test fun allProvidersRetryThenCompleteAndRemove() {
        var failStart = true
        var target = ""
        enter(CloudPreviewMode.Onboarding, Language.zh, Appearance.light) { fixture ->
            object : Endpoint by fixture {
                override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                    if (path.endsWith("/login/start") && failStart && body?.str("method") == target) {
                        failStart = false
                        throw java.io.IOException()
                    }
                    return fixture.request(path, method, body)
                }
            }
        }
        fun click(tag: String) {
            waitForTag(tag)
            compose.onNodeWithTag(tag).performScrollTo().performClick()
        }
        val methods = mapOf(
            "openai-codex" to listOf("browser", "device_code"), "anthropic" to listOf("browser", "copy_code"),
            "github-copilot" to listOf("device_code"), "kimi-coding" to listOf("device_code"),
            "xai" to listOf("device_code"), "openrouter" to listOf("browser"), "google" to listOf("browser")
        )
        for ((provider, choices) in methods) for (method in choices) {
            target = method
            click("cloud-add")
            click("cloud-login-$provider")
            if (provider == "openai-codex" && method == "browser") click("cloud-help")
            if (choices.size > 1 && method != "device_code") click("cloud-method-$method")
            waitForTag("cloud-login-error")
            if (provider == "openai-codex" && method == "browser") captureUxScreenshot("cloud-retry")
            click("cloud-retry-login")
            waitForTag("cloud-browser")
            captureUxScreenshot("cloud-$provider-$method")
            click("cloud-browser")
            if (method == "device_code") {
                compose.onNodeWithTag("cloud-device-code", useUnmergedTree = true).assertIsDisplayed()
                compose.activityRule.scenario.moveToState(Lifecycle.State.STARTED)
                compose.waitForIdle()
                compose.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
                compose.waitForIdle()
                // Preview completes after three reads. Advance Compose time through all three polling intervals.
                compose.mainClock.advanceTimeBy(6100)
            } else {
                compose.onNodeWithTag("cloud-callback").performTextInput("fixture")
                click("cloud-submit-callback")
            }
            waitForTag("cloud-manage-$provider")
            if (provider == "openai-codex" && method == "browser") captureUxScreenshot("cloud-connected")
            compose.mainClock.advanceTimeBy(3600)
            click("cloud-manage-$provider")
            compose.onNodeWithText("移除账号").performClick()
            compose.waitForIdle()
            if (provider == "openai-codex" && method == "browser") captureUxScreenshot("cloud-remove")
            compose.onNodeWithText("确认移除").performClick()
            waitForTag("cloud-add")
            compose.onNodeWithTag("cloud-manage-$provider").assertDoesNotExist()
            failStart = true
        }
    }

    @Test fun discoverCustomDirectoryAndSwitchAccount() {
        var requests = 0
        enter(CloudPreviewMode.Managed, Language.zh, Appearance.dark) { fixture ->
            object : Endpoint by fixture {
                override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                    if (path.endsWith("/discover")) when (++requests) {
                        1 -> throw ApiFailure(403, json("code" to CloudCode.DirectoryDenied.wire))
                        2 -> throw ApiFailure(422, json("code" to CloudCode.DirectoryUnsupported.wire))
                        3 -> throw ApiFailure(503, json("code" to CloudCode.StoreUnavailable.wire))
                        4 -> throw ApiFailure(503, json("code" to CloudCode.DirectoryFailed.wire))
                        5 -> return json("models" to emptyList<String>())
                        8 -> {
                            check(body?.str("revision") == "preview" && body.str("account_id").startsWith("key_"))
                            check(!body.has("api_key") && body.str("base_url") == "https://other.invalid/v1")
                        }
                    }
                    if (path.endsWith("/agents") && method == "POST") check(body?.get("model")?.asString == "")
                    if (path.contains("/agents/key_") && method == "PATCH")
                        check(body?.get("model")?.asString == "" && body.str("revision") == "preview" && !body.has("api_key"))
                    return fixture.request(path, method, body)
                }
            }
        }
        fun tag(id: String) = compose.onNodeWithTag(id)
        fun choose(field: String, value: String) {
            tag(field).performScrollTo().performClick()
            compose.onNode(hasText(value) and hasAnyAncestor(isPopup())).performScrollTo().performClick()
        }
        openCloud()
        waitForTag("cloud-key-add")
        captureUxScreenshot("cloud-managed")
        tag("cloud-key-add").performScrollTo().performClick()
        choose("cloud-provider", "自定义 · OpenAI 兼容")
        tag("cloud-key-model").assertDoesNotExist()
        tag("cloud-alias").performTextInput("Fixture")
        tag("cloud-url").performTextInput("https://example.invalid/v1")
        tag("cloud-key").performTextInput("synthetic")
        compose.runOnIdle { check(requests == 0) }
        for (expected in listOf("无权获取模型", "此接口不支持", "密钥存储暂不可用", "模型列表加载失败", "暂无可用模型", "已获取 2 个可用模型")) {
            tag("cloud-save").assertIsNotEnabled()
            tag("cloud-discover").performScrollTo().performClick()
            compose.onNodeWithText(expected, substring = true).assertExists()
            if (requests < 6) captureUxScreenshot("cloud-discovery-$requests")
        }
        compose.waitForIdle()
        captureUxScreenshot("cloud-custom")
        tag("cloud-save").assertIsEnabled()
        tag("cloud-url").performTextReplacement("https://other.invalid/v1")
        tag("cloud-discover").assertIsNotEnabled()
        tag("cloud-save").assertIsNotEnabled()
        tag("cloud-key").performTextInput("synthetic2")
        tag("cloud-discover").performScrollTo().performClick()
        tag("cloud-save").performClick()
        waitForTag("cloud-chat")
        compose.mainClock.advanceTimeBy(3600)
        compose.onNodeWithText("Fixture · OpenAI · Completions").performScrollTo().performClick()
        tag("cloud-key-model").assertDoesNotExist()
        tag("cloud-discover").performScrollTo().performClick()
        compose.onNodeWithText("已获取 2 个可用模型").assertExists()
        tag("cloud-save").performClick()
        compose.runOnIdle { check(requests == 8) }
        waitForTag("cloud-chat")
        compose.mainClock.advanceTimeBy(3600)
        tag("cloud-chat").performScrollTo().performClick()
        choose("cloud-account", "Fixture · OpenAI · Completions")
        tag("cloud-save").assertIsNotEnabled()
        choose("cloud-model", "openai-completions-fast")
        tag("cloud-thinking").assertIsNotEnabled()
        captureUxScreenshot("cloud-custom-choice")
        tag("cloud-save").performClick()
        tag("cloud-chat").assertTextContains("openai-completions-fast")
        tag("cloud-exec").performScrollTo().performClick()
        choose("cloud-account", "Fixture · OpenAI · Completions")
        choose("cloud-model", "openai-completions-pro")
        captureUxScreenshot("cloud-execution-key")
        tag("cloud-save").performClick()
        tag("cloud-exec").assertTextContains("openai-completions-pro")
        tag("cloud-chat").assertTextContains("openai-completions-fast")
    }

    @Test fun disabledKeyRequiresEnablingAndLegacyRenameKeepsModel() {
        var reads = 0
        var renamed = false
        enter(CloudPreviewMode.Managed, Language.en, Appearance.light) { fixture ->
            object : Endpoint by fixture {
                override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                    if (path.endsWith("/discover")) {
                        reads++
                        throw ApiFailure(403, json("code" to CloudCode.DirectoryDenied.wire))
                    }
                    if (path.endsWith("/key_ready") && method == "PATCH") {
                        check(body == json("name" to "Renamed"))
                        renamed = true
                        return json()
                    }
                    val response = fixture.request(path, method, body)
                    if (path.endsWith("/agents") && method == "GET") {
                        val accounts = response.asJsonObject.getAsJsonArray("accounts")
                        for (status in listOf("disabled", "ready")) {
                            accounts.add(json("id" to "key_$status", "provider" to "openai-completions", "name" to status,
                                "status" to status, "model" to "pinned", "base_url" to "https://example.invalid/v1", "revision" to "version"))
                        }
                    }
                    return response
                }
            }
        }
        fun tag(id: String) = compose.onNodeWithTag(id)
        fun edit(name: String) = compose.onNodeWithText("$name · OpenAI · Completions").performScrollTo().performClick()
        openCloud()
        waitForTag("cloud-chat")
        edit("disabled")
        tag("cloud-discover").assertDoesNotExist()
        tag("cloud-url").assertIsNotEnabled()
        tag("cloud-save").assertIsNotEnabled()
        captureUxScreenshot("cloud-key-disabled")
        tag("cloud-close").performClick()
        edit("ready")
        tag("cloud-save").assertIsNotEnabled()
        tag("cloud-alias").performTextReplacement("Renamed")
        tag("cloud-save").performClick()
        compose.runOnIdle { check(renamed && reads == 0) }
        waitForTag("cloud-chat")
        edit("ready")
        tag("cloud-discover").performScrollTo().performClick()
        tag("cloud-save").assertIsNotEnabled()
        compose.runOnIdle { check(reads == 1) }
    }

    @Test fun expiredLoginAndInvalidBindingRecover() {
        var stale = true
        enter(CloudPreviewMode.Managed, Language.en, Appearance.dark, expire = true) { preview ->
            object : Endpoint by preview {
                override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                    val result = preview.request(path, method, body)
                    if (stale && path == "/api/v1/cloud/agents" && method == "GET") {
                        val rows = result.asJsonObject.rows("accounts")
                        rows.first { it.str("provider") == "google" }.addProperty("status", "reauth")
                        rows.first { it.str("provider") == "anthropic" }.addProperty("status", "ready")
                    }
                    return result
                }
            }
        }
        fun click(id: String) {
            waitForTag(id)
            compose.onNodeWithTag(id).performScrollTo().performClick()
        }
        openCloud()
        click("cloud-chat")
        compose.onNodeWithTag("cloud-save").assertIsNotEnabled()
        compose.onNodeWithTag("cloud-account").assertTextContains("Not selected")
        captureUxScreenshot("cloud-stale")
        compose.onNodeWithTag("cloud-close").performClick()
        click("cloud-manage-google")
        compose.onNode(hasText("Sign in again") and hasAnyAncestor(isPopup())).performClick()
        waitForTag("cloud-retry-login")
        captureUxScreenshot("cloud-expired")
        click("cloud-retry-login")
        waitForTag("cloud-callback")
        compose.onNodeWithTag("cloud-callback").performTextInput("fixture")
        stale = false
        click("cloud-submit-callback")
        waitForTag("cloud-manage-google")
        click("cloud-chat")
        compose.onNodeWithTag("cloud-account").assertTextContains("Google")
    }

    @Test fun platformModeHasNoPersonalControls() {
        enter(CloudPreviewMode.Platform, Language.en, Appearance.light)
        openCloud()
        waitForTag("cloud-platform-models")
        compose.onNodeWithTag("cloud-key-add").assertDoesNotExist()
        compose.onNodeWithTag("cloud-login-google").assertDoesNotExist()
    }
}
