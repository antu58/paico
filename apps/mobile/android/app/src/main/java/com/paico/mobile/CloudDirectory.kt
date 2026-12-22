package com.paico.mobile

import androidx.compose.runtime.*
import kotlinx.coroutines.*

// Main-thread only. One Repository per gateway, signed-in owner and login generation.
internal class CloudDirectory {
    val execution = CloudRead<ExecutionDirectory>(retain = true)
    private val summaries = mutableMapOf<String?, CloudRead<CloudCatalog>>()
    private val models = mutableMapOf<Pair<Boolean, String>, Pair<String, CloudRead<List<CloudModel>>>>()

    fun summary(bot: String?) = summaries.getOrPut(bot) { CloudRead() }

    fun models(chat: Boolean, id: String, revision: String): CloudRead<List<CloudModel>> {
        val key = chat to id
        models[key]?.let { (old, entry) ->
            if (old == revision) return entry
            entry.invalidate()
        }
        return CloudRead<List<CloudModel>>().also { models[key] = revision to it }
    }

    fun invalidate(bot: String? = null) {
        if (bot != null) summaries[bot]?.invalidate()
        else {
            execution.invalidate()
            summaries.values.forEach { it.invalidate() }
            models.values.forEach { it.second.invalidate() }
        }
    }
}

internal class CloudRead<T : Any>(private val retain: Boolean = false, private val now: () -> Long = { android.os.SystemClock.elapsedRealtime() }) {
    private var fetched = 0L
    private var last by mutableStateOf<T?>(null)
    private var pending: Deferred<T>? = null
    var generation by mutableIntStateOf(0)
        private set
    var failed by mutableStateOf(false)
        private set
    var verified by mutableStateOf(false)
        private set
    val value get() = last?.takeIf { retain || now() - fetched < 300_000 }
    val fresh get() = verified && now() - fetched < 60_000

    fun revalidate() {
        if (!fresh && pending?.isActive != true) invalidate()
    }

    fun invalidate() {
        verified = false
        failed = false
        generation++
        pending?.cancel()
        pending = null
    }

    suspend fun read(load: suspend () -> T) = supervisorScope {
        if (fresh) return@supervisorScope
        val task = pending?.takeUnless { it.isCancelled } ?: async(start = CoroutineStart.LAZY) { load() }.also {
            verified = false
            failed = false
            pending = it
        }
        try {
            val result = task.await()
            if (pending === task) {
                last = result
                fetched = now()
                verified = true
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: SessionExpired) {
            throw e
        } catch (_: Exception) {
            if (pending === task) failed = true
        } finally {
            if (pending === task && !task.isActive) pending = null
        }
    }
}
