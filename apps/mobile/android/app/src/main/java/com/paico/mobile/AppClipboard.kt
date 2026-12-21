package com.paico.mobile

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.os.PersistableBundle

internal interface AppClipboard {
    fun paste(): String?
    fun write(clip: ClipData)
    fun clear(label: String)
}

internal class SystemClipboard(private val context: Context) : AppClipboard {
    private val manager get(): ClipboardManager {
        check(!BuildConfig.UI_TEST_STORAGE)
        return context.getSystemService(ClipboardManager::class.java)
    }
    override fun paste() = manager.primaryClip?.getItemAt(0)?.text?.toString()
    override fun write(clip: ClipData) = manager.setPrimaryClip(clip)
    override fun clear(label: String) {
        if (manager.primaryClipDescription?.label == label) manager.clearPrimaryClip()
    }
}

internal fun AppModel.copyText(text: String, label: String = t("复制", "Copy")): Boolean {
    val success = try {
        clipboard.write(ClipData.newPlainText(label, text).apply {
            // Hide the copied value in Android’s system clipboard preview.
            description.extras = PersistableBundle().apply { putBoolean("android.content.extra.IS_SENSITIVE", true) }
        })
        true
    } catch (_: RuntimeException) {
        false
    }
    if (success) showOperationToast("已复制", "Copied", isCopy = true)
    else showOperationToast("复制失败，请重试。", "Copy failed. Try again.", error = true, isCopy = true)
    return success
}
