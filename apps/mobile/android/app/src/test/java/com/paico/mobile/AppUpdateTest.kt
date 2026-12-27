package com.paico.mobile

import org.junit.Assert.*
import kotlinx.coroutines.*
import org.junit.Test

class AppUpdateTest {
    private val nextBuild = BuildConfig.VERSION_CODE + 2

    private fun parse(link: String, forced: Boolean = false, dismissed: String? = null, beta: Boolean = true) =
        AppUpdate.parse(json("has_update" to true, "force_update" to forced, "latest" to json(
            "release_id" to "r12", "version" to BuildConfig.VERSION_NAME, "build_number" to nextBuild,
            "platform" to "android", "arch" to "universal", "channel" to "beta", "external_url" to link, "release_notes" to "Faster startup"
        )), beta, Gateway())?.takeIf { it.visible(dismissed) }

    @Test fun updateRequiresSafeExternalLinkAndMatchingChannel() {
        val gateway = Gateway("https://gateway.example.org")
        val details = "/store/apps/details?id=${BuildConfig.BASE_APPLICATION_ID}"
        val link = "https://play.google.com$details"
        assertEquals("Version ${BuildConfig.VERSION_NAME} ($nextBuild) available · Beta", parse(link)?.title(true))
        for (forced in listOf(false, true)) {
            for (valid in listOf(link, "https://play.google.com:443$details"))
                assertEquals(valid, parse(valid, forced)?.updateURL(gateway, forced))
            for (bad in listOf("", "https://other.example.org/update", "http://play.google.com$details",
                "https://play.google.com.example.org$details", "https://user@play.google.com$details",
                "https://play.google.com:8443$details", "https://play.google.com/app$details", "$link.uitest",
                "$link&id=other", "https://gateway.example.org/download", "https://gateway.example.org/download?next=bad"))
                assertEquals(bad, if (forced) null else gateway.downloadPage, requireNotNull(parse(bad, forced)).updateURL(gateway, forced))
        }
        assertNull(parse(link, beta = false))
        assertNull(AppUpdate.parse(json("has_update" to false), false, Gateway()))
    }

    @Test fun anonymousCheckAndUpgradeRequired() = kotlinx.coroutines.runBlocking<Unit> {
        var required = false
        val transport = Transport { path, method, body, headers ->
            assertEquals("/release/v1/public/apps/paico/check?platform=android&arch=universal&channel=stable" +
                "&current_version=${BuildConfig.VERSION_NAME}&current_build=${BuildConfig.VERSION_CODE}", path)
            assertEquals("GET", method)
            assertNull(body)
            assertEquals(mapOf("Cache-Control" to "no-store"), headers)
            throw ApiFailure(426)
        }.withUpgradeGate { required = true }
        assertTrue(runCatching { transport.checkRelease(false, Gateway()) }.exceptionOrNull() is ApiFailure)
        assertTrue(required)
        assertEquals("https://example.org:8443/download", Gateway("https://example.org:8443/").downloadPage)
        assertNull(Gateway("http://localhost").downloadPage)
        assertThrows(IllegalArgumentException::class.java) { Gateway("https://user@example.org") }
    }

    @Test fun cancelledBetaCannotForceUpgradeWithLate426() = runBlocking {
        val started = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        var required = false
        val transport = Transport { path, _, _, _ ->
            if (path.contains("channel=beta")) {
                started.complete(Unit)
                withContext(NonCancellable) { release.await() }
                throw ApiFailure(426)
            }
            HttpReply(json("has_update" to false))
        }.withUpgradeGate { required = true }
        val old = launch { transport.releases(true, Gateway()) }
        started.await()
        old.cancel()
        assertEquals(ReleaseResult(null, false), transport.releases(false, Gateway()))
        release.complete(Unit)
        old.join()
        assertFalse(required)
    }

    @Test fun staleChannelAndInvalidChecksCannotOverwriteGate() {
        val forced = requireNotNull(parse("", forced = true))
        assertFalse(acceptRelease(true, false, null, forced))
        assertFalse(acceptRelease(false, true, forced, null))
        assertFalse(acceptRelease(true, true, forced, parse("", forced = true, beta = false)))
        assertFalse(acceptRelease(true, true, forced, parse("")))
        assertTrue(acceptRelease(true, true, forced, forced))
        assertTrue(acceptRelease(true, true, null, forced))
    }

    @Test fun staleReleasesCannotForceUpgrade() {
        for (version in listOf("0.9.9", "bad", BuildConfig.VERSION_NAME))
            assertNull(AppUpdate.parse(json("has_update" to true, "force_update" to true, "latest" to json(
                "platform" to "android", "arch" to "any", "version" to version, "build_number" to BuildConfig.VERSION_CODE, "release_id" to "r", "channel" to "stable"
            )), false, Gateway()))
    }

    @Test fun notificationsRespectPermissionAndDismissalExceptForced() {
        assertNull(parse("", dismissed = "r12"))
        val update = requireNotNull(parse("", forced = true, dismissed = "r12"))
        assertTrue(update.shouldNotify(true, emptySet()))
        assertFalse(update.shouldNotify(false, emptySet()))
        assertFalse(update.shouldNotify(true, setOf("r12")))
    }

    @Test fun betaIncludesStableAndComparesVersionThenBuild() = kotlinx.coroutines.runBlocking<Unit> {
        val gateway = Gateway("https://gateway.example.org")
        var betaBuild = nextBuild
        var betaVersion = BuildConfig.VERSION_NAME
        var touched = 0
        var arch = "universal"
        var platform = "android"
        val transport = Transport { path, _, _, _ ->
            val beta = path.contains("channel=beta")
            if (beta) touched++
            val channel = if (beta) "beta" else "stable"
            HttpReply(json("has_update" to true, "force_update" to !beta, "latest" to json(
                "platform" to if (beta) platform else "android", "arch" to if (beta) arch else "any",
                "version" to if (beta) betaVersion else BuildConfig.VERSION_NAME, "release_id" to channel,
                "build_number" to if (beta) betaBuild else nextBuild, "channel" to channel)))
        }
        assertEquals("stable", transport.releases(false, gateway).update?.id)
        assertEquals(0, touched)
        assertEquals("stable", transport.releases(true, gateway).update?.id)
        betaBuild = nextBuild - 1
        assertEquals("stable", transport.releases(true, gateway).update?.id)
        betaBuild = nextBuild + 1
        val winner = requireNotNull(transport.releases(true, gateway).update)
        assertEquals("beta", winner.id)
        assertTrue(winner.forced)
        betaBuild = 1
        betaVersion = "${BuildConfig.VERSION_NAME.substringBefore('.').toInt() + 1}.0.0"
        assertEquals("beta", transport.releases(true, gateway).update?.id)
        arch = "x64"
        assertTrue(transport.releases(true, gateway).failed)
        arch = "any"
        platform = "ios"
        val partial = transport.releases(true, gateway)
        assertTrue(partial.failed)
        assertEquals("stable", partial.update?.id)
    }

    @Test fun apkRequiresPinnedPathAndIntegrity() = kotlinx.coroutines.runBlocking<Unit> {
        val gateway = Gateway("https://gateway.example.org")
        val id = "b".repeat(32)
        val path = "/release/v1/public/apps/paico/artifacts/$id/download"
        val hash = sha256("abc".byteInputStream())
        fun candidate(url: String, arch: String = "universal") = json(
            "id" to id, "filename" to "fixture.apk", "kind" to "apk", "arch" to arch,
            "size_bytes" to 3, "sha256" to hash, "download_url" to url
        ).updateApk(gateway)
        val apk = requireNotNull(candidate(path))
        assertEquals(apk, candidate(gateway.canonical + path, "any"))
        assertNull(candidate(path, "arm64"))
        for (bad in listOf("https://other.example.org$path", "//$path", "$path?x=y", "$path#x",
            path.replace(id, "d".repeat(32)), "https://user@gateway.example.org$path"))
            assertNull(bad, candidate(bad))
        val file = java.io.File.createTempFile("apk-test", ".tmp")
        try {
            for (bad in listOf("ab", "abd", "abcd")) {
                assertTrue(runCatching { apk.receive(bad.byteInputStream(), file) {} }.isFailure)
            }
            var progress = 0
            apk.receive("abc".byteInputStream(), file) { progress = it }
            assertEquals(100, progress)
            assertEquals(hash, file.sha256())
        } finally { file.delete() }
    }
}
