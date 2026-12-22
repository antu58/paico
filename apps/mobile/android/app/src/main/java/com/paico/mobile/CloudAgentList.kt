package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

internal data class CloudAgentRow(
    val id: String, val name: String, val mark: String?, val model: String, val effort: String?, val enabled: Boolean
)

@Composable
internal fun CloudAgentList(
    english: Boolean, rows: List<CloudAgentRow>?, defaultId: String?, failed: Boolean, busy: Boolean,
    retry: () -> Unit, edit: (String) -> Unit, apply: (List<String>, String?) -> Unit
) {
    fun t(zh: String, en: String) = if (english) en else zh
    val enabled = rows.orEmpty().filter { it.enabled }
    val ids = enabled.map { it.id }
    val current = enabled.find { it.id == defaultId }
    val others = enabled.filter { it != current }
    val unlocked = !failed && !busy
    var help by remember { mutableStateOf(false) }
    var confirm by remember(rows, defaultId, failed) { mutableStateOf(false) }
    var replacement by remember(confirm) { mutableStateOf(others.singleOrNull()) }
    Column {
        Row(Modifier.padding(start = 12.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(t("智能体", "Agents"), color = linear.secondary, fontSize = 12.sp)
            IconButton(onClick = { help = true }, modifier = Modifier.semantics {
                contentDescription = t("了解云电脑智能体", "About cloud agents")
            }) {
                Box(Modifier.size(18.dp).border(1.4.dp, linear.secondary, CircleShape), contentAlignment = Alignment.Center) {
                    Text("?", color = linear.secondary, style = MaterialTheme.typography.labelMedium)
                }
            }
            if (busy) CircularProgressIndicator(Modifier.size(18.dp), color = linear.secondary)
        }
        ProfileCard {
            if (failed) {
                TextButton(onClick = retry, enabled = !busy) { Text(t("加载失败，重试", "Could not load agents. Retry")) }
            } else if (rows == null) {
                if (!busy) CircularProgressIndicator(Modifier.padding(14.dp).size(20.dp), color = linear.secondary)
            } else if (enabled.isEmpty()) {
                Text(if (rows.isEmpty()) t("暂无可用智能体", "No agents available")
                    else t("启用一个智能体后，派派就能在云电脑上执行任务。", "Enable an agent to run tasks on the cloud computer."),
                    Modifier.padding(15.dp), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
            }
            rows.orEmpty().forEachIndexed { index, row -> key(row.id) {
                if (index > 0) ProfileDivider(icon = true)
                Row(Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 9.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Row(Modifier.weight(1f).heightIn(min = 60.dp).clickable(enabled = unlocked, role = Role.Button) { edit(row.id) }
                        .padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(9.dp)) {
                        if (row.mark == null) Box(Modifier.size(22.dp).background(ProfileStyle.subtle, CircleShape),
                            contentAlignment = Alignment.Center) { Text(row.name.take(1), fontSize = 12.sp, color = linear.ink) }
                        else EngineBrand(row.mark, Modifier.size(22.dp))
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Text(row.name, Modifier.weight(1f, fill = false), fontSize = 15.sp, fontWeight = FontWeight.SemiBold,
                                    color = linear.ink, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                if (row == current) Text(t("默认", "Default"), Modifier.padding(start = 6.dp)
                                    .background(ProfileStyle.subtle, RoundedCornerShape(6.dp)).padding(horizontal = 6.dp),
                                    color = linear.link, fontSize = 11.sp)
                            }
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Text(row.model, Modifier.weight(1f, fill = false), color = linear.secondary,
                                    fontSize = 13.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                row.effort?.let { Text(" · $it", color = linear.secondary, fontSize = 13.sp) }
                                LinearChevronRight(color = linear.secondary, size = 13.dp)
                            }
                        }
                    }
                    if (row.enabled && row != current) {
                        TextButton(onClick = { apply(ids, row.id) }, enabled = unlocked, contentPadding = PaddingValues(4.dp),
                            modifier = Modifier.testTag("cloud-default-" + row.id).heightIn(min = 48.dp)) {
                            Text(t("设为默认", "Set as default"), color = linear.link, fontSize = 13.sp)
                        }
                    }
                    LinearSwitch(row.enabled, {
                        when {
                            !row.enabled -> apply(ids + row.id, if (ids.isEmpty()) row.id else defaultId)
                            row == current -> confirm = true
                            else -> apply(ids - row.id, defaultId)
                        }
                    }, Modifier.size(48.dp).testTag("cloud-switch-" + row.id).semantics { contentDescription = row.name }, unlocked)
                }
            } }
        }
    }
    if (help) AlertDialog(onDismissRequest = { help = false },
        title = { Text(t("云电脑智能体", "Cloud computer agents")) },
        text = { Text(t("点名称调整各自的执行模型。没有指定智能体时，新任务使用默认项。这里的设置不改变派派的对话模型。",
            "Tap a name to change its execution model. New tasks use the default agent unless you specify another. Pai’s chat model stays the same.")) },
        confirmButton = { TextButton(onClick = { help = false }) { Text(t("关闭", "Close")) } })
    if (confirm && current != null) {
        val last = others.isEmpty()
        AlertDialog(onDismissRequest = { confirm = false },
            title = { Text(if (last) t("停用最后一个智能体？", "Disable the last agent?")
                else t("停用 ${current.name}？", "Disable ${current.name}?")) },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState())) {
                    when (others.size) {
                        0 -> Text(t("停用后，云电脑将无法执行新任务。你可以随时重新启用智能体。",
                            "Your cloud computer won’t be able to run new tasks. You can enable an agent at any time."))
                        1 -> Text(t("将由 ${others.first().name} 作为默认智能体，执行新的云电脑任务。",
                            "${others.first().name} will be the default for new cloud computer tasks."))
                        else -> {
                            Text(t("请选择新的默认智能体。", "Choose a new default agent."))
                            others.forEach { next ->
                                Row(Modifier.fillMaxWidth().heightIn(min = 48.dp)
                                    .selectable(next == replacement, role = Role.RadioButton) { replacement = next },
                                    verticalAlignment = Alignment.CenterVertically) {
                                    RadioButton(next == replacement, onClick = null)
                                    Text(next.name, Modifier.padding(start = 10.dp))
                                }
                            }
                        }
                    }
                }
            },
            dismissButton = { TextButton(onClick = { confirm = false }) { Text(t("取消", "Cancel")) } },
            confirmButton = {
                TextButton(enabled = unlocked && (last || replacement != null), onClick = {
                    confirm = false
                    apply(others.map { it.id }, replacement?.id)
                }) { Text(if (last) t("停用", "Disable") else t("切换并停用", "Switch and disable")) }
            })
    }
}
