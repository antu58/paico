package com.paico.mobile

import android.view.KeyEvent
import org.junit.Assert.assertEquals
import org.junit.Test

class ComposerKeyTest {
    @Test fun composerActionFollowsReplyAndDraft() {
        assertEquals(ComposerAction.Idle, composerAction(false, " ", false))
        assertEquals(ComposerAction.Stop, composerAction(true, " ", false))
        assertEquals(ComposerAction.Send, composerAction(true, "继续", false))
        assertEquals(ComposerAction.Send, composerAction(true, "", true))
        assertEquals(ComposerAction.Send, composerAction(false, "", true))
    }

    @Test fun hardwareShortcuts() {
        fun key(code: Int = KeyEvent.KEYCODE_ENTER, ctrl: Boolean = false, alt: Boolean = false,
            shift: Boolean = false, hardware: Boolean = true, ime: Boolean = false,
            ready: Boolean = true, busy: Boolean = true) =
            composerKey(code, shift, ctrl, alt, false, hardware, ime, ready, busy)
        assertEquals(ComposerKey.Send, key())
        assertEquals(ComposerKey.Newline, key(shift = true))
        assertEquals(ComposerKey.Queue, key(ctrl = true))
        assertEquals(ComposerKey.Queue, key(alt = true))
        assertEquals(ComposerKey.Newline, key(ctrl = true, busy = false))
        assertEquals(ComposerKey.Newline, key(alt = true, busy = false))
        assertEquals(ComposerKey.Queue, key(KeyEvent.KEYCODE_TAB))
        assertEquals(null, key(KeyEvent.KEYCODE_TAB, ready = false))
        assertEquals(null, key(KeyEvent.KEYCODE_TAB, busy = false))
        assertEquals(null, key(KeyEvent.KEYCODE_TAB, ime = true))
        assertEquals(null, key(ime = true))
        assertEquals(null, key(hardware = false))
    }
}
