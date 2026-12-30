package com.paico.mobile

import android.animation.ValueAnimator
import androidx.compose.animation.core.*
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.google.gson.JsonElement

data class ToolStep(val id: String, val label: String, val label_en: String, val status: String) {
    internal fun title(english: Boolean) = if (english) label_en else label
}

// Only retain the public display fields. Never forward arbitrary tool data to the row or the cache.
internal fun parseToolSteps(raw: JsonElement): List<ToolStep>? {
    if (!raw.isJsonArray || raw.asJsonArray.size() !in 1..12) return null
    val ids = mutableSetOf<String>()
    return raw.asJsonArray.mapIndexed { index, item ->
        if (!item.isJsonObject) return null
        val row = item.asJsonObject
        fun field(name: String, limit: Int) = row[name]?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isString }
            ?.asString?.takeIf { it.length <= limit && it.isNotBlank() && it.none(Char::isISOControl) }
        val id = field("id", 128)?.takeIf(ids::add) ?: return null
        val status = row.str("status")
        when (status) {
            "running" -> if (index != raw.asJsonArray.size() - 1) return null
            "succeeded", "failed", "canceled" -> Unit
            else -> return null
        }
        ToolStep(id, field("label", 16) ?: return null, field("label_en", 48) ?: return null, status)
    }
}

@Composable
internal fun ToolStepRow(steps: List<ToolStep>, active: Boolean, english: Boolean) {
    val running = active && steps.last().status == "running"
    val multiple = steps.size > 1
    var expanded by rememberSaveable { mutableStateOf(false) }
    val summary = if (running || !multiple) steps.last().title(english)
        else if (english) "${steps.size} steps" else "共 ${steps.size} 步"
    val color = linear.secondary
    val style = MaterialTheme.typography.bodySmall
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        val action = if (expanded) { if (english) "Collapse" else "收起" } else { if (english) "Expand" else "展开" }
        val toggle = if (!multiple) Modifier else Modifier.clickable(role = Role.Button, onClickLabel = action) {
            expanded = !expanded
        }.heightIn(min = 48.dp)
        Row(toggle, verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            if (running) {
                val pulse = if (ValueAnimator.areAnimatorsEnabled()) rememberInfiniteTransition(label = "tool").animateFloat(
                    .35f, 1f, infiniteRepeatable(tween(700), RepeatMode.Reverse), label = "dot") else null
                Canvas(Modifier.size(6.dp)) { drawCircle(color, alpha = pulse?.value ?: 1f) }
            }
            Text(summary, Modifier.weight(1f, fill = false), color = color, style = style,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (multiple) {
                if (expanded) LinearChevronDown() else LinearChevronRight()
            }
        }
        if (expanded && multiple) steps.forEach { step ->
            key(step.id) { Text(step.title(english), Modifier.padding(start = 12.dp), color = color, style = style) }
        }
    }
}
