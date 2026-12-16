package com.paico.mobile

import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.Box
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties

/**
 * Observe only unclaimed taps, after children had both their Initial and Main
 * passes. Don't consume pointers or move focus on down; that would steal
 * clicks (especially Send with the IME up), long presses and selection.
 */
@Composable
internal fun Modifier.dismissKeyboardOnBlankTap(): Modifier {
    val focus = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    return pointerInput(focus, keyboard) {
        awaitEachGesture {
            val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Final)
            if (down.isConsumed) return@awaitEachGesture
            while (true) {
                val event = awaitPointerEvent(PointerEventPass.Final)
                val change = event.changes.singleOrNull() ?: break
                if (change.id != down.id || change.isConsumed ||
                    (change.position - down.position).getDistance() > viewConfiguration.touchSlop
                ) break
                if (!change.pressed) {
                    if (change.uptimeMillis - down.uptimeMillis < viewConfiguration.longPressTimeoutMillis) {
                        focus.clearFocus()
                        keyboard?.hide()
                    }
                    break
                }
            }
        }
    }
}

/** Dialogs own their own Compose root; the Activity root cannot see their taps. */
@Composable
internal fun KeyboardDismissDialog(
    onDismissRequest: () -> Unit,
    properties: DialogProperties = DialogProperties(),
    content: @Composable () -> Unit
) {
    Dialog(onDismissRequest = onDismissRequest, properties = properties) {
        ToastDialogHost()
        Box(Modifier.dismissKeyboardOnBlankTap(), propagateMinConstraints = true) { content() }
    }
}
