package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.unit.dp
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class CloudAgentListUiTest {
    @get:Rule val compose = createComposeRule()

    @Test fun sourceRowsAndDefault() {
        val rows = listOf(
            CloudAgentRow("a", "OpenAI", "oauth_openai", "Model A", "High", true),
            CloudAgentRow("b", "OpenAI", "oauth_openai", "Model B", "Medium", true),
            CloudAgentRow("c", "Google", "oauth_google", "Model C", "Low", false),
            CloudAgentRow("d", "千问 · An exceptionally long custom source name", "api_key", "LongModelNameWithoutSpacesForTruncation", "High", true)
        )
        val data = mutableStateOf(rows)
        val english = mutableStateOf(true)
        val dark = mutableStateOf(false)
        val writes = mutableListOf<Pair<List<String>, String?>>()
        var edited = ""
        compose.setContent {
            LinearTheme(dark.value) {
                Box(Modifier.fillMaxSize().background(ProfileStyle.canvas).padding(15.dp)) {
                    CloudAgentList(english.value, data.value, "a", false, false,
                        { fail() }, { edited = it }, { ids, next -> writes.add(ids to next) })
                }
            }
        }
        for (en in listOf(false, true)) for (night in listOf(false, true)) {
            compose.runOnIdle { english.value = en; dark.value = night }
            compose.onAllNodesWithText("OpenAI").assertCountEquals(2)
            compose.onNodeWithTag("cloud-switch-c").assertIsOff()
            captureUxScreenshot("698-agents-$en-$night")
        }
        compose.onNodeWithText("Model C").performClick()
        compose.runOnIdle { assertEquals("c", edited) }
        compose.onNodeWithTag("cloud-default-c").assertDoesNotExist()
        compose.onNodeWithTag("cloud-switch-a").performClick()
        compose.onNodeWithText("Switch and disable").assertIsNotEnabled()
        compose.onNodeWithText("Cancel").performClick()
        compose.runOnIdle { assertTrue(writes.isEmpty()) }
        compose.onNodeWithTag("cloud-switch-a").performClick()
        compose.onNode(hasText(rows.last().name) and hasAnyAncestor(isDialog())).performClick()
        compose.onNodeWithText("Switch and disable").performClick()
        compose.runOnIdle {
            assertEquals(listOf("b", "d") to "d", writes.single())
            data.value = rows.take(1)
        }
        compose.onNodeWithTag("cloud-switch-a").performClick()
        compose.onNodeWithText("Disable the last agent?").assertIsDisplayed()
        compose.onNodeWithText("Disable").performClick()
        compose.runOnIdle {
            assertEquals(emptyList<String>() to null, writes.last())
            data.value = listOf(rows[2])
        }
        compose.onNodeWithTag("cloud-switch-c").performClick()
        compose.runOnIdle { assertEquals(listOf("c") to "c", writes.last()) }
    }
}
