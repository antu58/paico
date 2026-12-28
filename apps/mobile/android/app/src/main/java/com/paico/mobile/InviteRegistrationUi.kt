package com.paico.mobile

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import java.time.ZoneId
import kotlinx.coroutines.*

@Composable
internal fun InviteActivation(model: AppModel, expiresAt: Long) {
    var code by remember(expiresAt, model.invitePrefill) { mutableStateOf(model.invitePrefill) }
    var wait by remember { mutableLongStateOf(0) }
    BackHandler { model.cancelInvite() }
    LaunchedEffect(expiresAt, model.busy) {
        if (!model.busy) {
            delay(expiresAt - System.currentTimeMillis())
            if (model.inviteExpiresAt == expiresAt) model.cancelInvite(expired = true)
        }
    }
    LaunchedEffect(model.inviteRetryAt) {
        do {
            wait = ((model.inviteRetryAt - System.currentTimeMillis() + 999) / 1000).coerceAtLeast(0)
            if (wait > 0) delay(1000)
        } while (wait > 0)
        if ((model.error as? ApiFailure)?.status == 429 && model.inviteRetryAt > 0) model.clearError()
    }
    val enabled = !model.busy && wait == 0L && code.isNotBlank()
    val button = Modifier.fillMaxWidth().heightIn(min = 48.dp)
    Text(model.t("输入邀请码完成注册", "Enter an invite code to sign up"),
        color = linear.ink, style = MaterialTheme.typography.titleMedium)
    LinearInput(code, { input ->
        code = normalizeInvite(input)
        if (wait == 0L) model.clearError()
    }, Modifier.fillMaxWidth().testTag("invite-input"), enabled = !model.busy,
        label = { Text(model.t("邀请码", "Invite code")) }, singleLine = true,
        isError = (model.error as? ApiFailure)?.body?.str("error") == "invalid_invite_code",
        keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Characters,
            keyboardType = KeyboardType.Ascii, autoCorrectEnabled = false, imeAction = ImeAction.Done),
        keyboardActions = KeyboardActions(onDone = { if (enabled) model.activateInvite(code) }))
    model.error?.let {
        val message = if (wait > 0) model.t("尝试次数过多，请 $wait 秒后再试。", "Too many attempts. Try again in ${wait}s.")
            else model.errorText(it)
        Text(message, Modifier.semantics { liveRegion = LiveRegionMode.Polite },
            style = MaterialTheme.typography.bodySmall, color = linear.danger)
    }
    LinearPrimaryButton({ model.activateInvite(code) }, button, enabled) { Text(model.t("完成注册", "Sign up")) }
    LinearTextButton({ model.cancelInvite() }, button, !model.busy) { Text(model.t("取消", "Cancel")) }
}

private const val invitePageSize = 5

@Composable
internal fun AccountInvites(model: AppModel, request: AccountRequest) {
    val scope = rememberCoroutineScope()
    var data by remember { mutableStateOf<PersonalInvite?>(null) }
    var busy by remember { mutableStateOf(false) }
    var failed by remember { mutableStateOf(false) }
    suspend fun load(offset: Int = 0, claim: Boolean = false) {
        if (busy) return
        busy = true
        val path = "/api/me/invite-code?limit=$invitePageSize&offset=$offset"
        try {
            val reply = try {
                request(path, if (claim) "POST" else "GET", null)
            } catch (e: ApiFailure) {
                if (!claim || e.body.str("error") !in setOf("user_invites_disabled", "invite_code_revoked")) throw e
                request(path, "GET", null)
            }
            currentCoroutineContext().ensureActive()
            data = PersonalInvite(reply)
            failed = false
        } catch (e: CancellationException) { throw e }
        catch (e: Exception) {
            if (e is ApiFailure && e.status in setOf(401, 403, 404)) data = null
            failed = true
        } finally { busy = false }
    }
    LaunchedEffect(model.foreground) {
        if (model.foreground) load(data?.offset ?: 0)
    }
    val invite = data?.takeIf { it.visible } ?: return
    val action = Modifier.heightIn(min = 48.dp)
    val enabled = !busy && model.foreground && !model.deletingAccount
    ProfileCard {
        Row(Modifier.fillMaxWidth().padding(horizontal = 15.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                Text(model.t("我的邀请码", "My invite code"), style = MaterialTheme.typography.titleSmall, color = linear.ink)
                val progress = "${invite.used} / ${invite.quota}"
                val summary = if (invite.quota > 0) model.t("已用 $progress", "Used $progress")
                    else model.t("已邀请 ${invite.used} 人", "${invite.used} invited")
                Text(summary, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
            }
            when {
                failed -> LinearTextButton({ scope.launch { load(invite.offset) } }, action, enabled) { Text(model.t("重试", "Retry")) }
                invite.canClaim -> LinearTextButton({ scope.launch { load(claim = true) } }, action, enabled,
                    colors = ButtonDefaults.textButtonColors(contentColor = linear.link)) {
                    Text(model.t("领取邀请码", "Get invite code"))
                }
                invite.code != null -> Text(invite.code, style = LinearTokens.mono.copy(fontWeight = FontWeight.SemiBold), color = linear.ink)
                else -> Text(when (invite.status) {
                    "revoked" -> model.t("已作废", "Revoked")
                    "expired" -> model.t("已过期", "Expired")
                    "exhausted" -> model.t("名额已用完", "Limit reached")
                    else -> model.t("已停用", "Disabled")
                }, color = linear.secondary)
            }
        }
        if (failed) {
            Text(model.t("无法更新邀请码，请重试。", "Couldn’t update your invite code. Try again."),
                Modifier.padding(horizontal = 15.dp, vertical = 6.dp), color = linear.danger, style = MaterialTheme.typography.bodySmall)
        } else invite.code?.let { code ->
            ProfileDivider()
            Row(Modifier.fillMaxWidth()) {
                LinearTextButton({ model.copyText(code) }, action.weight(1f), enabled) {
                    Text(model.t("复制邀请码", "Copy code"))
                }
                LinearTextButton({ model.copyText(model.gateway.canonical + "/?invite=" + enc(code)) }, action.weight(1f), enabled) {
                    Text(model.t("复制邀请链接", "Copy invite link"))
                }
            }
        }
        if (invite.total > 0) {
            ProfileDivider()
            Column(Modifier.fillMaxWidth().padding(15.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(model.t("邀请记录", "Invitation history"), style = MaterialTheme.typography.labelLarge, color = linear.ink)
                for (use in invite.uses) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(use.str("invited_user_id").ifBlank { model.t("账号已注销", "Deleted account") },
                            Modifier.weight(1f), color = linear.ink, style = MaterialTheme.typography.bodySmall)
                        scheduleTime(use.str("used_at"), ZoneId.systemDefault().id, model.display.english())?.let {
                            Text(it, color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                        }
                    }
                }
            }
            if (invite.total > invitePageSize) Row(Modifier.fillMaxWidth()) {
                LinearTextButton({ scope.launch { load(invite.offset - invitePageSize) } }, action.weight(1f),
                    enabled && invite.offset > 0) { Text(model.t("上一页", "Previous")) }
                LinearTextButton({ scope.launch { load(invite.offset + invitePageSize) } }, action.weight(1f),
                    enabled && invite.offset + invitePageSize < invite.total) { Text(model.t("下一页", "Next")) }
            }
        }
        if (busy) LinearProgressBar()
    }
}
