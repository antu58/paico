package com.paico.mobile

import androidx.compose.ui.unit.sp
import org.junit.Assert.assertEquals
import org.junit.Test

class AndroidTypographyTest {
    @Test fun controlsUseMobileSizes() {
        assertEquals(16.sp, LinearTokens.body.fontSize)
        assertEquals(24.sp, LinearTokens.body.lineHeight)
        assertEquals(14.sp, LinearTokens.buttonLabel.fontSize)
        assertEquals(20.sp, LinearTokens.buttonLabel.lineHeight)
    }

    @Test fun replyUsesReadingLineHeight() {
        assertEquals(16.sp, LinearTokens.replyBody.fontSize)
        assertEquals(26.sp, LinearTokens.replyBody.lineHeight)
    }
}
