package com.paico.mobile

import androidx.compose.ui.graphics.Color
import org.junit.Assert.*
import org.junit.Test
import javax.imageio.ImageIO

class SoftAvatarCatalogTest {
    @Test fun sidebarAvatarUsesDedicatedThemeColors() {
        assertEquals(Color(0xFFE2E5EA), LinearLight.paiAvatar)
        assertEquals(Color(0xFF23252A), LinearDark.paiAvatar)
        val catalog = SoftAvatarCatalog.preview()
        for (id in catalog.ids + SoftAvatarCatalog.ELLA_ID) assertNotNull(id, catalog.background(id))
        assertEquals(0xFF25273D.toInt(), catalog.background("mascot:ella")?.dark)
        assertEquals(0xFFD4E4F7.toInt(), catalog.background("mascot:A1")?.light)
        assertNull(catalog.background("unknown"))
    }

    @Test fun allRealAssetsAndMappingsAreComplete() {
        val catalog = SoftAvatarCatalog.preview()
        val ids = "cloudlet scallop shroom crescent bellflower snowpuff flutter cactus visual-orange narwhal dino axolotl starling sproutling ember wisp seraph cat jellyfish rabbit octopus lion hamster panda"
            .split(" ").map { "mascot:$it" }
        assertEquals(ids, catalog.ids)
        assertEquals((0..23).toList(), catalog.entries.map { it.shape })
        val old = "A1:cloudlet B1:seraph D1:scallop E1:lion F1:starling G1:shroom H1:cat H2:narwhal I1:snowpuff J1:jellyfish K2:ember L2:crescent M1:cactus N1:bellflower O1:rabbit P3:octopus Q1:hamster R3:flutter S2:sproutling T1:panda"
            .split(" ").associate { "mascot:" + it.substringBefore(":") to "mascot:" + it.substringAfter(":") }
        assertEquals(old, catalog.legacy)
        old.forEach { (id, normalized) -> assertEquals(normalized, catalog.normalize(id)) }
        ids.forEach { assertEquals(it, catalog.normalize(it)) }
        listOf("", "mascot:unknown", "unrecognized").forEach { assertEquals("mascot:cloudlet", catalog.normalize(it)) }
        catalog.entries.forEach { entry ->
            listOf(entry.png to 256, entry.png512 to 512).forEach { (path, side) ->
                val image = requireNotNull(javaClass.classLoader!!.getResourceAsStream("soft-avatars/$path")).use(ImageIO::read)
                assertEquals(path, side, image.width)
                assertEquals(path, side, image.height)
                assertTrue(path, image.colorModel.hasAlpha())
                assertEquals(path, 0, image.getRGB(0, 0) ushr 24)
            }
        }
        catalog.entries.forEach { entry ->
            listOf(false to 256, true to 512).forEach { (large, side) ->
                val path = catalog.flatPath(entry.id, large)
                val bytes = requireNotNull(javaClass.classLoader!!.getResourceAsStream(path)).use { it.readBytes() }
                val image = ImageIO.read(bytes.inputStream())
                assertEquals(path, side, image.width)
                assertEquals(path, side, image.height)
                assertTrue(path, image.colorModel.hasAlpha())
                assertEquals(path, 0, image.getRGB(0, 0) ushr 24)
                val oldPath = "soft-avatars/" + if (large) entry.png512 else entry.png
                val old = requireNotNull(javaClass.classLoader!!.getResourceAsStream(oldPath)).use { it.readBytes() }
                assertFalse(path, bytes.contentEquals(old))
                if (!large) {
                    fun filename(data: ByteArray) = entry.id.removePrefix("mascot:") + "-" +
                        java.security.MessageDigest.getInstance("SHA-256").digest(data).joinToString("") { "%02x".format(it) } + ".png"
                    assertTrue(catalog.matchesFlatFile(entry.id, filename(bytes)))
                    assertFalse(catalog.matchesFlatFile(entry.id, filename(old)))
                }
            }
        }
        assertEquals(ids, catalog.assets(ella = false).map { it.id })
        assertEquals(listOf(SoftAvatarCatalog.ELLA_ID) + ids, catalog.assets().map { it.id })
        assertEquals(SoftAvatarCatalog.ELLA_ID, catalog.normalize(SoftAvatarCatalog.ELLA_ID))
        assertEquals("flat-avatars/png-256/00-ella.png", catalog.flatPath(SoftAvatarCatalog.ELLA_ID, false))
        assertTrue(catalog.matchesFlatFile(SoftAvatarCatalog.ELLA_ID, "ella-c3ac0b6b6d37088281d83fdd8dfbb8b5a53fc442718178749faa0375e6860b0b.png"))
        assertEquals(catalog.flatPath("mascot:H1", false), catalog.flatPath("mascot:cat", false))
    }
}
