package com.paico.mobile

import java.io.File
import kotlin.math.abs
import org.junit.Assert.*
import org.junit.Test

class JellySceneTest {
    private val packed by lazy {
        File("../../../../packages/jelly-avatar/editor.html").inputStream().use { jellyGeometry(it) }
    }

    @Test fun editorMeshesFitGpuBuffersAndEachAccessoryHasAContactMap() {
        for (id in 0..8) {
            val scene = JellyScene(packed, PaiAppearance(0x117799, id))
            assertEquals(2, scene.arms.count { it.front })
            assertEquals(2, scene.arms.count { !it.front })
            assertEquals(1, scene.arms.count { it.cradle })
            assertEquals(2, scene.meshes.count { it.kind == 2 })
            assertEquals(id != 0, scene.meshes.any { it.kind == id + 2 && it.kind > 2 })
            val bell = scene.meshes.single { it.kind == 0 }
            assertEquals(id != 0, bell.vertices.asList().chunked(JellyMesh.stride).any { it[9] < 1f })
            for (mesh in scene.meshes) {
                assertTrue(mesh.vertices.all(Float::isFinite))
                assertTrue(mesh.indices.all { (it.toInt() and 65535) < mesh.vertices.size / JellyMesh.stride })
            }
        }
    }

    private fun JellyMesh.points() = (vertices.indices step JellyMesh.stride).map {
        Point3(vertices[it], vertices[it + 1], vertices[it + 2])
    }

    @Test fun photoAndLiveBellShareTheIdleFraming() {
        val catalog = SoftAvatarCatalog.preview()
        val headphones = checkNotNull(catalog.appearance(Bot("p", "Pai", avatar = "mascot:panda")))
        val looks = listOf(headphones, headphones.copy(ornament = 0), headphones.copy(yaw = 0, tilt = 0),
            headphones.copy(yaw = 1630, tilt = -3410), headphones.copy(yaw = -9100, tilt = 8370),
            headphones.copy(yaw = -9600, tilt = -6700), headphones.copy(ornament = 8, yaw = 6200, tilt = 2300))
        for (look in looks) {
            val scene = JellyScene(packed, look)
            val parked = JellyTimeline(PaiMotion.Device)
            repeat(20) { parked.step(.05f) }
            scene.animate(parked)
            // The editor expands non-E captures only when an actual vertex would leave the photo.
            val atE = look.yaw == -3300 && look.tilt == -1600
            val target = if (atE) Point3(-.07606628f, -.11713231f, .4870659f) else Point3(0f, 0f, .5271139f)
            val camera = JellyTransform.camera(look.yaw, look.tilt)
            val radius = scene.meshes.filter { it.kind != KEYBOARD }.maxOf { mesh ->
                mesh.points().maxOf { point ->
                    val p = camera.rotate(point - target)
                    maxOf(abs(p.x), abs(p.y))
                }
            }
            val span = if (atE) 2.472917f else maxOf(2.472917f, 2 * radius + .018f)
            val frame = chatPhotoFrame(look)
            if (atE) assertEquals(frame, chatPhotoFrame(null))
            val error = scene.meshes.single { it.kind == 0 }.points().maxOf { point ->
                val photo = camera.rotate(point - target) * (46f * frame.scale / span)
                val live = scene.body * point * (46f / CHAT_PORTRAIT_SPAN)
                maxOf(abs(photo.x + 46f * frame.x - live.x), abs(photo.y - 46f * frame.y - live.y))
            }
            assertEquals(look.toString(), 0f, error, .03f)
        }
    }

    @Test fun bellStaysAtIdleScaleThroughMotion() {
        val scene = JellyScene(packed, PaiAppearance(0x388DE4, 1))
        val bell = scene.meshes.single { it.kind == 0 }.points()
        val clock = JellyTimeline(null)
        fun width(): Float {
            scene.animate(clock)
            return bell.maxOf { (scene.body * it).x } - bell.minOf { (scene.body * it).x }
        }
        repeat(20) { clock.step(.05f) }
        val idle = width()
        assertEquals(43.34f, idle * 46f / CHAT_PORTRAIT_SPAN, .05f)
        repeat(1250) { clock.step(.05f) }
        assertTrue(clock.sleeping)
        // Allow foreshortening as the rigid bell nods and turns.
        assertEquals(idle, width(), idle * .02f)
        for (mode in listOf(PaiMotion.Ponder, PaiMotion.Work, PaiMotion.Device)) {
            clock.pose(mode)
            repeat(80) {
                clock.step(.05f)
                assertEquals(idle, width(), idle * .02f)
            }
        }
        assertNull(clock.delayMillis)
    }

    @Test fun bindsDoNotSlideOrScaleWhenChangingPoseOrDragging() {
        val scene = JellyScene(packed, PaiAppearance(0, 0))
        val clock = JellyTimeline(null)
        for (mode in listOf(PaiMotion.Ponder, PaiMotion.Work, null)) {
            clock.pose(mode)
            repeat(95) {
                clock.step(.05f)
                scene.animate(clock)
                for (arm in scene.arms) {
                    val bones = arm.bones
                    for (j in 0..15) assertEquals(if (j % 5 == 0) 1f else 0f, bones[j], .0001f)
                    assertTrue(bones.all(Float::isFinite))
                }
            }
            clock.drag(.32f, .13f)
        }
    }

    @Test fun activeUsesEachPulseIdleIsThrottledAndSleepIsOneWakeup() {
        val clock = JellyTimeline(null)
        assertEquals(0L, clock.delayMillis)
        repeat(25) { clock.step(.05f) }
        assertTrue(clock.delayMillis!! in 32L..50L)
        repeat(1250) { clock.step(.05f) }
        assertTrue(clock.delayMillis!! > 1000)
        clock.wakeFromSleep()
        assertFalse(clock.sleeping)
        repeat(60) { clock.step(.05f) }
        assertNull(clock.delayMillis)
        clock.poke()
        assertEquals(0L, clock.delayMillis)
        clock.pose(PaiMotion.Work)
        repeat(150) { clock.step(1f / 120) }
        assertEquals(1f, clock.work, .001f)
        assertEquals(0L, clock.delayMillis)
        assertEquals(0f, clock.swim, .001f)
    }

    @Test fun deviceReturnsToThePhotoAndStaysParkedUntilInputOrRealIdle() {
        val chat = Conversation("s", "pai", runtimeActivity = RuntimeActivity(true, false, 1, 0, 0, 0))
        val device = paiMotion("pai", null, listOf(chat), Workspace())
        val look = PaiAppearance(0x138883, 7, 1630, -3410)
        val scene = JellyScene(packed, look)
        val photo = JellyTransform.camera(look.yaw, look.tilt) * JellyTransform.artist.inverse() * JellyTransform.bind
        val clock = JellyTimeline(device)
        fun settle() {
            repeat(120) { if (clock.delayMillis != null) clock.step(1f / 60) }
            assertNull(clock.delayMillis)
            scene.animate(clock)
            assertArrayEquals(photo.array(), scene.body.array(), .00001f)
            for (arm in scene.arms) for (i in arm.bones.indices)
                assertEquals(if ((i % 16) % 5 == 0) 1f else 0f, arm.bones[i], .00001f)
            for (value in listOf(clock.eyeX, clock.eyeY, clock.blink, clock.wobble, clock.doze,
                clock.work, clock.typing.show, clock.typing.beat, clock.reach, clock.swim))
                assertEquals(0f, value, 0f)
        }
        settle()
        for (mode in listOf(PaiMotion.Work, PaiMotion.Ponder)) {
            clock.pose(mode)
            repeat(100) { clock.step(.02f) }
            assertEquals(0L, clock.delayMillis)
            assertTrue(if (mode == PaiMotion.Work) clock.typing.show > 0f else clock.reach > 0f)
            clock.pose(device)
            assertEquals(0L, clock.delayMillis)
            settle()
            // Even a surface redraw, well past the idle nap, cannot schedule a wake.
            repeat(1400) {
                clock.step(.05f)
                clock.pose(device)
                assertNull(clock.delayMillis)
                assertFalse(clock.sleeping)
            }
            settle()
        }
        clock.poke()
        assertEquals(0L, clock.delayMillis)
        clock.step(.06f)
        assertNotEquals(0f, clock.wobble)
        settle()
        clock.drag(.5f, -.2f)
        clock.step(.05f)
        assertTrue(clock.yaw > .1f)
        clock.release()
        settle()
        clock.pose(null)
        repeat(1190) { clock.step(.05f) }
        assertEquals(42L, clock.delayMillis)
        assertEquals(0f, clock.doze, 0f)
        repeat(80) { clock.step(.05f) }
        assertTrue(clock.sleeping)
        clock.pose(device)
        settle()
    }

    @Test fun keyboardSharesTheStageAndOnlyItsTwoFrontFingertipsPressTheAssignedKeys() {
        val clock = JellyTimeline(PaiMotion.Work)
        val scene = JellyScene(packed, PaiAppearance(0x6068DE, 1))
        val hits = mutableListOf<Int>()
        var last = 0
        repeat(222) {
            clock.step(.01f)
            scene.animate(clock)
            val writing = clock.typing
            val pressed = when {
                writing.left.press > .9f -> -1
                writing.right.press > .9f -> 1
                else -> 0
            }
            if (pressed != 0 && last != pressed) hits += pressed
            last = pressed
            if (it == 122) clock.drag(.56f, .20f)
            if (pressed == 0) return@repeat
            for (mesh in scene.meshes.filter { it.arm?.front == true }) {
                val arm = checkNotNull(mesh.arm)
                val side = if (arm.cradle) -1 else 1
                val contact = scene.deck.inverse() * scene.body
                val v = mesh.vertices
                val b = arm.bones
                var nearest = Float.POSITIVE_INFINITY
                for (i in v.indices step JellyMesh.stride) {
                    if (v[i+10] != 15f) continue
                    fun axis(a: Int) = b[240+a]*v[i] + b[244+a]*v[i+1] + b[248+a]*v[i+2] + b[252+a]
                    val tip = contact * Point3(axis(0), axis(1), axis(2))
                    nearest = minOf(nearest, tip.z)
                }
                if (side == pressed) assertEquals(.036f - TRAVEL, nearest, .01f)
                else assertTrue(nearest > .08f)
            }
        }
        assertEquals(listOf(-1,1,-1,1,-1,1,-1,1), hits)
        assertTrue(clock.typing.check > .9f)
        repeat(78) { clock.step(.005f) }
        assertTrue(clock.typing.right.press > .8f)
        assertEquals(0f, clock.typing.left.press, .001f)
    }

    @Test fun accentsAndFourHeadBobsAreIndependentOfRefreshRate() {
        val typing = JellyTyping()
        val ups = mutableListOf<Int>()
        var pulse = false
        for (i in 0..1775) {
            typing.update(i / 1000f, 1f)
            if (typing.pulse > .9f && !pulse) ups += i
            pulse = typing.pulse > .9f
        }
        assertEquals(4, ups.size)
        for ((i, ms) in listOf(146,318,485,649,827,995,1156,1325).withIndex()) {
            typing.update(ms / 1000f, 1f)
            val high = if (i % 2 == 0) typing.right.high else typing.left.high
            assertEquals(if (i in listOf(0,4,7)) 1f else .75f, high, .001f)
            assertEquals(1f, typing.beat, .001f)
        }
    }

    @Test fun photoKeepsItsCameraAndBadEditorDataFailsClosed() {
        val header = java.util.Base64.getEncoder().encodeToString(
            java.util.Base64.getDecoder().decode("iVBORw0KGgoAAAANSUhEUgAAAIAAAACA") + ByteArray(40))
        val saved = Bot("pai","Pai", avatar = "jelly:1:138883:7:1630:-3410:$header")
        assertEquals(PaiAppearance(0x138883, 7, 1630, -3410), SoftAvatarCatalog.preview().appearance(saved))
        assertTrue(runCatching { jellyGeometry("no asset".byteInputStream()) }.isFailure)
        assertTrue(runCatching { JellyScene(packed.copyOf(200), PaiAppearance(0x138883, 7)) }.isFailure)
    }

    @Test fun detachingWithoutADragDoesNotRestartAParkedAvatar() {
        val clock = JellyTimeline(null)
        repeat(1400) { clock.step(.05f) }
        assertNull(clock.delayMillis)
        clock.release()
        clock.pose(null)
        clock.step(0f)
        assertNull(clock.delayMillis)
        assertEquals(0f, clock.swim, 0f)
        clock.drag(.4f, .2f)
        clock.step(.05f)
        clock.release()
        repeat(24) { clock.step(.05f) }
        assertEquals(0f, clock.yaw, .001f)
        assertEquals(0f, clock.pitch, .001f)
        assertTrue(clock.delayMillis!! > 0)
    }

    @Test fun interruptionsBlendFromTheLastPoseAndDoNotReplaySwim() {
        val clock = JellyTimeline(PaiMotion.Ponder)
        repeat(45) { clock.step(.04f) }
        clock.pose(PaiMotion.Work)
        repeat(5) { clock.step(.05f) }
        val w = clock.work
        assertTrue(w in .1f.. .9f)
        clock.pose(PaiMotion.Ponder)
        clock.step(0f)
        assertEquals(w, clock.work, .001f)
        clock.drag(.5f, .25f)
        repeat(50) { clock.step(.02f); clock.pose(PaiMotion.Ponder) }
        assertEquals(.5f, clock.yaw, .001f)
        clock.release()
        repeat(50) { clock.step(.02f) }
        assertEquals(0f, clock.yaw, .001f)
        assertEquals(0f, clock.swim, .001f)
        assertTrue(clock.thinkTime > 1f)
    }
}
