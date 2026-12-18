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
        val link = "https://example.org/app?ref=test"
        val update = requireNotNull(parse(link))
        assertEquals(link, update.url)
        assertEquals("Version 1.0.2 (12) available · Beta", update.title(true))
        for (bad in listOf("", "http://example.org", "https://user@example.org", "intent://app", "https:///app"))
            assertNull(parse(bad)?.url)
        assertNull(parse(link, beta = false))
        assertNull(AppUpdate.parse(json("has_update" to false), false, null))
    }

    @Test fun notificationsRespectPermissionAndDismissalExceptForced() {
        assertNull(parse("", dismissed = "r12"))
        val update = requireNotNull(parse("", forced = true, dismissed = "r12"))
        assertTrue(update.shouldNotify(true, emptySet()))
        assertFalse(update.shouldNotify(false, emptySet()))
        assertFalse(update.shouldNotify(true, setOf("r12")))
    }
}
