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

    @Test fun validatesBothReceiptsAndPreservesWindowsPaths() {
        val name = "Report (1).pdf"
        val cloud = json("node_id" to "cloud", "device_name" to "个人云空间", "name" to name,
            "path" to "/uploads/$session/$name", "size_bytes" to 8, "is_directory" to false)
        assertEquals(name, cloudFileReceipt(cloud, session, 8).name)
        assertThrows(IllegalArgumentException::class.java) { cloudFileReceipt(cloud, session, 7) }
        for ((field, value) in listOf("name" to "../file", "path" to "/workspace/uploads/$session/$name",
            "node_id" to "desk", "is_directory" to "false")) {
            assertThrows(IllegalArgumentException::class.java) { cloudFileReceipt(cloud.deepCopy().apply { addProperty(field, value) }, session, 8) }
        }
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

    @Test fun cloudErrorsAreSpecificAndBilingual() {
        assertTrue(cloudUploadError(attachmentLimit("CLOUD_STORAGE_QUOTA_EXCEEDED"), false).contains("云空间不足"))
        assertTrue(cloudUploadError(attachmentLimit("ATTACHMENT_TOO_LARGE"), true).contains("20 MB"))
        assertTrue(cloudUploadError(ApiFailure(429), true).contains("busy"))
        assertTrue(cloudUploadError(ApiFailure(503), true).contains("unavailable"))
        assertTrue(cloudUploadError(ApiFailure(507), true).contains("full"))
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
        assertEquals("cloud", repo.load().defaultUploadNodeId)

        repo.createConversation("bot-1", session)
        val initial = repo.load().account!!.cloud_storage!!.worker_used_bytes
        val bytes = byteArrayOf(1, 2, 3)
        val first = cloudFileReceipt(endpoint.uploadCloudFile("bot-1", session, "Brief.txt", bytes, "first"), session, 3)
        val second = cloudFileReceipt(endpoint.uploadCloudFile("bot-1", session, "Brief.txt", bytes, "second"), session, 3)
        val peer = endpoint.receiveDeviceFile(node, "Brief.txt", 3)
        assertEquals("Brief (1).txt", second.name)
        assertEquals("/Downloads/Brief.txt", peer.path)
        assertEquals(initial + 6, repo.load().account!!.cloud_storage!!.worker_used_bytes)
        val refs = listOf(first, peer)
        repo.chatDelivery("bot-1", "", session, localFiles = refs, clientMessageId = "stable")
        repo.chatDelivery("bot-1", "", session, localFiles = refs, clientMessageId = "stable")
        assertEquals(refs, repo.conversationHistory(session).messages.single { it.role == "user" }.localFiles)
    }

    @Test fun fullPreviewQuotaRejectsWithoutAllocatingAReference() = runBlocking {
        val endpoint = PreviewEndpoint(true, storageBaseline = 5L * 1024 * 1024 * 1024)
        val repo = Repository(endpoint, "preview@example.test")
        repo.createConversation("bot-1", session)
        try {
            endpoint.uploadCloudFile("bot-1", session, "Brief.txt", byteArrayOf(1), "one")
            fail("Expected a quota error")
        } catch (e: ApiFailure) {
            assertEquals("CLOUD_STORAGE_QUOTA_EXCEEDED", e.body.str("code"))
        }
    }
}
