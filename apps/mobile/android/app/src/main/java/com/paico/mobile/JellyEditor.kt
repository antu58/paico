package com.paico.mobile

import android.annotation.SuppressLint
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.ui.graphics.asImageBitmap
import android.view.ViewGroup.LayoutParams
import android.webkit.*
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Surface
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.DialogProperties
import com.google.gson.JsonParser
import kotlinx.coroutines.delay

@Composable
internal fun FirstAvatar(model: AppModel, client: PaiDraft, enabled: Boolean) {
    var open by remember(client) { mutableStateOf(false) }
    val draft = Bot("", client.name, avatar = client.avatar)
    Box(Modifier.testTag("first-avatar").clickable(enabled, model.t("更换头像", "Change avatar"), Role.Button) { open = true }) {
        val assets = LocalContext.current.assets
        val preview = remember(assets, client.avatar) {
            if (client.avatar.isEmpty()) model.softAvatarCatalog.firstPai(assets)?.asImageBitmap() else null
        }
        if (preview != null) {
            Image(preview, null, Modifier.size(64.dp).background(linear.paiAvatar, CircleShape).padding(4.5.dp))
        } else Avatar(model, draft, 64.dp, variant = AvatarVariant.Circle)
    }
    if (open && enabled) MemberAvatarEditor(model, draft, onDraft = { client.avatar = it }) { open = false }
}

@Composable
internal fun MemberAvatarEditor(model: AppModel, member: Bot, onDraft: ((String) -> Unit)? = null, close: () -> Unit) {
    val owner = remember { model.activeRepository }
    val baseline = remember { member }
    var submitted by remember { mutableStateOf<Long?>(null) }

    fun save(avatar: String) {
        if (owner !== model.activeRepository) return
        if (onDraft != null) onDraft(avatar)
        else if (model.workspace.bots.any { it.id == baseline.id && it.deletingAt.isEmpty() }) {
            model.saveBot(baseline.copy(avatar = avatar), baseline)
        }
    }

    val context = LocalContext.current
    val web = remember { runCatching { WebView(context) }.getOrNull() }
    var ready by remember { mutableStateOf(false) }
    fun unavailable() {
        if (submitted == null && owner === model.activeRepository) {
            close()
            model.showOperationToast("暂时无法拍照，请重试。", "Camera unavailable. Try again.", error = true)
        }
    }
    LaunchedEffect(ready) {
        if (!ready) {
            if (web != null) delay(15000)
            unavailable()
        }
    }
    val completion = model.completionFor(submitted)
    LaunchedEffect(completion) {
        if (completion != null) {
            submitted = null
            if (completion.failure == null) close() else web?.evaluateJavascript("window.ellaResult(false)", null)
        }
    }
    KeyboardDismissDialog(
        onDismissRequest = { if (submitted == null) close() },
        properties = DialogProperties(usePlatformDefaultWidth = false)
    ) {
        val wide = LocalConfiguration.current.screenWidthDp > 605
        Surface(
            Modifier.padding(LocalDialogPane.current ?: PaddingValues()).widthIn(max = 760.dp).heightIn(max = if (wide) 600.dp else Dp.Infinity).fillMaxSize(),
            shape = if (wide) LinearTokens.xl else RectangleShape, color = linear.floating
        ) {
            Column(Modifier.imePadding()) {
                LinearSheetTopBar(model, model.t("调整头像", "Edit avatar"), "jelly-top-bar", submitted == null, close)
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    val initial = remember(baseline) {
                        if (jellyPhoto(baseline.avatar, baseline.protected) != null) baseline.avatar
                        else model.softAvatarCatalog.normalize(baseline)
                    }
                    val background = linear.floating.toArgb()
                    val theme = if (linear.dark) "dark" else "light"
                    if (web != null) AndroidView(
                        modifier = Modifier.fillMaxSize().testTag("jelly-editor"),
                        factory = {
                            // WRAP_CONTENT reports a zero CSS media height, even in a full-screen Compose box.
                            web.layoutParams = LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT)
                            web.setBackgroundColor(background)
                            web.loadEditor(initial, model.t("zh", "en"), baseline.protected, theme) { type, avatar ->
                                if (submitted != null || owner !== model.activeRepository) return@loadEditor
                                when (type) {
                                    "ready" -> ready = true
                                    "cancel" -> close()
                                    "save" -> {
                                        if (!ready || model.busy || jellyPhoto(avatar, baseline.protected) == null) {
                                            web.evaluateJavascript("window.ellaResult(false)", null)
                                            model.showOperationToast("头像保存失败，请重试。", "Could not save the avatar. Try again.", error = true)
                                            return@loadEditor
                                        }
                                        val prior = model.actionId
                                        save(avatar)
                                        if (model.actionId != prior) submitted = model.actionId else close()
                                    }
                                    "error" -> unavailable()
                                }
                            }
                            web
                        },
                        onRelease = {
                            it.removeJavascriptInterface("Ella")
                            it.stopLoading()
                            it.destroy()
                        }
                    )
                    if (!ready) CircularProgressIndicator()
                }
            }
        }
    }
}

private const val EDITOR_URL = "https://jelly.invalid/editor.html"

// Only the signed APK document gets the bridge. No external documents, storage, file URLs or network requests.
@SuppressLint("SetJavaScriptEnabled")
private fun WebView.loadEditor(avatar: String, lang: String, ella: Boolean, theme: String, event: (String, String) -> Unit) {
    settings.apply {
        allowFileAccess = false
        allowContentAccess = false
        blockNetworkLoads = true
        javaScriptEnabled = true
    }
    addJavascriptInterface(object {
        @JavascriptInterface fun postMessage(message: String) {
            if (message.length > 49280) return
            val data = runCatching { JsonParser.parseString(message).asJsonObject }.getOrNull() ?: return
            post { if (isAttachedToWindow) event(data.str("type"), data.str("avatar")) }
        }
    }, "Ella")
    webViewClient = object : WebViewClient() {
        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true
        override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
            if (request.isForMainFrame) event("error", "")
        }
        override fun onPageFinished(view: WebView, url: String) {
            if (url == EDITOR_URL && view.isAttachedToWindow) {
                view.evaluateJavascript("document.documentElement.dataset.theme='$theme';window.ellaOpen(${gson.toJson(avatar)},'$lang',$ella)", null)
            }
        }
        override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
            event("error", "")
            return true
        }
    }
    val html = runCatching { context.assets.open("editor.html").bufferedReader().use { it.readText() } }.getOrNull()
    if (html == null) post { event("error", "") }
    else loadDataWithBaseURL(EDITOR_URL, html, "text/html", "UTF-8", null)
}
