package com.paico.mobile

import android.app.Application
import android.content.pm.PackageManager
import androidx.lifecycle.viewModelScope
import com.google.gson.JsonObject
import java.io.File
import java.io.InputStream
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request

internal data class UpdateApk(val url: String, val size: Long, val sha256: String)

internal fun JsonObject.updateApk(gateway: Gateway): UpdateApk? {
    val id = str("id")
    val size = str("size_bytes").toLongOrNull() ?: return null
    val hash = str("sha256")
    if (gateway.downloadPage == null || str("kind") != "apk" || !str("filename").endsWith(".apk", true) ||
        str("arch") !in listOf("universal", "any") || !id.matches(Regex("[0-9a-f]{32}")) ||
        size <= 0 || !hash.matches(Regex("[0-9a-fA-F]{64}"))) return null
    val path = "/release/v1/public/apps/paico/artifacts/$id/download"
    val url = gateway.canonical + path
    if (str("download_url") !in listOf(path, url)) return null
    return UpdateApk(url, size, hash.lowercase())
}

internal data class ApkDownload(val progress: Int? = null, val failed: Boolean = false, val saved: String? = null) {
    val busy get() = progress != null
}

internal suspend fun UpdateApk.receive(input: InputStream, file: File, progress: (Int) -> Unit) {
    file.outputStream().use { output ->
        val bytes = ByteArray(64 * 1024)
        var total = 0L
        var percent = 0
        while (true) {
            currentCoroutineContext().ensureActive()
            val count = input.read(bytes)
            if (count < 0) break
            total += count
            check(total <= size)
            output.write(bytes, 0, count)
            val next = (100.0 * total / size).toInt()
            if (next != percent) { percent = next; progress(next) }
        }
        check(total == size)
    }
    check(file.sha256() == sha256)
}

@Suppress("DEPRECATION")
internal fun Application.verifyUpdatePackage(file: File, update: AppUpdate) {
    val flags = PackageManager.GET_SIGNING_CERTIFICATES
    val archive = requireNotNull(packageManager.getPackageArchiveInfo(file.path, flags))
    val installed = packageManager.getPackageInfo(packageName, flags)
    val signers = requireNotNull(installed.signingInfo).apkContentsSigners.toSet()
    check(archive.packageName == packageName && archive.versionName == update.version &&
        archive.longVersionCode == update.build.toLong() && archive.longVersionCode > installed.longVersionCode &&
        signers.isNotEmpty() && archive.signingInfo?.apkContentsSigners?.toSet() == signers)
}

private val apkClient by lazy {
    OkHttpClient.Builder().followRedirects(false).followSslRedirects(false).retryOnConnectionFailure(false)
        .callTimeout(30, TimeUnit.MINUTES).readTimeout(30, TimeUnit.SECONDS).build()
}

internal fun AppModel.downloadApk(update: AppUpdate) {
    val apk = update.apk ?: return
    if (appUpdate != update || apkDownload.busy || apkDownload.saved != null || openingUpdate || updateCheck == UpdateCheck.Checking) return
    apkDownload = ApkDownload(progress = 0)
    viewModelScope.launch {
        val app = getApplication<Application>()
        val result = runCatching {
            withContext(Dispatchers.IO) {
                val file = File.createTempFile("update-", ".apk", app.cacheDir)
                try {
                    val request = Request.Builder().url(apk.url).header("Cache-Control", "no-store").build()
                    apkClient.newCall(request).execute().use { response ->
                        check(response.code == 200 && !response.isRedirect)
                        apk.receive(requireNotNull(response.body).byteStream(), file) { apkDownload = ApkDownload(progress = it) }
                    }
                    app.verifyUpdatePackage(file, update)
                    ensureActive()
                    DownloadPublisher(app, storage, mime = "application/vnd.android.package-archive")
                        .publish(file, "PaiCo-${update.version}-${update.build}.apk", null)
                } finally { file.delete() }
            }
        }
        ensureActive()
        apkDownload = ApkDownload(failed = result.isFailure, saved = result.getOrNull())
    }
}
