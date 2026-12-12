package com.skiff.mobile

import android.content.ComponentName
import android.content.Intent
import android.content.res.Configuration
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.drawable.AdaptiveIconDrawable
import android.graphics.drawable.Drawable
import android.os.Build
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import java.io.DataInputStream
import java.util.Locale
import java.util.zip.ZipFile

@RunWith(AndroidJUnit4::class)
class LauncherAssetsUiTest {
    private val instrumentation get() = InstrumentationRegistry.getInstrumentation()

    @Test fun defaultLauncherEntryInheritsLocalizedLabel() {
        val context = instrumentation.targetContext
        check(BuildConfig.UI_TEST_STORAGE && context.packageName == EXPECTED_UI_TEST_APP_ID)
        val manager = context.packageManager
        assertEquals(R.string.app_name, context.applicationInfo.labelRes)
        for ((locale, expected) in listOf(Locale.ENGLISH to "PaiCo UI Test", Locale.SIMPLIFIED_CHINESE to "派派协作 UI Test")) {
            val configuration = Configuration(context.resources.configuration).apply { setLocale(locale) }
            assertEquals(expected, context.createConfigurationContext(configuration).getString(R.string.app_name))
        }
        val launch = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER).setPackage(context.packageName)
        val entries = manager.queryIntentActivities(launch, PackageManager.MATCH_DISABLED_COMPONENTS).map { it.activityInfo }
        assertEquals(setOf("com.skiff.mobile.MainActivityIndigo", "com.skiff.mobile.MainActivityDark",
            "com.skiff.mobile.MainActivityLight"), entries.map { it.name }.toSet())
        assertEquals("com.skiff.mobile.MainActivityIndigo", entries.single { it.enabled }.name)
        for (entry in entries) {
            assertEquals(MainActivity::class.java.name, entry.targetActivity)
            assertEquals(context.getString(R.string.app_name), entry.loadLabel(manager).toString())
            assertTrue(entry.icon in setOf(R.mipmap.ic_launcher, R.mipmap.ic_launcher_round))
        }
        assertEquals("com.skiff.mobile.MainActivityIndigo", manager.queryIntentActivities(launch, 0).single().activityInfo.name)
    }

    @Test fun legacyEntryCanLaunchUntilReplacementRestoresDefault() {
        val context = instrumentation.targetContext
        check(BuildConfig.UI_TEST_STORAGE && context.packageName == EXPECTED_UI_TEST_APP_ID)
        val manager = context.packageManager
        val entries = listOf("Indigo", "Dark", "Light")
            .map { ComponentName(context, MainActivity::class.java.name + it) }
        val entry = entries.first()
        val before = entries.associateWith(manager::getComponentEnabledSetting)
        val launch = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER).setPackage(context.packageName)
        fun set(component: ComponentName, state: Int) =
            manager.setComponentEnabledSetting(component, state, PackageManager.DONT_KILL_APP)
        try {
            for (legacy in entries.drop(1)) {
                set(entry, PackageManager.COMPONENT_ENABLED_STATE_DISABLED)
                set(legacy, PackageManager.COMPONENT_ENABLED_STATE_ENABLED)
                assertEquals(legacy.className, manager.queryIntentActivities(launch, 0).single().activityInfo.name)
                val migration = LauncherEntryMigration()
                repeat(2) { migration.onReceive(context, Intent(Intent.ACTION_MY_PACKAGE_REPLACED)) }
                assertTrue(entries.all { manager.getComponentEnabledSetting(it) == PackageManager.COMPONENT_ENABLED_STATE_DEFAULT })
                assertEquals(entry.className, manager.queryIntentActivities(launch, 0).single().activityInfo.name)
            }
        } finally {
            before.forEach { (component, state) -> set(component, state) }
        }
    }

    private enum class IconRole { Legacy, Background, Foreground, Monochrome, Notification, Brand }
    private data class IconAsset(val size: Int, val role: IconRole)

    private fun expectedAssets(): Map<String, IconAsset> = buildMap {
        for ((density, size) in mapOf("mdpi" to 48, "hdpi" to 72, "xhdpi" to 96,
            "xxhdpi" to 144, "xxxhdpi" to 192)) {
            for (name in listOf("ic_launcher", "ic_launcher_round")) {
                put("mipmap-$density/$name.png", IconAsset(size, IconRole.Legacy))
            }
            put("drawable-$density/ic_skiff_notification.png", IconAsset(size / 2, IconRole.Notification))
        }
        put("drawable-xxxhdpi/ic_launcher_fg_light.png", IconAsset(432, IconRole.Foreground))
        put("drawable-xxxhdpi/ic_launcher_bg_light.png", IconAsset(432, IconRole.Background))
        for (style in listOf("dark", "light")) {
            put("drawable-nodpi/ic_skiff_$style.png", IconAsset(1024, IconRole.Brand))
        }
        put("drawable-xxxhdpi/ic_launcher_monochrome.png", IconAsset(432, IconRole.Monochrome))
    }

    // Count 4-connected regions at half alpha coverage. In the source PNG
    // each enclosed eye must also have a completely transparent pixel.
    private fun assertSilhouette(
        label: String, pixels: IntArray, size: Int, bodies: Int, eyes: Int?,
        requireTrueCutouts: Boolean = true,
        coverage: Int = 128
    ) {
        fun regions(solid: Boolean): Pair<Int, Int> {
            val visited = BooleanArray(pixels.size)
            val queue = IntArray(pixels.size)
            var count = 0
            var trueCutouts = 0
            fun eligible(i: Int) = (Color.alpha(pixels[i]) >= coverage) == solid
            for (start in pixels.indices) {
                if (visited[start] || !eligible(start)) continue
                var head = 0
                var tail = 0
                var touchesEdge = false
                var transparent = false
                fun visit(i: Int) {
                    if (!visited[i] && eligible(i)) {
                        visited[i] = true
                        queue[tail++] = i
                    }
                }
                visit(start)
                while (head < tail) {
                    val i = queue[head++]
                    val x = i % size
                    val y = i / size
                    if (x == 0 || x == size - 1 || y == 0 || y == size - 1) touchesEdge = true
                    if (Color.alpha(pixels[i]) == 0) transparent = true
                    if (x > 0) visit(i - 1)
                    if (x < size - 1) visit(i + 1)
                    if (y > 0) visit(i - size)
                    if (y < size - 1) visit(i + size)
                }
                if (solid || !touchesEdge) {
                    count++
                    if (transparent) trueCutouts++
                }
            }
            return count to trueCutouts
        }
        assertEquals("$label: separate silhouettes", bodies, regions(true).first)
        if (eyes != null) {
            val (holes, trueCutouts) = regions(false)
            assertEquals("$label: enclosed eyes", eyes, holes)
            if (requireTrueCutouts) assertEquals("$label: truly transparent eyes", eyes, trueCutouts)
        }
    }

    @Test fun packagedIconsMatchV3RolesAndGeometry() {
        val context = instrumentation.targetContext
        check(BuildConfig.UI_TEST_STORAGE && context.packageName == EXPECTED_UI_TEST_APP_ID)
        val expected = expectedAssets()
        assertEquals(20, expected.size)
        ZipFile(context.applicationInfo.sourceDir).use { archive ->
            val icons = archive.entries().asSequence().filter {
                it.name.startsWith("res/") && it.name.endsWith(".png") &&
                    it.name.substringAfterLast('/').let { name ->
                        name.startsWith("ic_launcher") || name.startsWith("ic_skiff_")
                    }
            }.toList()
            assertEquals(20, icons.size)
            val actual = mutableSetOf<String>()
            icons.forEach { entry ->
                val path = entry.name.removePrefix("res/").replace(Regex("-v\\d+/"), "/")
                val asset = checkNotNull(expected[path]) { "Unexpected icon PNG: $path" }
                assertTrue("Duplicate icon PNG: $path", actual.add(path))
                val (size, role) = asset
                val rgb = role == IconRole.Legacy || role == IconRole.Background
                val bytes = archive.getInputStream(entry).use { it.readBytes() }
                DataInputStream(bytes.inputStream()).use { png ->
                    fun readChunkType() = String(ByteArray(4).also { png.readFully(it) }, Charsets.US_ASCII)
                    assertEquals(0x89504e470d0a1a0aUL.toLong(), png.readLong())
                    assertEquals(13, png.readInt())
                    assertEquals("IHDR", readChunkType())
                    assertEquals(entry.name, size, png.readInt())
                    assertEquals(entry.name, size, png.readInt())
                    assertEquals(8, png.readUnsignedByte())
                    assertEquals(if (rgb) 2 else 6, png.readUnsignedByte())
                    png.skipBytes(7) // compression, filter, interlace, CRC
                    while (png.available() > 0) {
                        val length = png.readInt()
                        val kind = readChunkType()
                        assertNotEquals("tRNS", kind)
                        png.skipBytes(length + 4)
                    }
                }
                val bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size)
                try {
                    assertEquals(entry.name, !rgb, bitmap.hasAlpha())
                    val pixels = IntArray(size * size)
                    bitmap.getPixels(pixels, 0, size, 0, 0, size, size)
                    if (rgb) {
                        val color = Color.parseColor("#F8F9FD")
                        for (i in 0 until size) {
                            assertEquals(path, color, pixels[i])
                            assertEquals(path, color, pixels[(size - 1) * size + i])
                            assertEquals(path, color, pixels[i * size])
                            assertEquals(path, color, pixels[i * size + size - 1])
                        }
                        if (role == IconRole.Background) assertTrue(path, pixels.all { it == color })
                    } else {
                        for (corner in listOf(0, size - 1, size * (size - 1), pixels.lastIndex)) {
                            assertEquals(path, 0, Color.alpha(pixels[corner]))
                        }
                        assertTrue(path, pixels.any { Color.alpha(it) == 255 })
                        if (role == IconRole.Brand) return@forEach
                        for (i in 0 until size) {
                            for (edge in listOf(i, (size - 1) * size + i, i * size, i * size + size - 1)) {
                                assertEquals(path, 0, Color.alpha(pixels[edge]))
                            }
                        }
                        if (role == IconRole.Foreground || role == IconRole.Monochrome) {
                            val radius = size * 33.0 / 108
                            assertTrue("$path: 66dp safe circle", pixels.indices.all { i ->
                                val x = i % size + .5 - size / 2.0
                                val y = i / size + .5 - size / 2.0
                                Color.alpha(pixels[i]) == 0 || x * x + y * y <= radius * radius
                            })
                        }
                        if (role == IconRole.Foreground) {
                            assertSilhouette(path, pixels, size, 4, 0)
                            // Even anti-aliased edges must not bridge the four shapes.
                            val covered = pixels.map { if (Color.alpha(it) > 0) Color.BLACK else Color.TRANSPARENT }.toIntArray()
                            assertSilhouette(path, covered, size, 4, 0)
                        } else {
                            val monochrome = role == IconRole.Monochrome
                            val rgbColor = if (monochrome) 0 else 0xFFFFFF
                            assertTrue("$path: pure mask color", pixels.all {
                                Color.alpha(it) == 0 || (it and 0xFFFFFF) == rgbColor
                            })
                            assertSilhouette(path, pixels, size, if (monochrome) 4 else 1, if (monochrome) 8 else 2)
                        }
                    }
                } finally {
                    bitmap.recycle()
                }
            }
            assertEquals(expected.keys, actual)
        }
    }

    @Test fun adaptiveIconKeepsLightArtworkAndSystemMonochromeInBothModes() {
        val context = instrumentation.targetContext
        check(BuildConfig.UI_TEST_STORAGE && context.packageName == EXPECTED_UI_TEST_APP_ID)
        fun themedContext(night: Boolean) = context.createConfigurationContext(
            Configuration(context.resources.configuration).apply {
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    if (night) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            }
        )
        for (night in listOf(false, true)) {
            val themed = themedContext(night)
            for (id in listOf(R.mipmap.ic_launcher, R.mipmap.ic_launcher_round)) {
                assertAdaptiveLayers(checkNotNull(themed.getDrawable(id)))
            }
        }
    }

    private fun assertAdaptiveLayers(drawable: Drawable) {
        assertTrue(drawable is AdaptiveIconDrawable)
        val adaptive = drawable as AdaptiveIconDrawable
        val foreground = checkNotNull(adaptive.foreground)
        val background = checkNotNull(adaptive.background)
        assertNotSame(foreground, background)
        fun render(layer: Drawable, verify: (Bitmap) -> Unit) {
            val bitmap = Bitmap.createBitmap(432, 432, Bitmap.Config.ARGB_8888)
            try {
                layer.setBounds(0, 0, 432, 432)
                layer.draw(Canvas(bitmap))
                verify(bitmap)
            } finally {
                bitmap.recycle()
            }
        }
        val bgColor = Color.parseColor("#F8F9FD")
        val fgColor = Color.parseColor("#5E6AD2")
        render(background) { bitmap ->
            assertEquals(bgColor, bitmap.getPixel(0, 0))
            assertEquals(bgColor, bitmap.getPixel(216, 210))
        }
        render(foreground) { bitmap ->
            assertEquals(0, Color.alpha(bitmap.getPixel(0, 0)))
            val pixels = IntArray(432 * 432)
            bitmap.getPixels(pixels, 0, 432, 0, 0, 432, 432)
            assertSilhouette("Runtime foreground", pixels, 432, 4, 0)
            assertTrue("Light launcher blue cloud", pixels.any { pixel ->
                Color.alpha(pixel) == 255 &&
                    kotlin.math.abs(Color.red(pixel) - Color.red(fgColor)) <= 2 &&
                    kotlin.math.abs(Color.green(pixel) - Color.green(fgColor)) <= 2 &&
                    kotlin.math.abs(Color.blue(pixel) - Color.blue(fgColor)) <= 2
            })
        }
        if (Build.VERSION.SDK_INT >= 33) {
            val monochrome = checkNotNull(adaptive.monochrome)
            assertNotSame(foreground, monochrome)
            assertNotSame(background, monochrome)
            render(monochrome) { bitmap ->
                val pixels = IntArray(432 * 432)
                bitmap.getPixels(pixels, 0, 432, 0, 0, 432, 432)
                // The APK's eight fully transparent eyes are checked at half
                // coverage above. Runtime density conversion can shift the
                // antialias coverage of thin eye boundaries; require all four
                // shapes and all eight openings at a common coverage contour.
                assertTrue("Runtime monochrome must retain four shapes and eight distinct eyes",
                    listOf(128, 96, 160, 64, 192).any { coverage ->
                        runCatching {
                            assertSilhouette("Runtime monochrome", pixels, 432, 4, 8,
                                requireTrueCutouts = false, coverage = coverage)
                        }.isSuccess
                    })
                assertTrue(pixels.any { it == Color.BLACK })
            }
        }
    }
}
