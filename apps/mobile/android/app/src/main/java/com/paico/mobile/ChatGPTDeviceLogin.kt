package com.paico.mobile

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

internal enum class SignInStep { Main, Help, Address, CopyFailed, Callback }

@Composable
internal fun ChatGPTDeviceLogin(
    model: AppModel, state: CloudLoginState, step: SignInStep, navigate: (SignInStep) -> Unit,
    hasBrowser: Boolean, browser: () -> Unit, open: () -> Boolean, copy: (String) -> Boolean,
    check: () -> Unit, retry: () -> Unit
) {
    val session = state.session
    val code = session?.deviceCode
    val url = session?.browserUrl
    val help = model.t("登录遇到问题？", "Trouble signing in?")
    val address = step == SignInStep.Address && url != null
    var waiting by remember(session?.id) { mutableStateOf(false) }
    val action = Modifier.fillMaxWidth().heightIn(min = 50.dp)
    if (step == SignInStep.Help && (url != null || hasBrowser)) {
        ProfileCard {
            @Composable fun option(tag: String, title: String, hint: String, click: () -> Unit) {
                Row(Modifier.fillMaxWidth().testTag(tag).clickable(onClick = click).padding(16.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    if (tag == "cloud-address") Icon(painterResource(R.drawable.ic_engine_link), null, tint = linear.secondary)
                    else LanguageGlyph(size = 20.dp)
                    Column(Modifier.weight(1f).padding(horizontal = 12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(title, fontWeight = FontWeight.Medium, color = linear.ink)
                        Text(hint, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                    }
                    LinearChevronRight()
                }
            }
            if (url != null) option("cloud-address", model.t("网页没打开", "Page didn’t open"),
                model.t("复制授权网址，在浏览器中打开。", "Copy the sign-in URL and open it in a browser.")) {
                navigate(SignInStep.Address)
            }
            if (url != null && hasBrowser) ProfileDivider()
            if (hasBrowser) option("cloud-method-browser", model.t("无法使用设备码", "Can’t use a device code"),
                model.t("改用浏览器登录，手动粘贴返回链接。", "Sign in with a browser and paste the redirect URL."), browser)
        }
        return
    }
    @Composable fun status(title: String, hint: String? = null, waiting: Boolean = false) {
        val clock = waiting || state.issue == CloudLoginState.Issue.Expired
        Row(Modifier.fillMaxWidth().testTag(if (waiting) "cloud-waiting" else "cloud-login-error"),
            horizontalArrangement = if (hint == null) Arrangement.Center else Arrangement.Start,
            verticalAlignment = Alignment.CenterVertically) {
            Icon(painterResource(if (clock) R.drawable.ic_engine_clock else R.drawable.ic_engine_info),
                null, tint = if (clock) linear.link else linear.warning)
            Text(title, Modifier.padding(start = 8.dp), color = linear.ink, fontWeight = FontWeight.SemiBold)
        }
        if (hint != null) Text(hint, color = linear.secondary)
    }
    if (session != null && code == null && state.issue == CloudLoginState.Issue.Poll) {
        status(model.signInError(CloudLoginState.Issue.Poll))
        LinearPrimaryButton(check, action.testTag("cloud-check")) { Text(model.t("重新检查", "Check again")) }
    } else if (code == null && state.issue == null) {
        LoginStatus(model.t("正在获取设备码…", "Getting your device code…"))
        return
    } else if (code == null || url == null) {
        val expired = state.issue == CloudLoginState.Issue.Expired
        status(if (expired) model.t("设备码已过期", "Device code expired") else model.signInError(state.issue ?: CloudLoginState.Issue.Failed))
        LinearPrimaryButton(retry, action.testTag("cloud-retry-login"), enabled = !state.busy) {
            Text(if (expired) model.t("获取新设备码", "Get a new device code") else model.t("重试", "Retry"))
        }
    } else {
        val offline = state.issue == CloudLoginState.Issue.Poll
        val manual = step == SignInStep.CopyFailed
        fun copyCode(): Boolean {
            val copied = copy(code)
            if (!address) navigate(if (copied) SignInStep.Main else SignInStep.CopyFailed)
            return copied
        }
        fun visit() {
            if (open()) { waiting = true; navigate(SignInStep.Main) } else navigate(SignInStep.Address)
        }
        when {
            address -> status(model.t("未能自动打开网页", "Page didn’t open"),
                model.t("在浏览器打开下方网址，输入设备码并确认。", "Open the URL in a browser, enter your device code and confirm."))
            offline -> status(model.t("暂时无法确认登录状态", "Can’t check sign-in status"),
                model.t("请检查网络连接，无需重复授权。", "Check your connection. No need to authorize again."))
            manual -> status(model.t("设备码未能复制", "Couldn’t copy the device code"),
                model.t("点设备码重试，或在 ChatGPT 手动输入。", "Tap the code to retry or enter it manually in ChatGPT."))
            waiting -> status(model.t("等待 ChatGPT 确认", "Waiting for ChatGPT"), waiting = true)
        }
        ProfileCard {
            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(model.t("设备码", "Device code"), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("cloud-copy-code")
                    .clickable(onClickLabel = model.t("复制设备码", "Copy device code")) { copyCode() },
                    verticalAlignment = Alignment.CenterVertically) {
                    Text(code, Modifier.weight(1f).testTag("cloud-device-code"), fontFamily = FontFamily.Monospace,
                        fontSize = 26.sp, lineHeight = 32.sp, fontWeight = FontWeight.SemiBold, color = linear.ink)
                    Icon(painterResource(R.drawable.ic_copy), null, Modifier.size(20.dp), tint = linear.link)
                }
                if (address) {
                    androidx.compose.material3.HorizontalDivider(color = ProfileStyle.separator)
                    Text(model.t("授权网址", "Sign-in URL"), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                    Text(url, color = linear.ink)
                }
            }
        }
        when {
            address -> {
                LinearPrimaryButton({ copy(url) }, action.testTag("cloud-copy-url")) {
                    Text(model.t("复制授权网址", "Copy sign-in URL"))
                }
                LinearTextButton(::visit, action.testTag("cloud-browser")) { Text(model.t("重新打开网页", "Reopen page")) }
                return
            }
            offline -> LinearPrimaryButton(check, action.testTag("cloud-check")) { Text(model.t("重新检查", "Check again")) }
            else -> {
                if (!waiting && !manual) Text(model.t("在 ChatGPT 粘贴设备码并确认授权。",
                    "Paste the device code in ChatGPT and authorize access."), color = linear.secondary)
                LinearPrimaryButton({ if (manual || copyCode()) visit() }, action.testTag("cloud-browser")) {
                    Text(when {
                        manual -> model.t("前往 ChatGPT ↗", "Go to ChatGPT ↗")
                        waiting -> model.t("重新复制并前往 ChatGPT ↗", "Copy again and go to ChatGPT ↗")
                        else -> model.t("复制设备码并前往 ChatGPT ↗", "Copy device code and go to ChatGPT ↗")
                    }, textAlign = TextAlign.Center)
                }
            }
        }
    }
    if (hasBrowser || url != null) LinearTextButton({ navigate(SignInStep.Help) }, action.testTag("cloud-help")) {
        Text(help)
        LinearChevronRight(size = 14.dp)
    }
}
