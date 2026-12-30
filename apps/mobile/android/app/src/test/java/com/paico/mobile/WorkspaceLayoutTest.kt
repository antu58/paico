package com.paico.mobile

import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import org.junit.Assert.*
import org.junit.Test

class WorkspaceLayoutTest {
    private fun layout(width: Int, scale: Float = 1f, hinge: WorkspaceFold? = null, page: Page = Page.Bots) =
        workspaceLayout(width.dp, 800.dp, scale, hinge, page)

    @Test fun onlyUsableWindowSpaceControlsSplit() {
        for (width in listOf(360, 510, 600, 613)) {
            val shell = layout(width)
            assertFalse(shell.rail)
            assertFalse(shell.wide)
            assertTrue(showBottomNavigation(shell.rail, Page.Bots, detail = false))
            assertFalse(showBottomNavigation(shell.rail, Page.Bots, detail = true))
        }
        for (height in listOf(280, 479, 900)) {
            val shell = workspaceLayout(614.dp, height.dp, 1f, null, Page.Bots)
            assertTrue(shell.wide)
            assertEquals(50.dp, shell.railWidth)
            assertEquals(204.dp, shell.listWidth)
        }
    }

    @Test fun resourceListSharesChatWidthAndReservesDetailSpace() {
        for ((width, rail, list) in listOf(Triple(669, 50, 204), Triple(834, 56, 236), Triple(1000, 60, 256))) {
            val shell = layout(width)
            assertEquals(rail.dp, shell.railWidth)
            assertEquals(list.dp, shell.listWidth)
            assertEquals(shell, layout(width, page = Page.Nodes))
        }
        for (scale in listOf(1f, 1.3f, 1.5f, 2f)) {
            var previous = 0.dp
            for (width in 510..1400) {
                val shell = layout(width, scale)
                if (!shell.wide) {
                    assertEquals(0.dp, previous)
                    continue
                }
                assertTrue(shell.rail && shell.railWidth in 50.dp..60.dp)
                assertTrue(shell.listWidth >= previous && shell.listWidth >= 204.dp)
                assertTrue(width.dp - shell.railWidth - shell.listWidth >= 48.dp + 312.dp * scale)
                previous = shell.listWidth
            }
            assertTrue(previous > 0.dp)
        }
        assertFalse(layout(669, 1.5f).wide)
        assertTrue(layout(1000, 1.5f).wide)
    }

    @Test fun inspectorFitsAfterReservingChatAndList() {
        for (width in listOf(613, 614, 669, 834, 1099)) assertEquals(0.dp, layout(width).inspectorWidth)
        for (width in listOf(1100, 1210)) {
            val shell = layout(width)
            assertEquals(320.dp, shell.inspectorWidth)
            assertTrue(width.dp - shell.railWidth - shell.listWidth - shell.inspectorWidth >= 360.dp)
            assertEquals(shell, workspaceLayout(width.dp, 260.dp, 1f, null, Page.Bots))
        }
        assertEquals(0.dp, layout(1210, page = Page.Nodes).inspectorWidth)
        assertTrue(layout(1100, 1.5f).wide)
        assertEquals(0.dp, layout(1100, 1.5f).inspectorWidth)
        assertTrue(layout(1460, 1.5f).inspectorWidth > 320.dp)
        val fold = WorkspaceFold(true, 420.dp, 440.dp)
        assertEquals(0.dp, layout(1119, hinge = fold).inspectorWidth)
        assertEquals(320.dp, layout(1120, hinge = fold).inspectorWidth)
        assertEquals(0.dp, layout(1210, hinge = WorkspaceFold(true, 600.dp, 610.dp)).inspectorWidth)
        assertEquals(320.dp, layout(1100, hinge = WorkspaceFold(false, 380.dp, 400.dp)).inspectorWidth)
    }

    @Test fun verticalHingeRequiresBothPanesToFitIndependently() {
        val fold = WorkspaceFold(true, 254.dp, 274.dp)
        assertEquals(fold, layout(634, hinge = fold).dual)
        assertEquals(fold, workspaceLayout(634.dp, 800.dp, 1f, WorkspaceFold(true, 360.dp, 380.dp), Page.Bots, rtl = true).dual)
        assertFalse(layout(633, hinge = fold).wide)
        assertFalse(layout(700, hinge = fold.copy(start = 253.dp)).wide)
        assertFalse(layout(700, 1.3f, fold).wide)
        assertEquals(layout(700), layout(700, hinge = fold.copy(separating = false)))
        assertEquals(layout(700), layout(700, hinge = WorkspaceFold(true, 810.dp, 830.dp)))
        val middle = WorkspaceFold(true, 420.dp, 440.dp)
        for (page in railPages) {
            val shell = layout(860, hinge = middle, page = page)
            assertTrue(shell.rail)
            assertEquals(page == Page.Bots, shell.wide)
            assertEquals(if (page == Page.Bots) middle else null, shell.dual)
            assertEquals(PaddingValues(end = 440.dp), shell.singlePane)
        }
        assertFalse(layout(860, hinge = middle, page = Page.Search).rail)
        assertTrue(layout(1100, hinge = middle).wide)
        assertTrue(layout(1100, hinge = middle, page = Page.Nodes).wide)
    }

    @Test fun tabletopNeverStraddlesTheHinge() {
        val fold = WorkspaceFold(false, 420.dp, 440.dp)
        val top = layout(860, hinge = fold)
        assertTrue(top.rail)
        assertEquals(PaddingValues(bottom = 380.dp), top.singlePane)
        val bottom = workspaceLayout(860.dp, 1000.dp, 1f, fold, Page.Tasks)
        assertTrue(bottom.rail)
        assertEquals(PaddingValues(top = 440.dp), bottom.singlePane)
    }

    @Test fun railMenuFitsBetweenItsAnchorAndTheHinge() {
        assertEquals(248.dp, railMenuWidth(null, 60.dp))
        for (start in listOf(254.dp, 300.dp, 320.dp, 420.dp)) {
            val fold = WorkspaceFold(true, start, start + 12.dp)
            val rail = layout(900, hinge = fold).railWidth
            assertTrue(railMenuWidth(fold, rail) in 196.dp..248.dp)
            assertTrue(rail + railMenuWidth(fold, rail) + 8.dp <= start)
        }
    }

    @Test fun sharedCanvasKeepsDistinctRailFeedback() {
        assertEquals(Color.White, LinearLight.canvas)
        assertEquals(Color(0xFFF8F9FB), LinearLight.workspaceList)
        assertEquals(Color(0xFFEEF0F4), LinearLight.workspaceSelection)
        assertEquals(Color(0xFFDFE3E9), LinearLight.railSelection)
        assertEquals(Color(0xFF252C39), LinearLight.railSelectionInk)
        assertEquals(Color(0xFF08090A), LinearDark.canvas)
        assertEquals(Color(0xFF101114), LinearDark.workspaceList)
        assertEquals(Color(0xFF1D2026), LinearDark.workspaceSelection)
        assertEquals(Color(0xFF2A303A), LinearDark.railSelection)
        assertEquals(Color(0xFFF0F3F8), LinearDark.railSelectionInk)
        for (palette in listOf(LinearLight, LinearDark)) {
            assertNotEquals(palette.chatSelection, palette.railSelection)
            assertNotEquals(palette.composerSendBg, palette.railSelection)
        }
    }
}
