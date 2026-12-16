package com.paico.mobile

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.ProgressBarRangeInfo
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.time.Instant

@RunWith(AndroidJUnit4::class)
class NodeTelemetryUiTest {
    @get:Rule val compose = createComposeRule()

    @Test fun quotaRowsKeepCompactColumnsAndOnlyRenderValidWindows() {
        val english = mutableStateOf(false)
        val agent = NodeAgent(id = "valid", quota = AgentQuota(scope = "shared", label = "Plan", windows = listOf(
            QuotaWindow("7-day window", 54.0, Instant.now().plusSeconds(113 * 3600).toString()),
            QuotaWindow("5小时窗口", 90.0, Instant.now().plusSeconds(8100).toString()),
            QuotaWindow("Expired window", 99.0, Instant.now().minusSeconds(5).toString()),
            QuotaWindow("Invalid window", Double.NaN)), summary = "Summary"))
        compose.setContent {
            LinearTheme(dark = false) {
                Box(Modifier.fillMaxSize()) {
                    Column(Modifier.width(300.dp)) {
                        AgentQuotaLine(agent, english.value)
                        AgentQuotaLine(agent.copy(id = "disabled", enabled = false), english.value)
                        AgentQuotaLine(NodeAgent(id = "empty", quota = AgentQuota(summary = "Summary")), english.value)
                    }
                }
            }
        }
        fun singleLine(value: String): TextLayoutResult {
            val node = compose.onNodeWithText(value, useUnmergedTree = true).assertIsDisplayed()
            val layouts = mutableListOf<TextLayoutResult>()
            node.performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
            val layout = layouts.single()
            assertEquals(1, layout.lineCount)
            assertFalse(layout.isLineEllipsized(0))
            return layout
        }
        fun verify() {
            singleLine("7d"); singleLine("5h"); singleLine("46%"); singleLine("10%")
            assertEquals(compose.onNodeWithText("7d", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot.left,
                compose.onNodeWithText("5h", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot.left)
            assertEquals(compose.onNodeWithText("46%", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot.right,
                compose.onNodeWithText("10%", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot.right)
            for (label in listOf("7d", "5h")) {
                val progress = compose.onNodeWithTag("quota-progress-$label", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
                val reset = compose.onNodeWithTag("quota-reset-$label", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
                assertEquals(progress.left, reset.left)
                assertTrue(progress.bottom <= reset.top)
            }
        }
        verify()
        for (fraction in listOf(0.46f, 0.10f)) compose.onNode(SemanticsMatcher.expectValue(
            SemanticsProperties.ProgressBarRangeInfo, ProgressBarRangeInfo(fraction, 0f..1f)), useUnmergedTree = true).assertIsDisplayed()
        compose.onNodeWithTag("agent-quota-disabled").assertDoesNotExist()
        compose.onNodeWithTag("agent-quota-empty").assertDoesNotExist()
        compose.onNodeWithText("Expired window", substring = true).assertDoesNotExist()
        compose.onNodeWithText("Invalid window", substring = true).assertDoesNotExist()
        compose.onNodeWithText("已用", substring = true).assertDoesNotExist()
        compose.onNodeWithText("4天17小时后重置", useUnmergedTree = true).assertIsDisplayed()
        compose.onNodeWithTag("quota-window-7d").performTouchInput { longClick() }
        compose.onNodeWithText("7天剩余 46% · 4天17小时后重置").assertIsDisplayed().performClick()
        compose.runOnIdle { english.value = true }
        verify()
        compose.onNodeWithText("Resets in 4d 17h", useUnmergedTree = true).assertIsDisplayed()
        compose.onNodeWithTag("quota-window-7d").performTouchInput { longClick() }
        compose.onNodeWithText("7-day remaining: 46% · Resets in 4d 17h").assertIsDisplayed()
    }

    @Test fun narrowGroupHeadingsEllipsizeButWindowLabelsAndFullDetailsDoNot() {
        val group = "Future model family with a very long descriptive name"
        val agent = NodeAgent(id = "generic", engine = "future-engine", quota = AgentQuota(windows = listOf(
            QuotaWindow("$group · 7天窗口", 11.0),
            QuotaWindow("5-hour window", 4.0, group = group),
            QuotaWindow("5h", 0.0, group = "Another family")
        )))
        compose.setContent {
            LinearTheme(dark = true) {
                Box(Modifier.fillMaxSize()) {
                    Column(Modifier.width(200.dp)) { AgentQuotaLine(agent, true) }
                }
            }
        }
        fun layout(node: SemanticsNodeInteraction): TextLayoutResult {
            val layouts = mutableListOf<TextLayoutResult>()
            node.assertIsDisplayed().performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
            return layouts.single()
        }
        val heading = layout(compose.onNodeWithText(group, useUnmergedTree = true))
        assertEquals(1, heading.lineCount)
        assertTrue(heading.isLineEllipsized(0))
        for (label in listOf("7d", "5h")) {
            val text = compose.onNode(hasText(label) and hasAnyAncestor(hasTestTag("quota-group-$group")), useUnmergedTree = true)
            assertFalse(layout(text).isLineEllipsized(0))
        }
        compose.onNodeWithTag("quota-window-7d").performTouchInput { longClick() }
        val fullHeading = compose.onNode(hasText(group) and hasAnyAncestor(hasTestTag("quota-details-generic")), useUnmergedTree = true)
        val fullLayout = layout(fullHeading)
        assertTrue((0 until fullLayout.lineCount).none { fullLayout.isLineEllipsized(it) })
        compose.onNodeWithText("7-day remaining: 89%").assertIsDisplayed()
        compose.onNodeWithText("5-hour remaining: 96%").assertIsDisplayed()
        compose.onNodeWithText("5-hour remaining: 100%").assertIsDisplayed()
    }
}
