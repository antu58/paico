package com.paico.mobile

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class DeviceAliasTest {
    @Test fun nodeUpdateCapability() {
        val node = Node.from(json("node_id" to "desk", "auto_update" to true, "node_update" to json("compatibility" to "update_required", "self_update" to true)))
        assertEquals("update_required", node.node_update?.compatibility)
        assertTrue(node.node_update?.self_update == true)
        assertNull(Node.from(json("node_id" to "cloud")).node_update)
    }

    @Test fun aliasProjectionAndUnicodeValidation() {
        val original = Node.from(json("node_id" to "test", "name" to "Original"))
        assertEquals("", original.alias)
        assertEquals("Original", original.displayName)
        assertEquals("Desk", original.copy(alias = "  Desk  ").displayName)
        assertEquals("Original", original.copy(alias = " ").displayName)
        assertTrue(validNodeAlias(""))
        assertTrue(validNodeAlias("  " + "🚀".repeat(60) + "  "))
        assertFalse(validNodeAlias("🚀".repeat(61)))
        for (control in listOf("\n", "\r", "\t", "\u0000", "\u007f", "\u0085", "\u2028", "\u2029")) {
            assertFalse(validNodeAlias("Name$control"))
        }
    }

    @Test fun serverAliasFailuresUseSpecificLocalizedMessages() {
        val length = ApiFailure(400, json("error" to "invalid device alias: maximum 60 characters"))
        val controls = ApiFailure(400, json("error" to "invalid device alias: control characters and line breaks are not allowed"))
        val missing = ApiFailure(404, json("error" to "device not found"))
        assertEquals("设备名称最多 60 个字符。", nodeAliasErrorText(length, false))
        assertEquals("Use at most 60 characters for the device name.", nodeAliasErrorText(length, true))
        assertEquals("设备名称不能包含控制字符或换行。", nodeAliasErrorText(controls, false))
        assertEquals("The device name cannot contain control characters or line breaks.", nodeAliasErrorText(controls, true))
        assertEquals("该设备已不存在。", nodeAliasErrorText(missing, false))
        assertEquals("This device no longer exists.", nodeAliasErrorText(missing, true))
        assertNull(nodeAliasErrorText(ApiFailure(400, json("error" to "invalid default execution agent")), true))
    }

    @Test fun previewRenameIsPersistentIndependentAndReflectedInDerivedNames() = runBlocking {
        val endpoint = PreviewEndpoint(true)
        val repo = Repository(endpoint, "test@preview")
        val mac = repo.load().nodes.single { it.node_id == "demo-mac" }
        repo.setDefaultWorker(mac, "codex")
        assertEquals("Workstation", repo.renameNode(mac, " Workstation "))
        val state = repo.load()
        val saved = state.nodes.single { it.node_id == mac.node_id }
        assertEquals("Mac Studio", saved.name)
        assertEquals("Workstation", saved.displayName)
        assertEquals("codex", saved.default_worker_engine)
        assertTrue(state.agents.filter { it.node == mac.node_id }.all { it.label.startsWith("Workstation / ") })
        val activeTasks = state.tasks.flatMap { it.activities }.filter { it.node_id == mac.node_id }
        assertTrue(activeTasks.isNotEmpty())
        assertTrue(activeTasks.all { it.node_alias == "Workstation" })
        repo.setDefaultWorker(saved, null)
        assertEquals("Workstation", repo.load().nodes.single { it.node_id == mac.node_id }.alias)
        assertEquals("", repo.renameNode(saved, ""))
        assertEquals("Mac Studio", repo.load().nodes.single { it.node_id == mac.node_id }.displayName)
        // This preview device has several ready engines. Only configured devices are route options.
        repo.setDefaultWorker(saved, "codex")
        val session = repo.createConversation("bot-1")
        repo.renameNode(mac, "Office Mac")
        repo.chat("bot-1", "Review release notes", session.id, execute = true)
        val route = repo.conversationMessages(session.id).last().execution_route!!
        assertEquals("Office Mac", route.options!!.single { it.id == mac.node_id }.name)

        endpoint.request("/api/v1/nodes/register-device", "POST", json("node_id" to "managed", "device_type" to "cloud"))
        val cloud = repo.load().nodes.single { it.isCloud }
        assertEquals("Cloud alias", repo.renameNode(cloud, "Cloud alias"))
        val mobile = state.nodes.single { it.device_type == "ios" }
        assertEquals("Phone alias", repo.renameNode(mobile, "Phone alias"))
        val browser = state.nodes.single { it.isTemporary }
        assertTrue(runCatching {
            endpoint.request("/api/v1/nodes/${browser.node_id}", "PATCH", json("alias" to "Not persistent"))
        }.exceptionOrNull() is ApiFailure)

        val registration = json("node_id" to mobile.node_id, "name" to "New hardware name",
            "device_type" to "ios")
        endpoint.request("/api/v1/nodes/register-device", "POST", registration)
        val registered = repo.load().nodes.single { it.node_id == mobile.node_id }
        assertEquals("New hardware name", registered.name)
        assertEquals("Phone alias", registered.displayName)
    }
}
