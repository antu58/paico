package com.paico.mobile

import androidx.compose.runtime.Composable

internal enum class HostSlot(val key: String, val permission: String) {
    Acquire("host.acquire", "host_acquisition"),
    NodeDetail("node.detail", "node_detail"),
    Account("account.extensions", "account_extensions"),
    Destinations("file.destinations", "file_destinations")
}

/** Registration is compiled into the app. A server flag cannot supply a renderer. */
internal class HostExtensions(private val registered: Map<HostSlot, @Composable () -> Unit> = emptyMap()) {
    fun resolve(slot: HostSlot, sync: HostSync): (@Composable () -> Unit)? =
        registered[slot]?.takeIf { sync.current?.onboarding?.extensions?.contains(slot) == true }
}
