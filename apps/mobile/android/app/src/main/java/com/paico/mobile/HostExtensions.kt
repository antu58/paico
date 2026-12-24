package com.paico.mobile

import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.remember

internal enum class HostSlot(val key: String, val permission: String) {
    Acquire("host.acquire", "host_acquisition"),
    NodeListBanner("node.list.banner", "node.list.banner"),
    NodeDetail("node.detail", "node_detail"),
    Account("account.extensions", "account_extensions")
}

/** On the main thread, after server confirmation and before dismissal, pass only the stable node ID. */
internal class HostAcquisitionContext(private val now: () -> Long, accept: (String) -> Unit) {
    private val main = Thread.currentThread()
    private var expires = Long.MAX_VALUE
    val onHostAcquired: (String) -> Unit = { id ->
        if (Thread.currentThread() === main && now() < expires) accept(id)
    }

    internal fun detach() { expires = now() + HostSync.ACQUISITION_MS }
}

/** Registration is compiled into the app. A server flag cannot supply a renderer. */
internal class HostExtensions(
    private val registered: Map<HostSlot, @Composable () -> Unit> = emptyMap(),
    private val acquisition: Map<HostSlot, @Composable (HostAcquisitionContext) -> Unit> = emptyMap(),
    val memorySummary: (MemoryLease) -> com.google.gson.JsonObject? = { it.summary },
    private val managedAgents: ((HostNode) -> (@Composable () -> Unit)?)? = null
) {
    fun acquisitionSlot(slot: HostSlot, sync: HostSync) = acquisition[slot]?.takeIf { sync.canAcquire(slot) }

    @Composable
    fun Acquisition(slot: HostSlot, sync: HostSync, refresh: () -> Unit) {
        val render = acquisition[slot]?.takeIf { sync.showsEntry(slot) } ?: return
        val operation = sync.acquisitionId
        val context = remember(sync, slot, operation) { sync.acquisitionContext(slot, refresh) } ?: return
        DisposableEffect(context) { onDispose { context.detach() } }
        render(context)
    }

    fun managedAgentSection(nodeId: String, sync: HostSync): (@Composable () -> Unit)? {
        val page = sync.baseline ?: return null
        if (HostSlot.NodeDetail !in page.onboarding.extensions) return null
        val node = page.nodes[nodeId]?.takeIf { it.attached && it.owned && it.deviceType == "cloud" } ?: return null
        if (!node.managedModels && sync.deviceDisplay?.nodes?.get(nodeId) == null) return null
        return managedAgents?.invoke(node)
    }

    fun resolve(slot: HostSlot, sync: HostSync): (@Composable () -> Unit)? {
        val page = if (slot == HostSlot.Account) sync.baseline else sync.current
        return registered[slot]?.takeIf { page?.onboarding?.extensions?.contains(slot) == true }
    }
}
