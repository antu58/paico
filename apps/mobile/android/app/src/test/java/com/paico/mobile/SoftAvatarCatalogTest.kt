package com.paico.mobile

import androidx.compose.ui.graphics.Color
import org.junit.Assert.*
import org.junit.Test
import javax.imageio.ImageIO

class SoftAvatarCatalogTest {
    @Test fun circleAvatarsUseTheNeutralControlSurface() {
        assertEquals(Color(0xFFF1F2F6), LinearLight.paiAvatar)
        assertEquals(Color(0xFF1E212A), LinearDark.paiAvatar)
    }

    @Test fun fallbackRetainsTheSameIdentityWhenBothPngSizesFail() {
        val catalog = SoftAvatarCatalog.preview()
        val fallback = javaClass.classLoader!!.getResourceAsStream("flat-avatars/fallback.json")!!.bufferedReader().use { it.readText() }
        fun bytes(id: String) = requireNotNull(catalog.fallbackBytes(id, fallback))
        assertArrayEquals(bytes("mascot:cat"), bytes("mascot:H1"))
        assertFalse(bytes("mascot:product").contentEquals(bytes("mascot:design")))
        assertEquals("WEBP", String(bytes("mascot:scallop"), 8, 4))
    }

    @Test fun allRealAssetsAndMappingsAreComplete() {
        val catalog = SoftAvatarCatalog.preview()
        val ids = "cloudlet scallop shroom crescent bellflower snowpuff flutter cactus visual-orange narwhal dino axolotl starling sproutling ember wisp seraph cat jellyfish rabbit octopus lion hamster panda"
            .split(" ").map { "mascot:$it" }
        val retired = setOf("mascot:scallop", "mascot:shroom", "mascot:flutter", "mascot:wisp", "mascot:seraph")
        val choices = "product design development operations data content video".split(" ").map { "mascot:$it" } + (ids - retired)
        assertEquals(choices, catalog.ids)
        val headphones = setOf("mascot:cat", "mascot:panda", "mascot:dino")
        for (id in choices + retired + SoftAvatarCatalog.ELLA_ID) {
            assertEquals(if (id in headphones) 1.12f else 1.18f, catalog.transparentScale(id))
        }
        assertEquals(1.12f, catalog.transparentScale("mascot:H1"))
        assertEquals(15, catalog.assets().count { catalog.hasAccessory(it.id) })
        assertEquals("flat-avatars/png-256/02-design.png", catalog.flatPath("mascot:design", false))
        val old = "A1:cloudlet B1:seraph D1:scallop E1:lion F1:starling G1:shroom H1:cat H2:narwhal I1:snowpuff J1:jellyfish K2:ember L2:crescent M1:cactus N1:bellflower O1:rabbit P3:octopus Q1:hamster R3:flutter S2:sproutling T1:panda"
            .split(" ").associate { "mascot:" + it.substringBefore(":") to "mascot:" + it.substringAfter(":") }
        assertEquals(old, catalog.legacy)
        old.forEach { (id, normalized) ->
            assertEquals(normalized, catalog.normalize(id))
            for (large in listOf(false, true)) {
                assertEquals(catalog.flatPath(normalized, large), catalog.flatPath(id, large))
            }
        }
        ids.forEach { assertEquals(it, catalog.normalize(it)) }
        listOf("", "mascot:unknown", "unrecognized").forEach { assertEquals("mascot:cloudlet", catalog.normalize(it)) }
        (ids + choices + SoftAvatarCatalog.ELLA_ID).distinct().forEach { id ->
            listOf(false to 256, true to 512).forEach { (large, side) ->
                val path = catalog.flatPath(id, large)
                val bytes = requireNotNull(javaClass.classLoader!!.getResourceAsStream(path)).use { it.readBytes() }
                val image = ImageIO.read(bytes.inputStream())
                assertEquals(path, side, image.width)
                assertEquals(path, side, image.height)
                assertTrue(path, image.colorModel.hasAlpha())
                assertEquals(path, 0, image.getRGB(0, 0) ushr 24)
                if (id in ids) {
                    val dir = if (large) "avatars-512" else "avatars"
                    val compat = "soft-avatars/$dir/" + path.substringAfterLast('/')
                    assertNull(javaClass.classLoader!!.getResource(compat))
                }
                if (!large) {
                    fun filename(data: ByteArray) = id.removePrefix("mascot:") + "-" +
                        java.security.MessageDigest.getInstance("SHA-256").digest(data).joinToString("") { "%02x".format(it) } + ".png"
                    assertTrue(catalog.matchesFlatFile(id, filename(bytes)))
                    assertFalse(catalog.matchesFlatFile(id, filename(bytes + 1.toByte())))
                }
            }
        }
        assertEquals(choices, catalog.assets(ella = false).map { it.id })
        assertEquals(listOf(SoftAvatarCatalog.ELLA_ID) + choices, catalog.assets().map { it.id })
        assertEquals(SoftAvatarCatalog.ELLA_ID, catalog.normalize(SoftAvatarCatalog.ELLA_ID))
        assertEquals("flat-avatars/png-256/00-ella.png", catalog.flatPath(SoftAvatarCatalog.ELLA_ID, false))
        assertEquals("Mango", catalog.name("mascot:product", english = true))
    }
}
