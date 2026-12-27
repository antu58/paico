package com.paico.mobile

import android.content.Context
import android.content.res.AssetManager
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.LruCache
import com.google.gson.JsonParser
import java.util.Base64

internal data class WorkAppearance(val rgb: Int, val ornament: Int, val original: Boolean = false)

internal class SoftAvatarCatalog private constructor(
    val legacy: Map<String, String>, val defaultId: String,
    val ids: List<String>, private val flat: Map<String, FlatAvatar>, private val paiScale: Float, private val headphoneScale: Float
) {
    private data class FlatAvatar(val name: String, val nameEn: String, val rgb: Int, val ornament: Int, val small: String, val large: String, val filename: String)
    // Byte-weighted and lazy: static lists / large fallback frames share the same bounded cache.
    private val bitmaps by lazy {
        object : LruCache<String, Bitmap>(32 * 1024 * 1024) {
            override fun sizeOf(key: String, value: Bitmap) = value.allocationByteCount
        }
    }
    fun hasAccessory(id: String) = flat.getValue(normalize(id)).ornament != 0
    fun transparentScale(id: String): Float {
        val headphones = if (id.startsWith("jelly:")) id.splitToSequence(':').elementAtOrNull(3) == "1"
            else flat[normalize(id)]?.ornament == 1
        return if (headphones) headphoneScale else paiScale
    }
    private fun preset(id: String) = (legacy[id] ?: id).takeIf { it in flat }
    private fun preset(member: Bot): String? {
        preset(member.avatar)?.let { return it }
        // Only the name is meaningful on older snapshots. Never display old cached bytes.
        val file = member.avatar_filename
        if (file.isEmpty() || avatarFileDigest(file) == null) return null
        return preset("mascot:" + file.substringBeforeLast('-'))
    }

    fun normalize(id: String): String = preset(id) ?: defaultId
    fun normalize(member: Bot): String = preset(member) ?: if (member.protected) ELLA_ID else defaultId

    fun appearance(member: Bot): WorkAppearance? {
        val photo = member.avatar
        if (jellyPhoto(photo, member.protected) != null) {
            val (_, _, hex, accessory) = photo.split(':', limit = 5)
            return WorkAppearance(hex.toInt(16), accessory.toInt(), photo.startsWith("jelly:1:6068DE:0:-3300:-1600:"))
        }
        val id = preset(member) ?: return null
        if (id == ELLA_ID && !member.protected) return null
        val item = flat.getValue(id)
        return WorkAppearance(item.rgb, item.ornament, id == ELLA_ID)
    }

    fun name(id: String, english: Boolean = false) = flat.getValue(normalize(id)).run { if (english) nameEn else name }
    fun assets(ella: Boolean = true): List<AvatarAsset> =
        (if (ella) listOf(AvatarAsset(ELLA_ID, exclusive_to = "ella")) else emptyList()) + ids.map { AvatarAsset(it) }

    fun flatBitmap(assets: AssetManager, id: String, large: Boolean): Bitmap? =
        bitmapAt(assets, flatPath(id, large))

    fun fallbackBytes(id: String, json: String): ByteArray {
        val image = JsonParser.parseString(json).asJsonObject.get(normalize(id)).asString
        return Base64.getDecoder().decode(image.substringAfter(','))
    }

    @Synchronized
    fun thumbnail(assets: AssetManager, id: String): Bitmap? {
        bitmaps.get(id)?.let { return it }
        return runCatching {
            val bytes = assets.open("flat-avatars/fallback.json").bufferedReader().use { fallbackBytes(id, it.readText()) }
            BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.also { bitmaps.put(id, it) }
        }.getOrNull()
    }

    fun firstPai(assets: AssetManager) = bitmapAt(assets, "first-pai.png")

    fun matchesFlatFile(id: String, filename: String): Boolean = filename.isNotBlank() && flat[normalize(id)]?.filename == filename

    fun flatPath(id: String, large: Boolean): String {
        val row = flat.getValue(normalize(id))
        return "flat-avatars/" + if (large) row.large else row.small
    }

    @Synchronized
    private fun bitmapAt(assets: AssetManager, path: String): Bitmap? {
        bitmaps.get(path)?.let { return it }
        return runCatching {
            assets.open(path).use { BitmapFactory.decodeStream(it) }?.also { bitmaps.put(path, it) }
        }.getOrNull()
    }

    companion object {
        const val ROOT = "soft-avatars/"
        const val ELLA_ID = "mascot:ella"
        @Volatile private var installed: SoftAvatarCatalog? = null

        fun get(context: Context): SoftAvatarCatalog = installed ?: synchronized(this) {
            installed ?: parse(
                context.assets.open(ROOT + "legacy-mapping.json").bufferedReader().use { it.readText() },
                context.assets.open("flat-avatars/manifest.json").bufferedReader().use { it.readText() }
            ).also { installed = it }
        }

        /** The JVM/preview endpoint uses the same metadata files as Android assets. */
        fun preview(): SoftAvatarCatalog = installed ?: synchronized(this) {
            installed ?: parse(
                resource("legacy-mapping.json"),
                requireNotNull(SoftAvatarCatalog::class.java.classLoader?.getResourceAsStream("flat-avatars/manifest.json")).bufferedReader().use { it.readText() }
            ).also { installed = it }
        }

        private fun resource(name: String) =
            requireNotNull(SoftAvatarCatalog::class.java.classLoader?.getResourceAsStream(ROOT + name))
                .bufferedReader().use { it.readText() }

        private fun parse(mapping: String, flatManifest: String): SoftAvatarCatalog {
            val map = JsonParser.parseString(mapping).asJsonObject
            val legacy = map.getAsJsonObject("legacyToCanonical").entrySet().associate { it.key to it.value.asString }
            val defaultId = map.get("defaultId").asString
            val data = JsonParser.parseString(flatManifest).asJsonObject
            val files = data.getAsJsonObject("files")
            val choices = data.getAsJsonArray("avatars").toList()
            val flat = (choices + data.getAsJsonObject("exclusiveAvatar") + data.getAsJsonArray("retiredAvatars").toList()).associate { item ->
                val row = item.asJsonObject
                fun str(key: String) = row.get(key).asString
                val id = str("id")
                val small = str("png256")
                val hash = files.getAsJsonObject(small).get("sha256").asString
                "mascot:$id" to FlatAvatar(str("name"), str("nameEn"), str("color").drop(1).toInt(16), row.get("ornament").asInt, small, str("png512"), "$id-$hash.png")
            }
            val ids = choices.map { "mascot:" + it.asJsonObject.get("id").asString }
            require(defaultId in ids && ids.distinct() == ids && legacy.values.all { it in flat })
            return SoftAvatarCatalog(legacy, defaultId, ids, flat, data.get("paiScale").asFloat, data.get("headphoneScale").asFloat)
        }
    }
}
