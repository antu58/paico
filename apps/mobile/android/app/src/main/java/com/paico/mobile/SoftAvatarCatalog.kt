package com.paico.mobile

import android.content.Context
import android.content.res.AssetManager
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.LruCache
import com.google.gson.JsonParser

/** The manifest is the only shape/color/order authority; the shipped PNGs are its idle frames. */
internal data class SoftAvatar(
    val id: String, val name: String, val shape: Int,
    val width: Float, val height: Float, val irregular: Float,
    val tint: String, val shadow: String, val accent: String, val blush: String,
    val png: String, val png512: String
)

internal class SoftAvatarCatalog private constructor(
    val entries: List<SoftAvatar>, val legacy: Map<String, String>, val defaultId: String,
    val ids: List<String>, private val flat: Map<String, FlatAvatar>, private val paiScale: Float
) {
    private data class FlatAvatar(val name: String, val group: String, val small: String, val large: String, val filename: String)
    private val byId = entries.associateBy { it.id }
    // Byte-weighted and lazy: static lists / large fallback frames share the same bounded cache.
    private val bitmaps by lazy {
        object : LruCache<String, Bitmap>(32 * 1024 * 1024) {
            override fun sizeOf(key: String, value: Bitmap) = value.allocationByteCount
        }
    }
    fun isPai(id: String) = flat[id]?.group == "pai"
    fun transparentScale(id: String) = if (id == ELLA_ID || id in ids) paiScale else 1f
    fun normalize(id: String): String = (legacy[id] ?: id).takeIf { it in flat } ?: defaultId
    fun avatar(id: String): SoftAvatar = byId[normalize(id)] ?: byId.getValue(defaultId)
    fun name(id: String): String = flat.getValue(normalize(id)).name
    fun assets(ella: Boolean = true): List<AvatarAsset> =
        (if (ella) listOf(AvatarAsset(ELLA_ID, exclusive_to = "ella")) else emptyList()) + ids.map { AvatarAsset(it) }

    fun bitmap(assets: AssetManager, id: String, large: Boolean): Bitmap? {
        val avatar = avatar(id)
        return bitmapAt(assets, ROOT + if (large) avatar.png512 else avatar.png)
    }

    fun flatBitmap(assets: AssetManager, id: String, large: Boolean): Bitmap? =
        bitmapAt(assets, flatPath(id, large))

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
                context.assets.open(ROOT + "manifest.json").bufferedReader().use { it.readText() },
                context.assets.open(ROOT + "legacy-mapping.json").bufferedReader().use { it.readText() },
                context.assets.open("flat-avatars/manifest.json").bufferedReader().use { it.readText() }
            ).also { installed = it }
        }

        /** The JVM/preview endpoint uses the same metadata files as Android assets. */
        fun preview(): SoftAvatarCatalog = installed ?: synchronized(this) {
            installed ?: parse(
                resource("manifest.json"), resource("legacy-mapping.json"),
                requireNotNull(SoftAvatarCatalog::class.java.classLoader?.getResourceAsStream("flat-avatars/manifest.json")).bufferedReader().use { it.readText() }
            ).also { installed = it }
        }

        private fun resource(name: String) =
            requireNotNull(SoftAvatarCatalog::class.java.classLoader?.getResourceAsStream(ROOT + name))
                .bufferedReader().use { it.readText() }

        private fun parse(manifest: String, mapping: String, flatManifest: String): SoftAvatarCatalog {
            val rows = JsonParser.parseString(manifest).asJsonObject
            val map = JsonParser.parseString(mapping).asJsonObject
            val entries = rows.getAsJsonArray("avatars").map { item ->
                val row = item.asJsonObject
                fun str(key: String) = row.get(key).asString
                fun num(key: String) = row.get(key).asFloat
                SoftAvatar("mascot:" + str("id"), str("name"), row.get("shape").asInt,
                    num("width"), num("height"), num("irregular"), str("color"), str("shadow"),
                    str("accent"), str("blush"), str("png"), str("png512"))
            }
            val legacy = map.getAsJsonObject("legacyToCanonical").entrySet().associate { it.key to it.value.asString }
            val defaultId = map.get("defaultId").asString
            val ids = entries.map { it.id }
            require(entries.size == 24 && ids.distinct().size == 24 && entries.map { it.shape } == (0..23).toList())
            require(ids == map.getAsJsonArray("ids").map { it.asString } && defaultId in ids)
            require(legacy.size == 20 && legacy.values.distinct().size == 20 && legacy.values.all { it in ids })
            val data = JsonParser.parseString(flatManifest).asJsonObject
            val files = data.getAsJsonObject("files")
            val choices = data.getAsJsonArray("avatars").toList()
            val flat = (choices + data.getAsJsonObject("exclusiveAvatar") + data.getAsJsonArray("retiredAvatars").toList()).associate { item ->
                val row = item.asJsonObject
                fun str(key: String) = row.get(key).asString
                val id = str("id")
                val small = str("png256")
                val hash = files.getAsJsonObject(small).get("sha256").asString
                "mascot:$id" to FlatAvatar(str("name"), str("group"), small, str("png512"), "$id-$hash.png")
            }
            return SoftAvatarCatalog(entries, legacy, defaultId, choices.map { "mascot:" + it.asJsonObject.get("id").asString },
                flat, data.get("paiScale").asFloat)
        }
    }
}
