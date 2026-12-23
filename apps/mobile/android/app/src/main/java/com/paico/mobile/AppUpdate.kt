package com.paico.mobile

import android.app.Application
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.net.Uri
import androidx.lifecycle.viewModelScope
import com.google.gson.JsonObject
import com.google.gson.JsonPrimitive
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive

internal const val UPDATE_ACTION = "com.paico.mobile.OPEN_UPDATES"

internal val Gateway.downloadPage: String?
    get() = if (canonical.startsWith("https://")) "$canonical/download" else null

internal fun Transport.withUpgradeGate(required: () -> Unit) = Transport { path, method, body, headers ->
    try {
        send(path, method, body, headers)
    } catch (failure: ApiFailure) {
        if (failure.status == 426) {
            currentCoroutineContext().ensureActive()
            required()
        }
        throw failure
    }
}

internal data class AppUpdate(
    val id: String, val version: String, val build: Int, val beta: Boolean, val notes: String,
    val forced: Boolean, private val externalUrl: String?, val apk: UpdateApk? = null
) {
    fun updateURL(gateway: Gateway, required: Boolean): String? = when (externalUrl) {
        "https://play.google.com$details", "https://play.google.com:443$details" -> externalUrl
        else -> gateway.downloadPage.takeUnless { required }
    }

    fun title(english: Boolean) = (if (english) "Version $version ($build) available" else "发现新版本 $version ($build)") +
        if (beta) " · Beta" else if (english) " · Stable" else " · 正式版"

    fun visible(dismissed: String?) = forced || id != dismissed

    fun shouldNotify(enabled: Boolean, notified: Set<String>) = enabled && id !in notified

    companion object {
        private const val details = "/store/apps/details?id=${BuildConfig.BASE_APPLICATION_ID}"

        fun parse(response: JsonObject, beta: Boolean, gateway: Gateway): AppUpdate? {
            if (response.get("has_update") != JsonPrimitive(true)) return null
            val latest = response.getAsJsonObject("latest") ?: return null
            if (latest.str("platform") != "android" || latest.str("arch") !in listOf("universal", "any")) return null
            val id = latest.str("release_id")
            val version = latest.str("version")
            val build = latest.str("build_number").toIntOrNull() ?: return null
            val forced = response.get("force_update") == JsonPrimitive(true)
            if (!version.matches(Regex("""\d+\.\d+\.\d+""")) || build < 0) return null
            if (id.isBlank() || latest.str("channel") != (if (beta) "beta" else "stable")) return null
            val parts = version.split('.').map { it.toIntOrNull() ?: return null } + build
            if (compareBuild(parts, BuildConfig.VERSION_NAME.split('.').map(String::toInt) + BuildConfig.VERSION_CODE) <= 0) return null
            return AppUpdate(id, version, build, beta, latest.str("release_notes").trim(), forced, latest.str("external_url"),
                latest.rows("artifacts").firstNotNullOfOrNull { it.updateApk(gateway) })
        }
    }
}

private fun compareBuild(left: List<Int>, right: List<Int>): Int {
    for (i in left.indices) if (left[i] != right[i]) return left[i].compareTo(right[i])
    return 0
}

internal suspend fun AppModel.watchUpdates() {
    while (true) {
        checkUpdate(manual = false)
        kotlinx.coroutines.delay(4 * 60 * 60 * 1000L)
    }
}

internal suspend fun Transport.checkRelease(beta: Boolean, gateway: Gateway): AppUpdate? {
    val channel = if (beta) "beta" else "stable"
    val path = "/release/v1/public/apps/paico/check?platform=android&arch=universal&channel=$channel" +
        "&current_version=${enc(BuildConfig.VERSION_NAME)}&current_build=${BuildConfig.VERSION_CODE}"
    val reply = send(path, "GET", null, mapOf("Cache-Control" to "no-store"))
    val result = reply.value.asJsonObject
    if (result.get("has_update") == JsonPrimitive(false) && result.get("force_update") != JsonPrimitive(true)) return null
    return requireNotNull(AppUpdate.parse(result, beta, gateway))
}

internal fun acceptRelease(checkedBeta: Boolean, activeBeta: Boolean, current: AppUpdate?, next: AppUpdate?) =
    checkedBeta == activeBeta && (current?.forced != true || next?.forced == true)

internal enum class UpdateCheck { Idle, Checking, Current, Failed }

internal data class ReleaseResult(val update: AppUpdate?, val failed: Boolean)

internal suspend fun Transport.releases(beta: Boolean, gateway: Gateway): ReleaseResult = coroutineScope {
    val checks = (if (beta) listOf(false, true) else listOf(false))
        .map { async { runCatching { checkRelease(it, gateway) } } }.map { it.await() }
    val versions = checks.mapNotNull { it.getOrNull() }
    // Stable comes first and wins a tie. Either channel can require an upgrade.
    val best = versions.maxWithOrNull { a, b ->
        val left = a.version.split('.').map(String::toInt) + a.build
        val right = b.version.split('.').map(String::toInt) + b.build
        compareBuild(left, right)
    }
    ReleaseResult(best?.copy(forced = versions.any { it.forced }), checks.any { it.isFailure })
}

private const val channelID = "skiff-updates"

private fun AppModel.cancelUpdateNotice() {
    getApplication<Application>().getSystemService(NotificationManager::class.java).cancel(channelID, 1)
}

internal fun AppModel.clearUpdate() {
    updateJob?.cancel()
    updateCheck = UpdateCheck.Idle
    appUpdate = null
    apkDownload = ApkDownload()
    linkFailed = false
    cancelUpdateNotice()
}

internal fun AppModel.checkUpdate(manual: Boolean) {
    if (updateCheck == UpdateCheck.Checking || apkDownload.busy || openingUpdate) return
    if (gateway.downloadPage == null) { updateCheck = UpdateCheck.Failed; return }
    val beta = betaUpdates
    val prefs = storage.settings()
    updateCheck = UpdateCheck.Checking
    updateJob = viewModelScope.launch {
        val result = releaseTransport.releases(beta, gateway)
        ensureActive()
        val next = result.update
        updateCheck = when {
            result.failed -> UpdateCheck.Failed
            next == null -> UpdateCheck.Current
            else -> UpdateCheck.Idle
        }
        if (!acceptRelease(beta, betaUpdates, appUpdate, next)) return@launch
        val visible = next?.takeIf { manual || updateRequired || it.visible(prefs.getString("dismissedUpdate", null)) }
        if (visible == null || appUpdate != visible || manual) cancelUpdateNotice()
        if (appUpdate != visible) {
            apkDownload = ApkDownload()
            linkFailed = false
        }
        appUpdate = visible
        if (visible != null && !manual && !BuildConfig.UI_TEST_STORAGE) notifyUpdate(visible)
    }
}

private fun AppModel.notifyUpdate(next: AppUpdate) {
    val prefs = storage.settings()
    val context = getApplication<Application>()
    val manager = context.getSystemService(NotificationManager::class.java)
    val notified = prefs.getStringSet("notifiedUpdates", emptySet()).orEmpty()
    if (!next.shouldNotify(manager.areNotificationsEnabled(), notified)) return
    runCatching {
        manager.createNotificationChannel(NotificationChannel(channelID, t("应用更新", "App updates"), NotificationManager.IMPORTANCE_HIGH))
        if (manager.getNotificationChannel(channelID)?.importance == NotificationManager.IMPORTANCE_NONE) return
        val intent = Intent(context, MainActivity::class.java).setAction(UPDATE_ACTION)
            .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
        val click = PendingIntent.getActivity(context, 0, intent, PendingIntent.FLAG_IMMUTABLE)
        manager.notify(channelID, 1, Notification.Builder(context, channelID)
            .setSmallIcon(R.drawable.ic_skiff_notification).setContentTitle(next.title(display.english()))
            .setContentText(next.notes.take(140)).setContentIntent(click).setAutoCancel(true).build())
        prefs.edit().putStringSet("notifiedUpdates", notified + next.id).apply()
    }
}

internal fun AppModel.openUpdate(update: AppUpdate?, website: Boolean) {
    if (appUpdate != update || openingUpdate || apkDownload.busy) return
    val url = (if (website) gateway.downloadPage else update?.updateURL(gateway, updateRequired)) ?: return
    openingUpdate = true
    linkFailed = false
    runCatching {
        getApplication<Application>().startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url))
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
    }.onFailure {
        openingUpdate = false
        linkFailed = true
    }
}
