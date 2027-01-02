package com.paico.mobile

import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import org.junit.Assert.*
import org.junit.Test
import kotlin.math.roundToInt

class ChatTopEdgeTest {
    private fun edge(header: Int, control: Int = 27, pill: Int = Int.MIN_VALUE,
                     scale: Float = 1f, sdk: Int = 31, hardware: Boolean = true, contrast: Boolean = false,
                     controls: Int = header) =
        chatEdgeGeometry(header, controls, control, pill, scale, chatBlurEnabled(sdk, hardware, contrast))

    @Test fun toolbarUsesItsOwnCoordinatesNotTheStatusBarOrFold() {
        for (inset in listOf(0, 4, 40)) assertEquals(ChatEdge(27.dp), edge(inset + 54, inset + 27))
        assertEquals(ChatEdge(10.dp), edge(74, 64)) // source below the toolbar
        assertEquals(ChatEdge(27.dp), edge(162, 81, scale = 3f))
    }

    @Test fun theSoftEdgeFollowsThePaintedPillNotItsExpandedHitBox() {
        for ((header, center) in listOf(90 to 72, 102 to 78, 142 to 118, 165 to 141)) {
            val sample = edge(header, pill = center)
            val start = header - sample.extent.value
            assertEquals(center + 6f, start + sample.extent.value / 2, .01f)
            assertEquals(sample.extent, sample.overlay)
            assertEquals(sample, edge(header * 3, 81, center * 3, 3f))
            val lastSoft = (header - 4f - start) / sample.extent.value
            var previous = 0f
            for (i in 0..100) {
                val y = i / 100f
                val weights = (0..2).map { edgeWeight(y, it, sample.overlay.value) }
                assertTrue(weights.sum() >= previous && weights.sum() <= 1f)
                assertTrue(weights.count { it > 0f } <= 2)
                if (y <= lastSoft) assertEquals(0f, weights[0], 0f)
                if (i == 50) assertEquals(.5f, weights.sum(), .001f)
                previous = weights.sum()
            }
        }
    }

    @Test fun pillDetailRecoversAcrossTheHeaderBottomBeforeTheClip() {
        for (span in listOf(24f, 36f, 64f)) {
            // Distances from the header bottom, not from the 48 dp hit target.
            fun weight(offset: Float, level: Int) = edgeWeight(1f + offset / span, level, span)
            assertEquals(0f, weight(-PillMargin.value, 0), 0f)
            assertTrue(weight(0f, 0) > 0f && weight(0f, 1) > 0f)
            assertEquals(1f, weight(0f, 0) + weight(0f, 1), .0001f)
            var last = 0f
            for (i in 0..24) {
                val sharp = weight(i * .5f - PillMargin.value, 0)
                assertTrue(sharp >= last)
                last = sharp
            }
            for (end in listOf(6f, 8f)) {
                assertEquals(1f, weight(end, 0), .0001f)
                assertEquals(0f, weight(end, 1), .0001f)
            }
        }
    }

    @Test fun missingOrClippedControlsAndUnsupportedRenderingKeepTheViewportClear() {
        for (center in listOf(Int.MIN_VALUE, 0, 54, 72)) assertEquals(ChatEdge(), edge(54, center))
        assertEquals(ChatEdge(), edge(54, sdk = 30))
        assertEquals(ChatEdge(), edge(54, hardware = false))
        assertEquals(ChatEdge(), edge(54, sdk = 36, contrast = true))
        assertEquals(8.dp, edge(80, control = 72, pill = 74).extent)
        assertEquals(0.dp, edge(90, pill = 72, sdk = 30, controls = 54).overlay)
    }

    @Test fun nativeViewportDoesNotMoveEvenBeforeTheFirstMessageReachesTheToolbar() {
        for ((scale, bar, pill) in listOf(Triple(2.625f, 142, 96), Triple(1f, 54, 36))) {
            for (sdk in listOf(30, 31)) {
                for (source in listOf(0, (20 * scale).roundToInt())) {
                    val header = bar + source
                    val control = if (source == 0) bar / 2 else bar + source / 2
                    val idle = edge(header, control, scale = scale, sdk = sdk)
                    val busy = edge(header + pill, control, header + pill / 2, scale, sdk, controls = header)
                    assertEquals(header - (idle.overlap.value * scale).roundToInt(),
                        header + pill - (busy.overlap.value * scale).roundToInt())
                    assertEquals(idle.padding, busy.padding)
                }
            }
        }
    }

    @Test fun aSingleSwitchKeepsTheSameClearanceAtZeroAndOnePixelFromTheTop() {
        for (scale in listOf(1f, 2.625f, 3f)) {
            val density = Density(scale)
            val bar = (54 * scale).roundToInt()
            for (sdk in listOf(30, 31)) for (wide in listOf(false, true)) for (line in listOf(16.sp, 44.sp)) {
                val height = with(density) { maxOf(28.dp.roundToPx(), line.roundToPx()) + 2 * 4.dp.roundToPx() }
                val hit = maxOf(height, (48 * scale).roundToInt())
                fun first(active: Boolean): Int {
                    val header = if (active) bar + height else bar
                    val center = if (active) bar + height / 2 else Int.MIN_VALUE
                    val state = edge(header, bar / 2, center, scale, sdk, controls = bar)
                    val origin = header - (state.overlap.value * scale).roundToInt()
                    return origin + (state.contentTop(density, line, wide).value * scale).roundToInt()
                }
                val atTop = first(false)
                assertEquals(atTop, first(true))
                assertTrue(atTop - 1 >= bar + hit)
            }
        }
    }

    @Test fun changingThePillKeepsTheReadingOriginAtTheToolbar() {
        for (sdk in listOf(30, 31)) for (scale in listOf(1f, 2.625f, 3f)) {
            val toolbar = (54 * scale).roundToInt()
            for (extra in listOf(0, 96, 150, 0)) {
                val header = toolbar + extra
                val edge = edge(header, toolbar / 2, if (extra == 0) Int.MIN_VALUE else header - extra / 2, scale, sdk, controls = toolbar)
                val pane = header - (edge.overlay.value * scale).roundToInt()
                val origin = pane - ((edge.overlap - edge.overlay).value * scale).roundToInt() +
                    (edge.padding.value * scale).roundToInt()
                assertEquals(toolbar, origin)
                assertTrue(edge.overlap >= edge.extent)
                assertEquals(sdk < 31, edge.extent == 0.dp)
            }
        }
    }

    @Test fun adjacentLevelsShareOneFadeWithoutDoublePaintingTheText() {
        var previous = 0f
        for (index in 0..128) {
            val y = index / 128f
            val weights = (0..2).map { edgeWeight(y, it) }
            assertTrue(weights.all { it in 0f..1f })
            assertTrue(weights.count { it > 0f } <= 2)
            val opacity = weights.sum()
            assertTrue(opacity >= previous && opacity <= 1f)
            if (index == 0) assertEquals(0f, opacity, 0f)
            previous = opacity
        }
        assertEquals(1f, edgeWeight(1f, 0), 0f)
    }
}
