package com.paico.mobile

import androidx.compose.material3.*
import androidx.compose.runtime.*

internal fun agentStatus(model: AppModel, agent: NodeAgent) = when {
    !agent.enabled -> model.t("已禁用", "Disabled")
    agent.auth_status == "unauthenticated" -> model.t("未登录", "Not signed in")
    agent.ready -> model.t("已就绪", "Ready")
    else -> model.t("未就绪", "Not ready")
}

@Composable
internal fun NodeAgentEditor(model: AppModel, node: Node, initial: NodeAgent, close: () -> Unit) {
    val catalog = agentCatalog(node, initial)
    var modelName by remember(catalog, initial.id) { mutableStateOf(effectiveModel(catalog, initial.model)) }
    var thinking by remember(catalog, initial.id) { mutableStateOf(effectiveThinking(catalog, modelName, initial.thinking)) }
    FormDialog(
        model, model.t("模型设置", "Model"), close,
        model.displaysOwned(node) && validAgentSelection(catalog, modelName, thinking),
        save = { if (model.authorized(node)) model.configureAgent(node, initial, modelName, thinking) }
    ) {
        if (catalog == null || catalog.ids.isEmpty()) {
            LinearTextButton(onClick = { model.refresh() }, enabled = !model.busy) {
                Text(model.t("重新加载", "Reload"))
            }
        }
        AgentModelThinkingFields(
            model.display.english(), catalog, modelName, thinking,
            { modelName = it }, { thinking = it }, enabled = !model.busy, engine = initial.engine
        )
    }
}
