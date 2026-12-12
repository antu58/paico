package com.skiff.mobile

import com.google.gson.JsonNull
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class CloudModelsTest {
    private fun newRepo(mode: CloudPreviewMode) = Repository(PreviewEndpoint(true, cloudMode = mode), "preview@example.invalid")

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
        assertFalse(catalog.installed.any { it.engine == CloudEngine.ZCode })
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
