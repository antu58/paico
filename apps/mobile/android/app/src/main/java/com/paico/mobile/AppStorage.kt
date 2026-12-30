package com.paico.mobile

import android.content.Context
import android.util.AtomicFile
import java.io.File
import java.security.KeyStore
import java.util.UUID

// Compare against the configured base + suffix, not the actual variant ID:
// a missing applicationIdSuffix must fail closed before touching storage.
internal const val EXPECTED_UI_TEST_APP_ID = BuildConfig.BASE_APPLICATION_ID + ".uitest"

/**
 * All local user data paths. Production keeps its existing names; the dedicated
 * instrumentation APK has its own Android UID and an additional test namespace.
 * Capture a scope once per model/store so asynchronous work cannot change roots.
 */
internal class AppStorage private constructor(private val context: Context, private val scope: String?) {
    private fun prefName(name: String) = if (scope == null) "skiff-$name" else
        "skiff-test-$name" + if (scope == PERSISTENT) "" else "-$scope"
    fun settings() = context.getSharedPreferences(prefName("settings"), Context.MODE_PRIVATE)
    fun draftPreferences() = context.getSharedPreferences(prefName("attachment-drafts"), Context.MODE_PRIVATE)

    private val testCache = File(context.cacheDir, "skiff-test")
    val attachments = if (scope == null) File(context.cacheDir, "chat-attachments")
        else File(testCache, "chat-attachments/$scope")
    val media = if (scope == null) File(context.cacheDir, "chat-media") else File(testCache, "chat-media/$scope")
    val avatars = if (scope == null) File(context.cacheDir, "skiff_bot_avatars")
        else File(testCache, "avatars/$scope")
    val userAvatars = if (scope == null) File(context.cacheDir, "user-avatars")
        else File(testCache, "user-avatars/$scope")
    val p2p = if (scope == null) File(context.cacheDir, "skiff_p2p")
        else File(testCache, "p2p/$scope")
    val sessionFile = if (scope == null) File(context.noBackupFilesDir, "skiff-session.aes")
        else File(context.noBackupFilesDir, "skiff-test/$scope/skiff-test-session.aes")
    val sessionAlias = if (scope == null) "skiff.session.v1" else "skiff.test.session.$scope.v1"
    val downloads = if (scope == null) "Skiff" else "Skiff-test/$scope"

    private fun clearTemporary() {
        check(scope != null && scope != PERSISTENT && BuildConfig.UI_TEST_STORAGE)
        AtomicFile(sessionFile).delete()
        sessionFile.parentFile?.deleteRecursively()
        context.deleteSharedPreferences(prefName("settings"))
        context.deleteSharedPreferences(prefName("attachment-drafts"))
        listOf(attachments, media, avatars, userAvatars, p2p).forEach { it.deleteRecursively() }
        KeyStore.getInstance("AndroidKeyStore").apply { load(null); deleteEntry(sessionAlias) }
    }

    companion object {
        private const val PERSISTENT = "persistent"
        @Volatile private var testScope = PERSISTENT
        fun current(context: Context): AppStorage {
            if (BuildConfig.UI_TEST_STORAGE) check(context.packageName == EXPECTED_UI_TEST_APP_ID)
            return AppStorage(context.applicationContext, if (BuildConfig.UI_TEST_STORAGE) testScope else null)
        }

        /** Dedicated login/logout fixtures start empty and cannot replace persistent test credentials. */
        fun temporaryForTest(context: Context): AutoCloseable {
            check(BuildConfig.UI_TEST_STORAGE && context.packageName == EXPECTED_UI_TEST_APP_ID)
            val previous = testScope
            val next = "once-" + UUID.randomUUID()
            testScope = next
            val storage = current(context)
            return AutoCloseable {
                check(testScope == next)
                try { storage.clearTemporary() } finally { testScope = previous }
            }
        }
    }
}
