package com.paico.mobile

import com.google.gson.JsonNull
import org.junit.Assert.*
import org.junit.Test

class ModelPickerTest {
    private val option = ModelOption("org", "Vendor", "m", "Model", listOf("high"), listOf("fast"), true, false, "codex")
    private val choice = ModelSelection("org", "m", "high", "fast", "codex")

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
