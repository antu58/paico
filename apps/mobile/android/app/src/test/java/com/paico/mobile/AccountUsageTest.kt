package com.paico.mobile

import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test

class AccountUsageTest {
    @Test fun totalsCountEachTokenOnce() {
        assertEquals(21L, PeriodUsage(7, 14, mapOf("A" to 20, "B" to 1)).total)
        assertEquals(0L, PeriodUsage(0, 0, emptyMap()).total)
        assertThrows(IllegalArgumentException::class.java) { PeriodUsage(1, 1, mapOf("A" to 1)) }
        assertThrows(IllegalArgumentException::class.java) { UsageAllowance(-1, 100) }
        assertThrows(ArithmeticException::class.java) { PeriodUsage(Long.MAX_VALUE, 1, emptyMap()) }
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
        repeat(3) { failed.load(this, { true }) { calls++; error("unavailable") } }
        assertEquals(2, calls)
        assertTrue(failed.result!!.isFailure)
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
