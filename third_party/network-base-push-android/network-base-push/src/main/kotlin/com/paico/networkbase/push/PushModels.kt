package com.paico.networkbase.push

enum class PushVendor(val wireValue: String) {
    GOOGLE("google"),
    XIAOMI("xiaomi"),
    OPPO("oppo"),
    VIVO("vivo"),
    HONOR("honor"),
    OTHER("other")
}

enum class PushChannel(val wireValue: String) {
    FCM("fcm"),
    XIAOMI("xiaomi"),
    OPPO("oppo"),
    VIVO("vivo"),
    HONOR("honor")
}

data class PushConfig(
    val baseUrl: String,
    val appId: String,
    val deviceId: String,
    val authTokenProvider: () -> String,
    val appVersion: String = "",
    val locale: String = "zh_CN",
    val preferFcmOverseas: Boolean = false,
    val maxRetryAttempts: Int = 3
)

data class PushMessageIntent(
    val deepLink: String?,
    val title: String?,
    val body: String?,
    val extras: Map<String, String>
)

data class NotificationChannelSpec(
    val id: String,
    val name: String,
    val description: String = "",
    val importanceHigh: Boolean = true
)
