package com.paico.mobile

import android.app.Application
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import androidx.core.content.FileProvider
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.ViewModelStore
import androidx.test.core.app.ActivityScenario
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonParser
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File

@RunWith(AndroidJUnit4::class)
class StorageIsolationUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createEmptyComposeRule()

    @Test fun isolatedLoginPreviewLogoutPreserveProductionNamedFixturesAndOtherTestSessionByteForByte() {
        val context = InstrumentationRegistry.getInstrumentation().targetContext
        // These production-named fixtures live ONLY in the test APK's Android UID.
        assertEquals(EXPECTED_UI_TEST_APP_ID, context.packageName)
        assertTrue(BuildConfig.UI_TEST_STORAGE)
        val outer = AppStorage.current(context)
        val fixture = TokenSession("fixture-access", "fixture@example.test", Long.MAX_VALUE,
            Gateway().transport, Gateway().clientId, "fixture-refresh", Long.MAX_VALUE)
        SecureSession(outer).write(fixture)
        val outerBytes = outer.sessionFile.readBytes()
        outer.settings().edit().putString("language", "en").commit()
        val prefsDir = File(context.applicationInfo.dataDir, "shared_prefs")
        val simulatedPrefs = context.getSharedPreferences("skiff-settings", 0)
        val simulatedDrafts = context.getSharedPreferences("skiff-attachment-drafts", 0)
        val simulatedSession = File(context.noBackupFilesDir, "skiff-session.aes")
        val attachments = File(context.cacheDir, "chat-attachments/isolation-fixture.bin")
        val avatars = File(context.cacheDir, "skiff_bot_avatars/isolation-fixture.webp")
        val p2p = File(context.cacheDir, "skiff_p2p/isolation-fixture.part")
        val fixtureFiles = listOf(simulatedSession, attachments, avatars, p2p,
            File(prefsDir, "skiff-settings.xml"), File(prefsDir, "skiff-attachment-drafts.xml"))
        check(fixtureFiles.none { it.exists() }) { "Production-named fixtures must start empty in the isolated APK" }
        try {
            simulatedSession.writeBytes(outerBytes)
            assertTrue(simulatedPrefs.edit().putString("language", "zh").putString("appearance", "dark")
                .putString("device_installation", "simulated-real-device").commit())
            assertTrue(simulatedDrafts.edit().putString("simulated-real-draft", "fixture").commit())
            listOf(attachments, avatars, p2p).forEach { file ->
                file.parentFile?.mkdirs()
                file.writeBytes(byteArrayOf(3, 1, 4, 1, 5, 9))
            }
            val before = fixtureFiles.associateWith { it.readBytes() }
            AppStorage.temporaryForTest(context).use {
                val once = AppStorage.current(context)
                assertNotEquals(outer.sessionFile, once.sessionFile)
                assertNotEquals(outer.sessionAlias, once.sessionAlias)
                assertNull(SecureSession(once).read())
                assertTrue(once.settings().all.isEmpty())
                val draft = Attachment("test-draft", "fixture.txt", "text/plain", 3, "file", "")
                val draftFile = AttachmentDraftStore(once).write("fixture", "subject", "session", draft, byteArrayOf(1, 2, 3))
                assertTrue(draftFile.toPath().startsWith(once.attachments.toPath()))
                val authority = context.packageName + ".attachments"
                assertEquals(EXPECTED_UI_TEST_APP_ID + ".attachments", authority)
                val uri = FileProvider.getUriForFile(context, authority, draftFile)
                assertEquals(authority, uri.authority)
                assertArrayEquals(byteArrayOf(1, 2, 3),
                    context.contentResolver.openInputStream(uri)!!.use { it.readBytes() })
                val webp = "RIFF0000WEBP".toByteArray()
                val avatarName = "A1-${sha256(webp.inputStream())}.webp"
                val cached = runBlocking {
                    AvatarCache(once.avatars).load("fixture", avatarName, object : AvatarSource {
                        override suspend fun fetch(fileId: String, filename: String) = webp
                    })
                }
                assertArrayEquals(webp, cached)
                assertArrayEquals(webp, File(once.avatars, avatarName).readBytes())
                ActivityScenario.launch(MainActivity::class.java).use { scenario ->
                    lateinit var model: AppModel
                    scenario.onActivity { model = ViewModelProvider(it)[AppModel::class.java] }
                    assertEquals(AuthUiState.SignedOut, compose.detectAuthState())
                    compose.runOnIdle {
                        model.changeLanguage(Language.en)
                        model.changeAppearance(Appearance.light)
                    }
                    compose.onNodeWithText("Email").assertIsDisplayed()
                    // Exercise session clearing in preview entry, with a real encrypted
                    // file in the throwaway namespace (not the official user's file).
                    SecureSession(once).write(fixture.copy(token = "throwaway"))
                    assertEquals(AuthUiState.SignedOut, compose.enterPreviewIfSignedOut(model))
                    assertEquals(AuthUiState.SignedIn, compose.detectAuthState())
                    assertNull(SecureSession(once).read())
                    assertFalse(draftFile.exists())
                    val action = model.actionId
                    assertEquals(AuthUiState.SignedIn, compose.startPostLoginFlow {
                        fail("Already signed in: must not repeat login or clear session")
                    })
                    assertEquals(action, model.actionId)
                    compose.runOnIdle {
                        model.changeLanguage(Language.zh)
                        model.changeAppearance(Appearance.dark)
                        model.logout()
                    }
                    assertEquals(AuthUiState.SignedOut, compose.detectAuthState())
                    compose.waitUntil(10_000) { !model.busy }
                }
                before.forEach { (file, bytes) -> assertArrayEquals(file.path, bytes, file.readBytes()) }
            }
            assertArrayEquals(outerBytes, outer.sessionFile.readBytes())
            assertEquals(fixture, SecureSession(outer).read())
            assertEquals("en", outer.settings().getString("language", null))
            before.forEach { (file, bytes) -> assertArrayEquals(file.path, bytes, file.readBytes()) }
        } finally {
            // Delete only the synthetic files in the isolated uiTest package.
            context.deleteSharedPreferences("skiff-settings")
            context.deleteSharedPreferences("skiff-attachment-drafts")
            listOf(simulatedSession, attachments, avatars, p2p).forEach { it.delete() }
        }
    }
}

@RunWith(AndroidJUnit4::class)
class AuthAcceptanceUiTest {
    @get:Rule(order = 0) val temporary = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createComposeRule()

    @Test fun validStoredLoginIsRestoredAndBusinessAcceptanceSkipsLogin() {
        val app = ApplicationProvider.getApplicationContext<Application>()
        val storage = AppStorage.current(app)
        val gateway = Gateway("http://127.0.0.1:1", "fixture")
        val session = TokenSession("fake-access", "fixture@example.test", System.currentTimeMillis() + 3_600_000,
            gateway.transport, gateway.clientId, "fake-refresh", Long.MAX_VALUE)
        SecureSession(storage).write(session)
        val bytes = storage.sessionFile.readBytes()
        val endpoint = PreviewEndpoint(true)
        var signInCalls = 0
        val transport = Transport { path, method, body, headers ->
            if (path.startsWith("/login") || path.startsWith("/oauth2")) {
                signInCalls++
                error("Restored session must not request a new login")
            }
            assertEquals("Bearer fake-access", headers["Authorization"])
            HttpReply(endpoint.request(path, method, body?.let { JsonParser.parseString(it).asJsonObject }))
        }
        val models = ViewModelStore()
        lateinit var model: AppModel
        try {
            compose.runOnUiThread {
                val factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T = AppModel(app, gateway, transport) as T
                }
                model = ViewModelProvider(models, factory)[AppModel::class.java]
            }
            compose.setContent { LinearTheme(false) { AuthStateContent(model) } }
            assertEquals(AuthUiState.SignedIn, compose.detectAuthState())
            assertFalse(model.preview)
            assertEquals(AuthUiState.SignedIn, compose.startPostLoginFlow {
                fail("Already signed in: don't send a code, log out or enter preview")
            })
            assertEquals(0, signInCalls)
            assertEquals(session, SecureSession(storage).read())
            assertArrayEquals(bytes, storage.sessionFile.readBytes())
        } finally {
            compose.runOnUiThread { models.clear() }
        }
    }
}
