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

    @Test fun allRealAssetsAndMappingsAreComplete() {
        val catalog = SoftAvatarCatalog.preview()
        val ids = "cloudlet scallop shroom crescent bellflower snowpuff flutter cactus visual-orange narwhal dino axolotl starling sproutling ember wisp seraph cat jellyfish rabbit octopus lion hamster panda"
            .split(" ").map { "mascot:$it" }
        val retired = setOf("mascot:scallop", "mascot:shroom", "mascot:flutter", "mascot:wisp", "mascot:seraph")
        val choices = "product design development operations data content video".split(" ").map { "mascot:$it" } + (ids - retired)
        assertEquals(choices, catalog.ids)
        assertTrue(catalog.assets().all { catalog.transparentScale(it.id) == 1.18f })
        assertTrue(retired.all { catalog.transparentScale(it) == 1f })
        assertEquals(8, catalog.assets().count { catalog.isPai(it.id) })
        assertEquals("flat-avatars/png-256/02-design.png", catalog.flatPath("mascot:design", false))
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
        assertEquals(choices, catalog.assets(ella = false).map { it.id })
        assertEquals(listOf(SoftAvatarCatalog.ELLA_ID) + choices, catalog.assets().map { it.id })
        assertEquals(SoftAvatarCatalog.ELLA_ID, catalog.normalize(SoftAvatarCatalog.ELLA_ID))
        assertEquals("flat-avatars/png-256/00-ella.png", catalog.flatPath(SoftAvatarCatalog.ELLA_ID, false))
        assertTrue(catalog.matchesFlatFile(SoftAvatarCatalog.ELLA_ID, "ella-cecc92b0d4e1f6e9d7bcacb61286334e873e705a604f3d9a255c0dc4d2e29abb.png"))
        assertEquals(catalog.flatPath("mascot:H1", false), catalog.flatPath("mascot:cat", false))
    }
}
