package com.paico.mobile

import androidx.compose.foundation.layout.size
import androidx.compose.material3.Icon
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.unit.dp

@Composable
internal fun EngineBrand(provider: String?, modifier: Modifier = Modifier) {
    val icon = when (provider) {
        "openai-codex" -> R.drawable.ic_openai
        "google" -> R.drawable.ic_google
        "github", "github-copilot" -> R.drawable.ic_github
        else -> return
    }
    Icon(painterResource(icon), null, modifier.size(if (icon == R.drawable.ic_google) 18.dp else 20.dp),
        tint = if (icon == R.drawable.ic_google) Color.Unspecified else linear.ink)
}
