package com.paico.mobile

import kotlinx.coroutines.Job
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.yield
import org.junit.Assert.*
import org.junit.Test
import kotlin.coroutines.Continuation
import kotlin.coroutines.resume
import kotlin.coroutines.suspendCoroutine

class SecretReadRequestsTest {
    @Test fun lateViewCannotCopyOrClearNewRequest() = runBlocking {
        val requests = SecretReadRequests()
        var value = ""
        var cleared = 0
        lateinit var stale: Continuation<String>
        lateinit var latest: Continuation<String>
        lateinit var firstJob: Job
        requests.launch(this, { cleared++ }) { current ->
            firstJob = coroutineContext[Job]!!
            val result = suspendCoroutine<String> { stale = it }
            if (current()) value = result
        }
        yield()
        requests.cancel()
        assertTrue(firstJob.isCancelled)
        requests.launch(this, { cleared++ }) { current ->
            val result = suspendCoroutine<String> { latest = it }
            if (current()) value = result
        }
        yield()
        stale.resume("old")
        yield()
        assertEquals("", value)
        assertEquals(0, cleared)
        latest.resume("rotated")
        yield()
        assertEquals("rotated", value)
        assertEquals(1, cleared)
        requests.cancel()
    }
}
