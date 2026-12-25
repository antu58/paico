package com.paico.mobile

import androidx.compose.foundation.layout.size
import androidx.compose.material3.Icon
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.unit.dp

internal fun engineMark(engine: String) = when (engine) {
    "codex" -> R.drawable.ic_codex
    "claude" -> R.drawable.ic_claudecode
    "gemini" -> R.drawable.ic_geminicli
    "agy" -> R.drawable.ic_antigravity
    "copilot" -> R.drawable.ic_githubcopilot
    "cursor" -> R.drawable.ic_cursor
    "kimi" -> R.drawable.ic_kimi
    "pi-agent" -> R.drawable.ic_pi
    "opencode" -> R.drawable.ic_opencode
    "qwen" -> R.drawable.ic_qwen
    else -> null
}

// Older device catalogs have an engine and a model ID, but no provider.
internal fun agentModelMark(engine: String, model: String): Int? {
    val source = when (engine) {
        "codex" -> "openai"
        "claude" -> "anthropic"
        "agy", "gemini" -> "google"
        "kimi" -> "moonshot"
        "copilot", "cursor", "opencode", "qwen" -> engine
        else -> return null
    }
    return ModelSelection(source, model, engine = engine).brand
}

@Composable
internal fun ServiceIcon(icon: Int?, modifier: Modifier = Modifier) {
    if (icon != null) Icon(painterResource(icon), null, modifier.size(20.dp),
        tint = if (icon == R.drawable.ic_github) linear.ink else Color.Unspecified)
}

@Composable
internal fun EngineBrand(provider: String?, modifier: Modifier = Modifier) {
    val icon = when (provider) {
        "openai-codex" -> R.drawable.ic_openai
        "google" -> R.drawable.ic_google
        "github-copilot" -> R.drawable.ic_githubcopilot
        "github" -> R.drawable.ic_github
        else -> return
    }
    ServiceIcon(icon, modifier)
}
