package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.material3.Surface
import androidx.compose.foundation.layout.*
import androidx.compose.material3.Text
import androidx.compose.ui.unit.dp
import androidx.compose.ui.Modifier
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.test.*
import androidx.compose.ui.semantics.SemanticsProperties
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
        tag("model-$id").performScrollTo().performClick()
        tag("$id-$index").performClick()
    }
    private fun fixed(id: String) {
        tag("model-$id").assertDoesNotExist()
    }
    private fun shot(id: String) {
        compose.waitForIdle()
        captureUxScreenshot("model-$id")
    }

    @Test fun managedWorkerReconfirmsAReusedName() {
        val source = item.copy(engine = null, agent = "pi-agent", thinking = "high")
        val saved = initial.copy(engine = null, speed = "standard")
        val writes = mutableListOf<ModelSelection?>()
        compose.setContent {
            LinearTheme(en) {
                Column(Modifier.systemBarsPadding()) {
                    ModelRow(en, listOf(source), saved, true, worker = true, deviceType = "cloud",
                        workerEnabled = true) { writes.add(it) }
                }
            }
        }
        tag("model-chat").assertDoesNotExist()
        val row = tag("model-worker")
        row.assert(hasContentDescription(if (en) "Unavailable" else "不可用", substring = true))
        row.performClick()
        tag("model-save").assertIsNotEnabled()
        shot("source-changed")
        choose("agent", 0)
        choose("name", 0)
        tag("model-save").assertIsEnabled().performClick()
        compose.waitForIdle()
        assertEquals(listOf(saved), writes)
        row.performClick()
        tag("model-reset").performScrollTo().performClick()
        tag("model-save").assertIsEnabled().performClick()
        compose.waitForIdle()
        assertEquals(listOf(saved, null), writes)
    }

    @Test fun registrationOnlyOnDesktop() {
        val type = mutableStateOf("server")
        compose.setContent {
            LinearTheme(en) {
                Column(Modifier.systemBarsPadding()) {
                    ModelDefaults(en, emptyList(), null, null, true, deviceType = type.value,
                        registrationEngines = listOf("codex"), register = { _, _ -> item })
                }
            }
        }
        tag("model-register").assertDoesNotExist()
        shot("server-defaults")
        fun cancel() = compose.onNodeWithText(if (en) "Cancel" else "取消").performClick()
        tag("model-worker").performClick()
        tag("model-register").assertDoesNotExist()
        cancel()
        compose.runOnIdle { type.value = "desktop" }
        tag("model-register").assertDoesNotExist()
        shot("desktop-defaults")
        tag("model-chat").performClick()
        tag("model-register").assertDoesNotExist()
        cancel()
        tag("model-worker").performClick()
        tag("model-register").performScrollTo().assertIsDisplayed()
        shot("desktop-worker-empty")
    }

    @Test fun brandMatrix() {
        val models = listOf("gpt-4o", "gemini-3-pro", "claude-sonnet-4", "deepseek-chat", "qwen3",
            "kimi-k2", "grok-4", "minimax-m2")
        compose.setContent {
            LinearTheme(en) {
                Column(Modifier.systemBarsPadding().padding(16.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                    listOf(
                        (if (en) "Agents" else "智能体") to externalAgents.map { engineMark(it.first) },
                        (if (en) "Model" else "模型") to models.map { ModelSelection("cursor", it).brand }
                    ).forEach { (title, icons) ->
                        Text(title)
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                            icons.filterNotNull().forEach { ServiceIcon(it) }
                        }
                    }
                }
            }
        }
        shot("matrix")
    }

    @Test fun hostScope() {
        val sol = item.copy(provider_label = "飞天橙子", model = "gpt-6.3-sol", model_label = "")
        val astra = item.copy(engine = "pi-agent", provider = "openai", model = "gpt-6.3-astra", model_label = "")
        val source = mutableStateOf(sol)
        val host = mutableStateOf("server")
        val chat = mutableStateOf(initial.copy(model = sol.model))
        val worker = initial.copy(engine = astra.engine, provider = astra.provider, model = astra.model, speed = "standard")
        compose.setContent {
            LinearTheme(en) {
                Column(Modifier.systemBarsPadding()) {
                    val cloud = host.value == "cloud"
                    val catalog = if (cloud) listOf(astra.copy(engine = null, agent = "pi-agent")) else listOf(
                        source.value, astra.copy(engine = "codex"), astra, astra.copy(model = sol.model))
                    ModelDefaults(en, catalog, if (cloud) null else chat.value, if (cloud) chat.value else worker, true,
                        deviceType = host.value) { execution, update ->
                        assertEquals(cloud, execution)
                        chat.value = update
                    }
                }
            }
        }
        fun title(zh: String, english: String) = if (en) english else zh
        val high = title("高", "High")
        val fast = title("快速", "Fast")
        val row = tag("model-chat")
        row.assertContentDescriptionEquals("Codex · gpt-6.3-sol · $high · $fast")
        tag("model-worker").assertContentDescriptionEquals("Pi · gpt-6.3-astra · $high")
        shot("physical")
        row.performClick()
        val channel = tag("model-agent")
        channel.assertContentDescriptionEquals("Codex")
        shot("physical-editor")
        tag("model-name").performClick()
        compose.onNodeWithText("飞天橙子").assertIsDisplayed()
        shot("sources")
        tag("name-0").performClick()
        compose.onNodeWithText(title("取消", "Cancel")).performClick()
        compose.runOnIdle { source.value = sol.copy(provider_label = "Orange") }
        row.performClick()
        tag("model-name").performClick()
        compose.onNodeWithText("Orange").assertIsDisplayed()
        tag("name-1").performClick()
        choose("thinking", 1)
        tag("model-save").performClick()
        compose.waitForIdle()
        assertEquals(worker.copy(engine = "codex"), chat.value)
        row.performClick()
        choose("agent", 1)
        tag("model-thinking").assertDoesNotExist()
        choose("name", 0)
        choose("thinking", 1)
        tag("model-save").performClick()
        compose.waitForIdle()
        assertEquals(worker, chat.value)
        row.performClick()
        channel.assertContentDescriptionEquals("Pi")
        compose.runOnIdle {
            host.value = "cloud"
            chat.value = worker.copy(engine = null)
        }
        tag("model-save").assertDoesNotExist()
        row.assertDoesNotExist()
        val cloudRow = tag("model-worker")
        cloudRow.assertContentDescriptionEquals("Pi · gpt-6.3-astra · $high")
        shot("cloud")
        cloudRow.performClick()
        channel.assertContentDescriptionEquals("Pi")
        shot("cloud-editor")
        tag("model-speed").performClick()
        tag("model-save").performClick()
        compose.waitForIdle()
        assertEquals(false, chat.value.wire().has("engine"))
        cloudRow.assertContentDescriptionEquals("Pi · gpt-6.3-astra · $high · $fast")
        shot("cloud-fast")
    }

    @Test fun managedAuthorization() {
        val cloud = item.copy(engine = null, agent = "pi-agent")
        val entries = mutableStateOf(listOf(cloud))
        val selected = initial.copy(engine = null)
        var writes = 0
        compose.setContent {
            LinearTheme(en) {
                ModelDefaults(en, entries.value, null, selected, true, deviceType = "cloud", allowWorker = false) { _, _ -> writes++ }
            }
        }
        tag("model-worker").performClick()
        tag("model-speed").performClick()
        tag("model-save").assertIsNotEnabled()
        compose.onNodeWithText(if (en) "Cancel" else "取消").performClick()
        for (invalid in listOf(listOf(cloud, cloud), listOf(item))) {
            compose.runOnIdle { entries.value = invalid }
            tag("model-worker").performClick()
            tag("model-agent").assertDoesNotExist()
            tag("model-save").assertIsNotEnabled()
            compose.onNodeWithText(if (en) "Cancel" else "取消").performClick()
        }
        assertEquals(0, writes)
    }

    @Test fun registerDeviceModel() {
        val source = mutableStateOf(item.copy(provider = "channel-7", provider_label = "Original", model = "gpt-6.3-sol", custom_provider = true))
        val selected = initial.copy(provider = source.value.provider, model = source.value.model)
        val allow = mutableStateOf(true)
        var attempts = 0
        compose.setContent {
            LinearTheme(en) {
                Column(Modifier.systemBarsPadding()) {
                    ModelDefaults(en, listOf(source.value, source.value.copy(model = "sibling",
                        model_label = "Fixed", thinking_levels = emptyList(), speed_levels = emptyList()), item.copy(provider = "openai")),
                        selected, selected.copy(model = "sibling"), true, deviceType = "desktop",
                        registrationEngines = listOf("codex"),
                        register = if (!allow.value) null else { value, name ->
                            if (value.provider == "channel-8") {
                                assertEquals(ModelSelection("channel-8", "local-model", engine = "codex"), value)
                                source.value.copy(provider = value.provider, provider_label = name, model = value.model,
                                    model_label = "Local", thinking = "high", speed = "standard")
                            } else {
                                assertEquals(selected, value)
                                assertEquals("飞天橙子", name)
                                if (++attempts == 1) error("fixture service internals")
                                source.value = source.value.copy(provider_label = name)
                                source.value
                            }
                        }) { _, _ -> error("Must not patch defaults") }
                }
            }
        }
        fun open() {
            tag("model-register").assertDoesNotExist()
            tag("model-worker").performClick()
            tag("model-register").performScrollTo().performClick()
        }
        open()
        val name = tag("model-public-name")
        choose("agent", 0)
        tag("model-channel").performClick()
        shot("register-channel")
        tag("channel-1").performClick()
        tag("model-provider-key").performTextReplacement("openai")
        name.performTextReplacement("Orange")
        tag("model-identifier").performTextReplacement("local-model")
        tag("model-register-confirm").assertIsNotEnabled()
        tag("model-provider-key").performTextReplacement("channel-8")
        tag("model-identifier").performTextReplacement("local-model")
        androidx.test.espresso.Espresso.closeSoftKeyboard()
        tag("model-speed").assertDoesNotExist()
        shot("register-new")
        tag("model-register-confirm").performClick()
        tag("model-readback").assertContentDescriptionEquals("Codex · Local")
        shot("register-readback")
        tag("model-register-done").performClick()
        open()
        choose("agent", 0)
        choose("channel", 0)
        choose("name", 1)
        fixed("thinking")
        fixed("speed")
        tag("model-register-confirm").assertIsEnabled()
        shot("register-fixed")
        choose("name", 0)
        choose("thinking", 1)
        tag("model-speed").performClick()
        name.performTextReplacement("飞天橙子")
        androidx.test.espresso.Espresso.closeSoftKeyboard()
        tag("model-register-confirm").performClick()
        name.assertTextContains("飞天橙子")
        compose.onNodeWithText("fixture service internals", substring = true).assertDoesNotExist()
        shot("register-error")
        tag("model-register-confirm").performClick()
        compose.waitForIdle()
        assertEquals(2, attempts)
        tag("model-register-done").performClick()
        name.assertDoesNotExist()
        for (id in listOf("model-chat", "model-worker")) tag(id).assertExists()
        shot("register-saved")
        open()
        compose.runOnIdle { allow.value = false }
        tag("model-register").assertDoesNotExist()
        name.assertDoesNotExist()
    }

    @Test fun brandAndSpeed() {
        val standard = item.copy(provider = "google", provider_label = "Google", engine = "agy",
            model = "gpt-4o", model_label = "GPT-4o · A very long model name for this workspace")
        val other = standard.copy(model = "gemini-3-pro", model_label = "Gemini 3 Pro", speed_levels = emptyList())
        val value = ModelSelection("google", standard.model, "high", "standard", "agy")
        val chat = mutableStateOf(value)
        compose.setContent {
            LinearTheme(en) {
                Column(Modifier.systemBarsPadding()) {
                    ModelDefaults(en, listOf(standard, other, item.copy(provider = "openai")), chat.value,
                        value.copy(model = other.model, speed = "fast"), true, deviceType = "server") { _, updated -> chat.value = updated }
                }
            }
        }
        val speed = tag("model-speed")
        fun bolt(parent: String) = compose.onNode(hasTestTag("model-fast") and hasAnyAncestor(hasTestTag(parent)),
            useUnmergedTree = true)
        compose.onNodeWithTag("model-fast", useUnmergedTree = true).assertDoesNotExist()
        tag("model-chat").performClick()
        speed.performScrollTo().assertIsOff()
        val notice = compose.onNodeWithText(if (en) "Fast mode uses quota faster" else "快速模式会加快用量／额度消耗")
        notice.performScrollTo().assertIsDisplayed()
        shot("standard")
        speed.performClick()
        speed.assertIsOn()
        notice.assertIsDisplayed()
        shot("fast")
        tag("model-save").performClick()
        compose.waitForIdle()
        assertEquals(value.copy(speed = "fast"), chat.value)
        bolt("model-chat").assertIsDisplayed()
        shot("saved")
        tag("model-chat").performClick()
        tag("model-agent").performScrollTo().performClick()
        shot("providers")
        tag("agent-0").performClick()
        tag("model-name").performClick()
        shot("models")
        tag("name-1").performClick()
        fixed("speed")
        shot("no-speed")
    }

    @Test fun separateDefaultsAndResetDependentFields() {
        val chat = mutableStateOf(initial)
        val worker = mutableStateOf(initial)
        var calls = 0
        compose.setContent {
            LinearTheme(en) {
                Surface(Modifier.statusBarsPadding()) {
                    ModelDefaults(en, options, chat.value, worker.value, true, deviceType = "desktop") { execution, value ->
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
        fixed("speed")
        save.assertIsNotEnabled()
        choose("thinking", 0)
        save.assertIsEnabled()
        shot("thinking")
        choose("name", 2)
        fixed("thinking")
        speed.assertIsOff()
        save.assertIsEnabled()
        speed.performClick()
        shot("speed")
        choose("name", 3)
        fixed("thinking")
        fixed("speed")
        shot("fixed")
        tag("model-agent").performScrollTo().performClick()
        tag("agent-1").assertIsDisplayed()
        shot("sources")
        tag("agent-1").performClick()
        save.assertIsNotEnabled()
        choose("name", 0)
        choose("thinking", 1)
        speed.assertIsOff()
        save.assertIsEnabled()
        shot("long")
        save.performClick()
        compose.waitForIdle()
        assertEquals(initial.copy(engine = "pi-agent", speed = "standard"), chat.value)
        assertEquals(initial, worker.value)
        tag("model-worker").performClick()
        tag("model-agent").performClick()
        tag("agent-1").assertDoesNotExist()
        tag("agent-0").performClick()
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
                ModelDefaults(en, options, initial.copy(speed = "retired"), null, true, revision = revision.value, deviceType = "desktop") { _, _ ->
                    calls++
                    throw ApiFailure(409)
                }
            }
        }
        tag("model-chat").performClick()
        val save = tag("model-save")
        save.assertIsNotEnabled()
        tag("model-speed").performClick()
        compose.runOnIdle { revision.value = "new" }
        save.assertIsNotEnabled()
        compose.onNodeWithText(if (en) "Cancel" else "取消").performClick()
        tag("model-chat").performClick()
        tag("model-speed").performClick()
        save.performClick()
        save.assertIsNotEnabled()
        assertEquals(1, calls)
    }
}
