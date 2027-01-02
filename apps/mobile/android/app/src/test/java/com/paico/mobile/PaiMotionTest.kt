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
        fun motion(vararg rows: Conversation) = paiMotion("pai", "me", rows.toList(), Workspace())
        assertNull(motion(idle.copy(runtimeActivity = activity), work.copy(botId = "other"), work.copy(userId = "other")))
        assertEquals(PaiMotion.Ponder, motion(turn))
        assertEquals(PaiMotion.Ponder, motion(idle.copy(runtimeActivity = activity.copy(active_turn = true))))
        assertEquals(PaiMotion.Device, motion(work))
        assertEquals(PaiMotion.Ponder, motion(turn, work))
        assertEquals(PaiMotion.Ponder, motion(work, turn))
        assertEquals(PaiMotion.Work, motion(idle.copy(runtimeActivity = activity.copy(active_collaborations = 1))))
        assertNull(motion(idle))
    }

    @Test fun streamAndWorkspaceExecutionDoNotNeedAnOpenTab() {
        val worker = Worker("worker", "pai", "job", "running", "node", "agent", session_id = idle.id)
        val entry = LiveChatStreams.Entry(LiveChatStream(idle.id, "pai", "t", 0, ""))
        fun motion(worker: Worker) = paiMotion("pai", "me", listOf(idle), Workspace(workers = listOf(worker))) { LiveChatStreams(mapOf(idle.id to entry)) }
        assertEquals(PaiMotion.Ponder, motion(worker))
        assertEquals(PaiMotion.Ponder, motion(worker.copy(status = "waiting_user")))
        assertEquals(PaiMotion.Ponder, motion(worker.copy(bot_id = "other")))
    }

    @Test fun activePaiWorkWinsOverThinkingInEitherOrder() {
        val acting = idle.copy(runtimeActivity = activity.copy(active_collaborations = 1))
        val running = turn.copy(id = "other", messages = listOf(Message("assistant", "Tool", "m", activityTurnId = "t")))
        for (job in listOf(acting, running)) {
            assertEquals(PaiMotion.Work, paiMotion("pai", "me", listOf(turn, job), Workspace()))
            assertEquals(PaiMotion.Work, paiMotion("pai", "me", listOf(job, turn), Workspace()))
        }
    }

    @Test fun firstBodyAndDispatchCloseThinkingEvenBeforeTheSessionSettles() {
        val stream = LiveChatStream(turn.id, "pai", "t", 0, "")
        fun motion(entry: LiveChatStreams.Entry, chat: Conversation = turn) =
            paiMotion("pai", "me", listOf(chat), Workspace()) { LiveChatStreams(mapOf(chat.id to entry)) }
        val start = LiveChatStreams.Entry(stream)
        assertEquals(PaiMotion.Ponder, motion(start))
        assertNull(motion(start.copy(stream = stream.copy(text = "字"), showedBody = true)))
        assertNull(motion(start.copy(showedBody = true)))
        assertNull(motion(start.copy(ended = true)))
        val retired = LiveChatStreams(mapOf(turn.id to start)).retire(turn.id)
        assertNull(paiMotion("pai", "me", listOf(turn), Workspace()) { retired })
        val request = json("kind" to "request", "to_kind" to "device", "status" to "running").decode<HandoffCard>()
        val sent = Message("assistant", "", "d", task_card = request, activityTurnId = "t")
        assertNull(motion(start, turn.copy(messages = listOf(sent))))
        assertEquals(PaiMotion.Ponder, motion(start.copy(stream = stream.copy(turnId = "receipt")), turn.copy(messages = listOf(sent))))
    }

    @Test fun deviceAloneParksButAnIndependentTurnWinsAndCanEndFirst() {
        val device = Worker("w", "pai", "job", "running", "node", "agent", session_id = idle.id)
        val state = Workspace(workers = listOf(device))
        val card = json("kind" to "request", "to_kind" to "device", "id" to device.id, "status" to device.status).decode<HandoffCard>()
        val sent = idle.copy(activeTurnId = "dispatch", messages = listOf(
            Message("assistant", "", "order", task_card = card, activityTurnId = "dispatch")))
        fun motion(vararg rows: Conversation) = paiMotion("pai", "me", rows.toList(), state)
        assertNull(LiveChatStreams().waitingRow(sent))
        assertEquals(PaiMotion.Device, motion(sent))
        val acting = turn.copy(runtimeActivity = activity.copy(active_collaborations = 1))
        for (other in listOf(turn, acting)) {
            val expected = if (other == acting) PaiMotion.Work else PaiMotion.Ponder
            assertEquals(expected, motion(sent, other))
            assertEquals(expected, motion(other, sent))
            assertEquals(PaiMotion.Device, motion(sent, other.copy(activeTurnId = null, runtimeActivity = null)))
        }
        assertNotNull(LiveChatStreams().waitingRow(turn))
        val schedule = ScheduledTask("s", executor_bot_id = "pai", running_at = "now")
        assertEquals(PaiMotion.Work, paiMotion("pai", "me", listOf(sent), state.copy(schedules = listOf(schedule))))
        assertNull(paiMotion("pai", "me", listOf(idle), Workspace()))
    }

    @Test fun dispatchedDeviceNeverAnimatesPai() {
        val worker = Worker("w", "pai", "job", "queued", "node", "agent", session_id = "unloaded")
        fun motion(worker: Worker) = paiMotion("pai", "me", listOf(idle), Workspace(workers = listOf(worker)))
        assertEquals(PaiMotion.Device, motion(worker))
        assertEquals(PaiMotion.Device, motion(worker.copy(status = "running")))
        assertNull(motion(worker.copy(status = "succeeded")))
        assertNull(motion(worker.copy(user_id = "other")))
        assertNull(motion(worker.copy(status = "waiting_user")))
        assertNull(motion(worker.copy(bot_id = "other")))
    }

    @Test fun targetCollaborationCanPrecedeItsSessionButCannotCrossAccounts() {
        val incoming = BotCollaboration("c", "Review", "running", "pai", "origin", "unloaded")
        fun motion(order: BotCollaboration, row: Conversation = turn) =
            paiMotion("pai", "me", listOf(row), Workspace(collaborations = listOf(order)))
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
        fun motion(row: Conversation) = paiMotion("pai", "me", listOf(row), state)
        assertNull(motion(work))
        assertEquals(PaiMotion.Ponder, motion(work.copy(activeTurnId = "reply")))
        assertEquals(PaiMotion.Device, motion(work.copy(runtimeActivity = activity.copy(running_workers = 2))))
        assertNull(motion(work.copy(deletingAt = "now")))
    }

    @Test fun activeDeviceMustBelongToCurrentOwner() {
        val worker = Worker("w", "pai", "job", "running", "node", "agent", session_id = idle.id)
        assertNull(paiMotion("pai", "me", listOf(idle.copy(userId = "other")), Workspace(workers = listOf(worker))))
    }

    @Test fun senderAndWorkerOwnershipSurvivePartialSnapshots() {
        fun motion(snapshot: JsonObject, vararg rows: Conversation) =
            paiMotion("pai", "me", rows.toList(), mergeWorkspace(Workspace(), snapshot))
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

    @Test fun deviceProgressDoesNotOverrideAnIndependentTurn() {
        val first = Worker("w", "pai", "job", "running", "node", "agent", session_id = idle.id)
        val second = first.copy(id = "other", session_id = "unloaded")
        fun snapshot(vararg workers: Worker) = json("workers" to workers.toList())
        fun motion(state: Workspace, vararg rows: Conversation) = paiMotion("pai", "me", rows.toList(), state)
        val start = mergeWorkspace(Workspace(), snapshot(first, second), full = true)
        assertEquals(PaiMotion.Ponder, motion(start, idle, turn))
        val cancelled = first.copy(status = "canceled")
        val live = mergeWorkspace(start, snapshot(second, cancelled))
        assertEquals(PaiMotion.Ponder, motion(live, idle, turn))
        assertEquals(PaiMotion.Device, motion(mergeWorkspace(Workspace(), snapshot(cancelled, second), full = true), idle))
        val done = mergeWorkspace(live, snapshot(cancelled, second.copy(status = "succeeded")))
        assertEquals(PaiMotion.Ponder, motion(done, turn))
        assertNull(motion(done, idle))
    }

    @Test fun publicToolAndBackgroundTurnUseWorkOnlyWhileActive() {
        val step = Message("assistant", "检索中", "step", activityTurnId = "t")
        val schedule = ScheduledTask("s", executor_bot_id = "pai", running_at = "now")
        fun motion(chat: Conversation, state: Workspace = Workspace()) =
            paiMotion("pai", "me", listOf(chat), state)
        assertEquals(PaiMotion.Work, motion(turn.copy(messages = listOf(step))))
        val summary = turn.copy(turnRevision = 7)
        assertEquals(PaiMotion.Ponder, motion(summary))
        val loaded = summary.copy(beforeCursor = "")
        assertEquals(PaiMotion.Work, motion(loaded))
        assertEquals(PaiMotion.Ponder, motion(loaded.copy(messages = listOf(Message("user", "你好", "ask", turnId = "t")))))
        assertEquals(PaiMotion.Ponder, motion(turn.copy(messages = listOf(step.copy(activityTurnId = "old")))))
        assertNull(motion(idle.copy(messages = listOf(step))))
        assertEquals(PaiMotion.Work, motion(idle, Workspace(schedules = listOf(schedule))))
        assertNull(motion(idle, Workspace(schedules = listOf(schedule.copy(executor_bot_id = "peer")))))
    }

    @Test fun legacyPresetsUseTheirOwnPortrait() {
        val ella = Bot("pai", "Ella", kind = "secretary", avatar = "mascot:ella")
        val catalog = SoftAvatarCatalog.preview()
        assertEquals(PaiAppearance(0x6068DE, 0), catalog.appearance(ella))
        for (id in listOf("mascot:product", "mascot:design", "mascot:H1", "mascot:scallop")) {
            assertNotNull(id, catalog.appearance(ella.copy(kind = "member", avatar = id)))
        }
        assertNull(catalog.appearance(ella.copy(avatar = "mascot:iris")))
        assertNull(catalog.appearance(ella.copy(avatar = "jelly:1:6068DE:0:-3300:-1600:invalid")))
        assertNull(catalog.appearance(ella.copy(kind = "member")))
        val digest = "a".repeat(64)
        val member = Bot("pai", "Pai", avatar_filename = "product-$digest.png")
        assertEquals("mascot:product", catalog.normalize(member))
        assertEquals(PaiAppearance(0xF5B537, 0), catalog.appearance(member))
        assertEquals(PaiAppearance(0xFA795E, 0), catalog.appearance(member.copy(avatar = "mascot:design")))
        val headphones = member.copy(avatar_filename = "H1-$digest.webp")
        assertEquals("mascot:cat", catalog.normalize(headphones))
        assertEquals(PaiAppearance(0xF3892E, 1), catalog.appearance(headphones))
        assertEquals(catalog.appearance(headphones), catalog.appearance(member.copy(avatar = "mascot:H1")))
        val invalid = member.copy(avatar_filename = "../design-$digest.png")
        assertEquals("mascot:cloudlet", catalog.normalize(invalid))
        assertNull(catalog.appearance(invalid))
    }
}
