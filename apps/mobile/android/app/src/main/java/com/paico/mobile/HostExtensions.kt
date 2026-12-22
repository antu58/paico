package com.paico.mobile

import androidx.compose.runtime.Composable

internal enum class HostSlot(val key: String, val permission: String) {
    Acquire("host.acquire", "host_acquisition"),
    NodeListBanner("node.list.banner", "node.list.banner"),
    NodeDetail("node.detail", "node_detail"),
    Account("account.extensions", "account_extensions"),
    Destinations("file.destinations", "file_destinations")
}

/** Registration is compiled into the app. A server flag cannot supply a renderer. */
internal class HostExtensions(
    private val registered: Map<HostSlot, @Composable () -> Unit> = emptyMap(),
    private val managedAgents: ((HostNode) -> (@Composable () -> Unit)?)? = null
) {
    fun managedAgentSection(nodeId: String, sync: HostSync): (@Composable () -> Unit)? {
        val current = sync.current ?: return null
        if (HostSlot.NodeDetail !in current.onboarding.extensions) return null
        val node = current.nodes[nodeId]?.takeIf { it.attached && it.owned && it.deviceType == "cloud" } ?: return null
        return managedAgents?.invoke(node)
    }

    fun resolve(slot: HostSlot, sync: HostSync): (@Composable () -> Unit)? =
        registered[slot]?.takeIf { sync.current?.onboarding?.extensions?.contains(slot) == true }
}
