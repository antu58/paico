package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.graphics.toPixelMap
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonArray
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import java.time.Instant
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/** The B2 prototype scenes rendered in the actual app shell with an offline workspace. */
@RunWith(AndroidJUnit4::class)
class SidebarB2UiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun sparseLightAndDark() = verifyScene(false)
    @Test fun busyLightAndDark() = verifyScene(true)

    @OptIn(ExperimentalTestApi::class)
    private fun verifyScene(busy: Boolean) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(false)
        val members = listOf(
            Bot("secretary", "艾拉", kind = "secretary", avatar = "mascot:ella", summary = "你的个人工作台总入口"),
            Bot("bot-1", "测试助手", avatar = "mascot:scallop", summary = "用于项目测试"),
            Bot("bot-2", "项目经理与产品研发设计跨团队协调派派超长名称测试", avatar = "mascot:development", summary = "负责项目目标、计划、进度与风险跟踪")
        )
        val now = Instant.now()
        fun session(id: String, bot: String, title: String, seconds: Long = 60) =
            Conversation(id = id, botId = bot, title = title,
                messages = listOf(Message("assistant", "你好，有什么可以帮你？", id = "message-$id")),
                lastMessageAt = now.minusSeconds(seconds).toString())
        var sessions = listOf(
            session("b2-read", "secretary", "你好"),
            session("b2-intro", "bot-1", "介绍一下你自己")
        ) + if (busy) listOf(
            session("b2-running", "secretary", "MacBook 本机构建与回归").copy(status = "running"),
            session("b2-attention", "secretary", "生产发布前权限确认", 10).copy(needsYou = true, unreadCount = 1),
            session("b2-unread", "secretary", "飞书告警自动排查回执", 30).copy(unreadCount = 1),
        ) else emptyList()
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                val target = sessions.firstOrNull { path.startsWith("/api/v1/sessions/${it.id}/") }
                if (target != null) {
                    if (path.endsWith("/messages")) return json("items" to target.messages.map { it.wire() })
                    if (path.endsWith("/read")) {
                        sessions = SessionBook(sessions).read(target.id).sessions
                        return json()
                    }
                }
                val result = preview.request(path, method, body)
                if (path.substringBefore('?') == "/api/v1/workspace") result.asJsonObject.apply {
                    add("bots", gson.toJsonTree(members))
                    add("sessions", gson.toJsonTree(sessions.map { it.wire() }))
                    listOf("workers", "collaborations", "notifications", "tasks", "activities").forEach { add(it, JsonArray()) }
                }
                return result
            }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(Appearance.light) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(fixture) } }
        compose.waitUntil(10_000) { model.signedIn && model.preview && !model.busy }
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
        if (wide) tag("session-tab-bar").assertExists() else tag("session-tab-bar").assertDoesNotExist()
        // Select the normal read row (not the completion still awaiting the user's attention).
        compose.runOnIdle { model.selectSession("secretary", "b2-read") }
        compose.waitUntil(10_000) { !model.busy && model.selection.conversation == "b2-read" }
        tag("member-row-secretary").assertHasClickAction()
        tag("member-row-bot-1").assertHasClickAction()
        tag("member-row-bot-2").assertHasClickAction()
        val avatarSize = 30.dp
        val title = compose.onNode(hasText("对话") and hasAnyAncestor(hasTestTag("page-top-bar")), useUnmergedTree = true)
        val trailing = tag(if (wide) "conversation-list-toggle" else "create-pai").fetchSemanticsNode().boundsInRoot
        for (member in members) {
            val avatar = tag("pai-avatar-${member.id}").assertWidthIsEqualTo(avatarSize)
                .assertHeightIsEqualTo(avatarSize).fetchSemanticsNode().boundsInRoot
            assertEquals(title.fetchSemanticsNode().boundsInRoot.left, avatar.left, 2f)
            tag("member-row-${member.id}").assertHeightIsAtLeast(48.dp)
            val pen = tag("compose-${member.id}").assertWidthIsEqualTo(48.dp).assertHeightIsEqualTo(48.dp)
                .fetchSemanticsNode().boundsInRoot
            val icon = tag("compose-icon-${member.id}").assertWidthIsEqualTo(22.dp).assertHeightIsEqualTo(22.dp)
                .fetchSemanticsNode().boundsInRoot
            assertEquals(pen.center.x, icon.center.x, 1f)
            assertEquals(trailing.center.x, pen.center.x, 1f)
            val name = compose.onNode(hasText(member.name) and hasAnyAncestor(hasTestTag("member-row-${member.id}")),
                useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
            assertTrue(name.left > avatar.right && name.right <= pen.left)
            tag("member-indicator-${member.id}").assertDoesNotExist()
            tag("pai-aggregate-${member.id}").assertDoesNotExist()
            compose.onNodeWithText(member.summary, useUnmergedTree = true).assertDoesNotExist()
            if (member.id != "bot-2") {
                tag("member-tree-${member.id}").assertDoesNotExist()
                val row = tag(if (member.id == "secretary") "conversation-row-b2-read" else "conversation-row-b2-intro")
                    .assertHeightIsAtLeast(48.dp).fetchSemanticsNode().boundsInRoot
                assertEquals(tag("member-row-${member.id}").fetchSemanticsNode().boundsInRoot.left, row.left, 2f)
                assertEquals(pen.right, row.right, 2f)
                tag("member-fold-count-${member.id}").assertDoesNotExist()
            }
        }
        tag("member-tree-bot-2").assertDoesNotExist()
        tag("member-fold-count-bot-2").assertDoesNotExist()
        listOf("b2-read", "b2-intro").forEach { id ->
            compose.onNode(hasTestTag("session-ring-$id") and
                hasAnyAncestor(hasTestTag("member-list")), useUnmergedTree = true).assertDoesNotExist()
        }
        if (busy) {
            for ((id, state) in listOf("b2-running" to SessionRingState.Running,
                "b2-attention" to SessionRingState.NeedsYou, "b2-unread" to SessionRingState.CompletedUnread)) {
                val row = hasTestTag("conversation-row-$id")
                val glyph = compose.onNode(hasTestTag("session-ring-$id") and hasAnyAncestor(row), useUnmergedTree = true)
                    .assertIsDisplayed().assertContentDescriptionEquals(state.label(false))
                assertEquals(trailing.center.x, glyph.fetchSemanticsNode().boundsInRoot.center.x, 1f)
            }
        }
        if (busy) compose.runOnIdle { model.updateComposerText(Selection("bot-1", "b2-intro"), "整理本周测试结果") }
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle {
                model.selectSession("secretary", "b2-read")
                model.changeAppearance(theme)
            }
            compose.waitForIdle()
            // System bars, keyboard and ripple animations outlive Compose idleness.
            val dark = theme == Appearance.dark
            compose.waitUntil(5000) {
                val frame = tag("member-list").captureToImage().toPixelMap()
                (frame[1, 1].red < 0.5f) == dark
            }
            android.os.SystemClock.sleep(400)
            captureUxScreenshot("b2-${if (busy) "busy" else "sparse"}-${theme.name}")
            if (busy) {
                tag("member-row-bot-2").performClick()
                compose.waitUntil(5000) { model.activeSessionDraft?.key?.botId == "bot-2" }
                tag("composer-input").assertIsFocused()
                android.os.SystemClock.sleep(450)
                captureUxScreenshot("flat-new-${theme.name}")
                compose.runOnIdle { compose.activity.window.insetsController?.hide(android.view.WindowInsets.Type.ime()) }
                if (!wide) compose.onNodeWithContentDescription("返回列表").performClick()
            }
        }
        if (!busy) return
        fun expect(bot: String, session: String) {
            compose.waitUntil(5_000) { model.selection == Selection(bot, session) }
            tag("composer-input").assertIsDisplayed()
            if (!wide) compose.onNodeWithContentDescription("返回列表").performClick()
        }
        // The second visible row is unread. The first is pending, not the first fixture entry.
        tag("conversation-row-b2-unread").performClick()
        expect("secretary", "b2-unread")
        tag("pai-avatar-secretary").performTouchInput { click() }
        expect("secretary", "b2-attention")
        compose.onNode(hasText("艾拉") and hasAnyAncestor(hasTestTag("member-row-secretary")),
            useUnmergedTree = true).performTouchInput { click() }
        expect("secretary", "b2-attention")
        tag("member-row-secretary").performTouchInput { click(centerRight - androidx.compose.ui.geometry.Offset(6f, 0f)) }
        expect("secretary", "b2-attention")
        InstrumentationRegistry.getInstrumentation().sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_TAB)
        tag("member-row-bot-1").performSemanticsAction(SemanticsActions.RequestFocus)
        tag("member-row-bot-1").assertIsFocused().performKeyInput { pressKey(Key.Enter) }
        expect("bot-1", "b2-intro")
        tag("compose-bot-1").assertContentDescriptionEquals("与测试助手开启新会话").performTouchInput { click() }
        compose.waitUntil(5_000) { model.activeSessionDraft?.key?.botId == "bot-1" }
        val draft = model.selection
        compose.runOnIdle {
            model.updateComposerText(draft, "本地草稿")
            compose.activity.window.insetsController?.hide(android.view.WindowInsets.Type.ime())
        }
        if (!wide) compose.onNodeWithContentDescription("返回列表").performClick()
        tag("conversation-row-b2-intro").performClick()
        expect("bot-1", "b2-intro")
        tag("member-row-bot-1").performClick()
        expect("bot-1", draft.conversation)
        assertEquals("本地草稿", model.composerText(draft))
    }
}
