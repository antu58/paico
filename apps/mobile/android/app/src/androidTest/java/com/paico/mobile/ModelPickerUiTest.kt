package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.material3.Surface
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.ui.Modifier
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

class ModelPickerUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()
    private val en = InstrumentationRegistry.getArguments().getString("viewport")?.endsWith("en") == true
    private val initial = ModelSelection("org", "both", "high", "fast", "codex")
    private val item = ModelOption("org", "OpenAI", "both", "Atlas", listOf("low", "high"),
        listOf("standard", "fast"), true, true, "codex")
    private val options = listOf(item,
        item.copy(model = "think", model_label = "Atlas Plus", speed_levels = emptyList()),
        item.copy(model = "speed", model_label = "Atlas Sprint", thinking_levels = emptyList()),
        item.copy(model = "fixed", model_label = "Atlas Fixed", thinking_levels = emptyList(), speed_levels = emptyList()),
        item.copy(engine = "pi-agent", model_label = "Atlas on a very long multilingual workspace model name · 自定义", supports_worker = false))
    private fun tag(id: String) = compose.onNodeWithTag(id)
    private fun choose(id: String, index: Int) {
        tag("model-$id").performClick()
        tag("$id-$index").performClick()
    }
    private fun shot(id: String) {
        compose.waitForIdle()
        captureUxScreenshot("model-$id")
    }

    @Test fun separateDefaultsAndResetDependentFields() {
        val chat = mutableStateOf(initial)
        val worker = mutableStateOf(initial)
        var calls = 0
        compose.setContent {
            LinearTheme(en) {
                Surface(Modifier.statusBarsPadding()) {
                    ModelDefaults(en, options, chat.value, worker.value, true) { execution, value ->
                        calls++
                        (if (execution) worker else chat).value = value
                    }
                }
            }
        }
        tag("model-chat").performClick()
        val save = tag("model-save")
        save.assertIsNotEnabled()
        val thinking = tag("model-thinking")
        val speed = tag("model-speed")
        thinking.assertIsDisplayed()
        speed.assertIsDisplayed()
        shot("both")
        choose("name", 1)
        thinking.assertIsDisplayed()
        speed.assertDoesNotExist()
        save.assertIsNotEnabled()
        choose("thinking", 0)
        save.assertIsEnabled()
        shot("thinking")
        choose("name", 2)
        thinking.assertDoesNotExist()
        speed.assertIsDisplayed()
        save.assertIsNotEnabled()
        choose("speed", 1)
        shot("speed")
        choose("name", 3)
        thinking.assertDoesNotExist()
        speed.assertDoesNotExist()
        shot("fixed")
        tag("model-provider").performClick()
        tag("provider-1").assertIsDisplayed()
        shot("sources")
        tag("provider-1").performClick()
        save.assertIsNotEnabled()
        choose("name", 0)
        choose("thinking", 1)
        save.assertIsNotEnabled()
        choose("speed", 0)
        shot("long")
        save.performClick()
        compose.waitForIdle()
        assertEquals(initial.copy(engine = "pi-agent", speed = "standard"), chat.value)
        assertEquals(initial, worker.value)
        tag("model-worker").performClick()
        tag("model-provider").performClick()
        tag("provider-1").assertDoesNotExist()
        tag("provider-0").performClick()
        choose("name", 3)
        compose.onNodeWithText(if (en) "Cancel" else "取消").performClick()
        assertEquals(1, calls)
        tag("model-worker").performClick()
        choose("name", 3)
        save.performClick()
        compose.waitForIdle()
        assertEquals(initial.copy(model = "fixed", thinking = null, speed = null), worker.value)
        assertEquals(2, calls)
    }

    @Test fun staleAndRejectedValuesBlockWrites() {
        val revision = mutableStateOf("old")
        var calls = 0
        compose.setContent {
            LinearTheme(en) {
                ModelDefaults(en, options, initial.copy(speed = "retired"), null, true, revision = revision.value) { _, _ ->
                    calls++
                    throw ApiFailure(409)
                }
            }
        }
        tag("model-chat").performClick()
        val save = tag("model-save")
        save.assertIsNotEnabled()
        choose("speed", 0)
        compose.runOnIdle { revision.value = "new" }
        save.assertIsNotEnabled()
        compose.onNodeWithText(if (en) "Cancel" else "取消").performClick()
        tag("model-chat").performClick()
        choose("speed", 0)
        save.performClick()
        save.assertIsNotEnabled()
        assertEquals(1, calls)
    }
}
