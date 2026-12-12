package com.skiff.mobile

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.DialogProperties
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.first
import java.util.Locale

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun AddSkillDialog(model: AppModel, close: () -> Unit) {
    var tab by rememberSaveable { mutableIntStateOf(0) }
    val holder = rememberSaveableStateHolder()
    LaunchedEffect(Unit) {
        snapshotFlow { model.busy }.first { !it }
        model.loadRecommendedSkills()
    }
    KeyboardDismissDialog(
        onDismissRequest = { if (!model.busy) close() },
        properties = DialogProperties(usePlatformDefaultWidth = false)
    ) {
        BoxWithConstraints(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            val wide = maxWidth >= 768.dp
            Surface(
                modifier = if (wide) Modifier.widthIn(max = 660.dp).fillMaxWidth(0.88f).heightIn(max = 700.dp).testTag("add-skill-dialog")
                else Modifier.fillMaxSize().testTag("add-skill-dialog"),
                shape = if (wide) LinearTokens.floating else RoundedCornerShape(0.dp),
                color = linear.floating,
                border = if (wide) linearFloatingBorder else null,
                shadowElevation = if (wide) 12.dp else 0.dp,
                tonalElevation = 0.dp
            ) {
                Column(Modifier.fillMaxSize().imePadding(), horizontalAlignment = Alignment.CenterHorizontally) {
                    Row(
                        Modifier.fillMaxWidth().height(52.dp).padding(horizontal = 16.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Text(model.t("添加技能", "Add skills"), Modifier.weight(1f), style = MaterialTheme.typography.titleLarge)
                        LinearIconAction(
                            glyph = "×",
                            description = model.t("关闭", "Close"),
                            onClick = close,
                            enabled = !model.busy,
                            modifier = Modifier.testTag("close-skill-dialog")
                        )
                    }
                    HorizontalDivider(color = linear.border)
                    LinearUnderlineTabs(
                        tabs = listOf(model.t("平台推荐", "Recommended"), model.t("自定义创建", "Create custom")),
                        selectedIndex = tab,
                        onSelect = { tab = it },
                        enabled = !model.busy,
                        tabTag = { "skill-tab-$it" },
                        horizontalPadding = 16.dp
                    )
                    Box(Modifier.fillMaxWidth().weight(1f)) {
                        holder.SaveableStateProvider(tab) {
                            if (tab == 0) RecommendedSkillCatalog(model)
                            else SkillEditor(model, Skill("", ""), close = close)
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun SkillRecommendations(model: AppModel) {
    LaunchedEffect(Unit) {
        if (model.recommendedSkills == null && model.recommendedError == null) {
            snapshotFlow { model.busy }.first { !it }
            if (model.recommendedSkills == null) model.loadRecommendedSkills()
        }
    }
    Column(Modifier.fillMaxSize().testTag("skill-recommendations")) {
        Text(
            model.t("平台推荐技能", "Recommended skills"),
            Modifier.padding(horizontal = 20.dp, vertical = 14.dp),
            style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold, color = linear.ink
        )
        Box(Modifier.weight(1f)) { RecommendedSkillCatalog(model, showSearch = false) }
    }
}

@Composable
private fun RecommendedSkillCatalog(model: AppModel, showSearch: Boolean = true) {
    var query by rememberSaveable { mutableStateOf("") }
    var expanded by rememberSaveable { mutableStateOf<String?>(null) }
    val catalog = model.recommendedSkills
    val filtered = catalog.orEmpty().filter { it.matches(query) }
    Column(Modifier.fillMaxSize()) {
        if (showSearch) LinearInput(
            query, { query = it },
            Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp).testTag("recommended-skill-search"),
            placeholder = { Text(model.t("搜索技能", "Search skills")) },
            singleLine = true
        )
        if (model.recommendedLoading && catalog == null) {
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(Modifier.size(24.dp), strokeWidth = 2.dp, color = LinearTokens.accent)
            }
        } else {
            model.recommendedError?.let { error ->
                Row(
                    Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text(model.errorText(error), Modifier.weight(1f), color = linear.danger, style = MaterialTheme.typography.bodySmall)
                    if (catalog == null) LinearTextButton(onClick = model::loadRecommendedSkills, enabled = !model.busy) {
                        Text(model.t("重试", "Retry"))
                    }
                }
            }
            if (filtered.isEmpty() && catalog != null) {
                EmptyState(
                    if (query.isBlank()) model.t("暂无推荐技能", "No recommended skills")
                    else model.t("未找到技能", "No matching skills"),
                    Modifier.weight(1f).testTag("recommended-skill-empty")
                )
            } else {
                LazyColumn(
                    Modifier.weight(1f).fillMaxWidth().testTag("recommended-skill-list"),
                    contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = 18.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    items(filtered, key = { it.id }) { item ->
                        val open = expanded == item.id
                        RecommendedSkillCard(model, item, open, onPreview = {
                            expanded = if (open) null else item.id
                            if (!open && item.content == null) model.loadRecommendedSkill(item.id)
                        })
                    }
                }
            }
        }
    }
}

@Composable
private fun RecommendedSkillCard(model: AppModel, skill: RecommendedSkill, expanded: Boolean, onPreview: () -> Unit) {
    Surface(
        Modifier.fillMaxWidth().testTag("recommended-skill-${skill.id}"),
        shape = LinearTokens.lg, border = linearBorder, color = linear.panel, tonalElevation = 0.dp
    ) {
        Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(7.dp)) {
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(12.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text(
                    skill.name, Modifier.weight(1f).clickable(enabled = !model.busy, onClick = onPreview),
                    style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold), color = linear.ink
                )
                Box(Modifier.heightIn(min = 36.dp).widthIn(min = 60.dp), contentAlignment = Alignment.CenterEnd) {
                    when {
                        model.recommendedInstalling == skill.id -> CircularProgressIndicator(Modifier.size(20.dp).testTag("installing-${skill.id}"), strokeWidth = 2.dp, color = LinearTokens.accent)
                        skill.installed -> Box(Modifier.testTag("installed-${skill.id}")) {
                            LinearStatus(model.t("已添加", "Added"), color = linear.success)
                        }
                        else -> LinearSecondaryButton(
                            onClick = { model.installRecommendedSkill(skill.id) },
                            enabled = !model.busy,
                            modifier = Modifier.height(34.dp).testTag("install-${skill.id}"),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp)
                        ) { Text(model.t("添加", "Add"), style = MaterialTheme.typography.labelMedium) }
                    }
                }
            }
            SkillTags(skill.tags)
            if (skill.description.isNotBlank()) Text(
                skill.description, style = MaterialTheme.typography.bodySmall,
                color = linear.secondary, maxLines = if (expanded) Int.MAX_VALUE else 3, overflow = TextOverflow.Ellipsis
            )
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                LinearStatus(model.t("${skill.referenceCount} 个参考文件", "${skill.referenceCount} reference file" + if (skill.referenceCount == 1) "" else "s"))
                LinearTextButton(
                    onClick = onPreview, enabled = !model.busy,
                    modifier = Modifier.testTag("preview-${skill.id}"),
                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp)
                ) { Text(if (expanded) model.t("收起", "Collapse") else model.t("预览", "Preview"), style = MaterialTheme.typography.labelMedium) }
            }
            if (expanded) {
                HorizontalDivider(color = linear.border)
                when {
                    model.recommendedDetailLoading == skill.id -> CircularProgressIndicator(Modifier.size(22.dp).align(Alignment.CenterHorizontally), strokeWidth = 2.dp, color = LinearTokens.accent)
                    skill.content == null -> LinearTextButton(onClick = { model.loadRecommendedSkill(skill.id) }, enabled = !model.busy) {
                        Text(model.t("重新加载正文", "Reload content"))
                    }
                    else -> {
                        Text(model.t("正文", "Content"), style = MaterialTheme.typography.labelLarge, fontWeight = FontWeight.SemiBold)
                        Box(Modifier.fillMaxWidth().testTag("recommended-content-${skill.id}")) { SharedMarkdown(skill.content, readingMode = true) }
                        if (skill.references.isNotEmpty()) SkillReferenceList(model, skill.references)
                    }
                }
            }
        }
    }
}

private val skillTagHues = listOf(
    Color(0xFF7760A1) to Color(0xFFC2AFE5), // purple
    Color(0xFF356B91) to Color(0xFF99C3E4), // blue
    Color(0xFF376D64) to Color(0xFF9ACABD), // teal
    Color(0xFF537336) to Color(0xFFB6D09D), // green
    Color(0xFF895E36) to Color(0xFFE0BE93), // ochre
    Color(0xFF935B70) to Color(0xFFE3ACC1), // rose
    Color(0xFF5C6474) to Color(0xFFB7C1D1)  // slate
)

private fun skillTagHue(tag: String): Pair<Color, Color> = skillTagHues[when (tag.lowercase(Locale.ROOT)) {
    "设计", "design" -> 0
    "ui", "界面" -> 1
    "文档", "okf", "documentation", "docs" -> 2
    "开发", "development", "developer" -> 3
    "测试", "qa", "testing" -> 4
    "自动化", "automation" -> 3
    "审计", "审查", "业务", "流程", "audit", "workflow" -> 5
    "通用", "general" -> 6
    else -> Math.floorMod(tag.lowercase(Locale.ROOT).hashCode(), skillTagHues.size)
}]

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun SkillTags(tags: List<String>) {
    if (tags.isEmpty()) return
    val dark = linear.canvas.luminance() < 0.5f
    FlowRow(
        Modifier.fillMaxWidth().testTag("skill-tags"),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp)
    ) {
        tags.forEach { tag ->
            val (light, night) = skillTagHue(tag)
            val ink = if (dark) night else light
            Surface(
                shape = LinearTokens.xs,
                color = ink.copy(alpha = if (dark) 0.14f else 0.08f),
                border = BorderStroke(1.dp, ink.copy(alpha = if (dark) 0.28f else 0.22f)),
                contentColor = ink,
                tonalElevation = 0.dp
            ) {
                Text(tag, Modifier.padding(horizontal = 7.dp, vertical = 2.dp), style = MaterialTheme.typography.labelSmall)
            }
        }
    }
}

@Composable
internal fun SkillReferenceList(model: AppModel, references: List<SkillReference>, skillId: String? = null) {
    var opened by remember(skillId) { mutableStateOf<SkillReference?>(null) }
    Column(Modifier.fillMaxWidth().testTag("skill-references"), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(model.t("参考文件", "Reference files"), style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
        if (skillId == null) references.forEach { reference ->
            Text(reference.path, color = linear.secondary, style = MaterialTheme.typography.bodySmall)
        } else Surface(shape = LinearTokens.md, color = linear.panel, border = linearBorder, tonalElevation = 0.dp) {
            Column {
                references.forEachIndexed { index, reference ->
                    if (index > 0) HorizontalDivider(color = linear.border)
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 44.dp).clickable { opened = reference }
                            .testTag("skill-reference-${reference.path}").padding(horizontal = 12.dp, vertical = 9.dp),
                        horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically
                    ) {
                        Text(reference.path, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = linear.ink)
                        LinearChevronRight(color = linear.secondary, size = 14.dp)
                    }
                }
            }
        }
    }
    if (skillId != null) opened?.let { reference ->
        SkillReferenceDialog(model, skillId, reference) { opened = null }
    }
}

@Composable
private fun SkillReferenceDialog(model: AppModel, skillId: String, reference: SkillReference, close: () -> Unit) {
    var content by remember(skillId, reference) { mutableStateOf<SkillReferenceContent?>(null) }
    var failure by remember(skillId, reference) { mutableStateOf<Throwable?>(null) }
    var attempt by remember(skillId, reference) { mutableIntStateOf(0) }
    LaunchedEffect(skillId, reference, attempt) {
        failure = null
        try { content = model.skillReferenceContent(skillId, reference.path) }
        catch (e: CancellationException) { throw e }
        catch (e: Exception) { failure = e }
    }
    LinearDialog(
        onDismissRequest = close,
        title = { Text(reference.path.substringAfterLast('/')) },
        text = {
            Box(Modifier.fillMaxWidth().heightIn(min = 80.dp, max = 480.dp).testTag("skill-reference-content")) {
                when {
                    failure != null -> Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(model.errorText(requireNotNull(failure)), color = linear.danger, style = MaterialTheme.typography.bodySmall)
                        LinearTextButton(onClick = { attempt++ }) { Text(model.t("重试", "Retry")) }
                    }
                    content == null -> CircularProgressIndicator(Modifier.size(24.dp).align(Alignment.Center), strokeWidth = 2.dp, color = LinearTokens.accent)
                    else -> Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState())) {
                        val item = requireNotNull(content)
                        when {
                            item.binary -> Text(model.t("该文件无法预览", "This file cannot be previewed"), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                            item.content.isEmpty() -> Text(model.t("空文件", "Empty file"), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                            reference.path.endsWith(".md", ignoreCase = true) -> SharedMarkdown(item.content, readingMode = true)
                            else -> SelectionContainer { Text(item.content, style = LinearTokens.mono) }
                        }
                    }
                }
            }
        },
        confirmButton = { LinearTextButton(onClick = close) { Text(model.t("关闭", "Close")) } },
        dismissButton = {}
    )
}
