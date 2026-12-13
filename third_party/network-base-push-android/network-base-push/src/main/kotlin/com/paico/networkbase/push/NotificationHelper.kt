package com.paico.networkbase.push

import android.Manifest
import android.app.Activity
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat

object NotificationHelper {

    const val DEFAULT_CHANNEL_ID = "default_messages"
    const val DEFAULT_CHANNEL_NAME = "消息通知"

    /**
     * Checks Android 13+ (API 33) POST_NOTIFICATIONS runtime permission.
     * Always returns true on API < 33.
     */
    fun hasNotificationPermission(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
            return true
        }
        return ContextCompat.checkSelfPermission(
            context,
            Manifest.permission.POST_NOTIFICATIONS
        ) == PackageManager.PERMISSION_GRANTED
    }

    /**
     * Requests Android 13+ POST_NOTIFICATIONS permission if not yet granted.
     */
    fun requestNotificationPermission(activity: Activity, requestCode: Int = 9401): Boolean {
        if (hasNotificationPermission(activity)) {
            return true
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            ActivityCompat.requestPermissions(
                activity,
                arrayOf(Manifest.permission.POST_NOTIFICATIONS),
                requestCode
            )
        }
        return false
    }

    /**
     * Registers default and product-specific NotificationChannels on Android 8+ (API 26+).
     */
    fun ensureNotificationChannels(
        context: Context,
        channels: List<NotificationChannelSpec> = listOf(
            NotificationChannelSpec(DEFAULT_CHANNEL_ID, DEFAULT_CHANNEL_NAME, "通用私信与系统提醒")
        )
    ) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val manager = context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager ?: return
        for (spec in channels) {
            val importance = if (spec.importanceHigh) {
                NotificationManager.IMPORTANCE_HIGH
            } else {
                NotificationManager.IMPORTANCE_DEFAULT
            }
            val channel = NotificationChannel(spec.id, spec.name, importance).apply {
                description = spec.description
            }
            manager.createNotificationChannel(channel)
        }
    }

    /**
     * Parses a notification click Intent (from FCM, Xiaomi, OPPO, vivo, or Honor)
     * into a unified PushMessageIntent with normalized `deepLink` and `extras`.
     */
    fun parseIntent(intent: Intent?): PushMessageIntent? {
        if (intent == null) return null
        val extrasMap = mutableMapOf<String, String>()
        val bundle = intent.extras
        if (bundle != null) {
            for (key in bundle.keySet()) {
                val value = bundle.get(key)
                if (value != null) {
                    extrasMap[key] = value.toString()
                }
            }
        }
        val uriString = intent.dataString
        return parseExtras(extrasMap, uriString)
    }

    /**
     * Pure JVM-testable payload normalizer across all official Android push channels.
     */
    fun parseExtras(extras: Map<String, String>, intentUri: String? = null): PushMessageIntent {
        val deepLink = extras["deep_link"]
            ?: extras["extra.deep_link"]
            ?: extras["click_action_url"]
            ?: extras["skipContent"]
            ?: intentUri?.takeIf { it.isNotBlank() }

        val title = extras["title"] ?: extras["gcm.notification.title"]
        val body = extras["body"] ?: extras["content"] ?: extras["description"] ?: extras["gcm.notification.body"]
        return PushMessageIntent(
            deepLink = deepLink?.takeIf { it.isNotBlank() },
            title = title,
            body = body,
            extras = extras.toMap()
        )
    }
}
