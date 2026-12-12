package com.hoewo.networkbase.push

import android.os.Build

/**
 * Detects the Android device OEM brand and selects the highest-priority
 * official direct push channel (Xiaomi / OPPO / vivo / Honor -> fallback FCM).
 */
object DeviceVendorDetector {

    fun detectVendor(
        manufacturer: String = Build.MANUFACTURER.orEmpty(),
        brand: String = Build.BRAND.orEmpty()
    ): PushVendor {
        val m = manufacturer.trim().lowercase()
        val b = brand.trim().lowercase()
        val combined = "$m $b"
        return when {
            combined.contains("xiaomi") || combined.contains("redmi") || combined.contains("poco") || combined.contains("blackshark") ->
                PushVendor.XIAOMI
            combined.contains("oppo") || combined.contains("oneplus") || combined.contains("realme") ->
                PushVendor.OPPO
            combined.contains("vivo") || combined.contains("iqoo") ->
                PushVendor.VIVO
            combined.contains("honor") ->
                PushVendor.HONOR
            combined.contains("google") || combined.contains("samsung") || combined.contains("pixel") ->
                PushVendor.GOOGLE
            else -> PushVendor.OTHER
        }
    }

    fun preferredChannelForVendor(vendor: PushVendor, preferFcmOverseas: Boolean = false): PushChannel {
        if (preferFcmOverseas) return PushChannel.FCM
        return when (vendor) {
            PushVendor.XIAOMI -> PushChannel.XIAOMI
            PushVendor.OPPO -> PushChannel.OPPO
            PushVendor.VIVO -> PushChannel.VIVO
            PushVendor.HONOR -> PushChannel.HONOR
            PushVendor.GOOGLE, PushVendor.OTHER -> PushChannel.FCM
        }
    }

    /**
     * Selects the best available adapter for the current device, falling back to FCM
     * whenever an OEM adapter is not registered or unavailable on this ROM.
     */
    fun selectAdapter(
        adapters: Collection<PushChannelAdapter>,
        isAvailable: (PushChannelAdapter) -> Boolean,
        manufacturer: String = Build.MANUFACTURER.orEmpty(),
        brand: String = Build.BRAND.orEmpty(),
        preferFcmOverseas: Boolean = false
    ): PushChannelAdapter? {
        val vendor = detectVendor(manufacturer, brand)
        val preferred = preferredChannelForVendor(vendor, preferFcmOverseas)
        val byChannel = adapters.associateBy { it.channel }

        byChannel[preferred]?.takeIf(isAvailable)?.let { return it }
        byChannel[PushChannel.FCM]?.takeIf(isAvailable)?.let { return it }
        return adapters.firstOrNull(isAvailable)
    }
}
