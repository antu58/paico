package com.paico.mobile

import android.os.SystemClock
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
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
    val content = @Composable {
        key(model.accountSession) { AccountCenterContent(model, wide, request, close) }
    }
    if (wide) KeyboardDismissDialog(onDismissRequest = close, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Surface(
            Modifier.padding(LocalDialogPane.current ?: PaddingValues()).widthIn(max = 820.dp).fillMaxWidth(0.86f).fillMaxHeight(0.86f),
            shape = LinearTokens.floating,
            color = linear.floating,
            border = linearFloatingBorder,
            shadowElevation = if (linear.dark) 16.dp else 10.dp,
            tonalElevation = 0.dp
        ) {
            content()
        }
    } else content()
}

@Composable
private fun AccountCenterContent(model: AppModel, wide: Boolean, request: AccountRequest, close: () -> Unit) {
    val scope = rememberCoroutineScope()
    val mutations = remember(request) { AccountMutations(request) }
    val patPath = "/api/me/personal-access-tokens"
    var profile by remember { mutableStateOf<JsonObject?>(null) }
    var tokens by remember { mutableStateOf<List<JsonObject>>(emptyList()) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var nickname by remember { mutableStateOf<String?>(null) }
    var contact by remember { mutableStateOf<Pair<String, Boolean>?>(null) }
    var signingOut by remember { mutableStateOf(false) }
    var usageOpen by remember { mutableStateOf(false) }
    var deleting by remember(model.display.language, model.display.english()) { mutableStateOf(false) }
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
    LaunchedEffect(profile) { profile?.let(model::updateProfileIdentity) }
    if (usageOpen) {
        TokenUsageScreen(model) { usageOpen = false }
        return
    }
    Column(Modifier.fillMaxSize().background(ProfileStyle.canvas).testTag("account-center")) {
        PageTopBar(model, model.t("账号中心", "Account center"), back = close, containerColor = ProfileStyle.canvas)
        if (busy) LinearProgressBar()
        Column(
            Modifier.fillMaxWidth().weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = 15.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp)
        ) {
            if (error.isNotBlank()) Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall)
            if (model.workspace.nodes.none { it.node_id == model.nodeOperations?.localNode && it.isPhysical }) StorageEntry(model)
            if (profile == null) {
                if (!busy) LinearSecondaryButton(onClick = { run { reload() } }) { Text(model.t("重试", "Retry")) }
            } else {
                val info = profile!!
                ProfileCard {
                    val name = info.str("name").trim().ifBlank { info.str("email").substringBefore('@').ifBlank { info.str("phone") } }
                    Row(Modifier.fillMaxWidth().testTag("account-profile").padding(horizontal = 15.dp, vertical = 14.dp),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(13.dp)) {
                        AccountAvatarMenu(model, name)
                        Row(Modifier.weight(1f).heightIn(min = 54.dp).testTag("account-nickname")
                            .clickable { nickname = info.str("name") }, verticalAlignment = Alignment.CenterVertically) {
                            ProfileName(name, model.t("昵称 · 点击修改", "Nickname · Tap to edit"), Modifier.weight(1f))
                            LinearChevronRight(color = linear.secondary, size = 14.dp)
                        }
                    }
                    if (model.userAvatarError.isNotBlank()) {
                        Text(model.userAvatarError, Modifier.testTag("account-avatar-error").padding(horizontal = 15.dp, vertical = 8.dp),
                            color = linear.danger, style = MaterialTheme.typography.bodySmall)
                    }
                    for (type in listOf("email", "phone")) {
                        ProfileDivider()
                        ProfileContact(model, info, type) { contact = type to it }
                    }
                }
                AccountInvites(model, request)
            }
            if (wide) {
                if (model.preview) TokenUsageEntry(model) { usageOpen = true }
                model.hosts?.slot(HostSlot.Account)
            }
            ProfileCard {
                LinearTextButton(onClick = { signingOut = true }, enabled = !model.busy && !model.deletingAccount,
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("account-signout"),
                    colors = ButtonDefaults.textButtonColors(contentColor = linear.ink)) {
                    Text(model.t("退出登录", "Sign Out"), style = MaterialTheme.typography.bodyLarge)
                }
            }
            if (profile != null) {
                Column {
                    Row(Modifier.fillMaxWidth().padding(start = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text(model.t("个人访问令牌", "Personal access tokens"), Modifier.weight(1f),
                            color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                        LinearTextButton(onClick = { creating = true }, enabled = !busy,
                            colors = ButtonDefaults.textButtonColors(contentColor = linear.link),
                            modifier = Modifier.heightIn(min = 48.dp).testTag("account-create-token")) {
                            Text(model.t("+ 创建", "+ Create"))
                        }
                    }
                    ProfileCard {
                        if (tokens.isEmpty()) Box(Modifier.fillMaxWidth().heightIn(min = 76.dp), contentAlignment = Alignment.Center) {
                            Text(model.t("暂无访问令牌", "No access tokens"), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                        }
                        tokens.forEachIndexed { index, item ->
                            if (index > 0) ProfileDivider()
                            AccountRow(item.str("name"),
                                item.str("token_prefix") + " · " + item.str("expires_at").take(10).ifBlank { model.t("长期", "No expiry") }) {
                                if (item.str("status") == "expired") Text(model.t("已过期", "Expired"), color = linear.secondary)
                                LinearTextButton(onClick = { revoking = item }, enabled = !busy,
                                    colors = ButtonDefaults.textButtonColors(contentColor = ProfileStyle.danger)) {
                                    Text(model.t("撤销", "Revoke"))
                                }
                            }
                        }
                    }
                }
                LinearTextButton(onClick = { deleting = true }, enabled = !busy && !model.deletingAccount,
                    modifier = Modifier.align(Alignment.CenterHorizontally).padding(top = 20.dp)
                        .heightIn(min = 48.dp).testTag("account-delete"),
                    colors = ButtonDefaults.textButtonColors(contentColor = if (linear.dark) ProfileStyle.danger else linear.dangerStrong)) {
                    Text(model.t("注销账号", "Delete Account"), style = MaterialTheme.typography.bodySmall)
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
    if (signingOut) SignOutConfirmation(model) { signingOut = false }
    else if (deleting) DeletionDialog(model, profile!!, request, { deleting = false })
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
                    model.copyText(value, model.t("个人访问令牌", "Personal access token"))
                }) { Text(model.t("复制", "Copy")) }
            },
            dismissButton = { LinearTextButton(onClick = { secret = null }) { Text(model.t("完成", "Done")) } }
        )
    }
}

@Composable
private fun ProfileContact(model: AppModel, info: JsonObject, type: String, edit: (Boolean) -> Unit) {
    val label = if (type == "email") model.t("邮箱", "Email") else model.t("手机号", "Phone")
    val value = info.str(type)
    val verified = value.isNotBlank() && info.str("${type}_verified") == "true"
    val canUnlink = verified && info.str("email_verified") == "true" && info.str("phone_verified") == "true"
    var expanded by remember { mutableStateOf(false) }
    Box {
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("account-edit-$type")
            .clickable { if (canUnlink) expanded = true else edit(false) }.padding(horizontal = 15.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(label, color = linear.ink, style = MaterialTheme.typography.bodyMedium)
            Text(when {
                verified -> value
                value.isBlank() -> model.t("未绑定", "Not linked")
                else -> model.t("未验证", "Unverified")
            }, Modifier.weight(1f).semantics { if (verified) stateDescription = model.t("已验证", "Verified") },
                color = linear.secondary, style = MaterialTheme.typography.bodyMedium, textAlign = TextAlign.End,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            LinearChevronRight(color = linear.secondary, size = 14.dp)
        }
        LinearDropdownMenu(expanded, { expanded = false }) {
            LinearDropdownItem(model.t("更换", "Change"), { expanded = false; edit(false) }, Modifier.testTag("account-change-$type"))
            LinearDropdownItem(model.t("解绑", "Unlink"), { expanded = false; edit(true) }, Modifier.testTag("account-unlink-$type"), danger = true)
        }
    }
}

@Composable
private fun AccountRow(title: String, value: String, actions: @Composable RowScope.() -> Unit) {
    Row(Modifier.fillMaxWidth().padding(horizontal = 15.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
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
    val session = remember { model.accountSession }
    val english = remember { model.display.english() }
    val phrase = model.t("我确认注销账号", "I confirm account deletion")
    var confirmation by remember { mutableStateOf(TextFieldValue()) }
    var code by remember { mutableStateOf("") }
    var sent by remember { mutableStateOf(false) }
    var cooldown by remember { mutableIntStateOf(0) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    LaunchedEffect(cooldown) { if (cooldown > 0) { delay(1000); cooldown-- } }
    val scroll = rememberScrollState()
    LaunchedEffect(sent, error) { if (sent || error.isNotBlank()) scroll.scrollTo(scroll.maxValue) }
    fun valid() = session != null && session == model.accountSession && model.signedIn && !model.deletingAccount &&
        identifier.isNotBlank() && identifier.trim() in contacts && confirmation.composition == null &&
        confirmation.text == phrase && english == model.display.english()
    fun run(action: suspend () -> Unit) {
        if (busy || !valid()) return
        busy = true; error = ""
        scope.launch {
            try { if (valid()) action() }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { error = accountError(model, e); if (e is ApiFailure && e.retryAfter > 0) cooldown = e.retryAfter }
            finally { busy = false }
        }
    }
    // Identity requires the same wire value in both languages.
    fun payload() = json("identifier" to identifier.trim(), "confirmation" to "我确认注销账号")
    fun send() = run {
        if (cooldown == 0) {
            request("/api/me/deletion/verification-codes", "POST", payload())
            sent = true; cooldown = 60
        }
    }
    fun dismiss() {
        if (busy) return
        confirmation = TextFieldValue()
        close()
    }
    LinearDialog(
        onDismissRequest = ::dismiss,
        // Measure the whole window so a split keyboard also moves the action row.
        properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false),
        modifier = Modifier.fillMaxHeight().safeDrawingPadding()
            .padding(horizontal = 20.dp, vertical = 8.dp).wrapContentHeight(),
        title = { Text(model.t("注销账号", "Delete Account")) },
        text = {
            Column(Modifier.verticalScroll(scroll), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(model.t(
                    "注销后，你的账号和云端数据（包括历史消息、任务、技能、远程 MCP 及${AppEdition.storage}中的数据等）将永久清除，无法恢复。你电脑上的本地项目文件不受影响。",
                    "Your account and all cloud data will be permanently deleted. This includes your message history, tasks, skills, remote MCP servers, and data stored ${AppEdition.storageEn}. This can’t be undone. Local project files on your computer won’t be affected."
                ), color = linear.ink, style = MaterialTheme.typography.bodyMedium)
                Text(model.t("个人访问令牌也将永久删除，所有设备将退出登录。",
                    "Your personal access tokens will also be permanently deleted, and you’ll be signed out on all devices."),
                    color = linear.muted, style = MaterialTheme.typography.bodySmall)
                Field(identifier, { identifier = it }, model.t("已验证的邮箱或手机号", "Verified email or phone"), enabled = !sent && !busy)
                val prompt = model.t("请输入「$phrase」", "Type “$phrase”")
                Text(prompt, color = linear.ink, style = MaterialTheme.typography.labelMedium)
                OutlinedTextField(confirmation, { confirmation = it }, enabled = !busy,
                    modifier = Modifier.fillMaxWidth().testTag("delete-phrase").semantics { contentDescription = prompt },
                    keyboardOptions = KeyboardOptions(autoCorrectEnabled = false, imeAction = ImeAction.Done),
                    textStyle = MaterialTheme.typography.bodyMedium, shape = LinearTokens.md,
                    colors = OutlinedTextFieldDefaults.colors(focusedBorderColor = linear.strongBorder, unfocusedBorderColor = linear.border))
                if (sent) {
                    CodeField(model, code, { code = it }, enabled = !busy)
                    LinearTextButton(enabled = valid() && !busy && cooldown == 0, onClick = ::send) {
                        Text(if (cooldown > 0) "${cooldown}s" else model.t("重新发送", "Resend code"))
                    }
                }
                if (error.isNotBlank()) Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall)
            }
        },
        confirmButton = {
            if (sent) {
                LinearDangerButton(
                    modifier = Modifier.testTag("delete-confirm").onPreviewKeyEvent { it.key == Key.Enter || it.key == Key.NumPadEnter },
                    enabled = valid() && !busy && code.length == 6, onClick = {
                        run {
                            if (!sent || code.length != 6) return@run
                            request("/api/me/deletion", "POST", payload().apply { addProperty("verification_code", code) })
                            close()
                        }
                    }
                ) { Text(model.t("确认注销", "Delete Account")) }
            } else {
                LinearPrimaryButton(enabled = valid() && !busy && cooldown == 0, onClick = ::send) {
                    Text(model.t("发送验证码", "Send code"))
                }
            }
        },
        dismissButton = { LinearTextButton(onClick = ::dismiss, enabled = !busy) { Text(model.t("取消", "Cancel")) } }
    )
}
