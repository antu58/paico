package com.paico.mobile

import com.google.gson.JsonObject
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

    @Test fun knownWaitingWorkersAreNotActiveExecution() {
        val paused = Worker("w", "pai", "job", "waiting_user", "node", "engine", session_id = work.id)
        val state = Workspace(workers = listOf(paused))
        fun motion(row: Conversation) = paiMotion("pai", "me", listOf(row), state) { false }
        assertNull(motion(work))
        assertEquals(PaiMotion.Ponder, motion(work.copy(activeTurnId = "reply")))
        assertEquals(PaiMotion.Work, motion(work.copy(runtimeActivity = activity.copy(running_workers = 2))))
        assertNull(motion(work.copy(deletingAt = "now")))
    }

    @Test fun activeDeviceMustBelongToCurrentOwner() {
        val worker = Worker("w", "pai", "job", "running", "node", "agent", session_id = idle.id)
        assertNull(paiMotion("pai", "me", listOf(idle.copy(userId = "other")), Workspace(workers = listOf(worker))) { false })
    }

    @Test fun senderAndWorkerOwnershipSurvivePartialSnapshots() {
        fun motion(snapshot: JsonObject, vararg rows: Conversation) =
            paiMotion("pai", "me", rows.toList(), mergeWorkspace(Workspace(), snapshot)) { false }
        fun order(from: String, expect: Boolean = true) = json("collaborations" to listOf(
            json("id" to "order", "status" to "running", "from_bot_id" to from, "to_bot_id" to "other",
                "origin_session_id" to idle.id, "target_session_id" to "remote", "expect_reply" to expect)))
        assertEquals(PaiMotion.Work, motion(order("pai")))
        assertNull(motion(order("pai", false)))
        assertNull(motion(order("other"), idle))
        assertNull(motion(order("pai"), idle.copy(botId = "other")))
        assertNull(motion(order("pai"), idle.copy(userId = "other")))
        assertNull(motion(json("workers" to listOf(json("id" to "w", "user_id" to "other",
            "bot_id" to "pai", "status" to "running", "session_id" to "unknown")))))
    }

    @Test fun lastConcurrentWorkerWinsOverCancellationAndHistory() {
        val first = Worker("w", "pai", "job", "running", "node", "agent", session_id = idle.id)
        val second = first.copy(id = "other", session_id = "unloaded")
        fun snapshot(vararg workers: Worker) = json("workers" to workers.toList())
        fun motion(state: Workspace, vararg rows: Conversation) = paiMotion("pai", "me", rows.toList(), state) { false }
        val start = mergeWorkspace(Workspace(), snapshot(first, second), full = true)
        assertEquals(PaiMotion.Work, motion(start, idle, turn))
        val cancelled = first.copy(status = "canceled")
        val live = mergeWorkspace(start, snapshot(second, cancelled))
        assertEquals(PaiMotion.Work, motion(live, idle, turn))
        assertEquals(PaiMotion.Work, motion(mergeWorkspace(Workspace(), snapshot(cancelled, second), full = true), idle))
        val done = mergeWorkspace(live, snapshot(cancelled, second.copy(status = "succeeded")))
        assertEquals(PaiMotion.Ponder, motion(done, turn))
        assertNull(motion(done, idle))
    }

    @Test fun recolorOnlyBodyKeepingAlphaAndHighlights() {
        val rgb = 0x388DE4
        assertEquals(0x7F388DE4, workPixel(0x7F008000, rgb))
        assertEquals(0x7F1D4873, workPixel(0x7F004001, rgb))
        assertEquals(0x7FFFFFFF, workPixel(0x7F00FFFF, rgb))
        assertEquals(0x100000, workPixel(0x100000, rgb))
        assertEquals(0x7F108000, workPixel(0x7F108000, rgb))
        assertEquals(0x008000, workPixel(0x008000, rgb))
    }

    @Test fun legacyPresetsUseTheirOwnWorkPortrait() {
        val ella = Bot("pai", "Ella", kind = "secretary", avatar = "mascot:ella")
        val catalog = SoftAvatarCatalog.preview()
        assertTrue(catalog.appearance(ella)!!.original)
        for (id in listOf("mascot:product", "mascot:design", "mascot:H1", "mascot:scallop")) {
            assertNotNull(id, catalog.appearance(ella.copy(kind = "member", avatar = id)))
        }
        assertNull(catalog.appearance(ella.copy(avatar = "mascot:iris")))
        assertNull(catalog.appearance(ella.copy(avatar = "jelly:1:6068DE:0:-3300:-1600:invalid")))
        assertNull(catalog.appearance(ella.copy(kind = "member")))
        val digest = "a".repeat(64)
        val member = Bot("pai", "Pai", avatar_filename = "product-$digest.png")
        assertEquals("mascot:product", catalog.normalize(member))
        assertEquals(WorkAppearance(0xF5B537, 0), catalog.appearance(member))
        assertEquals(WorkAppearance(0xFA795E, 0), catalog.appearance(member.copy(avatar = "mascot:design")))
        val headphones = member.copy(avatar_filename = "H1-$digest.webp")
        assertEquals("mascot:cat", catalog.normalize(headphones))
        assertEquals(WorkAppearance(0xF3892E, 1), catalog.appearance(headphones))
        assertEquals(catalog.appearance(headphones), catalog.appearance(member.copy(avatar = "mascot:H1")))
        val invalid = member.copy(avatar_filename = "../design-$digest.png")
        assertEquals("mascot:cloudlet", catalog.normalize(invalid))
        assertNull(catalog.appearance(invalid))
    }
}
