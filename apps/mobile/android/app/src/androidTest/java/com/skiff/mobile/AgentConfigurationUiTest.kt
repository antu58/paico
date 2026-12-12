package com.skiff.mobile

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class AgentConfigurationUiTest {
    @get:Rule val compose = createComposeRule()

    @Test fun managedModelAndThinkingChoicesFilterToCapabilities() {
        val english = mutableStateOf(true)
        val modelName = mutableStateOf("provider/default")
        val thinking = mutableStateOf("low")
        val catalog = ManagedModels(listOf("provider/default", "provider/another"), "provider/default",
            listOf(ModelCapability("provider/default", supported_thinking_levels = listOf("low", "high"), default_thinking = "low"),
                ModelCapability("provider/another", supported_thinking_levels = listOf("medium", "xhigh"), default_thinking = "medium")))
        compose.setContent {
            LinearTheme(dark = true) {
                Column {
                    AgentModelThinkingFields(english.value, catalog, modelName.value, thinking.value,
                        { modelName.value = it }, { thinking.value = it })
                }
            }
        }
        compose.onNodeWithText("Model: provider/default").assertIsDisplayed().performClick()
        compose.onNodeWithText("provider/another").assertIsDisplayed().performClick()
        compose.onNodeWithText("Thinking: Medium").performClick()
        compose.onNodeWithText("Low").assertDoesNotExist()
        compose.onNodeWithText("Extra High").performClick()
        compose.runOnIdle { assertEquals("xhigh", thinking.value); english.value = false }
        compose.onNodeWithText("模型: provider/another").assertIsDisplayed()
        compose.onNodeWithText("思考: 极高").assertIsDisplayed()
        compose.onNodeWithText("思考: 极高").performClick()
        compose.onNodeWithText("跟随默认").assertDoesNotExist()
        compose.onNodeWithText("中").performClick()
        compose.runOnIdle { assertEquals("medium", thinking.value) }
    }

    @Test fun tokenUsageShowsUnlimitedAndDisabledWithoutCredentialEntry() {
        val english = mutableStateOf(true)
        compose.setContent {
            LinearTheme(dark = false) {
                LlmUsageLine(LlmUsage(12, 45, null, 100, false), english.value)
            }
        }
        compose.onNodeWithText("Model usage (UTC)").assertIsDisplayed()
        compose.onNodeWithText("Today tokens: 12 / Unlimited").assertIsDisplayed()
        compose.onNodeWithText("Model access disabled").assertIsDisplayed()
        compose.runOnIdle { english.value = false }
        compose.onNodeWithText("模型用量（UTC）").assertIsDisplayed()
        compose.onNodeWithText("今日 Token：12 / 不限额").assertIsDisplayed()
        compose.onNodeWithText("模型访问已禁用").assertIsDisplayed()
    }
}
