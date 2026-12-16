package com.paico.mobile

import org.junit.Assert.*
import org.junit.Test

class SoftAvatarStateTest {
    @Test fun realTurnProgressAndExpiry() {
        fun state(now: Long, active: String? = null, text: Boolean = false, pending: Boolean = false,
                  needs: Boolean = false, worker: Boolean = false, feedback: AvatarTurnFeedback? = null) =
            softAvatarState(pending, needs, active, text, worker, feedback, now)
        assertEquals((0..5).toList(), SoftAvatarState.entries.map { it.shaderValue })
        assertEquals(SoftAvatarState.Idle, state(0))
        assertEquals(SoftAvatarState.Listening, state(0, pending = true))
        assertEquals(SoftAvatarState.Listening, state(0, needs = true))
        assertEquals(SoftAvatarState.Thinking, state(100, active = "t", pending = true))
        val first = AvatarTurnFeedback("t").text(200)
        assertEquals(first, first.text(300)) // later chunks must not extend Idea
        assertEquals(SoftAvatarState.Idea, state(1399, "t", text = true, feedback = first))
        assertEquals(SoftAvatarState.Working, state(1400, "t", text = true, feedback = first))
        assertEquals(SoftAvatarState.Working, state(1400, "t", text = true)) // restored stream
        assertEquals(SoftAvatarState.Working, state(1500, worker = true))
        val complete = first.end("completed", 2000)
        assertEquals(4500L, complete.expiry(2000))
        assertEquals(SoftAvatarState.Complete, state(4499, "t", feedback = complete)) // stale active ID
        assertEquals(SoftAvatarState.Complete, state(4499, worker = true, feedback = complete))
        assertEquals(SoftAvatarState.Working, state(4500, worker = true, feedback = complete))
        assertEquals(SoftAvatarState.Idle, state(4500, feedback = complete))
        assertEquals(SoftAvatarState.Listening, state(4500, needs = true, feedback = complete))
        assertEquals(SoftAvatarState.Thinking, state(2100, active = "new-turn", feedback = complete))
        assertEquals(SoftAvatarState.Listening, state(2100, pending = true, feedback = complete))
        for (outcome in listOf("failed", "canceled")) {
            val ended = first.end(outcome, 2000)
            assertEquals(SoftAvatarState.Idle, state(2001, "t", feedback = ended))
            assertEquals(ended, ended.end("completed", 2100))
            assertNull(ended.expiry(2001))
        }
    }
}
