package com.skiff.mobile

import android.app.Application
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.ViewModelStore
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonParser
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class SessionShelfPersistenceUiTest {
    @get:Rule(order = 0) val temporary = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createEmptyComposeRule()

    @Test fun freshModelRecomputesDefaultShortcutsWithoutPrivateStorage() {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val app = ApplicationProvider.getApplicationContext<Application>()
        val storage = AppStorage.current(app)
        val gateway = Gateway("http://127.0.0.1:1", "fixture")
        val fixture = PreviewEndpoint(true)
        val token = TokenSession("fixture-access", "fixture@example.test", System.currentTimeMillis() + 3_600_000,
            gateway.transport, gateway.clientId, "fixture-refresh", Long.MAX_VALUE)
        SecureSession(storage).write(token)
        val transport = Transport { path, method, body, headers ->
            assertEquals("Bearer fixture-access", headers["Authorization"])
            HttpReply(fixture.request(path, method, body?.let { JsonParser.parseString(it).asJsonObject }))
        }
        val factory = object : ViewModelProvider.Factory {
            @Suppress("UNCHECKED_CAST")
            override fun <T : ViewModel> create(modelClass: Class<T>): T = AppModel(app, gateway, transport) as T
        }
        val firstStore = ViewModelStore()
        val nextStore = ViewModelStore()
        lateinit var model: AppModel
        val tab = Selection("bot-1", "s-3")
        try {
            compose.runOnUiThread { model = ViewModelProvider(firstStore, factory)[AppModel::class.java] }
            compose.waitUntil(10_000) { model.signedIn && !model.busy }
            compose.runOnUiThread {
                model.selectSession(tab.bot, tab.conversation)
                model.closeSessionTab(tab)
            }
            assertTrue(tab.conversation in model.sessionShelf.hidden)
            assertFalse(model.memberListCandidates().any { it.id == tab.conversation })
            compose.runOnUiThread { model.openNewConversation(tab.bot) }
            val draft = model.selection
            compose.runOnUiThread { model.updateComposerText(draft, "not saved") }
            assertEquals("not saved", model.composerText(draft))
            assertFalse(model.exportRealComposerText().contains(draft.conversation))
            assertFalse(model.exportRealComposerText().contains("not saved"))
            compose.runOnUiThread {
                firstStore.clear()
                model = ViewModelProvider(nextStore, factory)[AppModel::class.java]
            }
            compose.waitUntil(10_000) { model.signedIn && !model.busy }
            assertFalse(tab.conversation in model.sessionShelf.hidden)
            assertNull(model.sessionDraft(draft))
            assertFalse(model.book.sessions.any { it.id == draft.conversation })
            assertTrue(model.book.sessions.any { it.id == tab.conversation })
            assertTrue(model.memberListCandidates().any { it.id == tab.conversation })
            compose.runOnUiThread { model.selectSession(tab.bot, tab.conversation) }
            assertTrue(model.sessionTabs.entries.contains(tab))
        } finally {
            compose.runOnUiThread { firstStore.clear(); nextStore.clear() }
        }
    }
}
