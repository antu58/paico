package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class SystemZoneTest {
    @Test fun systemZoneChangesOnlyTimeZoneAndChecksOwner() = runBlocking {
        val writes = mutableListOf<JsonObject?>()
        var zone = "Europe/London"
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonObject {
                assertEquals("/api/v1/me/profile", path)
                if (method == "PATCH") {
                    writes += body
                    zone = requireNotNull(body).str("preferred_timezone")
                }
                return json("user_id" to "owner", "preferred_locale" to "en-US", "preferred_timezone" to zone)
            }
        }, "fixture")
        listOf("", "+08:00", "Invalid/City").forEach { assertNull(repo.syncZone("owner", it) { true }) }
        var owner = true
        assertNull(repo.syncZone("owner", "Asia/Shanghai") { owner.also { owner = false } })
        assertNull(repo.syncZone("other", "Asia/Shanghai") { true })
        assertNull(repo.syncZone("owner", "Asia/Shanghai") { false })
        assertTrue(writes.isEmpty())
        repeat(2) { assertEquals("Asia/Shanghai", repo.syncZone("owner", "Asia/Shanghai") { true }?.preferred_timezone) }
        assertEquals(listOf(json("preferred_timezone" to "Asia/Shanghai")), writes)
    }
}
