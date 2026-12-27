package com.paico.mobile

internal object AppEdition {
    val subscription: SeatSubscription? = null
    val subscriptions = emptySet<String>()
    const val cloud = "云电脑"
    const val cloudEn = "Cloud Computer"
    const val storage = "云电脑空间"
    const val storageEn = "on your Cloud Computer"

    fun client(model: AppModel, api: Endpoint, sync: HostSync, extensions: HostExtensions?) =
        HostClient(sync, api, extensions ?: HostExtensions())

    fun route(path: String) = path
    fun isHostRequest(path: String) = false
    fun permitsTools(model: AppModel, node: Node) = true
    fun permitsSecrets(host: HostNode, page: HostSnapshot) = true
    fun observer(model: AppModel): AppObserver? = null
}

internal val Node.useCloudLabel get() = displayName == node_id
internal val HostNode.useCloudLabel get() = displayName == id
