package com.paico.mobile

import android.graphics.Bitmap
import androidx.compose.ui.unit.dp
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

@RunWith(AndroidJUnit4::class)
class MemberProfileUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    private fun init(): AppModel {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark) }
        compose.enterPreviewIfSignedOut(model)
        ready(model) { model.preview }
        return model
    }
    private fun ready(model: AppModel, predicate: () -> Boolean = { true }) =
        compose.waitUntil(10_000) { !model.busy && predicate() }
    private fun openInfo(model: AppModel, bot: String, session: String, english: Boolean = true) {
        compose.runOnIdle { model.openChat(bot, session) }
        ready(model) { model.selection.bot == bot }
        compose.openChatMemberDetails(if (english) "Details" else "详情")
        compose.onNodeWithText(if (english) "Info" else "信息").performClick()
    }
    private fun hideKeyboard() = compose.runOnIdle {
        WindowCompat.getInsetsController(compose.activity.window, compose.activity.window.decorView)
            .hide(WindowInsetsCompat.Type.ime())
    }
    private fun shot(name: String) {
        compose.waitForIdle()
        Thread.sleep(350)
        captureUxScreenshot(name)
    }

    @Test fun nativeShaderFramesHaveTransparentEdgesOrFallback() {
        val catalog = SoftAvatarCatalog.get(compose.activity)
        val shapes = catalog.entries
        val latch = CountDownLatch(shapes.size)
        val frames = arrayOfNulls<Bitmap>(shapes.size)
        val finished = BooleanArray(shapes.size)
        val targets = shapes.mapIndexed { i, avatar ->
            val target = SoftAvatarGlRenderer.register(compose.activity, avatar, 64,
                SoftAvatarState.entries[i % SoftAvatarState.entries.size],
                onFrame = { bitmap ->
                    if (!finished[i]) {
                        frames[i] = bitmap.copy(Bitmap.Config.ARGB_8888, false)
                        finished[i] = true
                        latch.countDown()
                    }
                }, onFailure = {
                    if (!finished[i]) { finished[i] = true; latch.countDown() }
                })
            if (target == null) { finished[i] = true; latch.countDown() }
            target
        }
        try {
            assertTrue("Each target must render or return a fallback", latch.await(90, TimeUnit.SECONDS))
        } finally { targets.filterNotNull().forEach { it.close() } }
        frames.forEachIndexed { i, frame ->
            val bitmap = frame ?: requireNotNull(catalog.bitmap(compose.activity.assets, shapes[i].id, true))
            assertEquals(0, bitmap.getPixel(0, 0) ushr 24)
            assertEquals(0, bitmap.getPixel(bitmap.width - 1, bitmap.height - 1) ushr 24)
            val opaqueSamples = (1..7).sumOf { y ->
                (1..7).count { x -> (bitmap.getPixel(bitmap.width * x / 8, bitmap.height * y / 8) ushr 24) > 200 }
            }
            assertTrue("Visible shape for ${shapes[i].id}", opaqueSamples > 5)
        }
        frames[0]?.let { rendered ->
            val reference = Bitmap.createScaledBitmap(
                requireNotNull(catalog.bitmap(compose.activity.assets, "mascot:cloudlet", true)), 64, 64, true
            )
            fun overlap(flip: Boolean): Int = (0 until 64).sumOf { y ->
                (0 until 64).count { x ->
                    rendered.getPixel(x, y) ushr 24 > 127 &&
                        reference.getPixel(x, if (flip) 63 - y else y) ushr 24 > 127
                }
            }
            assertTrue("Cloudlet orientation agrees with the bundled PNG", overlap(false) > overlap(true))
        }
        android.util.Log.i("SoftAvatarQA", "Native shader frames: ${frames.count { it != null }}/${shapes.size}")
    }

    @Test fun avatarFeedbackTracksActualPreviewCompletionAndCancellation() {
        val model = init()
        val id = "s-3"
        compose.runOnIdle { model.openChat("bot-1", id) }
        ready(model) { model.selection.conversation == id }
        compose.runOnIdle { model.send("Organize the delivery plan", execute = false) }
        compose.waitUntil(10_000) { model.avatarFeedback[id]?.firstTextAt != null }
        val firstTurn = requireNotNull(model.avatarFeedback[id]).turnId
        compose.waitUntil(12_000) { model.avatarFeedback[id]?.terminal == "completed" }
        assertEquals(firstTurn, model.avatarFeedback[id]?.turnId)
        compose.runOnIdle { model.send("One more review", execute = false) }
        compose.waitUntil(10_000) {
            val feedback = model.avatarFeedback[id]
            feedback != null && feedback.turnId != firstTurn && feedback.firstTextAt != null &&
                model.book.sessions.single { it.id == id }.activeTurnId == feedback.turnId
        }
        val canceledTurn = requireNotNull(model.avatarFeedback[id]).turnId
        compose.runOnIdle { model.stopChat(id, canceledTurn) }
        compose.waitUntil(10_000) { model.avatarFeedback[id]?.terminal == "canceled" }
        assertEquals(canceledTurn, model.avatarFeedback[id]?.turnId)
    }

    @Test fun avatarLayersAcrossThemes() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(false)
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                val result = preview.request(path, method, body)
                if (path.substringBefore('?') == "/api/v1/workspace") {
                    result.asJsonObject.getAsJsonArray("sessions").asList().removeAll { it.asJsonObject.str("id") != "s-3" }
                    val bots = result.asJsonObject.getAsJsonArray("bots")
                    bots.add(gson.toJsonTree(Bot("design", "设计助手", avatar = "mascot:crescent")))
                    bots.zip(listOf("ella", "cloudlet", "scallop", "wisp")).forEach { (bot, id) ->
                        bot.asJsonObject.addProperty("avatar", "mascot:$id")
                    }
                }
                return result
            }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(fixture) } }
        ready(model) { model.preview && model.workspace.bots.size == 5 }
        fun capture(scene: String) {
            for (theme in listOf(Appearance.light, Appearance.dark)) {
                compose.runOnIdle { model.changeAppearance(theme) }
                shot("layers-$scene-$theme")
            }
        }
        compose.onNodeWithTag("pai-avatar-secretary", useUnmergedTree = true).assertWidthIsEqualTo(24.dp)
        compose.onNodeWithTag("pai-avatar-design", useUnmergedTree = true).assertIsDisplayed()
        capture("list")
        compose.runOnIdle { model.page = Page.Tasks }
        capture("tasks")
        compose.runOnIdle { model.openChat("bot-1", "s-3") }
        ready(model) { model.selection.conversation == "s-3" }
        compose.onNodeWithText("好的，我会核对资料来源。").assertExists()
        capture("chat")
    }

    @Test fun staticMemberAndProjectAvatarsAcrossThemes() {
        val model = init()
        shot("soft-avatar-member-list-dark")
        compose.runOnIdle { model.page = Page.Projects }
        compose.onNodeWithTag("project-tile-g-1").assertIsDisplayed()
        shot("soft-avatar-project-stack-dark")
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
        shot("soft-avatar-project-stack-light")
        compose.runOnIdle { model.page = Page.Bots }
        shot("soft-avatar-member-list-light")
    }

    @Test fun ellaExclusiveAvatarCanBeRestoredAcrossThemes() {
        val model = init()
        val ellaId = SoftAvatarCatalog.ELLA_ID
        assertEquals(ellaId, model.workspace.bots.single { it.protected }.avatarId)
        shot("ella-member-list-dark")
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
        shot("ella-member-list-light")
        openInfo(model, "secretary", "")
        val avatar = compose.onNodeWithTag("member-avatar")
        avatar.performScrollTo().performClick()
        val exclusive = compose.onNodeWithTag("avatar-option-" + ellaId)
        exclusive.assertIsDisplayed().assertIsSelected()
        shot("ella-picker-light")
        compose.runOnIdle { model.changeAppearance(Appearance.dark) }
        shot("ella-picker-dark")
        compose.onNodeWithTag("avatar-option-mascot:scallop").assertDoesNotExist()
        compose.onNodeWithTag("avatar-option-mascot:development").assertIsDisplayed()
        compose.onNodeWithTag("avatar-option-mascot:cloudlet").performScrollTo().performClick()
        compose.onNodeWithText("Save").performClick()
        ready(model) { model.workspace.bots.single { it.protected }.avatarId == "mascot:cloudlet" }
        avatar.performScrollTo().performClick()
        exclusive.assertIsDisplayed().assertIsNotSelected().performClick()
        compose.onNodeWithText("Save").performClick()
        ready(model) { model.workspace.bots.single { it.protected }.avatarId == ellaId }
    }

    @Test fun avatarSaveFailureAndRetryUseToastWithoutMovingProfile() = toastMatrix(english = true)

    @Test fun avatarToastAndChatInChinese() = toastMatrix(english = false)

    private fun toastMatrix(english: Boolean) {
        val model = init()
        compose.runOnIdle { model.changeLanguage(if (english) Language.en else Language.zh) }
        val save = compose.onNodeWithText(if (english) "Save" else "保存")
        val dismiss = compose.onNodeWithContentDescription(if (english) "Dismiss toast" else "关闭提示")
        val screen = compose.activity.window.decorView
        val safeTop = screen.rootWindowInsets.getInsets(
            android.view.WindowInsets.Type.systemBars() or android.view.WindowInsets.Type.displayCutout()
        ).top
        val expected = safeTop + with(compose.density) { (64.dp + 12.dp).roundToPx() }
        fun checkToast(scene: String) {
            val toast = compose.onNodeWithTag("notification-toast").assertIsDisplayed().fetchSemanticsNode()
            val origin = toast.positionOnScreen
            assertEquals(scene, expected.toFloat(), origin.y, 0f)
            assertEquals(scene, screen.width / 2f, origin.x + toast.size.width / 2f, 1f)
            assertTrue(origin.x >= with(compose.density) { 16.dp.roundToPx() })
            if (compose.activity.resources.configuration.screenWidthDp < 768) {
                val bar = compose.onNodeWithTag(if (scene.contains("save-error")) "form-top-bar" else "page-top-bar").fetchSemanticsNode()
                assertEquals(with(compose.density) { 64.dp.roundToPx() }, bar.size.height)
                val gap = origin.y - bar.positionOnScreen.y - bar.size.height
                assertEquals(scene, with(compose.density) { 12.dp.roundToPx().toFloat() }, gap, 0f)
            }
            shot(if (english) scene else "zh-$scene")
        }
        for ((appearance, name) in listOf(Appearance.light to "light", Appearance.dark to "dark")) {
            val preview = PreviewEndpoint(english = english)
            var throwOnce = true
            val endpoint = object : Endpoint by preview {
                override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                    if (throwOnce && path == "/api/v1/bots/bot-1" && method == "PATCH") {
                        throwOnce = false
                        error("fixture avatar save failure")
                    }
                    return preview.request(path, method, body)
                }
            }
            compose.runOnIdle { model.changeAppearance(appearance); model.enterPreview(endpoint) }
            ready(model) { model.preview && model.workspace.bots.any { it.id == "bot-1" } }
            openInfo(model, "bot-1", "s-1", english)
            shot("profile-$name")
            compose.onNodeWithTag("member-more").assertTouchTarget().performClick()
            compose.onNodeWithText(if (english) "Rename" else "修改名称").assertIsDisplayed()
            shot("profile-menu-$name")
            androidx.test.espresso.Espresso.pressBack()
            val avatar = compose.onNodeWithTag("member-avatar")
            val profile = compose.onNodeWithTag("member-profile-name")
            val originalBounds = profile.fetchSemanticsNode().boundsInRoot
            avatar.performScrollTo().performClick()
            shot("flat-picker-$name")
            compose.onNodeWithTag("avatar-option-mascot:panda").performScrollTo().performClick()
            save.performClick()
            ready(model) { model.notificationCenter.toasts.any { it.isError } }
            assertFalse(throwOnce)
            checkToast("avatar-save-error-$name")
            val toast = compose.onNodeWithTag("notification-toast").fetchSemanticsNode()
            val first = compose.onNodeWithTag("avatar-option-mascot:cloudlet").fetchSemanticsNode()
            assertTrue(first.positionOnScreen.y >= toast.positionOnScreen.y + toast.size.height)
            compose.onNodeWithText(if (english) "Could not save the avatar. Try again." else "头像保存失败，请重试。").assertIsDisplayed()
            dismiss.performClick()
            save.performClick()
            ready(model) { model.workspace.bots.single { it.id == "bot-1" }.avatarId == "mascot:panda" }
            compose.onNodeWithText(if (english) "Pai avatar updated" else "派派头像已更新").assertIsDisplayed()
            assertEquals(originalBounds, profile.fetchSemanticsNode().boundsInRoot)
            checkToast("avatar-save-success-$name")
            dismiss.performClick()
            compose.closeChatMemberDetails(if (english) "Close" else "收起")
            compose.onNodeWithTag("chat-composer").assertIsDisplayed()
            compose.runOnIdle { model.showOperationToast("派派资料已更新", "Pai details updated") }
            checkToast("avatar-chat-$name")
            dismiss.performClick()
            if (compose.activity.resources.configuration.screenWidthDp < 768) {
                compose.onNodeWithTag("notification-bell").assertTouchTarget().performClick()
                compose.onNodeWithTag("notification-top-bar").assertIsDisplayed()
                compose.runOnIdle { model.showOperationToast("派派资料已更新", "Pai details updated") }
                checkToast("notification-$name")
                dismiss.performClick()
                androidx.test.espresso.Espresso.pressBack()
                compose.waitUntil(5000) { !model.notificationOpen }
            }
            if (!english) {
                compose.onNodeWithTag("composer-input").performClick()
                compose.runOnIdle {
                    model.receiveNotification(WorkspaceEvent("notice-$name", "toast", "fixture", taskCanceledNotice(true)))
                }
                checkToast("avatar-keyboard-$name")
                dismiss.performClick()
                hideKeyboard()
            }
        }
    }

    @Test fun memberProfileOmitsMemoryChange() {
        val model = init()
        openInfo(model, "bot-1", "s-1")
        compose.onNodeWithText("Auto-organized", substring = true).assertDoesNotExist()
        shot("memory-en-dark")
        compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(Appearance.light) }
        compose.onNodeWithText("自动整理", substring = true).assertDoesNotExist()
        shot("memory-zh-light")
    }

    @Test fun inlineProfileAvatarAndFullScreenSkillSearch() {
        val model = init()
        compose.runOnIdle { model.saveSkill(Skill("", "Release quality", "QA checklist", content = "# Check")) }
        ready(model) { model.workspace.skills.any { it.name == "Release quality" } }
        val added = model.workspace.skills.single { it.name == "Release quality" }.id
        openInfo(model, "bot-1", "s-1")
        val name = compose.onNodeWithTag("member-profile-name")
        val summary = compose.onNodeWithTag("member-profile-summary")
        val avatar = compose.onNodeWithTag("member-avatar")
        avatar.assertIsDisplayed().assertContentDescriptionEquals("Change avatar")
        assertTrue(avatar.fetchSemanticsNode().boundsInRoot.right < name.fetchSemanticsNode().boundsInRoot.left)
        compose.onNodeWithText("Change avatar").assertDoesNotExist()
        compose.onNodeWithText("Edit").assertDoesNotExist()
        compose.onNodeWithText("Save").assertDoesNotExist()
        name.assertHasNoClickAction()
        summary.assertHasNoClickAction()
        compose.onNodeWithTag("member-more").performClick()
        compose.onNodeWithText("Rename").performClick()
        val nameEdit = compose.onNodeWithTag("edit-member-name")
        nameEdit.performTextReplacement("")
        compose.onNodeWithText("Name must contain 1–60 characters").assertIsDisplayed()
        compose.onNodeWithText("Save").assertIsNotEnabled()
        assertEquals("Project lead", model.workspace.bots.single { it.id == "bot-1" }.name)
        nameEdit.performTextReplacement("Delivery lead")
        compose.onNodeWithText("Save").performClick()
        ready(model) { model.workspace.bots.single { it.id == "bot-1" }.name == "Delivery lead" }
        compose.onNodeWithTag("member-more").performClick()
        compose.onNodeWithText("Edit summary").performClick()
        compose.onNodeWithTag("edit-member-summary").performTextReplacement("Coordinates Android delivery")
        compose.onNodeWithText("Save").performClick()
        ready(model) { model.workspace.bots.single { it.id == "bot-1" }.summary == "Coordinates Android delivery" }
        hideKeyboard()
        avatar.performScrollTo().performClick()
        compose.onNodeWithText("Change avatar").assertIsDisplayed()
        compose.onNodeWithTag("avatar-option-mascot:lion").assertIsSelected()
        compose.onNodeWithTag("avatar-option-mascot:cloudlet").performScrollTo().assertIsDisplayed()
        compose.onNodeWithTag("avatar-option-mascot:ella").assertDoesNotExist()
        compose.onNodeWithTag("avatar-option-mascot:panda").performScrollTo().assertIsDisplayed().performClick()
        compose.onNodeWithTag("avatar-option-mascot:panda").assertIsSelected()
        shot("soft-avatar-picker-dark")
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
        shot("soft-avatar-picker-light")
        compose.onNodeWithText("Save").performClick()
        ready(model) { model.workspace.bots.single { it.id == "bot-1" }.avatarId == "mascot:panda" }
        compose.runOnIdle { model.changeAppearance(Appearance.dark) }
        // Reopen the panel to drop the editing focus/keyboard before the visual audit.
        compose.closeChatMemberDetails()
        compose.openChatMemberDetails()
        compose.onNodeWithText("Info").performClick()
        avatar.performScrollTo().assertIsDisplayed()
        shot("member-info-dark")
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
        shot("member-info-light")
        compose.onNodeWithTag("add-member-skills").performScrollTo().performClick()
        compose.onNodeWithTag("member-skill-picker").assertIsDisplayed()
        compose.onNodeWithTag("mount-skill-skill-1").assertIsOn()
        shot("skill-picker-light")
        compose.runOnIdle { model.changeAppearance(Appearance.dark) }
        shot("skill-picker-dark")
        val search = compose.onNodeWithTag("member-skill-search")
        search.performTextReplacement("QA checklist")
        compose.onNodeWithTag("mount-skill-$added").assertIsDisplayed().assertIsOff().performClick()
        compose.onNodeWithTag("mount-skill-skill-1").assertDoesNotExist()
        search.performTextReplacement("project-bootstrap")
        compose.onNodeWithTag("mount-skill-bootstrap").assertDoesNotExist()
        compose.onNodeWithText("No matching skills").assertIsDisplayed()
        search.performTextReplacement("not found")
        compose.onNodeWithText("No matching skills").assertIsDisplayed()
        search.performTextReplacement("")
        hideKeyboard()
        compose.onNodeWithTag("mount-skill-skill-1").assertIsOn().performClick()
        compose.onNodeWithText("Save").performClick()
        ready(model) { model.workspace.bots.single { it.id == "bot-1" }.skills == setOf(added) }
        compose.onNodeWithTag("member-skill-picker").assertDoesNotExist()
        compose.onNodeWithTag("unmount-skill-$added").performScrollTo().performClick()
        ready(model) { added !in model.workspace.bots.single { it.id == "bot-1" }.skills }
        compose.closeChatMemberDetails()
        openInfo(model, "secretary", "")
        compose.onNodeWithTag("member-more").performClick()
        compose.onNodeWithText("Delete").assertDoesNotExist()
        androidx.test.espresso.Espresso.pressBack()
        compose.onNodeWithTag("unmount-skill-bootstrap").assertDoesNotExist()
        compose.onNodeWithTag("add-member-skills").performScrollTo().performClick()
        compose.onNodeWithTag("mount-skill-bootstrap").assertDoesNotExist()
        compose.onNodeWithTag("mount-skill-skill-1").assertIsOff().assertIsEnabled()
        compose.onNodeWithContentDescription("Close").performClick()
    }

    @Test fun platformUnavailableOffersSafeRetryGuidance() {
        val model = init()
        val failure = ApiFailure(409, json("code" to "SESSION_ENGINE_UNAVAILABLE", "error" to "当前平台默认对话智能体暂不可用，请稍后重试或联系管理员"))
        compose.runOnIdle {
            model.changeLanguage(Language.zh)
            assertEquals("当前平台默认对话智能体暂不可用，请稍后重试或联系管理员。", model.errorText(failure))
            model.changeLanguage(Language.en)
            assertEquals("The platform’s default chat agent is temporarily unavailable. Try again later or contact your administrator.", model.errorText(failure))
        }
    }

    @Test fun switchProfileLightChinese() = matrix(Appearance.light, Language.zh)
    @Test fun switchProfileDarkChinese() = matrix(Appearance.dark, Language.zh)
    @Test fun switchProfileLightEnglish() = matrix(Appearance.light, Language.en)
    @Test fun switchProfileDarkEnglish() = matrix(Appearance.dark, Language.en)

    private fun matrix(appearance: Appearance, language: Language) {
        val model = init()
        val english = language == Language.en
        fun t(zh: String, en: String) = if (english) en else zh
        val suffix = "session-switch-${appearance.name}-${language.name}"
        compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
        openInfo(model, "bot-1", "s-1", english)
        compose.onNodeWithTag("member-profile-name").assertHasNoClickAction()
        compose.onNodeWithText(t("对话模型","Chat model")).assertDoesNotExist()
        shot("$suffix-profile")
        val more = compose.onNodeWithTag("member-more")
        more.performClick()
        shot("$suffix-menu")
        compose.onNodeWithText(t("修改名称","Rename")).performClick()
        compose.onNodeWithTag("edit-member-name").assertIsDisplayed()
        shot("$suffix-rename")
        compose.onNodeWithText(t("取消","Cancel")).performClick()
        more.performClick()
        compose.onNodeWithText(t("编辑简介","Edit summary")).performClick()
        compose.onNodeWithTag("edit-member-summary").assertIsDisplayed()
        shot("$suffix-summary")
        compose.onNodeWithText(t("取消","Cancel")).performClick()
        compose.closeChatMemberDetails(t("收起","Close"))
        compose.onNodeWithTag("composer-model-status").assertDoesNotExist()
        compose.onNodeWithText("Historical engine switch").assertDoesNotExist()
        assertTrue(model.book.sessions.single { it.id == "s-1" }.messages.any { it.engineSwitch != null })
        shot("$suffix-clean-chat")
    }

    @Test fun memberDeletionExactPhraseFailureAndCompletion() {
        val model = init()
        openInfo(model, "bot-1", "s-1")
        compose.onNodeWithTag("member-more").performClick()
        compose.onNodeWithText("Delete").performClick()
        compose.onNodeWithText("Delete Pai \"Project lead\"").assertIsDisplayed()
        val input = compose.onNodeWithTag("delete-member-phrase")
        val confirm = compose.onNodeWithTag("confirm-delete-member")
        confirm.assertIsNotEnabled()
        input.performTextReplacement("I confirm deleting Developer")
        confirm.assertIsNotEnabled()
        input.performTextReplacement("  I confirm deleting Project lead  ")
        input.performImeAction()
        confirm.assertIsEnabled()
        shot("delete-member-dark")
        confirm.performClick()
        ready(model) { model.notificationCenter.hasPending }
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("member-delete-accepted").fetchSemanticsNodes().isEmpty() }
        assertTrue(model.workspace.bots.any { it.id == "bot-1" })
        compose.onNodeWithTag("notification-bell").performClick()
        compose.onNodeWithText("Tasks are still running. Wait for them to finish or stop them before retrying.").assertIsDisplayed()
        shot("delete-member-failure-dark")
        androidx.test.espresso.Espresso.pressBack()
        compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(Appearance.light) }
        openInfo(model, "bot-2", "s-5", english = false)
        val member = model.workspace.bots.single { it.id == "bot-2" }
        compose.onNodeWithTag("member-more").performClick()
        compose.onNodeWithText("删除").performClick()
        compose.onNodeWithText("删除派派「${member.name}」").assertIsDisplayed()
        confirm.assertIsNotEnabled()
        input.performTextReplacement("  我确认删除${member.name}  ")
        input.performImeAction()
        confirm.assertIsEnabled()
        shot("delete-member-light")
        confirm.performClick()
        ready(model) { model.workspace.bots.none { it.id == "bot-2" } }
        assertNull(model.actionCompletion?.failure)
        // Accepted state is intentionally transient; neither acceptance nor success
        // relies on a fixed-delay assertion about that animation frame.
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("member-delete-accepted").fetchSemanticsNodes().isEmpty() }
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("confirm-delete-member").fetchSemanticsNodes().isEmpty() }
        captureUxScreenshot("delete-member-completed-light")
        assertTrue(model.book.sessions.none { it.botId == "bot-2" })
        assertTrue(model.sessionTabs.entries.none { it.bot == "bot-2" })
        compose.onNodeWithTag("member-details-sidebar").assertDoesNotExist()
    }
}
