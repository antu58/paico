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

    @Test fun dispatchedDeviceNeverAnimatesPai() {
        val worker = Worker("w", "pai", "job", "queued", "node", "agent", session_id = "unloaded")
        fun motion(worker: Worker) = paiMotion("pai", "me", listOf(idle), Workspace(workers = listOf(worker)))
        assertNull(motion(worker))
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
        assertNull(motion(work.copy(runtimeActivity = activity.copy(running_workers = 2))))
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
        assertNull(motion(mergeWorkspace(Workspace(), snapshot(cancelled, second), full = true), idle))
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

    @Test fun allLooksShareThreeClipsAndEightIndependentBanks() {
        val files = java.io.File("../../../../packages/jelly-avatar/motion").listFiles()!!.toList()
        val names = listOf("ponder", "work", "nap") + (1..8).map { "ornament-$it" }
        assertEquals(names.map { "$it.pma" }.toSet(), files.map { it.name }.toSet())
        assertTrue(files.sumOf { it.length() } < 6_000_000)
    }

    @Test fun layeredFramesKeepEyeHighlightsAndScreenOrder() {
        fun pack(name: String) = java.io.File("../../../../packages/jelly-avatar/motion/$name.pma").readBytes()
        for ((name, ms) in mapOf("ponder" to 7000, "work" to 4000, "nap" to 8000)) {
            val body = pack(name)
            PaiFrames(body, PaiAppearance(0, 0)).use { frames ->
                assertEquals(ms, (0 until frames.count).sumOf { frames.frame(it) })
                if (name == "ponder") {
                    frames.frame(7)
                    assertTrue((frames.pixels[73*frames.width+96] and 255) > 210)
                }
            }
            for (id in 1..8) PaiFrames(body, PaiAppearance(0x117799, id), pack("ornament-$id")).use { frames ->
                frames.frame(0)
                frames.frame(frames.count-1)
                if (name == "nap" && id == 8) {
                    frames.frame(55) // Original frame 137, sail at the top of the bleed.
                    assertTrue((frames.pixels[2*frames.width+83] ushr 24) > 180)
                }
            }
        }
        fun rim(color: Int) = PaiFrames(pack("work"), PaiAppearance(color, 7), pack("ornament-7")).use { frames ->
            frames.frame(2)
            if (color == 0) for ((x,y) in listOf(58 to 57, 40 to 119, 92 to 112)) {
                val p = frames.pixels[y*frames.width+x]
                assertEquals(255, p ushr 24)
                assertEquals((p and 255)*0x10101, p and 0xffffff)
            }
            frames.pixels[81*frames.width+118]
        }
        assertEquals(rim(0), rim(0xF3892E))
        assertTrue((rim(0) and 255) > 200)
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
