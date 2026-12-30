package com.paico.mobile

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.google.gson.JsonObject
import kotlinx.coroutines.flow.first
import java.time.ZoneId

internal fun sourceLabel(model: AppModel, session: Conversation): String? =
    session.connectorKind.takeIf { it in connectorKinds }?.let { kind ->
        val channel = connectorKindLabel(model, kind)
        if (session.closedAt.isEmpty()) channel else channel + model.t(" · 已关闭", " · Closed")
    }

@Composable
internal fun ConnectorSource(model: AppModel, session: Conversation) {
    sourceLabel(model, session)?.let { LinearStatus(it) }
}

internal data class ConnectorEditorState(val kind: String, val initial: Connector? = null)

internal class MemberConnectorRoutes {
    var editing by mutableStateOf<ConnectorEditorState?>(null)
    var rotating by mutableStateOf<Connector?>(null)
    var deleting by mutableStateOf<Connector?>(null)
    var history by mutableStateOf("")
    var credential by mutableStateOf<Pair<String, String>?>(null)
    var load by mutableStateOf<ActionCompletion?>(null)

    fun receive(row: JsonObject) {
        val secret = row.str("inbound_secret")
        if (secret.isNotBlank()) credential = row.obj("config")?.str("inbound_url").orEmpty() to secret
    }
}

@Composable
internal fun MemberConnectorRoutes.loadOnce(model: AppModel, member: Bot) {
    LaunchedEffect(model.toolNetworkAvailable) {
        if (!model.preview && !model.toolNetworkAvailable) return@LaunchedEffect
        load = null
        snapshotFlow { model.busy }.first { !it }
        model.loadMemberConnectors(member.id)
        val id = model.actionId
        load = snapshotFlow { model.completionFor(id) }.first { it != null }
    }
}

@Composable
internal fun MemberConnectorRoutes.Rows(model: AppModel, member: Bot) {
    var addMenu by remember { mutableStateOf(false) }
    val phone = !LocalWide.current
    val empty = member.connectors.isEmpty()
    val status = if (!empty) null else model.bindingStatus(member) ?: when {
        load == null -> model.t("加载中…", "Loading…")
        load?.failure != null -> model.t("暂不可用", "Unavailable")
        else -> null
    }
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(if (phone) 0.dp else 8.dp)) {
        val addMenuAction: @Composable () -> Unit = {
            Box {
                MemberAddButton(model.t("添加连接器", "Add connector"), "add-connector", status) { addMenu = true }
                LinearDropdownMenu(addMenu && status == null, { addMenu = false }) {
                    connectorKinds.forEach { kind ->
                        LinearDropdownItem(
                            text = connectorKindLabel(model, kind),
                            leadingIcon = { ConnectorGlyph(kind) },
                            onClick = { addMenu = false; editing = ConnectorEditorState(kind) },
                            modifier = Modifier.testTag("add-$kind")
                        )
                    }
                }
            }
        }
        val title = model.t("连接器", "Connectors")
        if (phone || empty) {
            MemberAddRow(title, { Icon(painterResource(R.drawable.ic_engine_link), null, tint = linear.ink) }, addMenuAction)
        } else Heading(title, action = addMenuAction)
        member.connectors.forEach { row ->
            key(row.id) {
                var menu by remember { mutableStateOf(false) }
                if (phone) ProfileDivider(icon = true)
                Surface(
                    Modifier.fillMaxWidth().testTag("connector-${row.id}"),
                    shape = LinearTokens.md, border = if (phone) null else linearBorder,
                    color = if (phone) ProfileStyle.card else linear.panel, tonalElevation = 0.dp
                ) {
                    Column(Modifier.padding(start = if (phone) 47.dp else 12.dp, end = 12.dp, top = 9.dp, bottom = 9.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text(
                                row.name, Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis,
                                style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.Medium)
                            )
                            Box {
                                LinearIconAction(
                                    glyph = "⋯",
                                    description = model.t("管理 ${row.name}", "Manage ${row.name}"),
                                    onClick = { menu = true },
                                    modifier = Modifier.size(48.dp).testTag("connector-menu-${row.id}")
                                )
                                LinearDropdownMenu(menu, { menu = false }) {
                                    LinearDropdownItem(
                                        text = model.t("编辑", "Edit"), enabled = !model.busy,
                                        modifier = Modifier.testTag("edit-connector"),
                                        onClick = { menu = false; editing = ConnectorEditorState(row.kind, row) }
                                    )
                                    LinearDropdownItem(
                                        text = model.t("测试连接", "Test connection"), enabled = !model.busy,
                                        modifier = Modifier.testTag("test-connector"),
                                        onClick = { menu = false; model.testConnector(member.id, row.id) }
                                    )
                                    if (row.config.str("inbound_enabled").toBoolean()) {
                                        LinearDropdownItem(
                                            text = model.t("轮换密钥", "Rotate secret"), enabled = !model.busy,
                                            modifier = Modifier.testTag("rotate-connector"),
                                            onClick = { menu = false; rotating = row }
                                        )
                                        LinearDropdownItem(
                                            text = model.t("最近投递", "Recent deliveries"), enabled = !model.busy,
                                            modifier = Modifier.testTag("connector-history"),
                                            onClick = { menu = false; history = row.id }
                                        )
                                    }
                                    HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
                                    LinearDropdownItem(
                                        text = model.t("删除", "Delete"), enabled = !model.busy, danger = true,
                                        modifier = Modifier.testTag("delete-connector"),
                                        onClick = { menu = false; deleting = row }
                                    )
                                }
                            }
                        }
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                LinearStatus(connectorKindLabel(model, row.kind))
                                Text(statusText(model, row.status), style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                            }
                            LinearSwitch(
                                checked = row.enabled,
                                onCheckedChange = { model.writeConnector(member.id, row.id, json("enabled" to it)) },
                                enabled = !model.busy,
                                modifier = Modifier.testTag("connector-enabled-${row.id}").semantics {
                                    contentDescription = model.t("启用 ${row.name}", "Enable ${row.name}")
                                }
                            )
                        }
                        if (row.topic_unavailable) Text(model.t("原话题不可用，已恢复主会话。可编辑重选。",
                            "The topic is unavailable. New messages go to Main. Edit to choose another."),
                            style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                        row.last_test_ok?.let { ok ->
                            val result = if (ok) model.t("测试成功", "Test passed") else connectorTestError(model, row.last_test_error.orEmpty())
                            val time = scheduleTime(row.last_tested_at, ZoneId.systemDefault().id, model.display.english())
                            Text(
                                listOfNotNull(result, time).joinToString(" · "),
                                style = MaterialTheme.typography.labelSmall,
                                color = if (ok) linear.secondary else linear.danger,
                                modifier = Modifier.testTag("connector-test-result")
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun MemberConnectorRoutes.Editor(model: AppModel, member: Bot): Boolean {
    val delivery = member.connectors.firstOrNull { it.id == history }
    if (editing == null && rotating == null && deleting == null && delivery == null && credential == null) return false
    editing?.let { state ->
        MemberConnectorEditor(model, member.id, state.kind, state.initial, close = { editing = null }) { body ->
            model.writeConnector(member.id, state.initial?.id.orEmpty(), body, ::receive)
        }
    }
    rotating?.let { row ->
        var secret by remember { mutableStateOf("") }
        FormDialog(
            model, model.t("轮换签名密钥", "Rotate signing secret"), { rotating = null },
            valid = validWebhookSecret(secret), saveLabel = model.t("轮换", "Rotate"),
            save = { model.rotateConnector(member.id, row.id, secret, ::receive) },
            toastFeedback = true
        ) {
            Text(model.t("原密钥将立即失效。", "The current secret will stop working immediately."), style = MaterialTheme.typography.bodySmall)
            Field(
                secret, { secret = it }, model.t("平台密钥（留空自动生成）", "Platform secret (blank to generate)"),
                secret = true, keyboard = KeyboardType.Password, modifier = Modifier.fillMaxWidth().testTag("rotate-secret")
            )
        }
    }
    deleting?.let { row -> DeleteConnectorDialog(model, row, { deleting = null }) { model.removeConnector(member.id, row.id) } }
    delivery?.let { row ->
        WebhookHistory(model, row, { history = "" }) { id -> history = ""; model.openSourceConversation(member.id, id) }
    }
    if (editing == null && rotating == null) credential?.let { (url, secret) ->
        LinearDialog(
            onDismissRequest = { credential = null },
            title = { Text(model.t("保存签名密钥", "Save signing secret")) },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    CopyField(model, model.t("接收 URL", "Inbound URL"), url)
                    CopyField(model, model.t("一次性密钥", "One-time secret"), secret)
                }
            },
            confirmButton = {
                LinearPrimaryButton({ credential = null }, modifier = Modifier.testTag("secret-done")) {
                    Text(model.t("完成", "Done"))
                }
            },
            dismissButton = {}
        )
    }
    return true
}

@Composable
private fun CopyField(model: AppModel, title: String, value: String) {
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(title, Modifier.weight(1f), style = MaterialTheme.typography.labelMedium)
            LinearTextButton({ model.copyText(value, title) }) { Text(model.t("复制", "Copy")) }
        }
        Surface(shape = LinearTokens.md, color = linear.raised, tonalElevation = 0.dp) {
            SelectionContainer {
                Text(value, Modifier.fillMaxWidth().padding(10.dp), style = LinearTokens.mono, color = linear.ink)
            }
        }
    }
}

@Composable
private fun ToggleField(label: String, checked: Boolean, tag: String, change: (Boolean) -> Unit) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(label, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium, color = linear.ink)
        LinearSwitch(checked, change, modifier = Modifier.testTag(tag).semantics { contentDescription = label })
    }
}

@Composable
private fun MemberConnectorEditor(model: AppModel, bot: String, kind: String, initial: Connector?, close: () -> Unit, save: (JsonObject) -> Unit) {
    val config = initial?.config ?: JsonObject()
    val hook = kind == "webhook"
    val wecom = kind == "wechat"
    val accountKey = if (wecom) "bot_id" else "app_id"
    val secretKey = if (wecom) "secret" else "app_secret"
    var name by remember { mutableStateOf(initial?.name.orEmpty()) }
    var enabled by remember { mutableStateOf(initial?.enabled ?: true) }
    var account by remember { mutableStateOf(config.str(accountKey)) }
    var secret by remember { mutableStateOf("") }
    var senders by remember { mutableStateOf(config.strings("allowed_senders").joinToString(", ")) }
    var inbound by remember { mutableStateOf(config.str("inbound_enabled", "true").toBoolean()) }
    var outbound by remember { mutableStateOf(config.str("outbound_enabled").toBoolean()) }
    var adapter by remember { mutableStateOf(config.str("adapter", "standard")) }
    var destination by remember { mutableStateOf(initial?.default_topic_id.orEmpty()) }
    var trust by remember { mutableStateOf(initial?.trust_mode ?: "require_approval") }
    var bindingCode by remember { mutableStateOf("") }
    var rate by remember { mutableStateOf(config.str("rate_limit_per_hour", "60")) }
    var target by remember { mutableStateOf(config.str("target_url")) }
    var method by remember { mutableStateOf(config.str("http_method", "POST")) }
    var header by remember { mutableStateOf(config.str("signing_header", defaultConnectorSigningHeader)) }
    var clearSecret by remember { mutableStateOf(false) }
    var reply by remember { mutableStateOf(config.str("reply_callback").toBoolean()) }
    var events by remember { mutableStateOf(config.strings("events").toSet()) }
    val configured = config.str(if (hook) "has_outbound_secret" else "has_$secretKey").toBoolean()
    val keep = if (configured) model.t("（已配置，留空保留）", " (configured, blank to keep)") else ""
    val valid = name.trim().let { it.isNotEmpty() && it.codePointCount(0, it.length) <= 120 } &&
        if (hook) (inbound || outbound) && (!inbound || rate.toIntOrNull() in 1..300) &&
            (!outbound || validTargetUrl(target) && validSigningHeader(header.trim()))
        else account.isNotBlank() && (configured || secret.isNotBlank())
    val channel = connectorKindLabel(model, kind)
    val creating = initial == null
    FormDialog(
        model,
        if (creating) model.t(if (hook) "添加 Webhook" else "添加$channel", "Add $channel") else model.t("编辑$channel", "Edit $channel"),
        close, valid,
        saveLabel = if (creating) model.t("创建", "Create") else model.t("保存", "Save"),
        toastFeedback = true,
        save = {
            val values = JsonObject()
            if (hook) {
                values.addProperty("inbound_enabled", inbound)
                values.addProperty("outbound_enabled", outbound)
                values.addProperty("reply_callback", inbound && outbound && reply)
                if (inbound) {
                    values.addProperty("adapter", adapter)
                    values.addProperty("rate_limit_per_hour", rate.toInt())
                }
                if (outbound) {
                    values.addProperty("target_url", target.trim())
                    values.addProperty("http_method", method)
                    values.addProperty("signing_header", header.trim())
                    values.add("events", gson.toJsonTree(connectorEvents.filter { it in events }))
                    if (clearSecret || secret.isNotEmpty()) values.addProperty("outbound_secret", if (clearSecret) "" else secret)
                }
            } else {
                values.addProperty(accountKey, account.trim())
                if (secret.isNotBlank()) values.addProperty(secretKey, secret)
                values.add("allowed_senders", gson.toJsonTree(senders.split(',', '，', '\n').map(String::trim).filter(String::isNotEmpty).distinct()))
            }
            if (initial != null) values.keySet().removeAll { values[it] == config[it] }
            save(json("config" to values).apply {
                if (creating) addProperty("kind", kind)
                if ((!hook || inbound) && destination != initial?.default_topic_id.orEmpty()) addProperty("default_topic_id", destination)
                if (initial?.trust_mode != trust) addProperty("trust_mode", trust)
                if (trust == "full_trust" && bindingCode.isNotBlank()) addProperty("binding_code", bindingCode.trim())
                if (name.trim() != initial?.name) addProperty("name", name.trim())
                if (enabled != initial?.enabled) addProperty("enabled", enabled)
            })
        }
    ) {
        Field(name, { name = it }, model.t("名称", "Name"), modifier = Modifier.fillMaxWidth().testTag("connector-name"))
        ToggleField(model.t("启用", "Enabled"), enabled, "form-enabled") { enabled = it }
        if (!hook || inbound) {
            ObserveTopics(model, bot)
            val topics = model.topics
            val page = topics.list(bot)
            val key = topics.key(bot, false)
            if (page?.more == true && key !in topics.pending && key !in topics.failures) {
                LaunchedEffect(page) { topics.load(bot, next = true) }
            }
            Choice(model.t("默认入口", "Default destination"), destination, buildList {
                add("" to model.t("主会话", "Main"))
                topics.rows(bot).forEach { add(it.id to it.title) }
            }, { destination = it }, enabled = page != null)
            if (key in topics.failures) Text(model.t("无法加载话题，请重新打开。", "Couldn’t load topics. Reopen to retry."),
                style = MaterialTheme.typography.bodySmall, color = linear.secondary)
            if (initial?.topic_unavailable == true && destination.isEmpty()) Text(model.t("原话题不可用，已恢复主会话，可重新选择。",
                "The topic is unavailable. New messages go to Main until you choose another."),
                style = MaterialTheme.typography.bodySmall, color = linear.secondary)
            Choice(model.t("入口信任", "Incoming requests"), trust, buildList {
                add("require_approval" to model.t("需要审批", "Require approval"))
                add("bot_judged" to model.t("替我判断", "Let Pai decide"))
                if (!hook && !creating) add("full_trust" to model.t("完全信任", "Full trust"))
            }, { trust = it })
            if (trust == "bot_judged") Text(model.t("派派可读取记忆并直接处理请求。请只接入可信来源。",
                "Pai can read memory and handle requests directly. Use trusted sources only."), style = MaterialTheme.typography.bodySmall)
            if (trust == "full_trust") {
                Text(model.t("此私聊等同本人操作。", "This private chat acts as you.") + initial?.bound_sender.orEmpty(),
                    style = MaterialTheme.typography.bodySmall)
                if (initial?.bound_sender.isNullOrBlank()) Field(bindingCode, { bindingCode = it },
                    model.t("私聊发送 /bind 获取验证码", "Send /bind in private chat for a code"), secret = true, keyboard = KeyboardType.Password)
            }
        }
        if (!hook) {
            Field(
                account, { account = it }, if (wecom) model.t("智能机器人 ID", "Bot ID") else "App ID",
                modifier = Modifier.fillMaxWidth().testTag("connector-account")
            )
            Field(
                secret, { secret = it }, (if (wecom) "Secret" else "App Secret") + keep, secret = true, keyboard = KeyboardType.Password,
                modifier = Modifier.fillMaxWidth().testTag("connector-secret")
            )
            Field(senders, { senders = it }, model.t("允许发送者（可选）", "Allowed senders (optional)"), lines = 2)
        } else {
            ToggleField(model.t("接收外部调用", "Receive external calls"), inbound, "inbound") { inbound = it }
            ToggleField(model.t("向外发送消息", "Send outbound messages"), outbound, "outbound") { outbound = it }
            if (inbound) {
                if (outbound) Text(model.t("接收设置", "Inbound settings"), style = MaterialTheme.typography.titleSmall)
                Choice(model.t("来源", "Source"), adapter, WebhookAdapter.entries.map {
                    it.wire to if (it == WebhookAdapter.Standard) model.t("通用", "Generic") else it.label
                }, { adapter = it })
                Field(rate, { rate = it }, model.t("每小时次数（1–300）", "Calls per hour (1–300)"), keyboard = KeyboardType.Number)
                config.str("inbound_url").takeIf(String::isNotBlank)?.let { CopyField(model, model.t("接收 URL", "Inbound URL"), it) }
                config.str("inbound_secret_hint").takeIf(String::isNotBlank)?.let {
                    Text(model.t("签名密钥", "Signing secret") + " · " + it, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                }
            }
            if (outbound) {
                if (inbound) Text(model.t("发送设置", "Outbound settings"), style = MaterialTheme.typography.titleSmall)
                Field(
                    target, { target = it }, model.t("目标 HTTPS URL", "Target HTTPS URL"), keyboard = KeyboardType.Uri,
                    modifier = Modifier.fillMaxWidth().testTag("connector-target")
                )
                Choice(model.t("请求方法", "HTTP method"), method, listOf("POST" to "POST", "PUT" to "PUT"), { method = it })
                Field(header, { header = it }, model.t("签名请求头", "Signing header"))
                Field(
                    secret, { secret = it; clearSecret = false }, model.t("出站签名密钥", "Outbound signing secret") + keep,
                    secret = true, keyboard = KeyboardType.Password, modifier = Modifier.fillMaxWidth().testTag("connector-secret")
                )
                if (configured) ToggleField(model.t("清除出站密钥", "Clear outbound secret"), clearSecret, "clear-secret") { clearSecret = it; secret = "" }
                if (inbound) ToggleField(model.t("入站完成后回传回复", "Return inbound replies"), reply, "reply") { reply = it }
                connectorEvents.forEach { event ->
                    val checked = event in events
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 48.dp).toggleable(checked, role = Role.Checkbox) {
                            events = if (it) events + event else events - event
                        },
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        Checkbox(checked, null)
                        Text(connectorEventLabel(model, event), style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
        }
    }
}

@Composable
private fun WebhookHistory(model: AppModel, hook: Connector, close: () -> Unit, openSession: (String) -> Unit) {
    LinearDialog(
        onDismissRequest = close,
        title = { Text(model.t("最近调用记录", "Recent deliveries")) },
        text = {
            Column(
                Modifier.fillMaxWidth().heightIn(max = 540.dp).verticalScroll(rememberScrollState()).testTag("webhook-deliveries"),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                if (hook.deliveries.isEmpty()) SectionEmptyState(model.t("暂无调用记录", "No deliveries yet"))
                hook.deliveries.forEach { delivery ->
                    Column(Modifier.fillMaxWidth().testTag("webhook-delivery-${delivery.id}"), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            LinearStatus(webhookStatusText(delivery.status, model.display.english()))
                            if (delivery.is_sample) LinearStatus(model.t("测试", "Sample"))
                            LinearStatus(
                                if (delivery.signature_valid) model.t("验签通过", "Signature valid") else model.t("验签失败", "Invalid signature"),
                                if (delivery.signature_valid) linear.success else linear.danger
                            )
                        }
                        scheduleTime(delivery.created_at, ZoneId.systemDefault().id, model.display.english())?.let {
                            Text(it, style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                        }
                        if (delivery.event_key.isNotBlank() && !delivery.is_sample) Text(delivery.event_key, color = linear.ink, style = MaterialTheme.typography.bodySmall)
                        if (delivery.payload_preview.isNotBlank()) Surface(shape = LinearTokens.sm, color = linear.raised) {
                            SelectionContainer {
                                Text(delivery.payload_preview, Modifier.fillMaxWidth().padding(8.dp), style = LinearTokens.mono, maxLines = 5, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        if (delivery.error_message.isNotBlank()) Text(delivery.error_message, color = linear.danger, style = MaterialTheme.typography.bodySmall, maxLines = 4, overflow = TextOverflow.Ellipsis)
                        if (delivery.callback_status.isNotBlank()) {
                            val status = when (delivery.callback_status) {
                                "pending" -> model.t("待回调", "Callback pending")
                                "sending" -> model.t("正在回调", "Sending callback")
                                "sent", "completed", "succeeded" -> model.t("回调成功", "Callback sent")
                                "failed" -> model.t("回调失败", "Callback failed")
                                else -> model.t("回调状态未知", "Callback status unknown")
                            }
                            Text(status, style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                        }
                        delivery.session_id?.let { id ->
                            LinearTextButton(
                                onClick = { openSession(id) }, enabled = !model.busy,
                                modifier = Modifier.testTag("webhook-delivery-session")
                            ) { Text(model.t("打开会话", "Open conversation")) }
                        }
                        HorizontalDivider(color = linear.border)
                    }
                }
            }
        },
        confirmButton = { LinearPrimaryButton(onClick = close) { Text(model.t("完成", "Done")) } },
        dismissButton = {}
    )
}

@Composable
private fun DeleteConnectorDialog(model: AppModel, hook: Connector, close: () -> Unit, delete: () -> Unit) {
    var name by remember { mutableStateOf("") }
    var submitted by remember { mutableStateOf<Long?>(null) }
    val completion = model.completionFor(submitted)
    LaunchedEffect(completion) {
        if (completion != null && completion.id == submitted) {
            submitted = null
            if (completion.failure == null) close()
        }
    }
    LinearDialog(
        onDismissRequest = { if (submitted == null) close() },
        title = { Text(model.t("删除连接器？", "Delete connector?")) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(
                    model.t(
                        "删除「${hook.name}」后，连接将断开，已有话题仍可查看。",
                        "Deleting \"${hook.name}\" disconnects this channel. Conversation history is preserved."
                    ),
                    style = MaterialTheme.typography.bodySmall, color = linear.secondary
                )
                Text(model.t("输入「${hook.name}」确认删除", "Type \"${hook.name}\" to confirm"), style = MaterialTheme.typography.bodySmall, color = linear.ink)
                Field(
                    name, { name = it }, model.t("名称", "Name"), enabled = submitted == null,
                    modifier = Modifier.fillMaxWidth().testTag("webhook-delete-name")
                )
            }
        },
        confirmButton = {
            LinearDangerButton(
                onClick = {
                    if (!model.busy && submitted == null && name == hook.name) {
                        val prior = model.actionId
                        delete()
                        if (model.actionId != prior) submitted = model.actionId
                    }
                },
                enabled = name == hook.name && !model.busy && submitted == null,
                modifier = Modifier.testTag("webhook-confirm-delete")
            ) {
                Text(if (submitted == null) model.t("删除", "Delete") else model.t("提交中…", "Submitting…"))
            }
        },
        dismissButton = { LinearTextButton(onClick = close, enabled = submitted == null) { Text(model.t("取消", "Cancel")) } }
    )
}
