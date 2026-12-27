package com.paico.mobile

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import java.nio.file.Files

class DeviceCapabilitiesTest {
    @Test fun deviceWork() {
        for (kind in listOf("desktop", "server")) {
            val node = Node("desk", "Office", true, emptyList(), device_type = kind, owned = true,
                supports_terminal = true, supports_file_transfer = true)
            assertTrue(node.canSetDeviceWork && node.canTerminal && node.canTransfer)
            val paused = node.copy(accepting_work = false)
            assertTrue(paused.online && paused.canSetDeviceWork)
            assertEquals(listOf(NodeDetailSection.DeviceInfo), nodeDetailSections(paused))
            assertEquals(DeviceActivity.Paused, paused.deviceActivity(emptyList()))
            assertFalse(paused.canTransfer || paused.canTerminal)
            assertEquals(DeviceActivity.Standby, paused.copy(accepting_work = true).deviceActivity(emptyList()))
            assertFalse(node.copy(owned = false).canSetDeviceWork)
            assertFalse(node.copy(device_type = "cloud").canSetDeviceWork)
        }
    }

    @Test fun deviceWorkSync() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "test@preview")
        suspend fun device() = repo.load().nodes.single { it.node_id == "demo-mac" }
        for (enabled in listOf(false, true)) {
            repo.setDeviceWork(device(), enabled)
            assertEquals(!enabled, device().workPaused)
            assertTrue(device().online)
        }
    }

    @Test fun deviceActivityTracksEveryWorkerAndOfflineWins() {
        val desk = Node("desk", "Mac Studio", true, emptyList())
        val run = Worker("1", "bot", "", "running", "desk", "codex")
        val done = run.copy(status = "succeeded")
        assertEquals(DeviceActivity.Standby, desk.deviceActivity(listOf(run.copy(node_id = "other"))))
        assertEquals(DeviceActivity.Running, desk.deviceActivity(listOf(done, run.copy(id = "2"))))
        assertEquals(DeviceActivity.Offline, desk.copy(online = false).deviceActivity(listOf(run)))
        assertEquals(DeviceActivity.Standby, desk.deviceActivity(listOf(done, run.copy(id = "2", status = "failed"))))
        var workspace = Workspace(nodes = listOf(desk))
        for ((worker, expected) in listOf(run to DeviceActivity.Running, done to DeviceActivity.Standby)) {
            workspace = mergeWorkspace(workspace, json("workers" to listOf(worker)))
            assertEquals(expected, workspace.nodes.single().deviceActivity(workspace.workers))
        }
    }

    @Test fun registrationRefreshAndCapabilityGatingInPreview() = runBlocking {
        val device = AndroidDevice("install", "Phone", "gateway", "Android 16")
        assertEquals(device.id("owner"), device.id("owner"))
        assertNotEquals(device.id("owner"), device.id("another"))
        assertNotEquals(device.id("owner"), device.copy(namespace = "other").id("owner"))
        val repository = Repository(PreviewEndpoint(true), "preview@test", device)
        repeat(2) {
            val ws = repository.load()
            val local = ws.nodes.single { it.node_id == device.id("preview") }
            assertEquals("android", local.device_type)
            assertEquals("Android 16", local.osVersion)
            assertTrue(local.canTransfer)
            assertTrue(local.engines.isEmpty())
            assertFalse(local.supports_agents)
            assertFalse(local.canTerminal)
            assertFalse(local.canDesktop)
            assertFalse(local.copy(owned = false).canTransfer)
            assertFalse(local.copy(online = false).canTransfer)
            assertTrue(ws.nodes.single { it.node_id == "demo-mac" }.canDesktop)
        }
    }

    @Test fun legacyWorkingDirectoriesAreIgnoredRegardlessOfTheirShape() = runBlocking {
        val endpoint = PreviewEndpoint(true)
        val workspaceNode = Repository(endpoint, "preview@test").load().nodes.single { it.node_id == "demo-mac" }
        val listNode = endpoint.request("/api/v1/nodes").asJsonArray.map { Node.from(it.asJsonObject) }
            .single { it.node_id == "demo-mac" }
        assertEquals(workspaceNode, listNode)
        val base = json("node_id" to "legacy", "name" to "Legacy device", "os_version" to "Linux")
        for (oldValue in listOf(null, listOf("/legacy/work"), json("unexpected" to true), 42)) {
            val legacy = base.deepCopy().apply { add("allowed_repos", gson.toJsonTree(oldValue)) }
            assertEquals(Node.from(base), Node.from(legacy))
        }
        assertFalse(gson.toJsonTree(listNode).asJsonObject.has("allowed_repos"))
        assertEquals(listOf(NodeDetailSection.DeviceInfo, NodeDetailSection.Storage, NodeDetailSection.Agents, NodeDetailSection.ThirdPartyTools, NodeDetailSection.Secrets), nodeDetailSections(listNode))
    }

    @Test fun directTransferMetadataThenBoundedFramesAndVerifiedEnd() {
        val bytes = ByteArray(CHUNK_SIZE * 2 + 17) { (it % 251).toByte() }
        val row = TransferRecord("transfer", "phone", "report.bin", bytes.size.toLong(), sha256(bytes.inputStream()))
        val sink = java.io.ByteArrayOutputStream()
        ReceiveVerifier(row, sink).use { verifier ->
            assertFalse(verifier.control(json("type" to "metadata", "file_name" to row.file_name,
                "file_size" to row.file_size, "sha256" to row.sha256)))
            bytes.asList().chunked(CHUNK_SIZE).forEach { verifier.binary(it.toByteArray()) }
            assertTrue(verifier.control(json("type" to "end")))
            assertEquals(row.file_size, verifier.bytes)
        }
        assertArrayEquals(bytes, sink.toByteArray())
        assertEquals("report (2).bin", distinctName("report.bin") { it in setOf("report.bin", "report (1).bin") })
        assertEquals("received-file", safeFileName("../../.."))
    }

    @Test fun rejectsMissingMetadataWrongDigestOversizeAndDuplicateEnd() {
        val content = byteArrayOf(1, 2, 3)
        val row = TransferRecord("id", "phone", "file", content.size.toLong(), sha256(content.inputStream()))
        fun metadata(row: TransferRecord) = json("type" to "metadata", "file_name" to row.file_name,
            "file_size" to row.file_size, "sha256" to row.sha256)
        ReceiveVerifier(row, java.io.ByteArrayOutputStream()).use { verifier ->
            assertTrue(runCatching { verifier.binary(content) }.exceptionOrNull() is IntegrityFailure)
            assertTrue(runCatching { verifier.control(metadata(row.copy(file_size = 4))) }.exceptionOrNull() is IntegrityFailure)
            verifier.control(metadata(row))
            assertTrue(runCatching { verifier.binary(ByteArray(CHUNK_SIZE + 1)) }.exceptionOrNull() is IntegrityFailure)
            verifier.binary(byteArrayOf(3, 2, 1))
            assertTrue(runCatching { verifier.control(json("type" to "end")) }.exceptionOrNull() is IntegrityFailure)
        }
        assertEquals(DEFAULT_STUN, stunServers("turn:example.com"))
        assertEquals(listOf("stun:local.test:3478"), stunServers("stun:local.test:3478,turn:other.test"))
    }

    @Test fun browserPresenceIsTemporaryAndNeverAWorkNodeOrTransferTarget() {
        val browser = Node.from(json("node_id" to "browser", "device_type" to "browser", "online" to true,
            "ephemeral" to true, "owned" to true, "supports_agents" to true, "supports_file_transfer" to true))
        assertTrue(browser.ephemeral && browser.visible)
        assertFalse(browser.copy(online = false).visible)
        assertFalse(browser.canTransfer)
        assertFalse(Workspace(nodes = listOf(browser)).canDeleteNode(browser))
        assertTrue(Workspace(nodes = listOf(browser)).workNodes.isEmpty())
        assertTrue(capabilityLabels(browser, true).isEmpty())
        val device = AndroidDevice("install", "Phone", osVersion = "Android 16")
        val frame = registrationFrame(device, "subject", "user")
        assertEquals("user", frame.str("user_id"))
        assertEquals("Android 16", frame.str("os_version"))
        assertEquals("Android 16", device.payload("subject").str("os_version"))
        val caps = frame.obj("capabilities")!!
        assertEquals("true", caps.str("supports_file_transfer"))
        assertEquals("Android 16", caps.str("os_version"))
        for (key in listOf("supports_agents", "supports_terminal", "supports_remote_desktop"))
            assertEquals("false", caps.str(key))
        assertFalse(caps.has("ephemeral"))
    }

    @Test fun directoryGrantPersistsAndRevocationFallsBack() {
        var stored: String? = null
        val grants = mutableSetOf("content://provider/tree/first", "content://provider/tree/second")
        fun state() = DirectorySelection({ stored }, { stored = it }, { it in grants })
        state().choose(grants.first())
        assertEquals(grants.first(), state().current())
        state().choose(grants.last())
        assertEquals(grants.last(), state().current())
        grants.remove(stored)
        assertNull(state().current())
        assertTrue(runCatching { state().choose("content://ungranted") }.isFailure)
        state().choose(null)
        assertNull(stored)
    }

    @Test fun terminalWireAndSplitUTF8AndControls() {
        val bytes = "命令\r".toByteArray()
        val frame = com.google.gson.JsonParser.parseString(TerminalProtocol.input("命令\r")).asJsonObject
        assertEquals("terminal_input", frame.str("type"))
        assertArrayEquals(bytes, java.util.Base64.getDecoder().decode(frame.str("data")))
        assertEquals("Aw==", com.google.gson.JsonParser.parseString(TerminalProtocol.input("\u0003")).asJsonObject.str("data"))
        assertEquals("terminal_close", com.google.gson.JsonParser.parseString(TerminalProtocol.close()).asJsonObject.str("type"))
        val out = TerminalOutput()
        val character = "中".toByteArray()
        assertEquals("", out.accept(character.copyOfRange(0, 1)))
        assertEquals("中", out.accept(character.copyOfRange(1, character.size)))
        assertEquals("", out.accept("\u001b[3".toByteArray()))
        assertEquals("text\n", out.accept("1mtext\r\n".toByteArray()))
    }
}
