package com.skiff.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class SyncDeltaUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun offscreenTurnContinuesInOneBubbleInBothThemes() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.en) }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-1" && !model.busy }
        fun event(kind: String, seq: Int, text: String = "") = WorkspaceEvent(
            seq.toString(), "chat.stream.$kind", "s-2", json("session_id" to "s-2", "bot_id" to "bot-1",
                "turn_id" to "fixture-turn", "seq" to seq, "delta" to text), "session")
        compose.runOnIdle {
            model.receiveLiveStream(event("start", 0))
            model.receiveLiveStream(event("delta", 1, "Cross-device live "))
        }
        compose.runOnIdle { model.openChat("bot-1", "s-2") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-2" && !model.busy }
        compose.runOnIdle {
            model.receiveLiveStream(event("delta", 2, "streaming reply."))
            model.receiveLiveStream(event("delta", 2, "streaming reply."))
        }
        val answer = "Cross-device live streaming reply."
        compose.onAllNodesWithText(answer).assertCountEquals(1)
        for (theme in listOf(Appearance.dark, Appearance.light)) {
            compose.runOnIdle { model.changeAppearance(theme) }
            compose.waitForIdle()
            compose.onNodeWithText(answer).assertIsDisplayed()
            captureUxScreenshot("sync-stream-${theme.name}")
        }
    }
}
