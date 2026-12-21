package com.paico.mobile

import android.content.ClipData

internal class TestClipboard : AppClipboard {
    var value: ClipData? = null
    var writes = 0
    var denied = false
    override fun paste() = value?.getItemAt(0)?.text?.toString()
    override fun write(clip: ClipData) {
        if (denied) throw SecurityException()
        writes++
        value = clip
    }
    override fun clear(label: String) {
        if (value?.description?.label == label) value = null
    }
    val text get() = value?.getItemAt(0)?.text.toString()
}
