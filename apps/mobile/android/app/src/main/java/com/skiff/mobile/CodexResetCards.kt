package com.skiff.mobile

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.google.gson.JsonObject
import kotlinx.coroutines.CancellationException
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
    val available get() = status == "available" && (expires_at == null || expires_at > Instant.now().epochSecond)
}

data class CodexResetCredits(val available_count: Int, val credits: List<CodexResetCredit>?, val quota: AgentQuota?) {
    companion object {
        internal fun from(row: JsonObject): CodexResetCredits = CodexResetCredits(
            row.str("available_count").toInt(),
            row.get("credits")?.takeIf { it.isJsonArray }?.let { row.rows("credits").map { it.decode<CodexResetCredit>() } },
            row.obj("quota")?.let(AgentQuota::from)
        )
    }
}

enum class CodexResetOutcome(val wire: String) {
    Reset("reset"), NothingToReset("nothingToReset"), NoCredit("noCredit"), AlreadyRedeemed("alreadyRedeemed");
    fun message(english: Boolean): String {
        val (zh, en) = when (this) {
            Reset -> "已使用重置卡，Codex 额度已重置" to "Reset card used. Codex quota has been reset."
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

@Composable
internal fun CodexResetCardsDialog(model: AppModel, nodeId: String, agentId: String, close: () -> Unit) {
    var cards by remember(nodeId, agentId) { mutableStateOf<CodexResetCredits?>(null) }
    var loading by remember { mutableStateOf(true) }
    var using by remember { mutableStateOf<String?>(null) }
    var issue by remember { mutableStateOf<String?>(null) }
    var notice by remember { mutableStateOf<CodexResetOutcome?>(null) }
    var revision by remember { mutableIntStateOf(0) }
    val attempts = remember { mutableMapOf<String, String>() }
    val scope = rememberCoroutineScope()
    suspend fun load() {
        loading = true; issue = null
        try { cards = model.resetCredits(nodeId, agentId) }
        catch (e: CancellationException) { throw e }
        catch (e: Exception) { issue = model.errorText(e) }
        finally { loading = false }
    }
    LaunchedEffect(nodeId, agentId, revision) { load() }
    fun redeem(creditId: String?) {
        if (using != null || loading) return
        val key = creditId.orEmpty()
        val attempt = attempts.getOrPut(key) { UUID.randomUUID().toString() }
        using = key; issue = null; notice = null
        scope.launch {
            try {
                val result = model.consumeResetCredit(nodeId, agentId, creditId, attempt)
                attempts.remove(key)
                notice = result.outcome
                if (result.summary != null) cards = result.summary else { cards = null; load() }
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) { issue = model.errorText(e) }
            finally { using = null }
        }
    }
    fun date(value: Long) = DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM)
        .withLocale(if (model.display.english()) Locale.US else Locale.SIMPLIFIED_CHINESE)
        .withZone(ZoneId.systemDefault()).format(Instant.ofEpochSecond(value))
    LinearDialog(
        onDismissRequest = { if (using == null) close() },
        title = { Text(model.t("重置卡", "Reset cards")) },
        text = {
            Column(
                Modifier.fillMaxWidth().testTag("reset-cards-dialog").verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                notice?.takeUnless { it == CodexResetOutcome.NoCredit && cards?.available_count == 0 && cards?.credits.orEmpty().none { card -> card.available } }
                    ?.let { Text(it.message(model.display.english()), Modifier.testTag("reset-cards-notice"), color = linear.ink, style = MaterialTheme.typography.bodySmall) }
                issue?.let {
                    Text(it, color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                    LinearTextButton(onClick = { revision++ }, enabled = using == null && !loading) { Text(model.t("重试", "Retry")) }
                }
                if (loading) Box(Modifier.fillMaxWidth().heightIn(min = 96.dp), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator(Modifier.size(22.dp), strokeWidth = 2.dp, color = LinearTokens.accent)
                } else cards?.let { value ->
                    val available = value.credits.orEmpty().filter { it.available }
                    if (available.isEmpty() && value.available_count == 0) {
                        Box(Modifier.fillMaxWidth().heightIn(min = 96.dp), contentAlignment = Alignment.Center) {
                            Text(model.t("暂无可用重置卡", "No reset cards available"), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                        }
                    } else {
                        Text(model.t("${value.available_count} 张可用", "${value.available_count} available"), style = MaterialTheme.typography.labelMedium, color = linear.secondary)
                        available.forEach { card ->
                            Surface(shape = LinearTokens.md, color = linear.panel, border = linearBorder, tonalElevation = 0.dp) {
                                Row(
                                    Modifier.fillMaxWidth().padding(12.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(12.dp)
                                ) {
                                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                        Text(
                                            card.title?.takeIf { it.isNotBlank() } ?: model.t("Codex 额度重置卡", "Codex quota reset card"),
                                            style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.Medium),
                                            color = linear.ink
                                        )
                                        card.description?.takeIf { it.isNotBlank() }?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = linear.secondary) }
                                        if (card.granted_at > 0) Text(model.t("发放", "Granted") + " · " + date(card.granted_at), style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                                        card.expires_at?.let { Text(model.t("过期", "Expires") + " · " + date(it), style = MaterialTheme.typography.labelSmall, color = linear.secondary) }
                                    }
                                    LinearPrimaryButton(onClick = { redeem(card.id) }, enabled = using == null) {
                                        Text(if (using == card.id) model.t("使用中…", "Using…") else model.t("使用", "Use"))
                                    }
                                }
                            }
                        }
                        if (available.isEmpty()) LinearPrimaryButton(onClick = { redeem(null) }, enabled = using == null, modifier = Modifier.fillMaxWidth()) {
                            Text(if (using == "") model.t("使用中…", "Using…") else model.t("使用重置卡", "Use reset card"))
                        }
                    }
                }
            }
        },
        confirmButton = { LinearTextButton(onClick = close, enabled = using == null) { Text(model.t("关闭", "Close")) } },
        dismissButton = {}
    )
}
