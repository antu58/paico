package com.skiff.mobile

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp

private fun localized(english: Boolean, zh: String, en: String) = if (english) en else zh

internal fun builtinAgentStatus(node: Node, agent: NodeAgent, english: Boolean): String {
    val status = when {
        !node.online -> localized(english, "离线", "Offline")
        !agent.ready || agent.auth_status == "unauthenticated" -> localized(english, "暂不可用", "Unavailable")
        else -> localized(english, "已就绪", "Ready")
    }
    return localized(english, "默认", "Default") + " · " + status
}

internal fun thinkingOptions(english: Boolean): List<Pair<String, String>> =
    listOf(
        "off" to localized(english, "关闭", "Off"),
        "minimal" to localized(english, "极低", "Minimal"),
        "low" to localized(english, "低", "Low"),
        "medium" to localized(english, "中", "Medium"),
        "high" to localized(english, "高", "High"),
        "xhigh" to localized(english, "极高", "Extra High"),
        "max" to localized(english, "最大", "Max"))

internal fun thinkingLabel(level: String, english: Boolean) = thinkingOptions(english).firstOrNull { it.first == level }?.second ?: "—"

internal fun managedModelOptions(catalog: ManagedModels?, english: Boolean): List<Pair<String, String>> =
    catalog?.ids.orEmpty().map { it to it }

internal fun agentCatalog(node: Node, agent: NodeAgent, managed: ManagedModels?): ManagedModels? =
    if (node.isBuiltin(agent)) managed else node.agent_probes.firstOrNull { it.engine == agent.engine }?.let {
        ManagedModels(it.models.map(ModelCapability::id), it.default_model.ifBlank { it.models.firstOrNull { m -> m.is_default }?.id },
            it.models, it.default_thinking)
    }

internal fun effectiveModel(catalog: ManagedModels?, configured: String?) =
    configured.orEmpty().ifBlank { catalog?.defaultModel ?: catalog?.ids?.firstOrNull().orEmpty() }

internal fun supportedThinking(catalog: ManagedModels?, model: String, english: Boolean): List<Pair<String, String>> {
    val levels = catalog?.models?.firstOrNull { it.id == model }?.supported_thinking_levels.orEmpty()
    return thinkingOptions(english).filter { it.first in levels }
}
internal fun effectiveThinking(catalog: ManagedModels?, model: String, configured: String?): String {
    val options = supportedThinking(catalog, model, true).map { it.first }
    if (options.isEmpty()) return configured?.takeIf { it in thinkingOptions(true).map { it.first } }.orEmpty()
    return configured?.takeIf { it in options }
        ?: catalog?.models?.firstOrNull { it.id == model }?.default_thinking?.takeIf { it in options }
        ?: catalog?.defaultThinking?.takeIf { it in options }
        ?: options.firstOrNull().orEmpty()
}

internal data class EffectiveAgentConfig(val model: String, val thinking: String)

internal fun effectiveAgentConfig(catalog: ManagedModels?, agent: NodeAgent): EffectiveAgentConfig {
    val model = effectiveModel(catalog, agent.model)
    return EffectiveAgentConfig(model, effectiveThinking(catalog, model, agent.thinking))
}

internal fun llmFailureText(error: ApiFailure, english: Boolean): String? = when (error.body.str("code")) {
    "LLM_ACCESS_DISABLED" -> localized(english, "云端托管模型访问已禁用，请联系管理员。", "Cloud-managed model access is disabled. Contact your administrator.")
    "LLM_TOKEN_QUOTA_EXCEEDED" -> {
        val period = when (error.body.str("window")) {
            "daily" -> localized(english, "今日", "Daily")
            "monthly" -> localized(english, "本月", "Monthly")
            else -> localized(english, "当前", "Current")
        }
        val used = error.body.str("used_tokens")
        val limit = error.body.str("limit_tokens")
        localized(english, "云端托管模型${period} Token 用量已达上限。", "$period cloud-managed model token quota reached.") +
            if (used.isNotBlank() && limit.isNotBlank()) " ($used / $limit)" else ""
    }
    else -> null
}

@Composable
internal fun AgentModelThinkingFields(english: Boolean, catalog: ManagedModels?,
                                      modelName: String, thinking: String, setModel: (String) -> Unit,
                                      setThinking: (String) -> Unit, enabled: Boolean = true) {
    Choice(localized(english, "模型", "Model"), modelName, managedModelOptions(catalog, english), { next ->
        setModel(next)
        setThinking(effectiveThinking(catalog, next, thinking))
    }, enabled)
    Choice(localized(english, "思考", "Thinking"), thinking,
        supportedThinking(catalog, modelName, english), setThinking, enabled)
}
@Composable
internal fun LlmUsageLine(usage: LlmUsage, english: Boolean) {
    val unlimited = localized(english, "不限额", "Unlimited")
    val numStyle = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum")
    Column(verticalArrangement = androidx.compose.foundation.layout.Arrangement.spacedBy(3.dp)) {
        Text(
            localized(english, "模型用量（UTC）", "Model usage (UTC)"),
            style = MaterialTheme.typography.labelMedium,
            color = linear.secondary
        )
        Text(localized(english, "今日 Token：", "Today tokens: ") + usage.today_tokens + " / " + (usage.daily_token_limit?.toString() ?: unlimited), style = numStyle, color = linear.ink)
        Text(localized(english, "本月 Token：", "Month tokens: ") + usage.month_tokens + " / " + (usage.monthly_token_limit?.toString() ?: unlimited), style = numStyle, color = linear.ink)
        if (!usage.enabled) Text(localized(english, "模型访问已禁用", "Model access disabled"), style = MaterialTheme.typography.labelSmall, color = linear.danger)
        else if (usage.daily_token_limit?.let { usage.today_tokens >= it } == true ||
            usage.monthly_token_limit?.let { usage.month_tokens >= it } == true)
            Text(localized(english, "Token 用量已达上限。", "Token quota reached."), style = MaterialTheme.typography.labelSmall, color = linear.danger)
    }
}
