package com.paico.mobile

import org.junit.Assert.*
import org.junit.Test

class PaiMotionTest {
    private val idle = Conversation("main", "pai", userId = "me")
    private val turn = idle.copy(id = "turn", activeTurnId = "t")
    private val activity = RuntimeActivity(true, false, 0, 0, 1, 1)
    private val work = idle.copy(id = "work", runtimeActivity = activity.copy(running_workers = 1))

    @Test fun allTopicsButOnlyTheCurrentPaiAndOwner() {
        fun motion(vararg rows: Conversation) = paiMotion("pai", "me", rows.toList(), Workspace()) { false }
        assertNull(motion(idle.copy(runtimeActivity = activity), work.copy(botId = "other"), work.copy(userId = "other")))
        assertEquals(PaiMotion.Ponder, motion(turn))
        assertEquals(PaiMotion.Ponder, motion(idle.copy(runtimeActivity = activity.copy(active_turn = true))))
        assertEquals(PaiMotion.Work, motion(turn, work))
        assertEquals(PaiMotion.Work, motion(work, turn))
        assertEquals(PaiMotion.Work, motion(idle.copy(runtimeActivity = activity.copy(active_collaborations = 1))))
        assertNull(motion(idle))
    }

    @Test fun streamAndWorkspaceExecutionDoNotNeedAnOpenTab() {
        val worker = Worker("worker", "pai", "job", "running", "node", "agent", session_id = idle.id)
        fun motion(worker: Worker) = paiMotion("pai", "me", listOf(idle), Workspace(workers = listOf(worker))) { true }
        assertEquals(PaiMotion.Work, motion(worker))
        assertEquals(PaiMotion.Ponder, motion(worker.copy(status = "waiting_user")))
        assertEquals(PaiMotion.Ponder, motion(worker.copy(bot_id = "other")))
    }

    @Test fun queuedDeviceCountsAsWorkButWaitingAloneDoesNot() {
        val worker = Worker("w", "pai", "job", "queued", "node", "agent", session_id = "unloaded")
        fun motion(worker: Worker) = paiMotion("pai", "me", listOf(idle), Workspace(workers = listOf(worker))) { false }
        assertEquals(PaiMotion.Work, motion(worker))
        assertNull(motion(worker.copy(status = "waiting_user")))
        assertNull(motion(worker.copy(bot_id = "other")))
    }

    @Test fun targetCollaborationCanPrecedeItsSessionButCannotCrossAccounts() {
        val incoming = BotCollaboration("c", "Review", "running", "pai", "origin", "unloaded")
        fun motion(order: BotCollaboration, row: Conversation = turn) =
            paiMotion("pai", "me", listOf(row), Workspace(collaborations = listOf(order))) { false }
        for (state in listOf("running", "queued")) {
            val order = incoming.copy(status = state, expect_reply = false)
            assertEquals(PaiMotion.Work, motion(order))
            assertEquals(PaiMotion.Work, motion(order, idle.copy(id = "unloaded")))
            assertNull(motion(order, idle.copy(id = "unloaded", userId = "other")))
            assertNull(motion(order.copy(to_bot_id = "other"), idle))
            val outgoing = order.copy(to_bot_id = "other", origin_session_id = idle.id)
            assertNull(motion(outgoing, idle))
            assertEquals(PaiMotion.Work, motion(outgoing.copy(expect_reply = true), idle))
        }
        assertNull(motion(incoming.copy(status = "waiting_user"), idle))
    }

    @Test fun activeDeviceMustBelongToCurrentOwner() {
        val worker = Worker("w", "pai", "job", "running", "node", "agent", session_id = idle.id)
        assertNull(paiMotion("pai", "me", listOf(idle.copy(userId = "other")), Workspace(workers = listOf(worker))) { false })
    }

    @Test fun onlyEllaWithoutACustomLook() {
        val ella = Bot("pai", "Ella", kind = "secretary", avatar = "mascot:ella")
        assertTrue(ella.canAnimate())
        assertFalse(ella.copy(avatar = "mascot:iris").canAnimate())
        assertFalse(ella.copy(avatar = "jelly:1:6068DE:0:-3300:-1600:invalid").canAnimate())
    }
}
