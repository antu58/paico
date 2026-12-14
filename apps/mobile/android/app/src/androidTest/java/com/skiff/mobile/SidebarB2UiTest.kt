package com.skiff.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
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

    private fun verifyScene(busy: Boolean) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(false)
        val members = listOf(
            Bot("secretary", "艾拉", kind = "secretary", avatar = "mascot:cloudlet", summary = "你的个人工作台总入口"),
            Bot("bot-1", "测试助手", avatar = "mascot:scallop", summary = "用于项目测试"),
            Bot("bot-2", "项目经理", avatar = "mascot:seraph", summary = "负责项目目标、计划、进度与风险跟踪")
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
            session("b2-attention", "secretary", "生产发布前权限确认", 10).copy(needsYou = true, hasUnread = true),
            session("b2-unread", "secretary", "飞书告警自动排查回执", 30).copy(hasUnread = true),
            session("b2-collapsed-1", "bot-2", "双端发版里程碑核对"),
            session("b2-collapsed-2", "bot-2", "项目进展")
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
                if (path == "/api/v1/workspace") result.asJsonObject.apply {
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
        if (compose.onAllNodesWithTag("conversation-row-b2-read").fetchSemanticsNodes().isEmpty()) {
            tag("member-row-secretary").performClick()
        }
        tag("member-row-bot-1").performClick()

        val avatarSize = if (wide) 32.dp else 36.dp
        val title = compose.onNode(hasText("对话") and hasAnyAncestor(hasTestTag("page-top-bar")), useUnmergedTree = true)
        val plus = tag("create-pai").fetchSemanticsNode().boundsInRoot
        for (member in members) {
            val avatar = tag("pai-avatar-${member.id}").assertWidthIsEqualTo(avatarSize)
                .assertHeightIsEqualTo(avatarSize).fetchSemanticsNode().boundsInRoot
            assertEquals(title.fetchSemanticsNode().boundsInRoot.left, avatar.left, 2f)
            tag("member-row-${member.id}").assertHeightIsAtLeast(48.dp)
            val pen = tag("compose-${member.id}").assertWidthIsEqualTo(48.dp).assertHeightIsEqualTo(48.dp)
                .fetchSemanticsNode().boundsInRoot
            assertEquals(plus.center.x, pen.center.x, 1f)
            tag("member-indicator-${member.id}").assertDoesNotExist()
            tag("pai-aggregate-${member.id}").assertDoesNotExist()
            compose.onNodeWithText(member.summary, useUnmergedTree = true).assertDoesNotExist()
            if (member.id != "bot-2") {
                val tree = tag("member-tree-${member.id}").assertWidthIsEqualTo(1.dp).fetchSemanticsNode().boundsInRoot
                assertEquals(avatar.center.x, tree.center.x, 2f)
                val row = tag(if (member.id == "secretary") "conversation-row-b2-read" else "conversation-row-b2-intro")
                    .fetchSemanticsNode().boundsInRoot
                assertEquals(with(compose.density) { 12.dp.toPx() }, row.left - tree.center.x, 2f)
                tag("member-fold-count-${member.id}").assertDoesNotExist()
            }
        }
        tag("member-tree-bot-2").assertDoesNotExist()
        if (busy) tag("member-fold-count-bot-2").assertTextEquals("2")
        else tag("member-fold-count-bot-2").assertDoesNotExist()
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
                assertEquals(plus.center.x, glyph.fetchSemanticsNode().boundsInRoot.center.x, 1f)
            }
        }
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(theme) }
            compose.waitForIdle()
            captureUxScreenshot("b2-${if (busy) "busy" else "sparse"}-${theme.name}")
        }
    }
}
