package com.paico.mobile

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.RadioButton
import androidx.compose.material3.RadioButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.google.gson.JsonObject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale
import java.util.UUID

data class CodexResetCredit(
    val id: String, val title: String?, val description: String?, val status: String,
    val reset_type: String, val granted_at: Long, val expires_at: Long?
) {
    val available get() = !id.isNullOrEmpty() && reset_type == "codexRateLimits" && status == "available" && (expires_at == null || expires_at > Instant.now().epochSecond)
}

data class CodexResetCredits(val available_count: Int, val credits: List<CodexResetCredit>?, val quota: AgentQuota?) {
    companion object {
        internal fun from(row: JsonObject): CodexResetCredits = CodexResetCredits(
            row.str("available_count").toInt(),
            if (row.get("credits")?.isJsonNull == true) null else row.rows("credits").map { it.decode<CodexResetCredit>() },
            row.obj("quota")?.let(AgentQuota::from)
        )
    }
}

enum class CodexResetOutcome(val wire: String) {
    Reset("reset"), NothingToReset("nothingToReset"), NoCredit("noCredit"), AlreadyRedeemed("alreadyRedeemed");
    fun message(english: Boolean): String {
        val (zh, en) = when (this) {
            Reset -> "Codex 额度已重置" to "Codex quota reset"
            NothingToReset -> "当前额度暂无需重置" to "Current quota does not need resetting."
            NoCredit -> "暂无可用重置卡" to "No reset cards available"
            AlreadyRedeemed -> "该重置卡已使用" to "This reset card has already been used."
        }
        return if (english) en else zh
    }
}

data class CodexResetResult(val outcome: CodexResetOutcome, val summary: CodexResetCredits?, val quota: AgentQuota?) {
    companion object {
        internal fun from(row: JsonObject): CodexResetResult = CodexResetResult(
            CodexResetOutcome.entries.first { it.wire == row.str("outcome") },
            if (row.str("available_count").isNotBlank()) CodexResetCredits.from(row) else null,
            row.obj("quota")?.let(AgentQuota::from)
        )
    }
}

internal fun Node.canViewCards(agent: NodeAgent) = isPhysical && owned == true && online && supports_agents &&
    !updating && agent.engine == "codex" && agent.enabled && agent.ready && agent.auth_status != "unauthenticated" &&
    agent_probes.none { it.engine == agent.engine && it.running }

internal fun CodexResetCredits.canUse(selected: CodexResetCredit?) = available_count > 0 &&
    (if (credits == null) selected == null else selected != null && selected in credits && selected.available)

@Composable
internal fun CodexResetCardsSheet(model: AppModel, node: Node, agent: NodeAgent, close: () -> Unit) {
    val name = model.nodeDisplayName(node)
    val english = model.display.english()
    val account = remember { model.workspace.account }
    var cards by remember { mutableStateOf<CodexResetCredits?>(null) }
    var selected by remember { mutableStateOf<CodexResetCredit?>(null) }
    var confirm by remember { mutableStateOf(false) }
    var using by remember { mutableStateOf(false) }
    var issue by remember { mutableStateOf<String?>(null) }
    var notice by remember { mutableStateOf<CodexResetOutcome?>(null) }
    var revision by remember { mutableIntStateOf(0) }
    // A timeout may have consumed the card. Keep its key until an outcome is known.
    val attempts = remember { mutableMapOf<String?, String>() }
    val scope = rememberCoroutineScope()
    fun display(value: CodexResetCredits?) {
        cards = value
        selected = value?.credits?.firstOrNull { it.available }
    }
    LaunchedEffect(revision) {
        issue = null
        display(null)
        try { display(model.resetCredits(node.node_id, agent.id)) }
        catch (e: CancellationException) { throw e }
        catch (e: Exception) { issue = model.errorText(e) }
    }
    fun redeem() {
        if (!model.authorized(node)) return
        if (!confirm || using) return
        confirm = false
        val current = model.workspace.nodes.find { it.node_id == node.node_id && it.created_at == node.created_at }
        val target = current?.agents?.find { it.id == agent.id && it.auth_status == agent.auth_status }
        if (account == null || account.subject != model.workspace.account?.subject || account.user_id != model.workspace.account?.user_id ||
            target == null || !current.canViewCards(target)) {
            close()
            return
        }
        val card = selected
        if (cards?.canUse(card) != true) {
            issue = model.t("此卡已不可用，请重新查看。", "This card is unavailable. Check again.")
            return
        }
        using = true
        notice = null
        scope.launch(start = kotlinx.coroutines.CoroutineStart.UNDISPATCHED) {
            try {
                val key = attempts.getOrPut(card?.id) { UUID.randomUUID().toString() }
                val result = model.consumeResetCredit(node.node_id, agent.id, card?.id, key)
                attempts.remove(card?.id)
                if (result.outcome == CodexResetOutcome.Reset) {
                    close()
                    model.showOperationToast(result.outcome.message(false), result.outcome.message(true))
                } else {
                    notice = result.outcome
                    display(result.summary)
                    if (result.summary == null) revision++
                }
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                issue = if (e is ApiFailure && e.status in 400..499 && e.status != 408 && e.body.str("code") != "CODEX_RESET_OFFLINE")
                    model.errorText(e)
                else model.t("暂时无法确认使用结果。请先重新查看，不要重复使用。", "Result unknown. Check again before using another card.")
                display(null)
            } finally { using = false }
        }
    }
    fun expiry(value: Long): String {
        val date = DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM)
            .withLocale(if (english) Locale.US else Locale.SIMPLIFIED_CHINESE)
            .withZone(ZoneId.systemDefault()).format(Instant.ofEpochSecond(value))
        return model.t("${date}到期", "Expires $date")
    }
    val value = cards
    var now by remember(value) { mutableLongStateOf(Instant.now().epochSecond) }
    val next = value?.credits?.mapNotNull { it.expires_at }?.filter { it > now }?.minOrNull()
    LaunchedEffect(next) {
        if (next != null) {
            delay(next * 1000 - System.currentTimeMillis())
            now = Instant.now().epochSecond
            if (selected?.available == false) { confirm = false; selected = null }
        }
    }
    DeviceSheet(model, model.t("Codex 重置卡", "Codex reset cards"), close, using, "reset-close") {
        if (value != null) Surface(Modifier.fillMaxWidth().testTag("reset-cards-dialog"), shape = LinearTokens.lg, color = linear.panel) {
            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Column(Modifier.weight(1f)) {
                        Text(model.t("可用重置卡", "Available reset cards"), style = MaterialTheme.typography.titleMedium, color = linear.ink)
                        Text(model.t("$name · 当前 Codex 账号", "$name · Current Codex account"), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                    }
                    Text(model.t("${value.available_count} 张", value.available_count.toString()), style = MaterialTheme.typography.titleLarge, color = linear.ink)
                }
                (value.quota ?: agent.quota)?.let { QuotaLine("reset", it, english) }
                value.credits.orEmpty().forEach { card ->
                    val active = card.available && value.available_count > 0
                    HorizontalDivider(color = linear.floatingDivider)
                    Row(Modifier.fillMaxWidth().heightIn(min = 48.dp)
                        .selectable(selected == card, !using && active, Role.RadioButton) { selected = card },
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        RadioButton(selected == card && active, null, enabled = active,
                            colors = RadioButtonDefaults.colors(selectedColor = LinearTokens.accent))
                        Column(Modifier.weight(1f)) {
                            Text(card.title?.takeIf { it.isNotBlank() } ?: model.t("额度重置卡", "Quota reset card"),
                                style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.Medium),
                                color = if (active) linear.ink else linear.secondary)
                            val detail = when {
                                card.status == "redeemed" -> model.t("已使用", "Used")
                                card.expires_at != null && card.expires_at <= now -> model.t("已过期", "Expired")
                                !active -> model.t("不可用", "Unavailable")
                                else -> card.expires_at?.let(::expiry)
                            }
                            detail?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = linear.secondary) }
                        }
                    }
                }
            }
        }
        if (issue == null && value == null) {
            CircularProgressIndicator(Modifier.align(Alignment.CenterHorizontally).size(22.dp), color = LinearTokens.accent, strokeWidth = 2.dp)
        } else {
            val message = issue ?: notice?.message(english) ?: when {
                value?.available_count == 0 -> model.t("当前账号没有可用的重置卡。", "No reset cards available for this account.")
                using -> model.t("正在确认使用结果。", "Waiting for the result.")
                else -> model.t("仅查看不扣卡，确认使用后才会重置额度。", "Viewing cards is free. Your quota resets only after confirmation.")
            }
            Text(message, Modifier.testTag("reset-cards-notice"), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
            if (issue != null) LinearPrimaryButton({ revision++ }, Modifier.fillMaxWidth()) { Text(model.t("重新查看", "Check again")) }
            else LinearPrimaryButton({ confirm = true }, Modifier.fillMaxWidth().testTag("use-card"),
                enabled = model.displaysOwned(node) && !using && !confirm && value?.canUse(selected) == true) {
                Text(if (using) model.t("正在使用", "Using card") else model.t("使用重置卡", "Use reset card"))
            }
        }
    }
    if (confirm) LinearDialog(
        onDismissRequest = { confirm = false },
        title = { Text(model.t("使用 1 张重置卡？", "Use one reset card?")) },
        text = {
            Text(model.t("将重置 $name 上当前登录账号的 Codex 额度。", "This resets the Codex quota for the account currently signed in on $name.") +
                selected?.expires_at?.let { "\n" + expiry(it) }.orEmpty())
        },
        confirmButton = { LinearPrimaryButton(::redeem) { Text(model.t("确认使用", "Confirm use")) } },
        dismissButton = { LinearTextButton({ confirm = false }) { Text(model.t("取消", "Cancel")) } }
    )
}
