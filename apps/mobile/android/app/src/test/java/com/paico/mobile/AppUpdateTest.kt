package com.paico.mobile

import org.junit.Assert.*
import org.junit.Test

class AppUpdateTest {
    private fun parse(link: String, forced: Boolean = false, dismissed: String? = null, beta: Boolean = true) =
        AppUpdate.parse(json("has_update" to true, "force_update" to forced, "latest" to json(
            "release_id" to "r12", "version" to "1.0.2", "build_number" to 12,
            "channel" to "beta", "external_url" to link, "release_notes" to "Faster startup"
        )), beta, dismissed)

    @Test fun updateRequiresSafeExternalLinkAndMatchingChannel() {
        val gateway = Gateway("https://gateway.example.org")
        val details = "/store/apps/details?id=${BuildConfig.BASE_APPLICATION_ID}"
        val link = "https://play.google.com$details"
        assertEquals("Version 1.0.2 (12) available · Beta", parse(link)?.title(true))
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
        assertNull(AppUpdate.parse(json("has_update" to false), false, null))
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
        assertTrue(runCatching { transport.checkRelease(false, null) }.exceptionOrNull() is ApiFailure)
        assertTrue(required)
        assertEquals("https://example.org:8443/download", Gateway("https://example.org:8443/").downloadPage)
        assertNull(Gateway("http://localhost").downloadPage)
        assertThrows(IllegalArgumentException::class.java) { Gateway("https://user@example.org") }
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
                "version" to version, "build_number" to BuildConfig.VERSION_CODE, "release_id" to "r", "channel" to "stable"
            )), false, null))
    }

    @Test fun notificationsRespectPermissionAndDismissalExceptForced() {
        assertNull(parse("", dismissed = "r12"))
        val update = requireNotNull(parse("", forced = true, dismissed = "r12"))
        assertTrue(update.shouldNotify(true, emptySet()))
        assertFalse(update.shouldNotify(false, emptySet()))
        assertFalse(update.shouldNotify(true, setOf("r12")))
    }
}
