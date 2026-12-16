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
    private val flatFilenames: Map<String, String>,
    private val backgrounds: Map<String, Background>
) {
    data class Background(val light: Int, val dark: Int)
    fun background(id: String): Background? = backgrounds[legacy[id] ?: id]

    private val byId = entries.associateBy { it.id }
    // Byte-weighted and lazy: static lists / large fallback frames share the same bounded cache.
    private val bitmaps by lazy {
        object : LruCache<String, Bitmap>(32 * 1024 * 1024) {
            override fun sizeOf(key: String, value: Bitmap) = value.allocationByteCount
        }
    }
    val ids get() = entries.map { it.id }
    fun normalize(id: String): String = (legacy[id] ?: id).takeIf { it == ELLA_ID || it in byId } ?: defaultId
    fun avatar(id: String): SoftAvatar = byId[normalize(id)] ?: byId.getValue(defaultId)
    fun name(id: String): String = if (normalize(id) == ELLA_ID) "艾拉专属 · 品牌云耳" else avatar(id).name
    fun assets(ella: Boolean = true): List<AvatarAsset> =
        (if (ella) listOf(AvatarAsset(ELLA_ID, exclusive_to = "ella")) else emptyList()) + entries.map { AvatarAsset(it.id) }

    fun bitmap(assets: AssetManager, id: String, large: Boolean): Bitmap? {
        val avatar = avatar(id)
        return bitmapAt(assets, ROOT + if (large) avatar.png512 else avatar.png)
    }

    fun flatBitmap(assets: AssetManager, id: String, large: Boolean): Bitmap? =
        bitmapAt(assets, flatPath(id, large))

    fun matchesFlatFile(id: String, filename: String): Boolean = filename.isNotBlank() && flatFilenames[normalize(id)] == filename

    fun flatPath(id: String, large: Boolean): String {
        val name = if (normalize(id) == ELLA_ID) "00-ella.png" else avatar(id).png.substringAfterLast("/")
        return "flat-avatars/" + (if (large) "png-512/" else "png-256/") + name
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

        /** The JVM/preview endpoint uses the same two metadata files as Android assets. */
        fun preview(): SoftAvatarCatalog = installed ?: synchronized(this) {
            installed ?: parse(
                resource("manifest.json"), resource("legacy-mapping.json"),
                requireNotNull(SoftAvatarCatalog::class.java.classLoader?.getResourceAsStream("flat-avatars/manifest.json")).bufferedReader().use { it.readText() }
            ).also { installed = it }
        }

        private fun resource(name: String) =
            requireNotNull(SoftAvatarCatalog::class.java.classLoader?.getResourceAsStream(ROOT + name))
                .bufferedReader().use { it.readText() }

        fun parse(manifest: String, mapping: String, flatManifest: String? = null): SoftAvatarCatalog {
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
            val manifestData = flatManifest?.let { JsonParser.parseString(it).asJsonObject }
            val backgrounds = manifestData?.getAsJsonObject("backgrounds")?.entrySet()?.associate { (id, value) ->
                fun color(key: String) = value.asJsonObject.get(key).asString.removePrefix("#").toInt(16) or 0xFF000000.toInt()
                id to Background(color("light"), color("dark"))
            }.orEmpty()
            val flatFilenames = manifestData?.let { flat ->
                val files = flat.getAsJsonObject("files")
                (flat.getAsJsonArray("avatars").toList() + flat.getAsJsonObject("exclusiveAvatar")).associate { item ->
                    val row = item.asJsonObject
                    val id = row.get("id").asString
                    val path = row.get("png256").asString
                    "mascot:$id" to "$id-${files.getAsJsonObject(path).get("sha256").asString}.png"
                }.also { require(it.keys == ids.toSet() + ELLA_ID) }
            }.orEmpty()
            return SoftAvatarCatalog(entries, legacy, defaultId, flatFilenames, backgrounds)
        }
    }
}
