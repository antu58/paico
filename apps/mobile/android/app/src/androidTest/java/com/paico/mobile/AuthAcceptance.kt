package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.ComposeTestRule
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.rules.ExternalResource

/** Use around the Activity/Compose rule, so storage is isolated before model creation. */
class TemporaryStorageRule : ExternalResource() {
    private var scope: AutoCloseable? = null
    override fun before() {
        scope = AppStorage.temporaryForTest(InstrumentationRegistry.getInstrumentation().targetContext)
    }
    override fun after() {
        scope?.close()
        scope = null
    }
}

internal fun ComposeTestRule.detectAuthState(): AuthUiState {
    fun visible(state: AuthUiState) = onAllNodesWithTag(state.tag, useUnmergedTree = true)
        .fetchSemanticsNodes(atLeastOneRootRequired = false).isNotEmpty()
    val states = listOf(AuthUiState.SignedIn, AuthUiState.SignedOut, AuthUiState.RestoreRequired)
    waitUntil(10_000) { states.any(::visible) }
    return states.first(::visible)
}

/** Reuse a restored session first; only a signed-out test may start its isolated fixture. */
internal fun ComposeTestRule.startPostLoginFlow(onSignedOut: () -> Unit): AuthUiState {
    val initial = detectAuthState()
    check(initial != AuthUiState.RestoreRequired) { "Retry session restore; do not replace a saved session with a new login." }
    if (initial == AuthUiState.SignedOut) {
        onSignedOut()
        waitUntil(10_000) { onAllNodesWithTag(AuthUiState.SignedIn.tag, useUnmergedTree = true)
            .fetchSemanticsNodes(atLeastOneRootRequired = false).isNotEmpty() }
    }
    return initial
}

internal fun ComposeTestRule.enterPreviewIfSignedOut(model: AppModel) = startPostLoginFlow {
    check(BuildConfig.UI_TEST_STORAGE)
    runOnIdle { model.enterPreview() }
}

// Popup menus can take focus from the native dialog or bottom sheet underneath.
internal fun pressSystemBack() =
    InstrumentationRegistry.getInstrumentation().sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_BACK)

internal fun ComposeTestRule.openChatMemberDetails(phoneLabel: String = "Details") {
    val details = hasTestTag("tablet-member-details") or hasContentDescription(phoneLabel)
    onNode(details).assertIsDisplayed().performClick()
}

internal fun ComposeTestRule.assertWideMemberDetails() {
    onNode(hasTestTag("member-details-sidebar") or (hasTestTag("member-details-dialog") and hasAnyAncestor(isDialog())))
        .assertIsDisplayed()
}

internal fun ComposeTestRule.closeChatMemberDetails(phoneLabel: String = "Close") {
    if (onAllNodesWithTag("member-details-sidebar").fetchSemanticsNodes().isNotEmpty()) {
        onNodeWithTag("tablet-member-details").assertTouchTarget().performClick()
    } else {
        onNodeWithTag("member-details-close").assertTextEquals(if (phoneLabel == "收起") "完成" else "Done")
            .assertIsDisplayed().performClick()
    }
}

internal fun ComposeTestRule.openChatHistory() {
    onNodeWithTag("pai-header").assertTouchTarget().performClick()
    onNodeWithTag("chat-panel-Sessions").performClick().assertIsSelected()
}

internal fun ComposeTestRule.closeChatPanel() {
    onNodeWithTag("chat-panel-close").assertTouchTarget().performClick()
    onNodeWithTag("chat-panel").assertDoesNotExist()
}

internal fun ComposeTestRule.activitySession(id: String): SemanticsNodeInteraction {
    val row = hasTestTag("activity-session-$id")
    onNodeWithTag("activity-sessions").performScrollToNode(row)
    return onNode(row).assertIsDisplayed().assertTouchTarget()
}

internal fun ComposeTestRule.chooseChat(id: String) {
    openChatHistory()
    activitySession(id).performClick()
    onNodeWithTag("chat-panel").assertDoesNotExist()
}

internal fun ComposeTestRule.notificationEntry() =
    onNode(hasTestTag("notification-bell") or hasTestTag("nav-Notifications"))
