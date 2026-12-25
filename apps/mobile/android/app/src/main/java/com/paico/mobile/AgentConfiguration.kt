package com.paico.mobile

import androidx.compose.runtime.Composable

private fun localized(english: Boolean, zh: String, en: String) = if (english) en else zh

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
    return thinkingOptions(english).filter { it.first in levels }
}
internal fun effectiveThinking(catalog: AgentModelCatalog?, model: String, configured: String?): String {
    val options = supportedThinking(catalog, model, true).map { it.first }
    if (options.isEmpty()) return ""
    return configured?.takeIf { it in options }
        ?: catalog?.models?.firstOrNull { it.id == model }?.default_thinking?.takeIf { it in options }
        ?: catalog?.defaultThinking?.takeIf { it in options }
        ?: options.firstOrNull().orEmpty()
}

internal fun validAgentSelection(catalog: AgentModelCatalog?, model: String, thinking: String): Boolean {
    val capability = catalog?.models?.firstOrNull { it.id == model } ?: return false
    val levels = capability.supported_thinking_levels
    return if (levels.isEmpty()) thinking.isEmpty() else thinking in levels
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
        setThinking(effectiveThinking(catalog, next, thinking))
    }, enabled, mark = { agentModelMark(engine, it) })
    val options = supportedThinking(catalog, modelName, english)
    if (options.isNotEmpty()) Choice(localized(english, "思考", "Thinking"), thinking, options, setThinking, enabled)
}
