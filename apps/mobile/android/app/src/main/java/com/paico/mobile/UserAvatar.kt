package com.paico.mobile

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Matrix
import android.media.ExifInterface
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.clickable
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.google.gson.JsonObject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.nio.file.Files
import java.nio.file.StandardCopyOption
import java.util.concurrent.ConcurrentHashMap

internal const val MAX_USER_AVATAR_UPLOAD_BYTES = 2 * 1024 * 1024
internal const val MAX_USER_AVATAR_CACHE_BYTES = 2 * 1024 * 1024
internal const val MAX_USER_AVATAR_RESPONSE_BYTES = 512 * 1024
internal const val MAX_USER_AVATAR_DIMENSION = 512

private val USER_AVATAR_USER_ID_PATTERN = Regex("[A-Za-z0-9_-]{1,128}")
private val USER_AVATAR_SHA256_PATTERN = Regex("[a-f0-9]{64}")
private val USER_AVATAR_PNG_MAGIC = byteArrayOf(0x89.toByte(), 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a)
private val USER_AVATAR_JPEG_MAGIC = byteArrayOf(0xff.toByte(), 0xd8.toByte(), 0xff.toByte())

internal fun isValidAvatarUserId(userId: String): Boolean = USER_AVATAR_USER_ID_PATTERN.matches(userId)
internal fun isValidAvatarSha256(sha256: String?): Boolean = sha256 != null && USER_AVATAR_SHA256_PATTERN.matches(sha256)

internal fun isValidUserAvatarPath(path: String, userId: String, sha256: String): Boolean =
    isValidAvatarUserId(userId) && isValidAvatarSha256(sha256) && path == "/api/v1/users/$userId/avatar/$sha256"

internal fun isValidRasterAvatarBytes(bytes: ByteArray): Boolean {
    if (bytes.size < 8 || bytes.size > MAX_USER_AVATAR_CACHE_BYTES) return false
    val isPng = bytes.copyOfRange(0, 8).contentEquals(USER_AVATAR_PNG_MAGIC)
    val isJpeg = bytes.size >= 3 && bytes.copyOfRange(0, 3).contentEquals(USER_AVATAR_JPEG_MAGIC)
    val isWebp = bytes.size >= 12 &&
        bytes.copyOfRange(0, 4).contentEquals("RIFF".toByteArray()) &&
        bytes.copyOfRange(8, 12).contentEquals("WEBP".toByteArray())
    return isPng || isJpeg || isWebp
}

data class UserProfile(
    val user_id: String,
    val avatar_url: String? = null,
    val avatar_sha256: String? = null,
    val avatar_updated_at: String? = null,
    val preferred_locale: String? = null,
    val preferred_timezone: String? = null,
    val default_locale: String? = null,
    val default_timezone: String? = null
) {
    val language: Language get() = when (preferred_locale?.substringBefore('-')?.lowercase()) {
        null -> Language.system
        "zh" -> Language.zh
        else -> Language.en
    }
    val scheduleZone get() = preferred_timezone ?: default_timezone ?: java.time.ZoneId.systemDefault().id
    val hasCustomAvatar: Boolean
        get() = isValidAvatarUserId(user_id) &&
            isValidAvatarSha256(avatar_sha256) &&
            !avatar_url.isNullOrBlank() &&
            isValidUserAvatarPath(avatar_url, user_id, avatar_sha256!!)

    companion object {
        fun from(row: JsonObject): UserProfile = UserProfile(
            user_id = row.str("user_id"),
            avatar_url = row.str("avatar_url").ifBlank { null },
            avatar_sha256 = row.str("avatar_sha256").ifBlank { null },
            avatar_updated_at = row.str("avatar_updated_at").ifBlank { null },
            preferred_locale = row.str("preferred_locale").ifBlank { null },
            preferred_timezone = row.str("preferred_timezone").ifBlank { null },
            default_locale = row.str("default_locale").ifBlank { null },
            default_timezone = row.str("default_timezone").ifBlank { null }
        )
    }
}

interface UserAvatarSource {
    suspend fun fetch(userId: String, sha256: String, url: String): ByteArray
}

/**
 * Private disk + memory cache keyed strictly by (userId, sha256).
 * Cache hits read directly from disk with zero network requests.
 * Replacing or removing an avatar evicts stale fingerprint files immediately.
 * Logout or account switch wipes the entire directory so avatars never leak across accounts.
 */
class UserAvatarCache(private val root: File) {
    private val memory = object : LinkedHashMap<String, ByteArray>(16, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, ByteArray>?) = size > 16
    }
    private val locks = ConcurrentHashMap<String, Mutex>()

    internal fun userDir(userId: String): File = File(root, userId)
    internal fun avatarFile(userId: String, sha256: String): File = File(userDir(userId), "$sha256.png")

    private fun valid(bytes: ByteArray, expectedSha256: String): Boolean =
        isValidRasterAvatarBytes(bytes) && sha256(bytes.inputStream()) == expectedSha256

    suspend fun load(userId: String, sha256: String, url: String, source: UserAvatarSource): ByteArray? {
        if (!isValidUserAvatarPath(url, userId, sha256)) return null
        val key = "$userId:$sha256"
        return withContext(Dispatchers.IO) {
            locks.getOrPut(key) { Mutex() }.withLock {
                try {
                    synchronized(memory) { memory[key] }?.let { return@withLock it }
                    val file = avatarFile(userId, sha256)
                    val cached = if (file.isFile && file.length() in 8L..MAX_USER_AVATAR_CACHE_BYTES.toLong()) {
                        file.readBytes().takeIf { valid(it, sha256) }
                    } else null
                    val bytes = cached ?: run {
                        val fetched = source.fetch(userId, sha256, url)
                        require(valid(fetched, sha256))
                        val dir = userDir(userId)
                        dir.mkdirs()
                        val temp = Files.createTempFile(dir.toPath(), ".user-avatar-", ".tmp")
                        try {
                            Files.write(temp, fetched)
                            Files.move(temp, file.toPath(), StandardCopyOption.ATOMIC_MOVE, StandardCopyOption.REPLACE_EXISTING)
                        } finally {
                            Files.deleteIfExists(temp)
                        }
                        pruneUserLocked(userId, keepSha256 = sha256)
                        fetched
                    }
                    synchronized(memory) { memory[key] = bytes }
                    bytes
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    null
                }
            }
        }
    }

    suspend fun reconcile(userId: String, currentSha256: String?) {
        if (!isValidAvatarUserId(userId)) return
        val keep = currentSha256?.takeIf(::isValidAvatarSha256)
        withContext(Dispatchers.IO) {
            pruneUserLocked(userId, keepSha256 = keep)
        }
    }

    fun clearAll() {
        synchronized(memory) { memory.clear() }
        locks.clear()
        root.deleteRecursively()
    }

    private fun pruneUserLocked(userId: String, keepSha256: String?) {
        val prefix = "$userId:"
        val keepKey = keepSha256?.let { "$userId:$it" }
        synchronized(memory) {
            val iterator = memory.entries.iterator()
            while (iterator.hasNext()) {
                val entry = iterator.next()
                if (entry.key.startsWith(prefix) && entry.key != keepKey) iterator.remove()
            }
        }
        val dir = userDir(userId)
        if (!dir.exists()) return
        if (keepSha256 == null) {
            dir.deleteRecursively()
        } else {
            val keepName = "$keepSha256.png"
            dir.listFiles()?.forEach { child ->
                if (child.name != keepName) child.deleteRecursively()
            }
        }
    }
}

internal data class PreparedUserAvatar(
    val bytes: ByteArray,
    val mimeType: String,
    val filename: String
)

internal class InvalidAvatarImageException : IOException("Invalid avatar image")

internal fun exifOrientationMatrix(orientation: Int): Matrix = Matrix().apply {
    when (orientation) {
        ExifInterface.ORIENTATION_FLIP_HORIZONTAL -> postScale(-1f, 1f)
        ExifInterface.ORIENTATION_ROTATE_180 -> postRotate(180f)
        ExifInterface.ORIENTATION_FLIP_VERTICAL -> postScale(1f, -1f)
        ExifInterface.ORIENTATION_TRANSPOSE -> {
            postRotate(90f)
            postScale(-1f, 1f)
        }
        ExifInterface.ORIENTATION_ROTATE_90 -> postRotate(90f)
        ExifInterface.ORIENTATION_TRANSVERSE -> {
            postRotate(270f)
            postScale(-1f, 1f)
        }
        ExifInterface.ORIENTATION_ROTATE_270 -> postRotate(270f)
    }
}

/**
 * Decodes an image from ContentResolver, corrects EXIF orientation, center-crops
 * to a square, scales down to <= 512px without upscaling, and encodes as PNG
 * (or JPEG fallback if PNG exceeds the 2 MiB upload budget).
 */
internal fun prepareUserAvatarUpload(context: Context, uri: Uri): PreparedUserAvatar {
    val resolver = context.contentResolver
    val orientation = resolver.openInputStream(uri)?.use { stream ->
        runCatching {
            ExifInterface(stream).getAttributeInt(
                ExifInterface.TAG_ORIENTATION,
                ExifInterface.ORIENTATION_NORMAL
            )
        }.getOrDefault(ExifInterface.ORIENTATION_NORMAL)
    } ?: throw InvalidAvatarImageException()

    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    resolver.openInputStream(uri)?.use { stream ->
        BitmapFactory.decodeStream(stream, null, bounds)
    } ?: throw InvalidAvatarImageException()
    if (bounds.outWidth <= 0 || bounds.outHeight <= 0) throw InvalidAvatarImageException()

    var sampleSize = 1
    while (bounds.outWidth / (sampleSize * 2) >= MAX_USER_AVATAR_DIMENSION * 2 &&
        bounds.outHeight / (sampleSize * 2) >= MAX_USER_AVATAR_DIMENSION * 2) {
        sampleSize *= 2
    }
    val decodeOptions = BitmapFactory.Options().apply {
        inSampleSize = sampleSize
        inPreferredConfig = Bitmap.Config.ARGB_8888
    }
    val decoded = resolver.openInputStream(uri)?.use { stream ->
        BitmapFactory.decodeStream(stream, null, decodeOptions)
    } ?: throw InvalidAvatarImageException()
    return encodePreparedAvatarBitmap(decoded, orientation)
}

internal fun encodePreparedAvatarBitmap(
    decoded: Bitmap,
    orientation: Int = ExifInterface.ORIENTATION_NORMAL,
    maxDimension: Int = MAX_USER_AVATAR_DIMENSION
): PreparedUserAvatar {
    var oriented: Bitmap? = null
    var cropped: Bitmap? = null
    var scaled: Bitmap? = null
    try {
        val matrix = exifOrientationMatrix(orientation)
        oriented = if (matrix.isIdentity) decoded else Bitmap.createBitmap(
            decoded, 0, 0, decoded.width, decoded.height, matrix, true
        )
        val side = minOf(oriented.width, oriented.height)
        if (side <= 0) throw InvalidAvatarImageException()
        val x = (oriented.width - side) / 2
        val y = (oriented.height - side) / 2
        cropped = if (x == 0 && y == 0 && oriented.width == side && oriented.height == side) {
            oriented
        } else {
            Bitmap.createBitmap(oriented, x, y, side, side)
        }
        val target = minOf(side, maxDimension)
        scaled = if (target == side) cropped else Bitmap.createScaledBitmap(cropped, target, target, true)

        val pngOut = ByteArrayOutputStream()
        if (!scaled.compress(Bitmap.CompressFormat.PNG, 100, pngOut)) throw InvalidAvatarImageException()
        val pngBytes = pngOut.toByteArray()
        if (pngBytes.size in 8..MAX_USER_AVATAR_UPLOAD_BYTES) {
            return PreparedUserAvatar(pngBytes, "image/png", "avatar.png")
        }
        for (quality in listOf(90, 80, 70)) {
            val jpgOut = ByteArrayOutputStream()
            if (scaled.compress(Bitmap.CompressFormat.JPEG, quality, jpgOut)) {
                val jpgBytes = jpgOut.toByteArray()
                if (jpgBytes.size in 8..MAX_USER_AVATAR_UPLOAD_BYTES) {
                    return PreparedUserAvatar(jpgBytes, "image/jpeg", "avatar.jpg")
                }
            }
        }
        throw InvalidAvatarImageException()
    } finally {
        if (scaled != null && scaled !== cropped && scaled !== oriented && scaled !== decoded) scaled.recycle()
        if (cropped != null && cropped !== oriented && cropped !== decoded) cropped.recycle()
        if (oriented != null && oriented !== decoded) oriented.recycle()
        if (!decoded.isRecycled) decoded.recycle()
    }
}

internal fun userAvatarErrorMessage(model: AppModel, error: Exception): String = when (error) {
    is InvalidAvatarImageException -> model.t(
        "无法读取所选图片，请选择 PNG、JPEG 或 WebP 图片。",
        "Could not read the selected image. Choose a PNG, JPEG, or WebP photo."
    )
    is ApiFailure -> when {
        error.status == 413 -> model.t("图片体积超过 2 MB 上限，请选择更小的图片。", "Image exceeds the 2 MB limit. Choose a smaller photo.")
        error.status == 400 -> model.t("图片格式不受支持或尺寸过大，请换一张图片重试。", "Unsupported image format or dimensions. Try another photo.")
        error.status == 503 -> model.t("头像存储暂时繁忙，请稍后重试。", "Avatar storage is temporarily busy. Try again shortly.")
        error.status == 401 || error.status == 403 -> model.t("登录状态已失效，请重新登录后重试。", "Session expired. Sign in again and retry.")
        else -> model.t("头像更新失败，请稍后重试。", "Could not update avatar. Try again.")
    }
    else -> model.t("网络连接失败，请稍后重试。", "Connection failed. Try again.")
}

@Composable
internal fun UserAvatar(
    model: AppModel,
    size: Dp,
    modifier: Modifier = Modifier,
    selected: Boolean = false,
    fallbackInitial: String? = null,
    tagPrefix: String? = null,
    profileStyle: Boolean = false
) {
    val profile = model.workspace.profile
    val version = model.userAvatarVersion
    val email = model.workspace.account?.email.orEmpty()
    val initial = (fallbackInitial?.takeIf { it.isNotBlank() } ?: email.firstOrNull()?.uppercase() ?: "S")
    val bitmap by produceState<ImageBitmap?>(
        initialValue = null,
        key1 = profile?.user_id,
        key2 = profile?.avatar_sha256,
        key3 = version
    ) {
        value = if (profile?.hasCustomAvatar == true) {
            model.userAvatarBytes(profile)?.let { bytes ->
                withContext(Dispatchers.IO) {
                    BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
                }
            }
        } else null
    }
    val stateTag = tagPrefix?.let { prefix ->
        "$prefix-${if (bitmap != null) "custom" else "default"}"
    }
    Box(
        modifier
            .size(size)
            .clip(CircleShape)
            .then(if (profileStyle) Modifier.background(LinearTokens.accent) else Modifier
                .background(if (selected) LinearTokens.accent.copy(alpha = 0.18f) else linear.selected)
                .border(1.dp, if (selected) LinearTokens.accent else linear.border, CircleShape)),
        contentAlignment = Alignment.Center
    ) {
        Box(
            Modifier.fillMaxSize().then(if (stateTag != null) Modifier.testTag(stateTag) else Modifier),
            contentAlignment = Alignment.Center
        ) {
            if (bitmap != null) {
                Image(
                    bitmap = bitmap!!,
                    contentDescription = model.t("自定义头像", "Custom avatar"),
                    modifier = Modifier.fillMaxSize(),
                    contentScale = ContentScale.Crop
                )
            } else {
                val fontSize = when {
                    profileStyle -> 19.sp
                    size >= 44.dp -> 17.sp
                    size >= 34.dp -> 13.5.sp
                    else -> 12.sp
                }
                Text(
                    text = initial,
                    style = MaterialTheme.typography.titleMedium.copy(
                        fontSize = fontSize,
                        fontWeight = FontWeight.SemiBold
                    ),
                    color = if (profileStyle) Color.White else linear.ink
                )
            }
        }
    }
}

@Composable
internal fun AccountAvatarMenu(model: AppModel, name: String) {
    var expanded by remember { mutableStateOf(false) }
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.PickVisualMedia()) { uri ->
        if (uri != null) model.uploadUserAvatarFromUri(uri)
    }
    val description = model.t("头像", "Avatar")
    Box {
        Box(Modifier.testTag("account-avatar-menu").semantics { contentDescription = description }
            .clickable(enabled = !model.userAvatarBusy) { expanded = true }) {
            UserAvatar(model, 54.dp, fallbackInitial = name.firstOrNull()?.uppercase(), tagPrefix = "account-avatar", profileStyle = true)
            Box(Modifier.align(Alignment.BottomEnd).offset(2.dp, 2.dp).size(21.dp)
                .background(ProfileStyle.subtle, CircleShape).border(2.5.dp, ProfileStyle.card, CircleShape),
                contentAlignment = Alignment.Center) {
                val tint = linear.ink
                if (model.userAvatarBusy) CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp)
                else Canvas(Modifier.size(11.dp)) {
                    val u = size.width / 12
                    drawRoundRect(tint, Offset(u, 3*u), Size(10*u, 7.5f*u), CornerRadius(1.5f*u), style = Stroke(1.2f*u))
                    drawCircle(tint, 2*u, Offset(6*u, 6.7f*u), style = Stroke(1.2f*u))
                    drawRect(tint, Offset(4*u, 1.5f*u), Size(4*u, 1.5f*u))
                }
            }
        }
        LinearDropdownMenu(expanded, { expanded = false }) {
            LinearDropdownItem(model.t("更换头像", "Change avatar"), {
                expanded = false
                model.clearUserAvatarError()
                picker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly))
            }, Modifier.testTag("account-avatar-change"))
            if (model.workspace.profile?.hasCustomAvatar == true) {
                LinearDropdownItem(model.t("恢复默认头像", "Reset to default"), {
                    expanded = false
                    model.resetUserAvatar()
                }, Modifier.testTag("account-avatar-reset"))
            }
        }
    }
}
