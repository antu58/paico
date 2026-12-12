package com.skiff.mobile

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.google.gson.Gson
import com.google.gson.JsonParser
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import okhttp3.Call
import okhttp3.Callback
import okhttp3.CookieJar
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import java.io.File
import java.io.IOException
import java.security.MessageDigest
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

internal data class UpdateArtifact(
    val id: String, val kind: String, val arch: String, val size_bytes: Long,
    val sha256: String, val download_url: String
)
internal data class UpdateRelease(
    val version: String, val build_number: Long, val release_notes: String,
    val external_url: String?, val artifacts: List<UpdateArtifact>
) {
    fun apk(arch: String) = artifacts.filter { it.kind == "apk" && it.arch in setOf(arch, "universal", "any") }
        .minByOrNull { if (it.arch == arch) 0 else if (it.arch == "universal") 1 else 2 }

    val externalURL: String? get() = external_url?.toHttpUrlOrNull()
        ?.takeIf { it.isHttps && it.username.isEmpty() && it.password.isEmpty() }?.toString()
}
internal data class UpdateCheck(val current_version: String, val has_update: Boolean,
                                val force_update: Boolean, val latest: UpdateRelease?)
internal data class InstalledVersion(val name: String, val build: Long) {
    // Older builds expose 1.0; the release service requires three SemVer components.
    val semver: String get() = if (name.matches(Regex("[0-9]+\\.[0-9]+"))) "$name.0" else name
    companion object {
        fun read(context: Context): InstalledVersion {
            val info = context.packageManager.getPackageInfo(context.packageName, 0)
            return InstalledVersion(info.versionName.orEmpty(), info.longVersionCode)
        }
    }
}

internal enum class UpdateIssue { CheckFailed, DownloadFailed, Integrity, Unavailable, OpenFailed }
internal class UpdateIntegrityException : IOException("APK integrity verification failed")

internal interface UpdateClient {
    suspend fun check(): UpdateCheck
    suspend fun download(artifact: UpdateArtifact, directory: File, progress: (Int) -> Unit): File
}

/** A dedicated anonymous client; no token, cookie store, shared interceptors or redirects. */
internal class AppUpdater(
    private val gateway: Gateway,
    private val version: InstalledVersion,
    private val arch: String
) : UpdateClient {
    private val origin = gateway.transport.toHttpUrl()
    private val http = OkHttpClient.Builder()
        .cookieJar(CookieJar.NO_COOKIES)
        .followRedirects(false).followSslRedirects(false)
        .connectTimeout(15, TimeUnit.SECONDS).readTimeout(30, TimeUnit.SECONDS)
        .build()
    private fun request(url: HttpUrl) = Request.Builder().url(url).apply {
        gateway.hostHeader?.let { header("Host", it) }
    }.get().build()

    override suspend fun check(): UpdateCheck {
        val url = origin.newBuilder().encodedPath("$PUBLIC/check")
            .addQueryParameter("platform", "android").addQueryParameter("arch", arch)
            .addQueryParameter("channel", "stable").addQueryParameter("current_version", version.semver)
            .addQueryParameter("current_build", version.build.toString()).build()
        return suspendCancellableCoroutine { continuation ->
            val call = http.newCall(request(url))
            continuation.invokeOnCancellation { call.cancel() }
            call.enqueue(object : Callback {
                override fun onFailure(call: Call, e: IOException) { continuation.resumeWithException(e) }
                override fun onResponse(call: Call, response: Response) {
                    try {
                        val result = response.use {
                            if (it.code != 200) throw IOException("Update check failed")
                            val json = JsonParser.parseReader(it.body?.charStream()
                                ?: throw IOException("Missing response")).asJsonObject
                            require(json.get("current_version")?.asJsonPrimitive?.isString == true &&
                                json.get("has_update")?.asJsonPrimitive?.isBoolean == true &&
                                json.get("force_update")?.asJsonPrimitive?.isBoolean == true &&
                                json.has("latest"))
                            // Gson bypasses Kotlin constructors. Reject incomplete releases instead of
                            // persisting nulls in fields which the update UI treats as non-null.
                            if (!json.get("latest").isJsonNull) {
                                val release = json.getAsJsonObject("latest")
                                require(release.get("version")?.asJsonPrimitive?.isString == true &&
                                    release.get("build_number")?.asJsonPrimitive?.isNumber == true &&
                                    release.get("release_notes")?.asJsonPrimitive?.isString == true &&
                                    release.get("artifacts")?.isJsonArray == true)
                                release.getAsJsonArray("artifacts").forEach { value ->
                                    val artifact = value.asJsonObject
                                    require(listOf("id", "kind", "arch", "sha256", "download_url").all { field ->
                                        artifact.get(field)?.asJsonPrimitive?.isString == true
                                    } && artifact.get("size_bytes")?.asJsonPrimitive?.isNumber == true)
                                }
                            }
                            Gson().fromJson(json, UpdateCheck::class.java)
                        }
                        if (result.has_update && result.latest == null) throw IOException("Missing release")
                        continuation.resume(result)
                    } catch (e: Exception) { continuation.resumeWithException(e) }
                }
            })
        }
    }

    /** The service may return its internal root-relative /v1 path or the gateway /release path. */
    internal fun artifactURL(artifact: UpdateArtifact): HttpUrl {
        require(artifact.kind == "apk" && artifact.arch in setOf(arch, "universal", "any"))
        require(artifact.id.matches(Regex("[0-9a-f]{32}")))
        val raw = artifact.download_url
        val url = if (raw.startsWith("/v1/public/apps/skiff/artifacts/")) {
            origin.resolve("/release$raw")
        } else if (raw.startsWith("$PUBLIC/artifacts/")) {
            origin.resolve(raw)
        } else raw.toHttpUrlOrNull()
        requireNotNull(url)
        require(url.scheme == origin.scheme && url.host == origin.host && url.port == origin.port &&
            url.username.isEmpty() && url.password.isEmpty() && url.query == null && url.fragment == null)
        val path = "$PUBLIC/artifacts/${artifact.id}/download"
        require(url.encodedPath == path ||
            (url.encodedPath.startsWith("$path/") &&
                url.pathSegments.size == 9 && url.pathSegments.last().let { name ->
                    name.isNotBlank() && name.none { it == '/' || it == '\\' || it.isISOControl() }
                }))
        return url
    }

    override suspend fun download(artifact: UpdateArtifact, directory: File, progress: (Int) -> Unit): File {
        val url = artifactURL(artifact)
        require(artifact.sha256.matches(Regex("[0-9a-f]{64}")) && artifact.size_bytes > 0)
        return suspendCancellableCoroutine { continuation ->
            val call = http.newCall(request(url))
            continuation.invokeOnCancellation { call.cancel() }
            call.enqueue(object : Callback {
                override fun onFailure(call: Call, e: IOException) { continuation.resumeWithException(e) }
                override fun onResponse(call: Call, response: Response) {
                    var file: File? = null
                    try {
                        val verified = response.use {
                            if (it.code != 200) throw IOException("Download failed")
                            val body = it.body ?: throw IOException("Missing APK")
                            if (!directory.isDirectory && !directory.mkdirs()) throw IOException("Missing cache directory")
                            val destination = File.createTempFile("update-", ".apk", directory)
                            file = destination
                            val digest = MessageDigest.getInstance("SHA-256")
                            var bytes = 0L
                            var percent = -1
                            body.byteStream().use { input ->
                                destination.outputStream().buffered().use { output ->
                                    val buffer = ByteArray(64 * 1024)
                                    while (true) {
                                        if (!continuation.isActive) throw CancellationException()
                                        val count = input.read(buffer)
                                        if (count == -1) break
                                        bytes += count
                                        if (bytes > artifact.size_bytes) throw UpdateIntegrityException()
                                        digest.update(buffer, 0, count)
                                        output.write(buffer, 0, count)
                                        val next = (bytes.toDouble() / artifact.size_bytes * 100).toInt().coerceAtMost(99)
                                        if (next != percent) { percent = next; progress(next) }
                                    }
                                }
                            }
                            val hash = digest.digest().joinToString("") { "%02x".format(it) }
                            if (bytes != artifact.size_bytes || hash != artifact.sha256) throw UpdateIntegrityException()
                            progress(100)
                            destination
                        }
                        continuation.resume(verified) { _, value, _ -> value.delete() }
                    } catch (e: Exception) {
                        file?.delete()
                        continuation.resumeWithException(e)
                    }
                }
            })
        }
    }

    companion object {
        private const val PUBLIC = "/release/v1/public/apps/skiff"
        fun arch(abi: String?) = when (abi) { "arm64-v8a" -> "arm64"; "x86_64" -> "x64"; else -> "any" }
    }
}

/** ViewModel-owned state survives configuration changes; neither sign-in nor sign-out resets a forced update. */
internal class AppUpdateController(
    val version: InstalledVersion,
    private val arch: String,
    private val client: UpdateClient,
    private val directory: File,
    private val scope: CoroutineScope
) {
    var checking by mutableStateOf(false); private set
    var result by mutableStateOf<UpdateCheck?>(null); private set
    var isCurrent by mutableStateOf(false); private set
    var issue by mutableStateOf<UpdateIssue?>(null); private set
    var progress by mutableStateOf<Int?>(null); private set
    var verifiedFile by mutableStateOf<File?>(null); private set
    val release get() = result?.latest
    val required get() = result?.force_update == true
    val apk get() = release?.apk(arch)
    private var started = false
    private var downloadJob: Job? = null
    private var generation = 0
    private var pendingInstall = false

    fun checkOnLaunch() {
        if (started) return
        started = true
        check(manual = false)
    }
    fun check(manual: Boolean = true, retry: Boolean = false) {
        if (checking || progress != null || (result != null && !retry)) return
        checking = true; isCurrent = false; issue = null
        scope.launch {
            try {
                val response = client.check()
                if (response.has_update) {
                    verifiedFile?.delete(); verifiedFile = null; pendingInstall = false
                    result = response
                    if (apk == null && release?.externalURL == null) issue = UpdateIssue.Unavailable
                } else {
                    result = null
                    if (manual) isCurrent = true
                }
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { if (manual) issue = UpdateIssue.CheckFailed }
            finally { checking = false }
        }
    }
    fun dismiss() {
        if (required || progress != null) return
        result = null; isCurrent = false; issue = null
        verifiedFile?.delete(); verifiedFile = null; pendingInstall = false
    }
    fun download() {
        val artifact = apk ?: return
        if (progress != null || verifiedFile != null) return
        val attempt = ++generation
        progress = 0; issue = null
        downloadJob = scope.launch {
            try {
                val file = client.download(artifact, directory) { value ->
                    scope.launch { if (generation == attempt && progress != null) progress = value }
                }
                pendingInstall = true
                verifiedFile = file
            } catch (e: CancellationException) { throw e }
            catch (_: UpdateIntegrityException) { if (generation == attempt) issue = UpdateIssue.Integrity }
            catch (_: Exception) { if (generation == attempt) issue = UpdateIssue.DownloadFailed }
            finally { if (generation == attempt) progress = null }
        }
    }
    fun cancelDownload() {
        downloadJob?.cancel()
        generation++; progress = null
    }
    fun consumeInstallRequest(): Boolean {
        if (!pendingInstall || verifiedFile == null) return false
        pendingInstall = false
        return true
    }
    fun openFailed() {
        if (verifiedFile?.exists() == false) verifiedFile = null
        issue = UpdateIssue.OpenFailed
    }
    fun closeNotice() { isCurrent = false; issue = null }

    companion object {
        fun create(context: Context, gateway: Gateway, scope: CoroutineScope): AppUpdateController {
            val version = InstalledVersion.read(context)
            val arch = AppUpdater.arch(Build.SUPPORTED_ABIS.firstOrNull())
            return AppUpdateController(version, arch, AppUpdater(gateway, version, arch),
                File(context.cacheDir, "updates"), scope)
        }
    }
}

internal fun Context.installUpdate(file: File) {
    check(file.isFile && packageManager.canRequestPackageInstalls())
    val uri = FileProvider.getUriForFile(this, "$packageName.attachments", file)
    startActivity(Intent(Intent.ACTION_VIEW).setDataAndType(uri, "application/vnd.android.package-archive")
        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK))
}

internal fun Context.unknownAppsSettings() = Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:$packageName"))
