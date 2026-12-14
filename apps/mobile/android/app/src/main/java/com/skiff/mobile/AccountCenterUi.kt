package com.skiff.mobile

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.os.PersistableBundle
import android.os.SystemClock
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.DialogProperties
import com.google.gson.JsonObject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@Composable
internal fun AccountCenter(model: AppModel, wide: Boolean, request: AccountRequest = model::accountRequest, close: () -> Unit) {
    if (wide) KeyboardDismissDialog(onDismissRequest = close, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Surface(
            Modifier.widthIn(max = 820.dp).fillMaxWidth(0.86f).fillMaxHeight(0.86f),
            shape = LinearTokens.floating,
            color = linear.floating,
            border = linearFloatingBorder,
            shadowElevation = if (linear.dark) 16.dp else 10.dp,
            tonalElevation = 0.dp
        ) {
            AccountCenterContent(model, request, close)
        }
    } else AccountCenterContent(model, request, close)
}

@Composable
private fun AccountCenterContent(model: AppModel, request: AccountRequest, close: () -> Unit) {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    val mutations = remember(request) { AccountMutations(request) }
    val patPath = "/api/me/personal-access-tokens"
    var profile by remember { mutableStateOf<JsonObject?>(null) }
    var tokens by remember { mutableStateOf<List<JsonObject>>(emptyList()) }
    var tab by remember { mutableIntStateOf(0) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var nickname by remember { mutableStateOf<String?>(null) }
    var contact by remember { mutableStateOf<Pair<String, Boolean>?>(null) }
    var deleting by remember { mutableStateOf(false) }
    var creating by remember { mutableStateOf(false) }
    var revoking by remember { mutableStateOf<JsonObject?>(null) }
    var reauth by remember { mutableStateOf<String?>(null) }
    var reauthNeeded by remember { mutableStateOf(false) }
    var reauthCooldown by remember { mutableIntStateOf(0) }
    var secret by remember { mutableStateOf<String?>(null) }
    suspend fun reloadTokens() { tokens = request(patPath, "GET", null).rows("personal_access_tokens") }
    suspend fun reload() { profile = request("/api/me", "GET", null); reloadTokens() }
    fun run(action: suspend () -> Unit) {
        if (busy) return
        busy = true; error = ""
        scope.launch {
            try { action() }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { error = accountError(model, e); if (reauthNeeded && e is ApiFailure && e.retryAfter > 0) reauthCooldown = e.retryAfter }
            finally { busy = false }
        }
    }
    fun toast() = model.showOperationToast("已保存", "Saved")
    fun finishPat(result: JsonObject) {
        secret = result.str("token").ifBlank { null }
        creating = false; revoking = null; reauth = null; reauthNeeded = false
    }
    suspend fun writePat(path: String, method: String, body: JsonObject?) {
        val result = mutations.write(path, method, body)
        if (result == null) {
            creating = false; revoking = null; reauthNeeded = true; reauthCooldown = 0
            reauth = mutations.sendCode().str("identifier"); reauthCooldown = 60
        } else { finishPat(result); reloadTokens() }
    }
    LaunchedEffect(Unit) { run { reload() } }
    Column(Modifier.fillMaxSize().background(linear.canvas).testTag("account-center")) {
        PageTopBar(model, model.t("账号中心", "Account center"), back = close, bell = false)
        LinearUnderlineTabs(
            tabs = listOf(model.t("个人信息", "Personal information"), model.t("个人访问令牌", "Personal access tokens")),
            selectedIndex = tab,
            onSelect = { tab = it },
            horizontalPadding = 16.dp
        )
        if (busy) LinearProgressBar()
        Column(
            Modifier.fillMaxWidth().weight(1f).verticalScroll(rememberScrollState()).padding(18.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp)
        ) {
            if (error.isNotBlank()) Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall)
            if (profile == null) {
                if (!busy) LinearSecondaryButton(onClick = { run { reload() } }) { Text(model.t("重试", "Retry")) }
            } else if (tab == 0) {
                val info = profile!!
                Panel {
                    Heading(model.t("个人信息", "Personal information"))
                    Row(
                        Modifier.fillMaxWidth().padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(14.dp)
                    ) {
                        UserAvatar(
                            model = model,
                            size = 48.dp,
                            fallbackInitial = info.str("name").firstOrNull()?.uppercase(),
                            tagPrefix = "account-avatar"
                        )
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text(
                                model.t("头像", "Avatar"),
                                style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.Medium),
                                color = linear.ink
                            )
                            UserAvatarActionButtons(model, tagPrefix = "account-avatar")
                        }
                    }
                    HorizontalDivider(color = linear.border)
                    AccountRow(model.t("昵称", "Nickname"), info.str("name")) {
                        LinearTextButton(onClick = { nickname = info.str("name") }) { Text(model.t("修改", "Edit")) }
                    }
                    for ((type, label) in listOf("email" to model.t("邮箱", "Email"), "phone" to model.t("手机号", "Phone"))) {
                        HorizontalDivider(color = linear.border)
                        val verified = info.str("${type}_verified") == "true"
                        AccountRow(label, info.str(type).ifBlank { model.t("未绑定", "Not linked") }) {
                            if (verified) LinearStatus(model.t("已验证", "Verified"), color = linear.success)
                            LinearTextButton(onClick = { contact = type to false }, modifier = Modifier.heightIn(min = 48.dp).testTag("account-edit-$type")) {
                                Text(if (info.str(type).isBlank()) model.t("添加", "Add") else model.t("更换", "Change"))
                            }
                        }
                        if (verified && info.str("email_verified") == "true" && info.str("phone_verified") == "true") {
                            LinearTextButton(onClick = { contact = type to true }, modifier = Modifier.heightIn(min = 48.dp).testTag("account-unlink-$type")) {
                                Text(model.t("解绑", "Unlink"), color = linear.danger)
                            }
                        }
                    }
                }
                Panel {
                    LinearTextButton(
                        onClick = { deleting = true }, enabled = !busy,
                        colors = ButtonDefaults.textButtonColors(contentColor = linear.danger)
                    ) { Text(model.t("注销账号", "Delete account")) }
                }
            } else {
                Panel {
                    Heading(model.t("个人访问令牌", "Personal access tokens")) {
                        LinearPrimaryButton(
                            onClick = { creating = true }, enabled = !busy,
                            modifier = Modifier.heightIn(min = 48.dp).testTag("account-create-token"),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)
                        ) { Text(model.t("创建", "Create"), style = MaterialTheme.typography.bodySmall) }
                    }
                    if (tokens.isEmpty()) SectionEmptyState(model.t("暂无令牌", "No tokens"))
                    tokens.forEach { item ->
                        HorizontalDivider(color = linear.border)
                        AccountRow(
                            item.str("name"),
                            item.str("token_prefix") + " · " + item.str("expires_at").take(10).ifBlank { model.t("长期", "No expiry") }
                        ) {
                            if (item.str("status") == "expired") LinearStatus(model.t("已过期", "Expired"))
                            LinearTextButton(
                                onClick = { revoking = item }, enabled = !busy,
                                colors = ButtonDefaults.textButtonColors(contentColor = linear.danger)
                            ) { Text(model.t("撤销", "Revoke")) }
                        }
                    }
                }
            }
        }
    }
    nickname?.let { value ->
        LinearDialog(
            onDismissRequest = { if (!busy) nickname = null },
            title = { Text(model.t("修改昵称", "Edit nickname")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Field(value, { nickname = it }, model.t("昵称", "Nickname"))
                    if (error.isNotBlank()) Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall)
                }
            },
            confirmButton = {
                LinearPrimaryButton(enabled = value.isNotBlank() && !busy, onClick = {
                    run { profile = request("/api/me", "PATCH", json("name" to value.trim())); nickname = null; toast() }
                }) { Text(model.t("保存", "Save")) }
            },
            dismissButton = { LinearTextButton(onClick = { nickname = null }, enabled = !busy) { Text(model.t("取消", "Cancel")) } }
        )
    }
    contact?.let { (type, unbind) ->
        ContactChangeDialog(model, profile!!, type, unbind, request, { contact = null }) { updated ->
            val firstPhone = profile?.str("phone").isNullOrBlank()
            profile = updated
            contact = null
            if (type == "phone" && !unbind) {
                if (firstPhone) model.showOperationToast("手机号已绑定", "Phone number linked")
                else model.showOperationToast("手机号已更换", "Phone number updated")
            } else toast()
        }
    }
    if (deleting) DeletionDialog(model, profile!!, request, { deleting = false })
    if (creating) {
        var name by remember { mutableStateOf("") }
        var days by remember { mutableStateOf(90) }
        LinearDialog(
            onDismissRequest = { if (!busy) creating = false },
            title = { Text(model.t("创建访问令牌", "Create access token")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Field(name, { name = it }, model.t("名称", "Name"))
                    Choice(
                        model.t("有效期", "Expiry"), days,
                        listOf(30, 90, 180, 365, 0).map { it to if (it == 0) model.t("长期", "No expiry") else model.t("${it} 天", "$it days") },
                        { days = it }
                    )
                    if (error.isNotBlank()) Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall)
                }
            },
            confirmButton = {
                LinearPrimaryButton(
                    enabled = name.isNotBlank() && name.toByteArray().size <= 100 && !busy,
                    onClick = { run { writePat(patPath, "POST", json("name" to name.trim(), "expires_in_days" to days)) } }
                ) { Text(model.t("创建", "Create")) }
            },
            dismissButton = { LinearTextButton(onClick = { creating = false }, enabled = !busy) { Text(model.t("取消", "Cancel")) } }
        )
    }
    revoking?.let { item ->
        LinearDialog(
            onDismissRequest = { if (!busy) revoking = null },
            title = { Text(model.t("撤销访问令牌？", "Revoke access token?")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(item.str("name"), style = MaterialTheme.typography.titleSmall, color = linear.ink)
                    Text(model.t("使用此令牌的应用将无法继续访问。", "Apps using this token will lose access."), style = MaterialTheme.typography.bodySmall)
                    if (error.isNotBlank()) Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall)
                }
            },
            confirmButton = {
                LinearDangerButton(enabled = !busy, onClick = { run { writePat("$patPath/${enc(item.str("id"))}", "DELETE", null) } }) {
                    Text(model.t("撤销", "Revoke"))
                }
            },
            dismissButton = { LinearTextButton(onClick = { revoking = null }, enabled = !busy) { Text(model.t("取消", "Cancel")) } }
        )
    }
    if (reauthNeeded) {
        var code by remember { mutableStateOf("") }
        LaunchedEffect(reauthCooldown) { if (reauthCooldown > 0) { delay(1000); reauthCooldown-- } }
        LinearDialog(
            onDismissRequest = { if (!busy) { mutations.cancel(); reauthNeeded = false; reauth = null } },
            title = { Text(model.t("验证身份", "Verify your identity")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    reauth?.let { Text(model.t("验证码已发送至 ", "Code sent to ") + it, style = MaterialTheme.typography.bodySmall) }
                    CodeField(model, code, { code = it })
                    LinearTextButton(enabled = !busy && reauthCooldown == 0, onClick = { run { reauth = mutations.sendCode().str("identifier"); reauthCooldown = 60 } }) {
                        Text(if (reauthCooldown > 0) "${reauthCooldown}s" else model.t("重新发送", "Resend code"))
                    }
                    if (error.isNotBlank()) Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall)
                }
            },
            confirmButton = {
                LinearPrimaryButton(enabled = code.length == 6 && !busy, onClick = {
                    run { finishPat(mutations.verifyAndReplay(code)); reloadTokens() }
                }) { Text(model.t("验证", "Verify")) }
            },
            dismissButton = {
                LinearTextButton(onClick = { mutations.cancel(); reauthNeeded = false; reauth = null }, enabled = !busy) {
                    Text(model.t("取消", "Cancel"))
                }
            }
        )
    }
    secret?.let { value ->
        LinearDialog(
            onDismissRequest = { secret = null },
            title = { Text(model.t("访问令牌已创建", "Access token created")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(model.t("请立即复制令牌，关闭后无法再次查看。", "Copy your token now. It will not be shown again."), style = MaterialTheme.typography.bodySmall)
                    Surface(shape = LinearTokens.md, color = linear.canvas, border = linearBorder, tonalElevation = 0.dp) {
                        SelectionContainer { Text(value, Modifier.fillMaxWidth().padding(10.dp), style = LinearTokens.mono, color = linear.ink) }
                    }
                }
            },
            confirmButton = {
                LinearPrimaryButton(onClick = {
                    (context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager).setPrimaryClip(
                        ClipData.newPlainText(model.t("个人访问令牌", "Personal access token"), value).apply {
                            description.extras = PersistableBundle().apply { putBoolean("android.content.extra.IS_SENSITIVE", true) }
                        }
                    )
                    secret = null
                }) { Text(model.t("复制", "Copy")) }
            },
            dismissButton = { LinearTextButton(onClick = { secret = null }) { Text(model.t("完成", "Done")) } }
        )
    }
}

@Composable
private fun AccountRow(title: String, value: String, actions: @Composable RowScope.() -> Unit) {
    Row(Modifier.fillMaxWidth().padding(vertical = 2.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(title, style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.Medium), color = linear.ink)
            Text(value, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
        }
        actions()
    }
}

private fun accountError(model: AppModel, e: Exception, phoneTarget: Boolean = false): String = when (e) {
    is ApiFailure -> when {
        e.body.str("error") == "account_session_unavailable" -> model.t("当前登录无法打开账号中心，请重新登录后重试。", "This session cannot open your account center. Sign in again and retry.")
        e.status == 429 -> model.t("发送过于频繁，请稍后重试。", "Too many requests. Try again later.")
        e.status == 403 -> model.t("暂无权限，请联系管理员。", "Access denied. Contact your administrator.")
        e.body.str("error") in setOf("invalid_verification_code", "reauthentication_failed") -> model.t("验证码错误，请重试。", "Incorrect code. Try again.")
        e.body.str("error") == "invalid_identifier" && phoneTarget -> model.t("请输入有效的手机号。", "Enter a valid phone number.")
        e.body.str("error") == "delivery_failed" -> if (phoneTarget)
            model.t("短信发送失败，请检查手机号或稍后重试。", "Could not send the SMS. Check your phone number or try again later.")
            else model.t("验证码发送失败，请稍后重试。", "Could not send a code. Try again later.")
        e.body.str("error") in setOf("change_expired", "code_expired") ->
            model.t("验证码或验证流程已过期，请重新开始。", "The code or verification session has expired. Start again.")
        e.body.str("error") == "already_bound" -> model.t("此联系方式已绑定到当前账号。", "This contact is already linked to your account.")
        e.body.str("error") == "identifier_in_use" -> model.t("此联系方式已被其他账号使用。", "This contact is already used by another account.")
        e.body.str("error") == "verified_contact_required" ->
            model.t("当前账号没有已验证的联系方式，请联系管理员。", "Your account has no verified contact. Contact your administrator.")
        e.status == 409 -> model.t("操作无法完成，请重新开始或检查联系方式。", "Unable to complete. Restart or check your contact details.")
        else -> model.t("操作失败，请检查输入后重试。", "Request failed. Check your input and try again.")
    }
    else -> model.t("连接失败，请重试。", "Connection failed. Try again.")
}

@Composable
private fun CodeField(model: AppModel, code: String, setCode: (String) -> Unit, enabled: Boolean = true,
                      modifier: Modifier = Modifier.fillMaxWidth()) =
    Field(code, { setCode(it.filter { digit -> digit in '0'..'9' }.take(6)) }, model.t("六位验证码", "Six-digit code"),
        keyboard = KeyboardType.Number, enabled = enabled, modifier = modifier)

@Composable
private fun ContactChangeDialog(
    model: AppModel, profile: JsonObject, type: String, unbind: Boolean,
    request: AccountRequest, close: () -> Unit, complete: (JsonObject) -> Unit
) {
    val scope = rememberCoroutineScope()
    val isPhone = type == "phone"
    val currentPhone = profile.str("phone")
    val (initialPhone, initialRegion) = remember(currentPhone) { phoneEntry(currentPhone, DEFAULT_PHONE_REGION) }
    val contacts = listOf("email", "phone").filter { profile.str("${it}_verified") == "true" && profile.str(it).isNotBlank() }
    var existing by remember { mutableStateOf(if (unbind) type else contacts.firstOrNull().orEmpty()) }
    var step by remember { mutableIntStateOf(0) }
    var id by remember { mutableStateOf("") }
    var masked by remember { mutableStateOf("") }
    var target by remember { mutableStateOf(if (isPhone && profile.str("phone_verified") != "true") initialPhone else "") }
    var phoneRegion by remember { mutableStateOf(initialRegion) }
    var code by remember { mutableStateOf("") }
    var cooldown by remember { mutableIntStateOf(0) }
    var cooldownUntil by remember { mutableLongStateOf(0L) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var invalidPhone by remember { mutableStateOf(false) }
    val phoneTarget = isPhone && step in 2..3
    val smsCodeFocus = remember { FocusRequester() }
    LaunchedEffect(phoneTarget, step) {
        if (phoneTarget && step == 3) smsCodeFocus.requestFocus()
    }
    LaunchedEffect(cooldownUntil) {
        while (cooldown > 0) {
            delay(minOf(1000L, (cooldownUntil - SystemClock.elapsedRealtime()).coerceAtLeast(1L)))
            cooldown = ((cooldownUntil - SystemClock.elapsedRealtime() + 999) / 1000).toInt().coerceAtLeast(0)
        }
    }
    fun startCooldown(seconds: Int) {
        cooldown = seconds.coerceAtLeast(0)
        cooldownUntil = SystemClock.elapsedRealtime() + cooldown * 1000L
    }
    fun run(action: suspend () -> Unit) {
        if (busy) return
        busy = true; error = ""
        scope.launch {
            try { action() }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                error = accountError(model, e, phoneTarget)
                if (e is ApiFailure && e.status == 429) startCooldown(if (e.retryAfter > 0) e.retryAfter else 60)
            }
            finally { busy = false }
        }
    }
    val root = "/api/me/contact-changes"
    suspend fun sendExisting() {
        val reply = request(root, "POST", json("action" to if (unbind) "unbind" else "bind", "contact_type" to type, "verification_contact" to existing))
        id = reply.str("id"); masked = reply.str("identifier"); step = 1; code = ""
        startCooldown(reply.str("retry_after").toIntOrNull() ?: 60)
    }
    suspend fun sendTarget() {
        val identifier = if (isPhone) normalizePhoneNumber(target, phoneRegion) else target.trim()
        if (identifier == null) { invalidPhone = true; return }
        step = 2
        code = ""
        val reply = request("$root/$id/target-code", "POST", json("identifier" to identifier))
        masked = reply.str("identifier"); step = 3
        startCooldown(reply.str("retry_after").toIntOrNull() ?: 60)
    }
    val label = if (type == "email") model.t("邮箱", "email") else model.t("手机号", "phone")
    val title = when {
        unbind -> model.t("解绑$label", "Unlink $label")
        !isPhone -> model.t("设置$label", "Set $label")
        profile.str("phone_verified") == "true" -> model.t("更换手机号", "Change phone number")
        else -> model.t("绑定手机号", "Link phone number")
    }
    val resendLabel = if (cooldown > 0) model.t("$cooldown 秒后重发", "Resend in ${cooldown}s")
        else model.t("重新发送", "Resend code")
    LinearDialog(
        onDismissRequest = { if (!busy) close() },
        title = { Text(title) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                if (phoneTarget) {
                    PhoneNumberField(model, target, phoneRegion,
                        onChange = { number, region ->
                            target = number; phoneRegion = region; step = 2; code = ""; error = ""; invalidPhone = false
                        },
                        enabled = !busy, label = model.t("新手机号", "New phone number"), isError = invalidPhone)
                    if (invalidPhone) Text(model.t("请输入有效的手机号。", "Enter a valid phone number."),
                        style = MaterialTheme.typography.bodySmall, color = linear.danger)
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.Bottom,
                        horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        CodeField(model, code, { code = it }, enabled = !busy && step == 3,
                            modifier = Modifier.weight(1f).focusRequester(smsCodeFocus))
                        LinearSecondaryButton(onClick = { run { sendTarget() } },
                            enabled = !busy && cooldown == 0 && target.isNotBlank(),
                            modifier = Modifier.testTag("send-phone-target-code"),
                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 8.dp)) {
                            Text(if (step == 3 || cooldown > 0) resendLabel else model.t("发送验证码", "Send code"), maxLines = 1)
                        }
                    }
                    if (step == 3) Text(model.t("验证码已发送至 $masked", "Code sent to $masked"),
                        style = MaterialTheme.typography.bodySmall, color = linear.success)
                } else when (step) {
                    0 -> {
                        if (contacts.isEmpty()) Text(model.t("当前账号没有已验证的联系方式，请联系管理员。", "Your account has no verified contact. Contact your administrator."),
                            style = MaterialTheme.typography.bodySmall, color = linear.danger)
                        else if (unbind) Text(model.t("将解绑 ${profile.str(existing)}，请先验证身份。", "Verify ${profile.str(existing)} before unlinking it."), style = MaterialTheme.typography.bodySmall)
                        else Choice(model.t("验证方式", "Verify using"), existing, contacts.map { it to profile.str(it) }, { existing = it })
                    }
                    1, 3 -> {
                        Text(model.t("验证码已发送至 ", "Code sent to ") + masked, style = MaterialTheme.typography.bodySmall)
                        CodeField(model, code, { code = it }, enabled = !busy)
                        LinearTextButton(enabled = cooldown == 0 && !busy, onClick = { run { if (step == 1) sendExisting() else sendTarget() } }) {
                            Text(resendLabel)
                        }
                    }
                    2 -> Field(
                        target, { target = it },
                        model.t("新邮箱", "New email"),
                        keyboard = KeyboardType.Email, enabled = !busy
                    )
                    4 -> Text(model.t("身份验证通过。确认解绑 ${profile.str(type)}？", "Identity verified. Unlink ${profile.str(type)}?"), style = MaterialTheme.typography.bodySmall)
                }
                if (error.isNotBlank()) Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall)
            }
        },
        confirmButton = {
            LinearPrimaryButton(
                enabled = !busy && when (step) {
                    0 -> existing.isNotBlank() && cooldown == 0
                    2 -> !isPhone && target.isNotBlank() && cooldown == 0
                    4 -> true
                    else -> code.length == 6
                },
                onClick = {
                    run {
                        when (step) {
                            0 -> sendExisting()
                            1 -> {
                                request("$root/$id/verify-existing", "POST", json("verification_code" to code))
                                step = if (unbind) 4 else 2; code = ""; startCooldown(0)
                            }
                            2 -> sendTarget()
                            3 -> complete(request("$root/$id/confirm", "POST", json("verification_code" to code)))
                            4 -> complete(request("$root/$id/confirm", "POST", json()))
                        }
                    }
                }
            ) {
                Text(when {
                    phoneTarget -> model.t("确认", "Confirm")
                    step == 0 || step == 2 -> if (cooldown > 0) resendLabel else model.t("发送验证码", "Send code")
                    step == 4 -> model.t("确认解绑", "Confirm unlink")
                    else -> model.t("确认", "Confirm")
                })
            }
        },
        dismissButton = { LinearTextButton(onClick = close, enabled = !busy) { Text(model.t("取消", "Cancel")) } }
    )
}

@Composable
private fun DeletionDialog(model: AppModel, profile: JsonObject, request: AccountRequest, close: () -> Unit) {
    val scope = rememberCoroutineScope()
    val contacts = listOf("email", "phone").filter { profile.str("${it}_verified") == "true" }.map { profile.str(it) }
    var identifier by remember { mutableStateOf("") }
    var confirmation by remember { mutableStateOf("") }
    var code by remember { mutableStateOf("") }
    var sent by remember { mutableStateOf(false) }
    var cooldown by remember { mutableIntStateOf(0) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    LaunchedEffect(cooldown) { if (cooldown > 0) { delay(1000); cooldown-- } }
    val valid = identifier.trim() in contacts && confirmation == "我确认注销账号"
    fun run(action: suspend () -> Unit) {
        if (busy) return
        busy = true; error = ""
        scope.launch {
            try { action() }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { error = accountError(model, e); if (e is ApiFailure && e.retryAfter > 0) cooldown = e.retryAfter }
            finally { busy = false }
        }
    }
    fun payload() = json("identifier" to identifier.trim(), "confirmation" to confirmation)
    fun send() = run { request("/api/me/deletion/verification-codes", "POST", payload()); sent = true; cooldown = 60 }
    LinearDialog(
        onDismissRequest = { if (!busy) close() },
        title = { Text(model.t("注销账号", "Delete account")) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(
                    model.t("账号及访问令牌将永久删除，所有设备将退出登录。", "Your account and tokens will be permanently deleted and all devices signed out."),
                    color = linear.danger, style = MaterialTheme.typography.bodySmall
                )
                Field(identifier, { identifier = it }, model.t("已验证的邮箱或手机号", "Verified email or phone"), enabled = !sent)
                Field(confirmation, { confirmation = it }, model.t("输入：我确认注销账号", "Enter: 我确认注销账号"), enabled = !sent)
                if (sent) {
                    CodeField(model, code, { code = it })
                    LinearTextButton(enabled = !busy && cooldown == 0, onClick = ::send) {
                        Text(if (cooldown > 0) "${cooldown}s" else model.t("重新发送", "Resend code"))
                    }
                }
                if (error.isNotBlank()) Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall)
            }
        },
        confirmButton = {
            if (sent) {
                LinearDangerButton(enabled = valid && !busy && code.length == 6, onClick = {
                    run {
                        request("/api/me/deletion", "POST", payload().apply { addProperty("verification_code", code) })
                        close()
                    }
                }) { Text(model.t("确认注销", "Delete account")) }
            } else {
                LinearPrimaryButton(enabled = valid && !busy, onClick = ::send) {
                    Text(model.t("发送验证码", "Send code"))
                }
            }
        },
        dismissButton = { LinearTextButton(onClick = close, enabled = !busy) { Text(model.t("取消", "Cancel")) } }
    )
}
