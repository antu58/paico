package com.paico.mobile

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class ChatDeviceFilesTest {
    private val session = "0123456789abcdef0123456789abcdef"
    private val computer = Node("desk", "Computer", false, emptyList(), "desktop",
        supports_file_transfer = true, owned = true, alias = " Studio ")

    @Test fun preferenceProjectionAndComputerEligibility() {
        assertEquals("", projectedUploadTarget(json(), "desk", full = true))
        assertEquals("", projectedUploadTarget(json("default_upload_node_id" to null), "desk", full = false))
        assertEquals("desk", projectedUploadTarget(json("profile" to json("default_upload_node_id" to "cloud")), "desk", full = false))
        assertEquals("missing", projectedUploadTarget(json("default_upload_node_id" to "missing"), "desk", full = false))
        assertEquals("cloud", projectedUploadTarget(json("default_upload_node_id" to "cloud"), "desk", full = false))
        assertTrue(computer.isPhysical)
        assertFalse(computer.copy(node_id = "cloud").isPhysical)
        assertFalse(computer.copy(node_id = "browser-legacy").isPhysical)
        assertFalse(computer.copy(owned = false).isPhysical)
        assertFalse(computer.copy(ephemeral = true).isPhysical)
        assertTrue(computer.isUploadComputer)
        assertFalse(computer.copy(owned = null).isUploadComputer)
        assertFalse(computer.copy(ephemeral = true).isUploadComputer)
        assertFalse(computer.copy(device_type = "ios").isUploadComputer)
        assertFalse(computer.copy(kind = "cloud").isUploadComputer)
    }

    @Test fun validatesComputerReceiptsAndPreservesWindowsPaths() {
        val name = "Report (1).pdf"
        val windows = "C:\\Downloads\\$name"
        val row = TransferRecord("transfer", "desk", "Report.pdf", 8, "metadata", "completed", saved_path = windows)
        val ref = computerFileReceipt(row, computer, 8)
        assertEquals(windows, ref.path)
        assertEquals(name, ref.name)
        assertEquals("Studio", ref.device_name)
        for (invalid in listOf(row.copy(saved_path = "Downloads/a"), row.copy(saved_path = "C:\\"),
            row.copy(status = "failed"), row.copy(target_node_id = "other"))) {
            assertThrows(IllegalArgumentException::class.java) { computerFileReceipt(invalid, computer, 8) }
        }
    }

    @Test fun previewRoutesSeparatelyAndDefaultResetsOnlyOnDeletion() = runBlocking {
        val endpoint = PreviewEndpoint(true)
        val repo = Repository(endpoint, "preview@example.test")
        val book = repo.load()
        val node = book.nodes.single { it.node_id == "demo-mac" }
        val offline = book.nodes.single { it.node_id == "demo-linux" }
        assertEquals(offline.node_id, repo.updateUploadTarget(offline.node_id))
        assertEquals(offline.node_id, repo.load().defaultUploadNodeId)
        try {
            endpoint.receiveDeviceFile(offline, "Brief.txt", 3)
            fail("Offline preview cannot return a file reference")
        } catch (e: ApiFailure) { assertEquals(409, e.status) }
        assertEquals(offline.node_id, repo.load().defaultUploadNodeId)
        repo.deleteNode(offline.node_id)
        assertEquals("", repo.load().defaultUploadNodeId)
        assertTrue(runCatching { repo.updateUploadTarget("cloud") }.isFailure)
        assertEquals(node.node_id, repo.updateUploadTarget(node.node_id))
        assertEquals("", repo.updateUploadTarget(""))
        assertEquals("", repo.load().defaultUploadNodeId)

        repo.createConversation("bot-1", session)
        val peer = endpoint.receiveDeviceFile(node, "Brief.txt", 3)
        val second = endpoint.receiveDeviceFile(node, "Brief.txt", 3)
        assertEquals("Brief (1).txt", second.name)
        assertEquals("/Downloads/Brief.txt", peer.path)
        val refs = listOf(peer, second)
        repo.chatDelivery("bot-1", "", session, localFiles = refs, clientMessageId = "stable")
        repo.chatDelivery("bot-1", "", session, localFiles = refs, clientMessageId = "stable")
        assertEquals(refs, repo.conversationHistory(session).messages.single { it.role == "user" }.localFiles)
    }
}
