package com.paico.mobile

import java.awt.image.BufferedImage
import java.io.ByteArrayOutputStream
import java.util.Base64
import javax.imageio.ImageIO
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class JellyPhotoTest {
    private fun png(size: Int = 128) = ByteArrayOutputStream().apply {
        ImageIO.write(BufferedImage(size, size, BufferedImage.TYPE_INT_ARGB), "png", this)
    }.toByteArray()
    private val prefix = "jelly:1:9659C9:8:-3300:-1600:"
    private val photo = prefix + Base64.getEncoder().encodeToString(png())

    @Test fun onlyBoundedVersionOnePngPhotosAreDisplayed() {
        val catalog = SoftAvatarCatalog.preview()
        assertEquals(1.18f, catalog.transparentScale(photo))
        assertEquals(1.12f, catalog.transparentScale(photo.replace(":8:", ":1:")))
        assertArrayEquals(png(), jellyPhoto(photo))
        assertNotNull(jellyPhoto(photo.replace("-3300:-1600", "18000:-9000")))
        assertNull(jellyPhoto(photo.replace("9659C9", "6068DE"), ella = false))
        for (bad in listOf("mascot:cat", photo.replace(":1:", ":2:"), photo.replace(":8:", ":9:"),
            photo.replace("-3300", "-18001"), photo.replace("-1600", "9001"), photo.replace("9659C9", "aa3300"),
            photo + "x".repeat(49152), prefix + "!!!!", prefix + Base64.getEncoder().encodeToString(png(129)))) {
            assertNull(jellyPhoto(bad))
        }
    }

    @Test fun customPhotosKeepTheirOwnAppearanceDuringWork() {
        val original = photo.replace("9659C9:8", "6068DE:0")
        val ella = Bot("pai", "Ella", kind = "secretary", avatar = original)
        val catalog = SoftAvatarCatalog.preview()
        assertTrue(catalog.appearance(ella)!!.original)
        assertNull(catalog.appearance(ella.copy(kind = "member")))
        val member = ella.copy(kind = "member", avatar = photo, avatar_filename = "product-${"a".repeat(64)}.png")
        assertEquals(WorkAppearance(0x9659C9, 8), catalog.appearance(member))
        for (avatar in listOf(photo, original.replace("6068DE", "9659C9"), original.replace(":0:", ":8:"),
                original.replace("-3300", "-3200"), original.replace("-1600", "1200"))) {
            assertNotNull(jellyPhoto(avatar))
            assertFalse(catalog.appearance(ella.copy(avatar = avatar))!!.original)
        }
    }

    @Test fun anotherWorkspaceReaderGetsThePhotoAndCanRestoreAPreset() = runBlocking {
        val fixture = PreviewEndpoint(true)
        val writer = Repository(fixture, "test")
        val reader = Repository(fixture, "test")
        val before = writer.load().bots.single { it.id == "bot-1" }
        writer.saveBot(before.copy(avatar = photo), before)
        val after = reader.load().bots.single { it.id == before.id }
        assertEquals(photo, after.avatarId)
        assertEquals(before.name, after.name)
        assertEquals(photo, mergeWorkspace(Workspace(), json("bots" to listOf(after))).bots.single().avatarId)
        assertEquals(400, assertThrows(ApiFailure::class.java) {
            runBlocking { writer.saveBot(after.copy(avatar = photo.replace("9659C9", "6068DE")), after) }
        }.status)
        writer.saveBot(after.copy(avatar = "mascot:H1"), after)
        assertEquals("mascot:cat", reader.load().bots.single { it.id == before.id }.avatarId)
    }
}
