package com.paico.mobile

import androidx.compose.ui.unit.dp
import org.junit.Assert.*
import org.junit.Test

class ChatTopEdgeTest {
    private fun edge(header: Int, control: Int = 27, pill: Int = Int.MIN_VALUE,
                     scale: Float = 1f, sdk: Int = 31, hardware: Boolean = true, contrast: Boolean = false) =
        chatEdgeGeometry(header, control, pill, scale, sdk, hardware, contrast)

    @Test fun toolbarUsesItsOwnCoordinatesNotTheStatusBarOrFold() {
        for (inset in listOf(0, 4, 40)) assertEquals(ChatEdge(27.dp), edge(inset + 54, inset + 27))
        assertEquals(ChatEdge(10.dp), edge(74, 64)) // source below the toolbar
        assertEquals(ChatEdge(27.dp), edge(162, 81, scale = 3f))
    }

    @Test fun lastLightDefocusTracksTheMeasuredPillNotItsNominalFontSize() {
        // Normal, large text, optional source line and a relocated chat pane.
        for ((header, center) in listOf(90 to 72, 102 to 78, 142 to 118, 165 to 141)) {
            val sample = edge(header, pill = center)
            val start = header - sample.extent.value
            assertEquals(center - 14f, start, .01f)
            assertEquals(center + 10f, start + sample.fade.value, .01f)
            val y = (center + 6 - start) / sample.fade.value
            assertTrue(edgeWeight(y, 0) > edgeWeight(y, 1))
            assertTrue(edgeWeight(y, 1) > 0f)
            assertEquals(0f, edgeWeight(y, 2), 0f)
            assertEquals(sample, edge(header * 3, 81, center * 3, 3f))
        }
    }

    @Test fun missingOrClippedControlsAndUnsupportedRenderingKeepTheViewportClear() {
        for (center in listOf(Int.MIN_VALUE, 0, 54, 72)) assertEquals(ChatEdge(), edge(54, center))
        assertEquals(ChatEdge(), edge(54, sdk = 30))
        assertEquals(ChatEdge(), edge(54, hardware = false))
        assertEquals(ChatEdge(), edge(54, sdk = 36, contrast = true))
        assertEquals(ChatEdge(8.dp), edge(80, control = 72, pill = 74))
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
