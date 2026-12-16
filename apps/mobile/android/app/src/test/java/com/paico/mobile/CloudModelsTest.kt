package com.paico.mobile

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import com.google.gson.JsonNull
import com.google.gson.JsonObject
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.yield
import org.junit.Assert.*
import org.junit.Test

class CloudModelsTest {
    @Test fun wizardLayoutAndThemeMarks() {
        for ((width, count, columns) in listOf(Triple(599, 8, 1), Triple(600, 3, 1), Triple(600, 4, 2), Triple(1024, 8, 2))) {
            val layout = CloudWizardLayout(width.dp, count)
            assertEquals(columns, layout.columns)
            assertEquals(if (width < 600) 52.dp else 54.dp, layout.tileHeight)
            assertEquals(if (width < 600) 8.dp else 10.dp, layout.gap)
            if (width >= 600) {
                assertEquals(if (columns == 2) 560.dp else 440.dp, layout.contentWidth)
                assertEquals(if (columns == 2) 420.dp else 440.dp, layout.actionWidth)
            }
        }
        assertEquals(CloudEngine.standard.toSet(), cloudMarks.keys)
        assertEquals(8, cloudMarks.values.map { it.light }.distinct().size)
        assertEquals(8, cloudMarks.values.map { it.dark }.distinct().size)
        assertEquals(Color(0xFF10A37F), cloudMarks.getValue(CloudEngine.Codex).light)
        assertEquals(Color(0xFF34D399), cloudMarks.getValue(CloudEngine.Codex).dark)
        assertEquals(Color(0xFF25833D), LinearLight.cloudSuccess)
        assertEquals(Color(0xFF47BA69), LinearDark.cloudSuccess)
    }

    private fun newRepo(mode: CloudPreviewMode) = Repository(PreviewEndpoint(true, cloudMode = mode), "preview@example.invalid")

    private suspend fun CoroutineScope.pending(repo: Repository, engine: CloudEngine): CloudLoginState {
        val state = CloudLoginState(repo, this) { true }
        state.start(engine, { state.accept(it) { _, _ -> fail() } }, { fail() }, { fail() })
        withTimeout(1_000) { while (state.busy) yield() }
        assertNotNull(state.session)
        return state
    }

    @Test fun codexResumeReadsImmediatelyAndCompletesOnceWithCatalog() = runBlocking {
        val repo = newRepo(CloudPreviewMode.Onboarding)
        val state = pending(repo, CloudEngine.Codex)
        val id = requireNotNull(state.session).id
        launch(start = CoroutineStart.UNDISPATCHED) {
            state.poll({ fail() }, { fail() }, { fail() })
        }.cancelAndJoin()
        repeat(2) { repo.cloudLogin(id) }
        var receipts = 0
        fun complete(engine: CloudEngine, catalog: CloudCatalog?) {
            assertEquals(CloudEngine.Codex, engine)
            assertEquals(engine, catalog?.loggedIn?.single()?.engine)
            receipts++
        }
        withTimeout(1_000) {
            state.poll({ state.accept(it, ::complete) }, { fail() }, { fail() })
        }
        state.reconcile(repo.cloudAgents(), ::complete)
        assertEquals(1, receipts)
        assertFalse(state.usable())
        assertNull(state.session)
    }

    @Test fun callbackAndCatalogRespectThePendingEngineAndTerminalStatus() = runBlocking {
        val repo = newRepo(CloudPreviewMode.Onboarding)
        val agy = pending(repo, CloudEngine.Agy)
        agy.submit("demo", { result ->
            agy.accept(result) { engine, catalog -> assertEquals(engine, catalog?.loggedIn?.single()?.engine) }
        }, { fail() }, { fail() })
        withTimeout(1_000) { while (agy.busy) yield() }
        assertFalse(agy.usable())
        for (status in listOf("failed", "expired", "canceled", "succeeded")) {
            val state = pending(repo, CloudEngine.Codex)
            state.reconcile(repo.cloudAgents()) { _, _ -> fail("Agy is not Codex") }
            val wire = requireNotNull(state.session).wire().apply { addProperty("status", status) }
            var refresh = false
            state.accept(CloudLoginSession.from(wire)) { _, catalog -> refresh = catalog == null }
            assertEquals(status == "succeeded", refresh)
            assertEquals(!refresh, state.usable())
            assertEquals(!refresh, state.issue != null)
        }
        val resumed = pending(repo, CloudEngine.Codex)
        val id = requireNotNull(resumed.session).id
        repeat(3) { repo.cloudLogin(id) }
        resumed.reconcile(repo.cloudAgents()) { engine, catalog ->
            assertTrue(catalog!!.loggedIn.any { it.engine == engine })
        }
        assertFalse(resumed.usable())
        resumed.accept(repo.cloudLogin(id)) { _, _ -> fail() }
    }

    @Test fun workspaceProjectionKeepsAbsentCloudSetupAndClearsExplicitNull() = runBlocking {
        val initial = newRepo(CloudPreviewMode.Onboarding).load()
        val setup = requireNotNull(initial.cloudSetup)
        assertTrue(setup.needsSetup)
        assertEquals("cli_login", setup.authKind)
        assertEquals(setup, mergeWorkspace(initial, json("cursor" to "next")).cloudSetup)
        val cleared = mergeWorkspace(initial, JsonObject().apply { add("cloud_setup", JsonNull.INSTANCE) })
        assertNull(cleared.cloudSetup)
        assertNull(mergeWorkspace(initial, json(), full = true).cloudSetup)
    }

    @Test fun roleRecommendationsAndThinkingFollowTheLoggedInCatalogue() = runBlocking {
        val repo = newRepo(CloudPreviewMode.Onboarding)
        val session = repo.startCloudLogin(CloudEngine.Claude)
        val completed = repo.submitCloudCallback(session.id, "demo")
        val catalog = requireNotNull(completed.agents)
        assertEquals(CloudEngine.standard, catalog.installed.map { it.engine })
        assertEquals(listOf(CloudEngine.Claude), catalog.selectable.map { it.engine })
        val chat = requireNotNull(catalog.recommended(CloudModelUse.Chat, CloudEngine.Claude))
        val exec = requireNotNull(catalog.recommended(CloudModelUse.Execution, CloudEngine.Claude))
        assertEquals(CloudSelection("claude", "preview-fast", "low"), chat)
        assertEquals(CloudSelection("claude", "preview-pro", "high"), exec)
        val agent = catalog.selectable.single()
        val simple = agent.selection(agent.models.single { it.id == "preview-simple" }, "high")
        assertEquals("", simple.thinking)
        assertEquals(simple, catalog.validated(simple))
        assertNull(catalog.validated(chat.copy(engine = "codex")))
        assertNull(catalog.validated(exec.copy(thinking = "invalid")))
        assertTrue(repo.saveCloudPreferences(chat, exec, complete = false).setup.needsSetup)
        val saved = repo.saveCloudPreferences(chat, exec, complete = true)
        assertFalse(saved.setup.needsSetup)
        assertEquals(chat, saved.setup.chat)
        assertEquals(exec, saved.setup.exec)
    }

    @Test fun unknownEngineDoesNotDiscardCatalogAndInvalidRecommendationStaysOnPreferredRow() {
        val ids = CloudEngine.standard.map { it.wire } + "next-cli"
        val rows = ids.map { id ->
            json("engine" to id, "name" to "Server label", "found" to (id != "zcode"), "logged_in" to (id != "agy"),
                "default_model" to "second", "models" to listOf(json("id" to "first", "is_default" to true),
                    json("id" to "second", "supported_thinking_levels" to emptyList<String>())),
                "recommended_chat" to CloudSelection("codex", "first", "").wire(),
                "recommended_exec" to CloudSelection(id, "missing", "high").wire())
        }
        val catalog = CloudCatalog.from(json("user_managed_models" to true, "available_engines" to rows,
            "recommended_chat" to CloudSelection("kimi", "first", "").wire()))
        assertEquals(ids, catalog.engines.map { it.engine.wire })
        assertEquals(listOf("Codex", "Claude Code", "Gemini CLI", "Agy", "ZCode", "GitHub Copilot CLI",
            "Cursor CLI", "Kimi Code CLI", "Server label"), catalog.engines.map { it.name })
        assertFalse(catalog.installed.any { it.engine == CloudEngine.ZCode })
        assertFalse(catalog.selectable.any { it.engine == CloudEngine.Agy })
        assertEquals("kimi", catalog.recommended(CloudModelUse.Chat)?.engine)
        assertEquals(CloudSelection("cursor", "second", ""), catalog.recommended(CloudModelUse.Chat, CloudEngine.Cursor))
        assertEquals(CloudSelection("copilot", "second", ""), catalog.recommended(CloudModelUse.Execution, CloudEngine.Copilot))
        assertNull(catalog.validated(CloudSelection("kimi", "default", "")))
    }

    @Test fun nativeModelsAcrossEnginesAndExpiredRetry() = runBlocking {
        val repo = Repository(PreviewEndpoint(true, cloudMode = CloudPreviewMode.Onboarding, expireNextLogin = true), "preview")
        val first = repo.startCloudLogin(CloudEngine.Cursor)
        val expired = repo.cloudLogin(first.id)
        assertEquals(CloudLoginSession.Status.Expired, expired.status)
        assertNull(expired.browserUrl)
        for (engine in listOf(CloudEngine.Cursor, CloudEngine.Copilot, CloudEngine.Kimi)) {
            var login = repo.startCloudLogin(engine)
            assertNotEquals(first.id, login.id)
            assertEquals(CloudLoginSession.Flow.DeviceCode, login.flow)
            assertNotNull(login.browserUrl)
            assertEquals(engine == CloudEngine.Cursor, login.deviceCode == null)
            assertNull(CloudLoginSession.from(login.wire().apply { addProperty("flow", "callback_url") }).deviceCode)
            repeat(3) { login = repo.cloudLogin(login.id) }
            val catalog = requireNotNull(login.agents)
            val expected = CloudSelection(engine.wire, if (engine == CloudEngine.Kimi) "default" else "auto", "")
            assertEquals(expected, catalog.recommended(CloudModelUse.Chat, engine))
            assertEquals(expected, catalog.recommended(CloudModelUse.Execution, engine))
        }
        val catalog = repo.cloudAgents()
        val chat = requireNotNull(catalog.recommended(CloudModelUse.Chat, CloudEngine.Cursor))
        val exec = requireNotNull(catalog.recommended(CloudModelUse.Execution, CloudEngine.Kimi))
        val saved = repo.saveCloudPreferences(chat, exec, true)
        assertFalse(saved.setup.setupRequired)
        assertEquals(chat, saved.setup.chat)
        assertEquals(exec, saved.setup.exec)
    }

    @Test fun pendingLoginCanBeCanceledAndTerminalStatesContainNoSecrets() = runBlocking {
        val repo = newRepo(CloudPreviewMode.Onboarding)
        val session = repo.startCloudLogin(CloudEngine.Claude)
        assertEquals(CloudLoginSession.Flow.CallbackUrl, session.flow)
        assertNotNull(session.browserUrl)
        try {
            repo.submitCloudCallback(session.id, "bad")
            fail("Invalid callback was accepted")
        } catch (e: CloudFailure) { assertEquals(CloudCode.InvalidCallback, e.code) }
        assertEquals(CloudLoginSession.Status.Pending, repo.cloudLogin(session.id).status)
        val canceled = repo.cancelCloudLogin(session.id)
        assertEquals(CloudLoginSession.Status.Canceled, canceled.status)
        assertNull(canceled.pendingId)
        assertNull(canceled.browserUrl)
        assertFalse(CloudLoginSession.validCallback("好".repeat(3000)))
        val device = repo.startCloudLogin(CloudEngine.Codex)
        assertEquals(CloudLoginSession.Flow.DeviceCode, device.flow)
        assertNotNull(device.userCode)
        repeat(2) { assertEquals(CloudLoginSession.Status.Pending, repo.cloudLogin(device.id).status) }
        val completed = repo.cloudLogin(device.id)
        assertEquals(CloudLoginSession.Status.Completed, completed.status)
        assertNull(completed.authUrl)
        assertNull(completed.userCode)
    }

    @Test fun platformCloudIsReadOnlyAndLastRemovalNeedsConfirmation() = runBlocking {
        val platform = newRepo(CloudPreviewMode.Platform)
        val setup = requireNotNull(platform.load().cloudSetup)
        assertFalse(setup.needsSetup)
        assertFalse(setup.userManagedModels)
        assertEquals(CloudSelection("codex", "preview-fast", "low"), setup.chat)
        assertEquals(CloudSelection("agy", "preview-pro", "high"), setup.exec)
        assertTrue(platform.cloudAgents().installed.isEmpty())
        try {
            platform.startCloudLogin(CloudEngine.Codex)
            fail("The platform should block personal login")
        } catch (e: CloudFailure) { assertEquals(CloudCode.PlatformManaged, e.code) }
        val repo = newRepo(CloudPreviewMode.Managed)
        val one = repo.removeCloudAgent(CloudEngine.Codex, confirm = false)
        assertFalse(one.setup.needsSetup)
        assertEquals("claude", one.setup.chat?.engine)
        assertTrue(one.needsRemoveConfirmation(CloudEngine.Claude))
        try {
            repo.removeCloudAgent(CloudEngine.Claude, confirm = false)
            fail("Last agent was removed without confirmation")
        } catch (e: CloudFailure) { assertEquals(CloudCode.ConfirmLast, e.code) }
        val none = repo.removeCloudAgent(CloudEngine.Claude, confirm = true)
        assertTrue(none.setup.needsSetup)
        assertFalse(none.setup.onboardingCompleted)
        assertNull(none.setup.chat)
        assertNull(none.setup.exec)
        assertTrue(none.loggedIn.isEmpty())
    }

    @Test fun cloudErrorsUseOnlyDedicatedCodeNotBackendText() {
        assertEquals(CloudCode.SetupRequired, CloudCode.from(ApiFailure(409, json("code" to "CLOUD_AGENT_SETUP_REQUIRED", "error" to "ignored"))))
        assertNull(CloudCode.from(ApiFailure(409, json("error" to "LAST_CLOUD_AGENT_CONFIRM_REQUIRED"))))
    }
}
