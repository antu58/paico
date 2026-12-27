package com.paico.mobile

import org.junit.Assert.*
import org.junit.Test

internal const val fixtureWorkspace = "/api/v1/workspace"

class AppEditionTest {
    @Test fun publicEntry() {
        assertTrue(seatSubscriptionRequests.isEmpty())
        assertNull(AppEdition.subscription)
        for (path in listOf(fixtureWorkspace, "$fixtureWorkspace/delta?since=1", "$fixtureWorkspace/streams")) {
            assertEquals(path, AppEdition.route(path))
        }
    }
}
