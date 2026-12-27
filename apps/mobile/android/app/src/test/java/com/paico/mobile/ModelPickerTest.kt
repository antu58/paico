package com.paico.mobile

import com.google.gson.JsonNull
import org.junit.Assert.*
import org.junit.Test

class ModelPickerTest {
    private val option = ModelOption("org", "Vendor", "m", "Model", listOf("high"), listOf("standard", "fast"), true, false, "codex")
    private val choice = ModelSelection("org", "m", "high", "fast", "codex")

    @Test fun unknownEffortIsSavedAsDeclaredWithoutSpeedAliases() {
        val levels = listOf("low", "medium", "high", "xhigh", "max", "ultra", "persistent", "new_v1", "priority")
        val item = json("provider" to "org", "engine" to "codex", "model" to "m", "model_label" to "Model",
            "thinking_levels" to levels + listOf("-flag", "x y"), "speed_levels" to listOf("standard", "fast"),
            "supports_chat" to true, "supports_worker" to true).modelOption()
        assertEquals(levels, item.thinking_levels)
        assertFalse(item.accepts(choice.copy(thinking = "-flag")))
        val value = choice.copy(thinking = "priority", speed = "standard")
        assertTrue(item.accepts(value))
        assertEquals("priority", value.wire().str("thinking"))
        assertEquals("Model · priority", value.presentation(listOf(item), true, "desktop").text)
    }

    @Test fun nativePermissions() {
        val model = option.copy(supports_worker = true, permissions = listOf(PermissionMode("custom", "甲", "A", true)))
        assertTrue(model.accepts(choice.copy(permission = "custom")))
        assertFalse(model.accepts(choice.copy(permission = "unknown")))
    }

    @Test fun registrationReadback() {
        val row = option.copy(custom_provider = true)
        val blank = choice.copy(thinking = null, speed = null)
        assertEquals(blank, row.readback(blank))
        assertEquals(choice, row.readback(choice))
        assertEquals(choice, row.copy(thinking = "high", speed = "fast").readback(blank))
        assertEquals("Model", row.readback(blank)
            .presentation(listOf(row.copy(thinking_levels = emptyList(), speed_levels = emptyList())), true, "desktop").text)
    }

    @Test fun localizedLevelsAndEffectiveEngine() {
        val keys = "off minimal low medium high xhigh max none auto priority fast normal standard default flex batch turbo unknown".split(" ")
        assertEquals("关闭 极低 低 中 高 极高 最大 无 自动 快速 快速 标准 标准 标准 弹性 批量 极速 unknown", keys.joinToString(" ") { levelLabel(it, false) })
        assertEquals("Off Minimal Low Medium High Extra High Max None Auto Fast Fast Standard Standard Standard Flex Batch Turbo unknown",
            keys.joinToString(" ") { levelLabel(it, true) })
        val page = hostBody("complete")
        page.rows("bots").single().add("effective_chat_model", choice.wire().apply {
            addProperty("speed", "priority")
            addProperty("reasoning_effort", "high")
            addProperty("inherited", true)
            addProperty("inherited_from", "device")
        })
        assertEquals(choice, page.hostSnapshot(null, true, false).bots.values.single().effectiveChatModel?.value)
    }

    @Test fun modelBrand() {
        assertEquals(R.drawable.ic_openai, ModelSelection("google", "gpt-5.4", engine = "agy").brand)
        assertEquals(R.drawable.ic_openai, ModelSelection("openai", "gpt-6.3-astra", engine = "codex").brand)
        assertEquals(R.drawable.ic_openai, ModelSelection("openai-codex", "gpt-5.6-luna").brand)
        assertEquals(R.drawable.ic_openai, ModelSelection("github-copilot", "gpt-4o", engine = "pi-agent").brand)
        assertEquals(R.drawable.ic_claude, ModelSelection("google", "claude-opus-5-5", engine = "agy").brand)
        assertEquals(R.drawable.ic_claude, ModelSelection("anthropic", "sonnet", engine = "claude").brand)
        assertEquals(R.drawable.ic_claude, ModelSelection("openrouter", "anthropic/claude-fable-5").brand)
        assertEquals(R.drawable.ic_gemini, ModelSelection("google", "gemini-4-neon", engine = "agy").brand)
        assertEquals(R.drawable.ic_gemini, ModelSelection("google", "gemini-3-pro").brand)
        assertEquals(R.drawable.ic_qwen, ModelSelection("alibaba", "qwen3-coder", engine = "qwen").brand)
        assertEquals(R.drawable.ic_kimi, ModelSelection("moonshot", "kimi-k2.5", engine = "kimi").brand)
        assertEquals(R.drawable.ic_deepseek, ModelSelection("deepseek", "deepseek-chat", engine = "opencode").brand)
        assertEquals(R.drawable.ic_grok, ModelSelection("xai", "grok-4").brand)
        assertEquals(R.drawable.ic_minimax, ModelSelection("minimax", "MiniMax-M2.5").brand)
        assertEquals(null, ModelSelection("openai", "local-gpt-4o", engine = "codex").brand)
        assertEquals(null, ModelSelection("openai", "gpt-custom", engine = "codex").brand)
        assertEquals(null, ModelSelection("openai-compatible", "gpt-4o", engine = "pi-agent").brand)
        assertEquals(null, ModelSelection("custom", "gpt-6.3-astra", engine = "codex").brand)
        assertNull(option.copy(provider = "cursor", model = "gpt-4o", custom_provider = true).brand)
        assertEquals(null, ModelSelection("openrouter", "custom/gpt-4o").brand)
        assertEquals(null, ModelSelection("google", "auto", engine = "agy").brand)
    }

    @Test fun engineAndProviderBrands() {
        assertEquals(R.drawable.ic_codex, engineMark("codex"))
        assertEquals(R.drawable.ic_claudecode, engineMark("claude"))
        assertEquals(R.drawable.ic_geminicli, engineMark("gemini"))
        assertEquals(R.drawable.ic_antigravity, engineMark("agy"))
        assertEquals(R.drawable.ic_openai, agentModelMark("agy", "gpt-4o"))
        assertEquals(R.drawable.ic_gemini, agentModelMark("gemini", "gemini-3-pro"))
        assertNull(agentModelMark("pi-agent", "gpt-4o"))
        assertNull(agentModelMark("codex", "gpt-custom"))
        assertNull(engineMark("custom"))
    }

    @Test fun hostSummary() {
        val sol = option.copy(provider_label = "飞天橙子", model = "gpt-6.3-sol", model_label = "")
        val astra = sol.copy(provider = "openai", provider_label = "OpenAI", model = "gpt-6.3-astra",
            speed_levels = listOf("standard"), engine = "pi-agent")
        val sameName = sol.copy(engine = "pi-agent", provider_label = "Another")
        val entries = listOf(sameName, sol.copy(provider = "other", provider_label = "Other"), sol, astra)
        val fast = choice.copy(model = sol.model)
        val standard = ModelSelection("openai", astra.model, "high", "standard", "pi-agent")
        val desktop = fast.presentation(entries, false, "desktop")
        assertEquals("gpt-6.3-sol · 飞天橙子 · 高 · 快速", desktop.text)
        assertEquals("Codex · " + desktop.text, desktop.spoken)
        assertEquals(R.drawable.ic_codex, desktop.icon)
        assertTrue(desktop.fast)
        val server = standard.presentation(entries, false, "server")
        assertEquals("gpt-6.3-astra · 高", server.text)
        assertEquals("Pi · " + server.text, server.spoken)
        assertEquals(R.drawable.ic_pi, server.icon)
        assertFalse(server.fast)
        val cloud = standard.presentation(entries, true, "cloud")
        assertEquals("gpt-6.3-astra · High", cloud.text)
        assertEquals(R.drawable.ic_pi, cloud.icon)
        assertEquals("Pi · " + cloud.text, cloud.spoken)
        assertEquals("gpt-6.3-sol · Fast", fast.presentation(listOf(sameName), true, "desktop").text)
        for (label in listOf("", " ", "org", " org ")) {
            val noLabel = sol.copy(provider_label = label, model_label = "Name", thinking_levels = emptyList(), speed_levels = emptyList())
            val summary = fast.presentation(listOf(noLabel), true, "desktop")
            assertEquals("Name", summary.text)
            assertFalse(summary.fast)
        }
        assertEquals("gpt-6.3-sol", fast.copy(engine = null, thinking = null, speed = null)
            .presentation(listOf(sol.copy(provider_label = "新名字", engine = null)), false, "cloud").text)
        val unavailable = fast.presentation(listOf(sol.copy(speed_levels = listOf("standard"))), true, "desktop")
        assertFalse(unavailable.fast)
        assertEquals("gpt-6.3-sol · High", unavailable.text)
    }

    @Test fun effectiveWithoutCatalog() {
        val live = EffectiveModel(choice, "device", "Effective", "Running")
        val old = choice.copy(model = "retired")
        for (catalog in listOf(null, emptyList(), listOf(option.copy(model = "different")))) {
            assertEquals(live, catalog.currentModel(old, live, null, old))
            assertNull(catalog.currentModel(old, null, live, old))
            assertNull(catalog.currentModel(old, null, null, old))
            assertEquals("Running · Fast",
                live.value.presentation(catalog.orEmpty(), true, "desktop", live).text)
        }
        val entries = listOf(option)
        assertNull(entries.currentModel(old, null, null, choice))
        assertEquals(live, entries.currentModel(null, null, live, choice))
        assertNull(entries.currentModel(choice.copy(speed = "removed"), null, null, null))
    }

    @Test fun modelRoutes() {
        val cloud = option.copy(engine = null, agent = "pi-agent")
        assertEquals(listOf(cloud), listOf(cloud).forUse(false, "cloud"))
        assertTrue(listOf(option).forUse(false, "cloud").isEmpty())
        assertTrue(listOf(cloud, cloud.copy(supports_chat = false)).forUse(false, "cloud").isEmpty())
        assertTrue(listOf(cloud, option).forUse(false, "cloud").isEmpty())
        assertTrue(listOf(cloud, option.copy(engine = "")).forUse(false, "server").isEmpty())
        assertEquals(listOf(option), listOf(option, cloud).forUse(false, "desktop"))
    }

    @Test fun effectiveLabelsAndThinking() {
        val data = hostBody("complete")
        val device = data.rows("nodes").single()
        val row = choice.wire().apply {
            addProperty("reasoning", "low")
            addProperty("reasoning_effort", "low")
            addProperty("provider_label", "新名称")
            addProperty("model_label", "新模型")
        }
        device.add("effective_chat_model", row)
        fun read() = data.hostSnapshot(null, true, false).nodes.values.single().effectiveChatModel!!
        val shown = read()
        assertEquals("新模型 · 高 · 快速", shown.value.presentation(listOf(option), false, "desktop", shown).text)
        row.remove("thinking")
        assertEquals("low", read().value.thinking)
        row.remove("reasoning_effort")
        assertEquals("low", read().value.thinking)
        assertEquals("Model · High · Fast", choice.presentation(listOf(option), true, "desktop",
            shown.copy(value = choice.copy(engine = "pi-agent"))).text)
    }

    @Test fun registrationErrorsAreLocal() {
        for (en in listOf(false, true)) {
            val messages = listOf("HOST_MODEL_UNSUPPORTED", "HOST_MODEL_UNAVAILABLE", "HOST_FORBIDDEN",
                "HOST_NOT_FOUND", "HOST_MANAGED", "PAI_HOST_OFFLINE", "INVALID_INPUT", "unrecognized").map {
                val message = modelRegistrationError(it, en)
                assertFalse(message.contains(it))
                assertEquals(!en, message.any { c -> c in '一'..'龥' })
                message
            }
            assertEquals(8, messages.distinct().size)
        }
        assertTrue(validProviderName("好".repeat(60)))
        assertFalse(validProviderName("a\rb"))
        assertFalse(validProviderName("x".repeat(61)))
    }

    @Test fun speedWrap() {
        val row = choice.presentation(listOf(option), false, "desktop")
        assertEquals("快\u2060速", row.displaySpeed)
        val standard = row.copy(speed = "标准", fast = false)
        assertEquals("标\u2060准", standard.displaySpeed)
        assertEquals("Codex · Model · 高", standard.spoken)
        assertEquals("Standard", standard.copy(speed = "Standard").displaySpeed)
    }

    @Test fun staticModelLevels() {
        val fixed = option.copy(thinking_levels = emptyList(), speed_levels = emptyList())
        assertEquals("Off", levelText(null, fixed.thinking_levels, "off", true))
        assertEquals("不可用", levelText("fast", fixed.speed_levels, "standard", false))
        assertEquals("Unknown", levelText(null, option.speed_levels, "standard", true))
        assertEquals("不可用", levelText("retired", option.thinking_levels, "off", false))
        val selected = choice.copy(thinking = null, speed = null)
        assertTrue(fixed.accepts(selected))
        assertFalse(selected.wire().has("thinking"))
        assertFalse(selected.wire().has("speed"))
    }

    @Test fun fastIcon() {
        assertTrue(choice.showsFastIcon(null))
        assertTrue(choice.showsFastIcon(listOf("priority", "fast")))
        assertFalse(choice.showsFastIcon(emptyList()))
        assertFalse(choice.showsFastIcon(listOf("priority")))
        for (speed in listOf(null, "priority", "standard", "default", "normal", "turbo", "unknown"))
            assertFalse(choice.copy(speed = speed).showsFastIcon(null))
    }

    @Test fun exactSourceAndIndependentLevels() {
        for (thinking in listOf(null, "high")) for (speed in listOf(null, "fast")) {
            val model = option.copy(thinking_levels = listOfNotNull(thinking), speed_levels = listOfNotNull(speed))
            val selected = choice.copy(thinking = thinking, speed = speed)
            assertTrue(model.accepts(selected))
            assertFalse(model.accepts(selected.copy(engine = "pi-agent")))
            assertFalse(model.accepts(selected.copy(provider = "other")))
            assertFalse(model.accepts(selected.copy(model = "other")))
            assertFalse(model.accepts(selected.copy(speed = "unknown")))
            assertFalse(model.accepts(selected.copy(thinking = "low")))
            assertFalse(model.accepts(selected.copy(thinking = if (thinking == null) "high" else null)))
            assertFalse(model.accepts(selected.copy(speed = if (speed == null) "fast" else null)))
        }
    }

    @Test fun readUsesHostCatalogAndNullOverrideIsExplicit() {
        val data = hostBody("complete")
        val node = data.rows("nodes").single()
        val bot = data.rows("bots").single()
        val worker = option.copy(engine = "pi-agent", supports_chat = false, supports_worker = true)
        val defaults = choice.copy(engine = worker.engine)
        node.add("model_catalog", gson.toJsonTree(listOf(option, worker)))
        node.add("default_chat_model", gson.toJsonTree(choice))
        node.add("default_worker_model", gson.toJsonTree(defaults))
        bot.add("chat_model", JsonNull.INSTANCE)
        val snapshot = data.hostSnapshot(null, true, false)
        val host = snapshot.nodes.values.single()
        assertEquals(listOf(option), host.modelCatalog!!.forUse(false, "desktop"))
        assertEquals(listOf(worker), host.modelCatalog.forUse(true, "desktop"))
        assertEquals(choice, host.defaultChatModel)
        assertEquals(defaults, host.defaultWorkerModel)
        assertTrue(snapshot.bots.values.single().hasChatModel)
        assertNull(snapshot.bots.values.single().chatModel)
        bot.add("chat_model", choice.wire().apply { addProperty("speed", "priority") })
        node.add("model_catalog", gson.toJsonTree(listOf(option.copy(speed_levels = listOf("priority")), worker)))
        val legacy = data.hostSnapshot(snapshot, true, true)
        val selected = requireNotNull(legacy.bots.values.single().chatModel)
        val row = legacy.nodes.values.single().modelCatalog!!.forUse(false, "desktop").single()
        assertEquals(choice, selected)
        assertEquals("fast", selected.wire().get("speed").asString)
        assertEquals(listOf("standard", "fast"), row.speed_levels)
        assertEquals("standard", row.initialSpeed())
        assertTrue(row.accepts(selected))
        node.addProperty("owned", false)
        assertFalse(data.hostSnapshot(null, true, false).nodes.values.single().hasModels)
    }

    @Test fun malformedAndAmbiguousOptionsCannotBeSelected() {
        val data = hostBody("complete")
        val node = data.rows("nodes").single()
        node.add("model_catalog", gson.toJsonTree(listOf(option, option)))
        assertThrows(IllegalArgumentException::class.java) { data.hostSnapshot(null, true, false) }
        node.add("model_catalog", gson.toJsonTree(listOf(option.copy(speed_levels = listOf("fast", "fast")))))
        assertThrows(IllegalArgumentException::class.java) { data.hostSnapshot(null, true, false) }
        node.add("model_catalog", gson.toJsonTree(emptyList<ModelOption>()))
        val host = data.hostSnapshot(null, true, false).nodes.values.single()
        assertTrue(host.hasModels)
        assertEquals(emptyList<ModelOption>(), host.modelCatalog)
    }
}
