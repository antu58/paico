package com.skiff.mobile

import java.io.EOFException
import java.net.SocketException
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class MobileExperienceTest {
    @Test fun onlyCurrentBackgroundWorkCounts() {
        val session = Conversation("current", "pai", activeTurnId = "live", status = "running",
            workers = listOf(SessionWorker("done", "running"), SessionWorker("foreign", "running")))
        fun worker(id: String, status: String, sessionId: String) =
            Worker(id, "pai", "", status, "", "", session_id = sessionId)
        fun collaboration(id: String, origin: String, status: String, expectsReply: Boolean = true) =
            BotCollaboration(id, "", status, "other", origin,
                if (origin == session.id) "target" else session.id, expect_reply = expectsReply)
        val work = session.backgroundWork(Workspace(
            workers = listOf(worker("device", "queued", session.id), worker("done", "completed", session.id),
                worker("foreign", "running", "another-chat"), worker("blocked", "waiting_user", session.id)),
            collaborations = listOf(collaboration("ask", session.id, "running"),
                collaboration("one-way", session.id, "running", false), collaboration("blocked", session.id, "waiting_user"),
                collaboration("incoming", "another-chat", "queued"))
        ))
        assertEquals(listOf("device"), work.workers.map { it.id })
        assertEquals(listOf("ask"), work.collaborations.map { it.id })
        assertEquals(2, work.size)
        assertTrue(session.copy(workers = emptyList()).backgroundWork(Workspace()).isEmpty())
        assertEquals(listOf(1, 2, 3, 1), (0..3).map(::thinkingDots))
    }

    @Test fun readRetriesOnlyOnceAndOnlyWhileForeground() = runBlocking {
        for ((method, read, foreground) in listOf(Triple("GET", false, true), Triple("POST", true, true),
            Triple("POST", false, true), Triple("GET", false, false))) {
            var attempts = 0
            val failure = runCatching {
                retryMobileRead(method, read, { foreground }) {
                    if (++attempts == 1) throw EOFException()
                    throw SocketException("Connection reset")
                }
            }.exceptionOrNull()
            val expected = if (foreground && (method == "GET" || read)) 2 else 1
            assertEquals(expected, attempts)
            assertTrue(if (expected == 2) failure is SocketException else failure is EOFException)
        }
        var attempts = 0
        val canceled = runCatching {
            retryMobileRead("GET", false, { true }) {
                attempts++
                throw CancellationException("lifecycle")
            }
        }.exceptionOrNull()
        assertEquals(1, attempts)
        assertTrue(canceled is CancellationException)
    }

    @Test fun backgroundAndCancellationAreQuietWithoutMaskingForegroundWrites() {
        assertTrue(suppressMobileError(CancellationException(), foreground = true))
        assertTrue(suppressMobileError(SocketException(), foreground = false))
        assertTrue(suppressMobileError(EOFException(), foreground = true, automatic = true))
        assertFalse(suppressMobileError(SocketException(), foreground = true))
        assertFalse(suppressMobileError(ApiFailure(403), foreground = true, automatic = true))
    }
}
