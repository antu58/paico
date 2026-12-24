package com.paico.mobile

import com.google.gson.JsonNull
import org.junit.Assert.*
import org.junit.Test

class ModelPickerTest {
    private val option = ModelOption("org", "Vendor", "m", "Model", listOf("high"), listOf("fast"), true, false, "codex")
    private val choice = ModelSelection("org", "m", "high", "fast", "codex")

    @Test fun localizedLevelsAndEffectiveEngine() {
        val keys = "off minimal low medium high xhigh max none auto priority fast normal standard default flex batch turbo unknown".split(" ")
        assertEquals("关闭 极低 低 中 高 极高 最大 无 自动 标准 快速 标准 标准 标准 弹性 批量 极速 其他", keys.joinToString(" ") { levelLabel(it, false) })
        assertEquals("Off Minimal Low Medium High Extra High Max None Auto Standard Fast Standard Standard Standard Flex Batch Turbo Other",
            keys.joinToString(" ") { levelLabel(it, true) })
        val page = hostBody("complete")
        page.rows("bots").single().add("effective_chat_model", choice.wire().apply {
            addProperty("reasoning_effort", "high")
            addProperty("inherited", true)
            addProperty("inherited_from", "device")
        })
        assertEquals(choice, page.hostSnapshot(null, true, false).bots.values.single().effectiveChatModel?.value)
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
        assertEquals(listOf(option), host.modelCatalog!!.forUse(false))
        assertEquals(listOf(worker), host.modelCatalog.forUse(true))
        assertEquals(choice, host.defaultChatModel)
        assertEquals(defaults, host.defaultWorkerModel)
        assertTrue(snapshot.bots.values.single().hasChatModel)
        assertNull(snapshot.bots.values.single().chatModel)
        bot.add("chat_model", gson.toJsonTree(choice))
        assertEquals(choice, data.hostSnapshot(snapshot, true, true).bots.values.single().chatModel)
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
