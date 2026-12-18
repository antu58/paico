package com.paico.mobile

import android.app.Application
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.net.Uri
import com.google.gson.JsonObject
import com.google.gson.JsonPrimitive
import java.net.URI
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive

internal const val UPDATE_ACTION = "com.paico.mobile.OPEN_UPDATES"

internal data class AppUpdate(
    val id: String, val version: String, val build: Int, val beta: Boolean, val notes: String,
    val forced: Boolean, val url: String?
) {
    fun title(english: Boolean) = (if (english) "Version $version ($build) available" else "发现新版本 $version ($build)") +
        if (!beta) "" else if (english) " · Beta" else " · 测试版"

    fun shouldNotify(enabled: Boolean, notified: Set<String>) = enabled && id !in notified

    companion object {
        fun parse(response: JsonObject, beta: Boolean, dismissed: String?): AppUpdate? {
            if (response.get("has_update") != JsonPrimitive(true)) return null
            val latest = response.getAsJsonObject("latest") ?: return null
            val id = latest.str("release_id")
            val version = latest.str("version")
            val build = latest.str("build_number").toIntOrNull() ?: return null
            val forced = response.get("force_update") == JsonPrimitive(true)
            if (id.isBlank() || version.isBlank() || (id == dismissed && !forced) ||
                latest.str("channel") != (if (beta) "beta" else "stable")) return null
            val url = runCatching { URI(latest.str("external_url")) }.getOrNull()
                ?.takeIf { it.scheme == "https" && it.host != null && it.rawUserInfo == null }?.toString()
            return AppUpdate(id, version, build, beta, latest.str("release_notes").trim(), forced, url)
        }
    }
}

internal suspend fun AppModel.watchUpdates() {
    while (true) {
        checkUpdate()
        kotlinx.coroutines.delay(4 * 60 * 60 * 1000L)
    }
}

private suspend fun AppModel.checkUpdate() {
    val channel = if (betaUpdates) "beta" else "stable"
    val path = "/release/v1/public/apps/skiff/check?platform=android&arch=universal&channel=$channel" +
        "&current_version=${enc(BuildConfig.VERSION_NAME)}&current_build=${BuildConfig.VERSION_CODE}"
    val prefs = storage.settings()
    val next = runCatching {
        val reply = releaseTransport.send(path, "GET", null, emptyMap())
        AppUpdate.parse(reply.value.asJsonObject, betaUpdates, prefs.getString("dismissedUpdate", null))
    }.getOrElse { return }
    currentCoroutineContext().ensureActive()
    appUpdate = next
    if (next == null) return
    val context = getApplication<Application>()
    val manager = context.getSystemService(NotificationManager::class.java)
    val notified = prefs.getStringSet("notifiedUpdates", emptySet()).orEmpty()
    if (!next.shouldNotify(manager.areNotificationsEnabled(), notified)) return
    val channelID = "skiff-updates"
    runCatching {
        manager.createNotificationChannel(NotificationChannel(channelID, t("应用更新", "App updates"), NotificationManager.IMPORTANCE_HIGH))
        val intent = Intent(context, MainActivity::class.java).setAction(UPDATE_ACTION)
            .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
        val click = PendingIntent.getActivity(context, 0, intent, PendingIntent.FLAG_IMMUTABLE)
        manager.notify(channelID, 1, Notification.Builder(context, channelID)
            .setSmallIcon(R.drawable.ic_skiff_notification).setContentTitle(next.title(display.english()))
            .setContentText(next.notes.take(140)).setContentIntent(click).setAutoCancel(true).build())
        prefs.edit().putStringSet("notifiedUpdates", notified + next.id).apply()
    }
}

internal fun AppModel.openUpdate(url: String) {
    runCatching {
        getApplication<Application>().startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url))
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
    }.onFailure { showOperationToast("无法打开更新链接", "Could not open the update link", error = true) }
}
