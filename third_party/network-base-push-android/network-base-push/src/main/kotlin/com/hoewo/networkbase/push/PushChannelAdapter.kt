package com.hoewo.networkbase.push

import android.content.Context

/**
 * Plugin interface for official Android push channels (FCM, Xiaomi, OPPO, vivo, Honor).
 * Host applications can plug in any combination of official vendor SDKs without
 * coupling the core library to closed-source proprietary AARs.
 */
interface PushChannelAdapter {
    val channel: PushChannel
    val vendor: PushVendor
    fun isAvailable(context: Context?): Boolean
    fun register(context: Context?, onToken: (String) -> Unit, onError: (Throwable) -> Unit)
    fun unregister(context: Context?)
}

/**
 * Functional delegate used by official vendor adapters to bridge their SDK calls
 * (for example MiPushClient, HeytapPushManager, vivo PushClient, HonorPushClient,
 * or FirebaseMessaging) with zero compile-time dependency on closed-source AARs.
 */
interface VendorSdkBridge {
    fun isSupported(context: Context?): Boolean = true
    fun fetchToken(context: Context?, onToken: (String) -> Unit, onError: (Throwable) -> Unit)
    fun revokeToken(context: Context?) {}
}

/**
 * Standard Google Firebase Cloud Messaging (FCM) channel adapter.
 * Wire `bridge` to `FirebaseMessaging.getInstance().token` in your host app.
 */
class FcmChannelAdapter(
    private val bridge: VendorSdkBridge
) : PushChannelAdapter {
    override val channel: PushChannel = PushChannel.FCM
    override val vendor: PushVendor = PushVendor.GOOGLE

    override fun isAvailable(context: Context?): Boolean = bridge.isSupported(context)

    override fun register(context: Context?, onToken: (String) -> Unit, onError: (Throwable) -> Unit) {
        bridge.fetchToken(context, onToken, onError)
    }

    override fun unregister(context: Context?) {
        bridge.revokeToken(context)
    }
}

/** Official Xiaomi MiPush bridge adapter (MiPushClient.registerPush / getRegId). */
class XiaomiPushAdapter(
    private val bridge: VendorSdkBridge
) : PushChannelAdapter {
    override val channel: PushChannel = PushChannel.XIAOMI
    override val vendor: PushVendor = PushVendor.XIAOMI

    override fun isAvailable(context: Context?): Boolean = bridge.isSupported(context)

    override fun register(context: Context?, onToken: (String) -> Unit, onError: (Throwable) -> Unit) {
        bridge.fetchToken(context, onToken, onError)
    }

    override fun unregister(context: Context?) {
        bridge.revokeToken(context)
    }
}

/** Official OPPO Push bridge adapter (HeytapPushManager.register / getRegisterID). */
class OppoPushAdapter(
    private val bridge: VendorSdkBridge
) : PushChannelAdapter {
    override val channel: PushChannel = PushChannel.OPPO
    override val vendor: PushVendor = PushVendor.OPPO

    override fun isAvailable(context: Context?): Boolean = bridge.isSupported(context)

    override fun register(context: Context?, onToken: (String) -> Unit, onError: (Throwable) -> Unit) {
        bridge.fetchToken(context, onToken, onError)
    }

    override fun unregister(context: Context?) {
        bridge.revokeToken(context)
    }
}

/** Official vivo Push bridge adapter (PushClient.getInstance(ctx).turnOnPush / getRegId). */
class VivoPushAdapter(
    private val bridge: VendorSdkBridge
) : PushChannelAdapter {
    override val channel: PushChannel = PushChannel.VIVO
    override val vendor: PushVendor = PushVendor.VIVO

    override fun isAvailable(context: Context?): Boolean = bridge.isSupported(context)

    override fun register(context: Context?, onToken: (String) -> Unit, onError: (Throwable) -> Unit) {
        bridge.fetchToken(context, onToken, onError)
    }

    override fun unregister(context: Context?) {
        bridge.revokeToken(context)
    }
}

/** Official Honor Push bridge adapter (HonorPushClient.getInstance().getPushToken). */
class HonorPushAdapter(
    private val bridge: VendorSdkBridge
) : PushChannelAdapter {
    override val channel: PushChannel = PushChannel.HONOR
    override val vendor: PushVendor = PushVendor.HONOR

    override fun isAvailable(context: Context?): Boolean = bridge.isSupported(context)

    override fun register(context: Context?, onToken: (String) -> Unit, onError: (Throwable) -> Unit) {
        bridge.fetchToken(context, onToken, onError)
    }

    override fun unregister(context: Context?) {
        bridge.revokeToken(context)
    }
}
