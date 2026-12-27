package com.paico.mobile

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable

private fun localized(english: Boolean, zh: String, en: String) = if (english) en else zh

private val effortId = Regex("[a-z][a-z0-9_-]{0,31}")

internal fun declaredLevels(ids: List<String>) =
    ids.asSequence().filter(effortId::matches).distinct().take(32).toList()

internal fun thinkingLabel(level: String, english: Boolean) = when (level) {
    "off" -> localized(english, "关闭", "Off")
    "minimal" -> localized(english, "极低", "Minimal")
    "low" -> localized(english, "低", "Low")
    "medium" -> localized(english, "中", "Medium")
    "high" -> localized(english, "高", "High")
    "xhigh" -> localized(english, "极高", "Extra High")
    "max" -> localized(english, "最大", "Max")
    "ultra" -> localized(english, "超高", "Ultra")
    "persistent" -> localized(english, "持续", "Persistent")
    else -> level.takeIf(effortId::matches) ?: "—"
}

internal fun agentCatalog(node: Node, agent: NodeAgent): AgentModelCatalog? =
    node.agent_probes.firstOrNull { it.engine == agent.engine }?.let {
        val models = it.models.filter { model -> model.id.isNotBlank() }.distinctBy(ModelCapability::id)
        AgentModelCatalog(models.map(ModelCapability::id), it.default_model.takeIf { id -> models.any { model -> model.id == id } }
            ?: models.firstOrNull { model -> model.is_default }?.id, models, it.default_thinking)
    }

internal fun effectiveModel(catalog: AgentModelCatalog?, configured: String?) =
    configured.orEmpty().ifBlank { catalog?.defaultModel ?: catalog?.ids?.firstOrNull().orEmpty() }

internal fun supportedThinking(catalog: AgentModelCatalog?, model: String, english: Boolean): List<Pair<String, String>> {
    val levels = catalog?.models?.firstOrNull { it.id == model }?.supported_thinking_levels.orEmpty()
    return declaredLevels(levels).map { it to thinkingLabel(it, english) }
}
internal fun effectiveThinking(catalog: AgentModelCatalog?, model: String, configured: String?): String {
    if (!configured.isNullOrBlank()) return configured
    val item = catalog?.models?.firstOrNull { it.id == model } ?: return ""
    val options = declaredLevels(item.supported_thinking_levels)
    return item.default_thinking.takeIf { it in options }
        ?: catalog.defaultThinking.takeIf { it in options }
        ?: options.firstOrNull().orEmpty()
}

internal fun validAgentSelection(catalog: AgentModelCatalog?, model: String, thinking: String): Boolean {
    val capability = catalog?.models?.firstOrNull { it.id == model } ?: return false
    val levels = capability.supported_thinking_levels
    return if (levels.isEmpty()) thinking.isEmpty() else thinking in declaredLevels(levels)
}

internal data class EffectiveAgentConfig(val model: String, val thinking: String)

internal fun effectiveAgentConfig(catalog: AgentModelCatalog?, agent: NodeAgent): EffectiveAgentConfig {
    val model = effectiveModel(catalog, agent.model)
    return EffectiveAgentConfig(model, effectiveThinking(catalog, model, agent.thinking))
}

@Composable
internal fun AgentModelThinkingFields(english: Boolean, catalog: AgentModelCatalog?,
                                      modelName: String, thinking: String, setModel: (String) -> Unit,
                                      setThinking: (String) -> Unit, enabled: Boolean = true, engine: String = "") {
    Choice(localized(english, "模型", "Model"), modelName, catalog?.ids.orEmpty().map { it to it }, { next ->
        setModel(next)
        setThinking(effectiveThinking(catalog, next, null))
    }, enabled, mark = { agentModelMark(engine, it) })
    val options = supportedThinking(catalog, modelName, english)
    if (options.isNotEmpty()) Choice(localized(english, "思考", "Thinking"), thinking, options, setThinking, enabled)
    if (thinking.isNotEmpty() && options.none { it.first == thinking }) {
        Text(localized(english, "原思考强度不可用，请重新选择。", "Thinking level unavailable. Choose again."), color = linear.secondary)
        if (options.isEmpty()) LinearTextButton({ setThinking("") }, enabled = enabled) {
            Text(localized(english, "使用模型默认值", "Use model default"))
        }
    }
}
