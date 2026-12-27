package com.paico.mobile

import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import org.junit.Assert.*
import org.junit.Test

class WorkspaceLayoutTest {
    @Test fun coverAndPhoneUseExistingBottomNavigationEvenInLandscape() {
        for ((width, height) in listOf(360 to 800, 840 to 520, 1100 to 599)) {
            val layout = workspaceLayout(width.dp, height.dp, false, null, Page.Bots)
            assertFalse(layout.rail)
            assertFalse(layout.wide)
            assertTrue(showBottomNavigation(layout.rail, Page.Bots, detail = false))
            assertFalse(showBottomNavigation(layout.rail, Page.Bots, detail = true))
        }
    }

    @Test fun flatInnerDisplayAndTabletStillRespectAvailableSpace() {
        val flat = WorkspaceFold(true, 300.dp, 300.dp, separating = false)
        for (fold in listOf(null, flat)) {
            fun layout(w: Int, h: Int) = workspaceLayout(w.dp, h.dp, fold == null, fold, Page.Bots)
            assertFalse(layout(599, 900).rail)
            assertFalse(layout(850, 479).rail)
            val tablet = layout(600, 480)
            assertTrue(tablet.rail && tablet.wide)
            assertNull(tablet.dual)
            assertEquals(PaddingValues(), tablet.singlePane)
        }
    }

    @Test fun verticalHingeKeepsTheRailButOnlyChatsSpanBothPanes() {
        val fold = WorkspaceFold(true, 420.dp, 440.dp)
        fun layout(page: Page) = workspaceLayout(860.dp, 640.dp, false, fold, page)
        assertEquals(fold, layout(Page.Bots).dual)
        for (page in railPages) {
            val shell = layout(page)
            assertTrue(shell.rail)
            assertEquals(page == Page.Bots, shell.wide)
            assertEquals(if (page == Page.Bots) fold else null, shell.dual)
            assertEquals(PaddingValues(end = 440.dp), shell.singlePane)
        }
        assertFalse(layout(Page.Search).rail)
        assertNull(workspaceLayout(759.dp, 640.dp, true, fold, Page.Bots).dual)
        assertNull(workspaceLayout(860.dp, 400.dp, true, fold, Page.Bots).dual)
        assertFalse(workspaceLayout(800.dp, 500.dp, false, WorkspaceFold(true, 810.dp, 830.dp), Page.Bots).rail)
    }

    @Test fun tabletopNeverStraddlesTheHinge() {
        val fold = WorkspaceFold(false, 420.dp, 440.dp)
        val top = workspaceLayout(860.dp, 800.dp, true, fold, Page.Bots)
        assertFalse(top.rail)
        assertEquals(PaddingValues(bottom = 380.dp), top.singlePane)
        val bottom = workspaceLayout(860.dp, 1000.dp, true, fold, Page.Tasks)
        assertTrue(bottom.rail)
        assertEquals(PaddingValues(top = 440.dp), bottom.singlePane)
    }

    @Test fun resourceListSharesChatWidthAndReservesDetailSpace() {
        assertEquals(268.dp, resourceListWidth(1200.dp - RailWidth))
        for (width in listOf(600, 620, 648, 720, 960, 1280)) {
            val room = width.dp - RailWidth
            val list = resourceListWidth(room)
            assertTrue(list in 208.dp..268.dp)
            assertTrue(room - list >= 320.dp)
        }
    }

    @Test fun railMenuFitsBetweenItsAnchorAndTheHinge() {
        assertEquals(248.dp, railMenuWidth(null))
        for (start in listOf(300.dp, 320.dp, 420.dp)) {
            val fold = WorkspaceFold(true, start, start + 12.dp)
            assertTrue(railMenuWidth(fold) in 228.dp..248.dp)
            assertTrue(RailWidth + railMenuWidth(fold) + 8.dp <= start)
        }
    }

    @Test fun sharedCanvasKeepsDistinctRailFeedback() {
        assertEquals(Color.White, LinearLight.canvas)
        assertEquals(Color(0xFFF8F9FB), LinearLight.workspaceList)
        assertEquals(Color(0xFFEEF0F4), LinearLight.workspaceSelection)
        assertEquals(Color(0xFFE8EBEF), LinearLight.inspectorLine)
        assertEquals(Color(0xFFDFE3E9), LinearLight.railSelection)
        assertEquals(Color(0xFF252C39), LinearLight.railSelectionInk)
        assertEquals(Color(0xFF08090A), LinearDark.canvas)
        assertEquals(Color(0xFF101114), LinearDark.workspaceList)
        assertEquals(Color(0xFF1D2026), LinearDark.workspaceSelection)
        assertEquals(Color(0xFF202329), LinearDark.inspectorLine)
        assertEquals(Color(0xFF2A303A), LinearDark.railSelection)
        assertEquals(Color(0xFFF0F3F8), LinearDark.railSelectionInk)
        for (palette in listOf(LinearLight, LinearDark)) {
            assertNotEquals(palette.chatSelection, palette.railSelection)
            assertNotEquals(palette.composerSendBg, palette.railSelection)
        }
    }
}
