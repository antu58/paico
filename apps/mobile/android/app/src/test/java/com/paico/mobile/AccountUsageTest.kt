package com.paico.mobile

import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test

class AccountUsageTest {
    @Test fun tokenFormatting() {
        val cases = listOf(
            0L to "0", 547L to "547", 999L to "999",
            1000L to "1.0K", 1050L to "1.1K", 12935L to "12.9K",
            999949L to "999.9K", 999950L to "1.0M", 999999L to "1.0M",
            1000000L to "1.0M", 1049999L to "1.0M", 1050000L to "1.1M",
            1200000L to "1.2M", 1000000000L to "1000.0M", 9007199254740991L to "9007199254.7M",
            Long.MAX_VALUE to "9223372036854.8M"
        )
        for ((value, expected) in cases) assertEquals(value.toString(), expected, formatTokenUsage(value))
    }

    @Test fun totalsCountEachTokenOnce() {
        assertEquals(21L, PeriodUsage(7, 14, mapOf("A" to 20, "B" to 1)).total)
        assertEquals(0L, PeriodUsage(0, 0, emptyMap()).total)
        assertThrows(IllegalArgumentException::class.java) { PeriodUsage(1, 1, mapOf("A" to 1)) }
        assertThrows(IllegalArgumentException::class.java) { UsageAllowance(-1, 100) }
        assertThrows(ArithmeticException::class.java) { PeriodUsage(Long.MAX_VALUE, 1, emptyMap()) }
    }

    @Test fun aConfirmedReadIsReusedUntilNewUsageOrReconnect() = runBlocking {
        val summary = UsageRead<Int>()
        var calls = 0
        summary.load(this, { true }) { ++calls }
        summary.pause()
        summary.load(this, { true }) { ++calls }
        assertEquals(1, calls)
        assertEquals(1, summary.result?.getOrThrow())
        val stale = CompletableDeferred<Int>()
        summary.load(this, { true }, revision = 1) { stale.await() }
        summary.pause()
        summary.load(this, { true }, revision = 1) { ++calls }
        stale.complete(99)
        yield()
        assertEquals(2, summary.result?.getOrThrow())
        summary.pause()
        summary.load(this, { true }, revision = 1) { ++calls }
        assertEquals(2, calls)
    }

    @Test fun gateCoalescingFailureAndLateCompletion() = runBlocking {
        var calls = 0
        val read = UsageRead<Int>()
        val slow = CompletableDeferred<Int>()
        read.load(this, { false }) { ++calls }
        assertEquals(0, calls)
        repeat(3) { read.load(this, { true }) { calls++; slow.await() } }
        assertEquals(1, calls)
        val other = UsageRead<Int>()
        other.load(this, { true }) { 30 }
        slow.complete(1)
        yield()
        read.load(this, { true }) { ++calls }
        assertEquals(1, calls)
        assertEquals(1, read.result!!.getOrThrow())
        assertEquals(30, other.result!!.getOrThrow())
        val failed = UsageRead<Int>()
        repeat(3) { failed.load(this, { true }) {
            if (++calls == 2) throw ApiFailure(502)
            if (calls == 3) throw java.io.IOException()
            7
        } }
        assertNull(failed.result)
        withTimeout(5000) { while (failed.result == null) delay(10) }
        assertEquals(7, failed.result!!.getOrThrow())
        assertEquals(4, calls)
    }

    @Test fun cacheFollowsLoginAndCancelsOnRevocation() = runBlocking {
        val store = AccountUsageStore(this)
        val me = HostAccount("fixture", "owner", 1)
        store.update(me)
        val current = store.session!!
        store.update(me)
        assertSame(current, store.session)
        current.summary.load(current.scope, { true }) { awaitCancellation() }
        store.update(me.copy(userId = "another"))
        assertFalse(current.scope.isActive)
        assertNull(store.session!!.summary.result)
        val other = store.session!!
        store.update(null)
        assertFalse(other.scope.isActive)
        assertNull(store.session)
    }
}
