package com.paico.mobile

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.async
import kotlinx.coroutines.Job
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive

// Main-thread only. AppModel resets this on identity, gateway session or management changes.
internal class CloudDirectory(private val scope: CoroutineScope, private val now: () -> Long = { System.nanoTime() / 1_000_000 }) {
    data class Key(val id: String, val provider: String, val revision: String)
    data class Snapshot(val rows: List<CloudModel>, val at: Long)
    private val snapshots = mutableMapOf<Key, Snapshot>()
    private val requests = mutableMapOf<Key, Deferred<Snapshot>>()
    private var listing: Deferred<CloudCatalog>? = null
    private var generation = -1L

    fun invalidateListing() {
        listing?.cancel()
        listing = null
    }

    fun reset() {
        invalidateListing()
        requests.values.toList().forEach { it.cancel() }
        requests.clear()
        snapshots.clear()
    }

    suspend fun catalog(repo: Repository, refresh: Long): CloudCatalog {
        if (generation != refresh) {
            invalidateListing()
            generation = refresh
        }
        listing?.let { return it.await() }
        val request = scope.async(start = CoroutineStart.LAZY) {
            try {
                val result = repo.cloudAgents()
                currentCoroutineContext().ensureActive()
                val active = result.accounts.filter { it.ready }.map { it.directoryKey }.toSet()
                snapshots.keys.retainAll(active)
                (requests.keys - active).forEach { requests.remove(it)?.cancel() }
                result
            } finally {
                if (listing == coroutineContext[Job]) listing = null
            }
        }
        listing = request
        return request.await()
    }

    fun remaining(snapshot: Snapshot) = 300_000 - (now() - snapshot.at)
    fun snapshot(key: Key) = snapshots[key]?.takeIf { remaining(it) > 0 }
    fun fresh(snapshot: Snapshot) = now() - snapshot.at < 60_000

    suspend fun models(repo: Repository, key: Key, force: Boolean = false): Snapshot {
        requests[key]?.let { return it.await() }
        if (!force) snapshot(key)?.takeIf(::fresh)?.let { return it }
        val request = scope.async(start = CoroutineStart.LAZY) {
            try {
                val rows = repo.cloudModels(key.id, refresh = force)
                currentCoroutineContext().ensureActive()
                Snapshot(rows, now()).also {
                    if (rows.isEmpty()) snapshots.remove(key) else snapshots[key] = it
                }
            } catch (e: Exception) {
                currentCoroutineContext().ensureActive()
                when (CloudCode.from(e)) {
                    CloudCode.AuthRequired, CloudCode.AgentMissing, CloudCode.PlatformManaged -> snapshots.remove(key)
                    else -> Unit
                }
                throw e
            } finally {
                if (requests[key] == coroutineContext[Job]) requests.remove(key)
            }
        }
        requests[key] = request
        return request.await()
    }
}

internal val CloudAccount.directoryKey get() = CloudDirectory.Key(id, provider, revision)
