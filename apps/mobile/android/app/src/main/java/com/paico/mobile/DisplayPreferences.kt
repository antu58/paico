package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlin.math.roundToInt

private val sizes = listOf(90, 100, 115, 130)

private fun AppModel.sizeLabel() = when (messageSize) {
    90 -> t("小", "Small")
    115 -> t("大", "Large")
    130 -> t("特大", "Extra large")
    else -> t("标准", "Standard")
}

private fun AppModel.themeLabel(theme: Appearance) = when (theme) {
    Appearance.system -> t("跟随系统", "System")
    Appearance.light -> t("浅色", "Light")
    Appearance.dark -> t("深色", "Dark")
}

internal fun TabletSettingsPage.preferenceTitle(model: AppModel) =
    if (this == TabletSettingsPage.Languages) model.t("语言", "Language")
    else model.t("外观与字号", "Appearance and text size")

@Composable
internal fun DisplayChoices(model: AppModel, open: (TabletSettingsPage) -> Unit) {
    val language = languageOptions(model).first { it.first == model.display.language }.second
    ProfileOption(TabletSettingsPage.Languages.preferenceTitle(model), language,
        Modifier.clickable { open(TabletSettingsPage.Languages) }) { LanguageGlyph(size = 18.dp) }
    ProfileDivider(icon = true)
    ProfileOption(TabletSettingsPage.Display.preferenceTitle(model),
        model.themeLabel(model.display.appearance) + " · " + model.sizeLabel(),
        Modifier.clickable { open(TabletSettingsPage.Display) }) { AppearanceGlyph() }
}

@Composable
internal fun PreferenceDetail(model: AppModel, page: TabletSettingsPage) {
    if (page == TabletSettingsPage.Languages) LanguageChoices(model) else AppearanceControls(model)
}

@Composable
private fun LanguageChoices(model: AppModel) {
    var query by rememberSaveable { mutableStateOf("") }
    val results = languageOptions(model).filter { (key, label) ->
        val keywords = when (key) {
            Language.system -> "跟随系统 system"
            Language.zh -> "zh Chinese 中文"
            Language.en -> "en 英语 英文"
        }
        "$label $keywords".contains(query.trim(), ignoreCase = true)
    }
    val prompt = model.t("搜索语言", "Search languages")
    LinearInput(query, { query = it }, Modifier.fillMaxWidth().testTag("language-query")
        .semantics { contentDescription = prompt }, singleLine = true, placeholder = { Text(prompt) })
    if (results.isEmpty()) Text(model.t("未找到语言", "No languages found"), Modifier.padding(15.dp), color = linear.secondary)
    results.groupBy { it.first == Language.system }.values.forEach { group ->
        Spacer(Modifier.height(14.dp))
        ProfileCard {
            group.forEachIndexed { index, (key, label) ->
                val selected = model.display.language == key
                if (index > 0) ProfileDivider()
                Row(Modifier.fillMaxWidth().heightIn(min = 48.dp)
                    .selectable(selected, role = Role.RadioButton) { if (!selected) model.changeLanguage(key) }
                    .padding(horizontal = 15.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(label, Modifier.weight(1f), style = LinearTokens.body, color = linear.ink)
                    if (selected) Text("✓", Modifier.clearAndSetSemantics {}, color = linear.link)
                }
            }
        }
    }
}

@Composable
private fun AppearanceControls(model: AppModel) {
    val t = model::t
    Column(Modifier.fillMaxWidth().background(linear.canvas, ProfileStyle.shape).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp)) {
        Text(t("今天 16:20", "Today 16:20"), Modifier.align(Alignment.CenterHorizontally), color = linear.secondary, fontSize = 12.sp)
        val lines = listOf(
            t("傍晚去哪儿散步？", "Where should we walk tonight?"),
            t("去河边吧，吹吹晚风。", "By the river, for the evening breeze."),
            t("从哪儿出发好？", "Where should we start?"),
            t("从老桥沿河走到码头，正好能看日落。", "Walk from the old bridge to the pier. We’ll catch the sunset.")
        )
        MessageTypography(model) {
            lines.forEachIndexed { index, line ->
                val user = index % 2 == 0
                val bubble = if (user) Modifier.align(Alignment.End)
                    .background(linear.userBubble, RoundedCornerShape(16.dp, 16.dp, 5.dp, 16.dp))
                    .padding(horizontal = 13.dp, vertical = 8.dp) else Modifier
                Text(line, bubble, color = linear.ink, style = if (user) LinearTokens.body else LinearTokens.replyBody)
            }
        }
    }
    Spacer(Modifier.height(16.dp))
    ProfileCard {
        FlowRow(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 8.dp),
            horizontalArrangement = Arrangement.SpaceBetween, itemVerticalAlignment = Alignment.CenterVertically) {
            Text(t("外观", "Appearance"), style = LinearTokens.body, color = linear.ink)
            Row(Modifier.background(ProfileStyle.subtle, RoundedCornerShape(12.dp)).padding(3.dp)) {
                Appearance.entries.forEach { theme ->
                    val selected = theme == model.display.appearance
                    Box(Modifier.clip(RoundedCornerShape(9.dp))
                        .then(if (selected) Modifier.background(ProfileStyle.card) else Modifier)
                        .selectable(selected, role = Role.RadioButton) { model.changeAppearance(theme) }
                        .heightIn(min = 48.dp).padding(horizontal = 10.dp), contentAlignment = Alignment.Center) {
                        Text(model.themeLabel(theme), fontSize = 14.sp, color = linear.ink)
                    }
                }
            }
        }
        ProfileDivider()
        val title = t("消息字号", "Message text size")
        val current = model.sizeLabel()
        val index = sizes.indexOf(model.messageSize).coerceAtLeast(0)
        Row(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 10.dp)) {
            Text(title, Modifier.weight(1f), style = LinearTokens.body, color = linear.ink)
            Text(current, color = linear.secondary)
        }
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            IconButton({ model.changeMessageSize(sizes[index - 1]) }, enabled = index > 0,
                modifier = Modifier.semantics { contentDescription = t("缩小字号", "Decrease text size") }) { Text("A", fontSize = 13.sp) }
            Slider(index.toFloat(), { model.changeMessageSize(sizes[it.roundToInt()]) },
                Modifier.weight(1f).testTag("message-size").semantics { contentDescription = title; stateDescription = current },
                steps = sizes.size - 2, valueRange = 0f..sizes.lastIndex.toFloat())
            IconButton({ model.changeMessageSize(sizes[index + 1]) }, enabled = index < sizes.lastIndex,
                modifier = Modifier.semantics { contentDescription = t("放大字号", "Increase text size") }) { Text("A", fontSize = 22.sp) }
        }
    }
    Text(t("字号仅影响聊天消息。", "Text size only affects chat messages."), Modifier.padding(14.dp),
        color = linear.secondary, style = MaterialTheme.typography.bodySmall)
}
