package com.skiff.mobile

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.*
import org.junit.Test
import org.webrtc.PeerConnection
import java.io.IOException

class TransferReliabilityTest {
    private val row = TransferRecord("t-1", "desktop", "report.bin", 1024L,
        "a".repeat(64), source_node_id = "phone", source_name = "Phone", target_name = "Mac Studio")

    @Test fun serverIceAndLocalizedFailure() {
        val urls = listOf("turns:turn.example.com:5349?transport=tcp", "turn:turn.example.com:3478?transport=udp")
        val supplied = json("id" to "t", "ice_servers" to listOf(
            json("urls" to listOf("stun:example.com")),
            json("urls" to urls, "username" to "user", "credential" to "fixture")
        )).decode<TransferRecord>().iceServers(DEFAULT_STUN)
        assertEquals(2, supplied.size)
        assertEquals(listOf("stun:example.com"), supplied.first().urls)
        assertEquals(urls, supplied.last().urls)
        assertEquals("user", supplied.last().username)
        assertEquals("fixture", supplied.last().password)
        assertEquals(DEFAULT_STUN, row.iceServers(DEFAULT_STUN).flatMap { it.urls })
        assertTrue(row.copy(ice_servers = emptyList()).iceServers(DEFAULT_STUN).isEmpty())
        for (reason in listOf("connection_failed", "Direct connection failed. Check both networks and retry.")) {
            val notice = UserNotification.from(json("kind" to "transfer.failed", "message" to reason, "message_en" to "File transfer failed."))
            assertEquals("点对点连接失败，请检查双方网络后重试。", notice.message(false))
            assertEquals("File transfer failed.", notice.message(true))
        }
    }

    @Test fun progressStagesAndBounds() {
        assertEquals("正在建立直连…", transferStage(row, false))
        assertEquals("Connecting directly…", transferStage(row, true))
        val progress = row.copy(status = "transferring", bytes_transferred = 512)
        assertEquals(0.5f, progress.fraction, 0f)
        assertEquals(50, progress.percent)
        assertEquals("传输中 50%（512 B / 1.0 KiB）", transferStage(progress, false))
        assertEquals("Transferring 50% (512 B / 1.0 KiB)", transferStage(progress, true))
        assertEquals(100, progress.copy(bytes_transferred = 2048).percent)
        assertEquals(0, progress.copy(bytes_transferred = -1).percent)
        assertEquals(100, progress.copy(file_size = 0, bytes_transferred = 0).percent)
    }

    @Test fun defaultStunHandshakeAndRemoteCandidateTolerance() {
        assertEquals(listOf("stun:stun.miwifi.com:3478", "stun:stun.cloudflare.com:3478"), stunServers(null))
        assertEquals(25_000L, HANDSHAKE_TIMEOUT_MS)
        assertEquals(300L, SIGNAL_FALLBACK_MS)
        assertFalse(terminalIceState(PeerConnection.IceConnectionState.DISCONNECTED))
        assertTrue(terminalIceState(PeerConnection.IceConnectionState.FAILED))
        assertTrue(terminalIceState(PeerConnection.IceConnectionState.CLOSED))
        fun candidate(value: String, index: String) = json("type" to "ice_candidate",
            "candidate" to json("candidate" to value, "sdpMid" to "0", "sdpMLineIndex" to index))
        assertNull(remoteIceCandidate(candidate("", "")))
        assertTrue(runCatching { remoteIceCandidate(candidate("invalid", "0")) }.isFailure)
        assertTrue(runCatching { remoteIceCandidate(candidate("candidate:1", "bad")) }.isFailure)
        val valid = "candidate:1 1 udp 1 192.0.2.1 3478 typ host"
        assertEquals(valid, remoteIceCandidate(candidate(valid, "0"))?.sdp)
        val relay = valid.replace("typ host", "typ relay")
        assertEquals(relay, remoteIceCandidate(candidate(relay, "0"))?.sdp)
    }

    @Test fun signalingFallsBackWithoutSseAndRecoversFromTransientFetchFailure() = runBlocking {
        val wake = Channel<Unit>(Channel.CONFLATED)
        val cursors = mutableListOf<Int>()
        val accepted = mutableListOf<String>()
        fun signal(seq: Int, type: String) = TransferSignal(seq, json("type" to type))
        withTimeout(1000) {
            awaitPeerSignals(wake, { "answer" !in accepted }, fetch = { after ->
                cursors.add(after)
                when (cursors.size) {
                    1 -> throw IOException("transient")
                    2 -> emptyList()
                    3 -> listOf(signal(1, "ice_candidate"))
                    else -> listOf(signal(2, "answer"), signal(1, "ice_candidate"))
                }
            }, accept = { accepted.add(it.str("type")) }, fallbackMs = 1)
        }
        assertEquals(listOf(0, 0, 0, 1), cursors)
        assertEquals(listOf("ice_candidate", "answer"), accepted)
        wake.close()
        Unit
    }

    @Test fun onceConnectedLateIceWaitsForSseInsteadOfPolling() = runBlocking {
        val wake = Channel<Unit>(Channel.CONFLATED)
        val fetched = CompletableDeferred<Unit>()
        var active = true
        var calls = 0
        val job = launch {
            awaitPeerSignals(wake, { active }, fetch = {
                calls++
                if (calls == 1) fetched.complete(Unit) else active = false
                emptyList()
            }, accept = {}, fallbackMs = 1, connecting = { false })
        }
        withTimeout(1000) {
            fetched.await()
            delay(20)
            assertEquals(1, calls)
            wake.send(Unit)
            job.join()
        }
        assertEquals(2, calls)
    }

    @Test fun cancelPayloadAndNonCanceledFailuresAreDistinctAndStayDismissible() {
        assertEquals(json("canceled" to true), transferFailurePayload(null, true))
        val problem = transferProblem(TransferException(TransferProblem.HandshakeTimeout), true)
        assertEquals(TransferProblem.HandshakeTimeout, problem)
        assertEquals(json("canceled" to false, "reason" to problem.zh), transferFailurePayload(problem.zh, false))
        assertTrue(runCatching { transferFailurePayload(null, false) }.isFailure)
        assertEquals(TransferProblem.Integrity, transferProblem(IntegrityFailure(), false))
        assertEquals(TransferProblem.Offline, transferProblem(ApiFailure(409, json("code" to "NODE_OFFLINE")), true))
        val issue = TransferIssue("desktop", "report.bin", problem)
        assertEquals(problem.en, issue.reason(true))
        val feedback = emptyList<TransferIssue>().replacing(issue).replacing(issue.copy(problem = TransferProblem.Disconnected))
        assertEquals(TransferProblem.Disconnected, feedback.single().problem)
        assertTrue(feedback.withoutIssue("desktop").isEmpty())
        assertEquals("Disk full", issue.copy(remoteReason = "Disk full").reason(true))
    }

    @Test fun completionToastDeduplicatesLocalAndServerInEitherOrderEvenAfterDismissal() {
        val local = transferCompletedEvent(row, "phone")
        assertEquals("已发送「report.bin」到 Mac Studio", local.payload.str("title"))
        val server = WorkspaceEvent("12", "toast", row.id, json("kind" to "transfer.completed",
            "resource_id" to row.id, "title_en" to "File sent"))
        for ((first, second) in listOf(local to server, server to local)) {
            val state = NotificationCenterState().event(first)
            assertEquals(1, state.event(second).toasts.size)
            assertTrue(state.consumeToast(first.id).event(second).toasts.isEmpty())
        }
        assertEquals(2, NotificationCenterState().event(local)
            .event(transferCompletedEvent(row.copy(id = "t-2"), "phone")).toasts.size)
        assertEquals("Received “report.bin” from Phone", transferCompletedEvent(row, "desktop").payload.str("title_en"))
    }
}
