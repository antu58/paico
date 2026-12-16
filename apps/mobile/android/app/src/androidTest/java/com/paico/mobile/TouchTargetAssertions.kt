package com.paico.mobile

import androidx.compose.ui.test.SemanticsNodeInteraction
import androidx.compose.ui.test.assertHasClickAction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.unit.dp
import org.junit.Assert.assertTrue

internal fun SemanticsNodeInteraction.assertTouchTarget(): SemanticsNodeInteraction {
    val node = assertIsDisplayed().assertHasClickAction().fetchSemanticsNode()
    val bounds = node.touchBoundsInRoot
    with(node.layoutInfo.density) {
        val minimum = 48.dp.roundToPx()
        val size = "${bounds.width.toDp()} × ${bounds.height.toDp()}"
        println("Touch target ${node.config[SemanticsProperties.TestTag]} $size")
        assertTrue("Expected at least 48 dp per side, got $size", bounds.width >= minimum && bounds.height >= minimum)
    }
    return this
}
