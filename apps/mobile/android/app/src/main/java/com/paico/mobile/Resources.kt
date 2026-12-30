package com.paico.mobile

import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.drawBehind
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

internal fun resourceListWidth(available: Dp) = (available - 320.dp).coerceIn(208.dp, WorkspaceListWidth)

@Composable
internal fun Split(
    model: AppModel, wide: Boolean, selected: Boolean, clear: () -> Unit,
    list: @Composable () -> Unit, detail: @Composable () -> Unit,
    detailTitle: String?, page: Page, actions: @Composable RowScope.() -> Unit = {},
    emptyDetail: (@Composable () -> Unit)? = null,
    listTitle: (@Composable () -> Unit)? = null
) {
    val fullDetail = !wide && selected
    val extension = !LocalWide.current && page !in primaryPages
    ReportDetailVisibility(fullDetail || extension)
    BackHandler(fullDetail, onBack = clear)
    val background = if (!wide && !selected && page == Page.Nodes) ProfileStyle.canvas else linear.canvas
    Column(Modifier.fillMaxSize().background(background)) {
        if (!wide && !fullDetail && listTitle != null) LinearTopBar(
            title = listTitle,
            navigationIcon = {
                LinearIconAction("‹", model.t("返回", "Back")) {
                    model.page = if (page == Page.Schedules) Page.Tasks else Page.Me
                }
            },
            actions = actions
        ) else if (!wide && (!fullDetail || detailTitle != null)) PageTopBar(
            model, if (fullDetail) detailTitle.orEmpty() else pageTitle(model, page),
            back = when { fullDetail -> clear; extension -> ({ model.page = Page.Me }); else -> null },
            containerColor = background,
            actions = actions
        )
        var collapsed by rememberSaveable(page) { mutableStateOf(false) }
        val listState = rememberSaveableStateHolder()
        // Removing the list saves its scroll position without detaching the detail or covering its actions.
        BoxWithConstraints(Modifier.weight(1f).fillMaxWidth()) {
            val listWidth = resourceListWidth(maxWidth)
            Row(Modifier.fillMaxSize()) {
                if (wide && collapsed) {
                    Box(Modifier.width(56.dp).padding(top = 10.dp).height(56.dp), contentAlignment = Alignment.Center) {
                        PanelToggle(model, false, page = page) { collapsed = false }
                    }
                } else if (wide) {
                    Column(Modifier.width(listWidth).testTag("resource-list").workspaceList()) {
                        LinearTopBar(
                            title = listTitle ?: { Text(pageTitle(model, page), fontSize = 17.sp, fontWeight = FontWeight.Bold,
                                maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            expandedHeight = 56.dp, containerColor = Color.Transparent,
                            navigationIcon = { PanelToggle(model, true, page = page) { collapsed = true } },
                            actions = actions
                        )
                        Box(Modifier.weight(1f).fillMaxWidth()) { listState.SaveableStateProvider(page.name, list) }
                    }
                } else if (!selected) {
                    Box(Modifier.fillMaxSize()) { listState.SaveableStateProvider(page.name, list) }
                }
                if (selected || wide) Box(Modifier.weight(1f).fillMaxHeight().testTag("resource-detail-pane")) {
                    if (selected) detail()
                    else if (emptyDetail != null) emptyDetail()
                    else RiverEmpty(model, River.Lookout, model.t("选择一项", "Select an item"), Modifier.testTag("resource-detail-empty"))
                }
            }
        }
    }
}

@Composable
private fun ScrollPage(padding: PaddingValues = PaddingValues(16.dp), content: @Composable ColumnScope.() -> Unit) {
    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(padding),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(12.dp), content = content
    )
}

@Composable
private fun SidebarListRow(
    title: String, subtitle: String, selected: Boolean, open: () -> Unit,
    wide: Boolean, modifier: Modifier = Modifier
) {
    Column(
        modifier.fillMaxWidth().sidebarRow(wide, selected)
            .clickable(onClick = open)
            .padding(horizontal = 10.dp, vertical = if (wide) 9.dp else 11.dp),
        verticalArrangement = Arrangement.spacedBy(2.dp)
    ) {
        Text(
            title,
            style = MaterialTheme.typography.bodyMedium.copy(fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium),
            color = if (wide && !selected) linear.muted else linear.ink,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis
        )
        if (subtitle.isNotBlank()) {
            Text(
                subtitle,
                style = MaterialTheme.typography.labelSmall,
                color = linear.secondary,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
        }
    }
}

@Composable
fun SkillScreen(model: AppModel, wide: Boolean) {
    var selected by rememberSaveable { mutableStateOf("") }
    var editing by rememberSaveable(selected) { mutableStateOf(false) }
    var adding by rememberSaveable { mutableStateOf(false) }
    var removal by remember { mutableStateOf<Skill?>(null) }
    val skills = model.workspace.userSkills
    val skill = skills.find { it.id == selected }
    val clear = { if (editing) { if (!model.busy) editing = false } else selected = "" }
    Split(model, wide, skill != null, clear, {
        if (skills.isEmpty()) {
            if (wide || adding) RiverEmpty(model, River.Summit, model.t("暂无技能", "No skills"), Modifier.testTag("resource-empty-skill"))
            else Column(Modifier.fillMaxSize()) {
                val emptyCatalog = model.recommendedSkills?.isEmpty() == true
                RiverEmpty(model, River.Summit, model.t("暂无技能", "No skills"),
                    Modifier.testTag("resource-empty-skill").then(if (emptyCatalog) Modifier.weight(1f) else Modifier.height(220.dp)))
                Box(Modifier.weight(1f)) { SkillRecommendations(model) }
            }
        } else {
            Column(
                Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 8.dp, vertical = 6.dp),
                verticalArrangement = Arrangement.spacedBy(2.dp)
            ) {
                skills.forEach { s ->
                    SidebarListRow(
                        s.name, s.description, s.id == selected, { selected = s.id }, wide,
                        modifier = Modifier.testTag("personal-skill-${s.id}")
                    )
                }
            }
        }
    }, {
        skill?.let { s ->
            key(s.id) {
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.TopCenter) {
                    Column(Modifier.widthIn(max = 750.dp).fillMaxSize()) {
                        if (editing) {
                            if (wide) Text(
                                s.name, Modifier.padding(horizontal = 24.dp, vertical = 14.dp),
                                style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.SemiBold
                            )
                            SkillEditor(model, s) { editing = false }
                        } else SkillDetail(model, s, wide, { editing = true }, { removal = s })
                    }
                }
            }
        }
    }, detailTitle = skill?.name.orEmpty(), page = Page.Skills, actions = {
        if (skill == null || wide) LinearIconAction("+", model.t("添加技能", "Add Skills")) { adding = true }
        else if (!editing) SkillMoreMenu(model, skill.id, { editing = true }, { removal = skill })
    }, emptyDetail = { if (!adding) SkillRecommendations(model) })
    if (adding) AddSkillDialog(model) { adding = false }
    removal?.let { s ->
        Confirm(
            model, model.t("删除技能？", "Delete Skill?"),
            model.t("若有派派正在使用此技能，需先确认解除关联。", "Pais using this Skill must be detached before deletion."),
            { removal = null }, { model.requestSkillDelete(s.id) }
        )
    }
}

@Composable
private fun SkillMoreMenu(model: AppModel, id: String, edit: () -> Unit, delete: () -> Unit) {
    var expanded by remember(id) { mutableStateOf(false) }
    Box {
        LinearIconAction(
            glyph = "⋯",
            description = model.t("更多操作", "More actions"),
            onClick = { expanded = true },
            enabled = !model.busy,
            modifier = Modifier.testTag("skill-more-menu")
        )
        LinearDropdownMenu(expanded, onDismissRequest = { expanded = false }) {
            LinearDropdownItem(
                text = model.t("编辑", "Edit"), enabled = !model.busy,
                modifier = Modifier.testTag("edit-skill"),
                onClick = { expanded = false; edit() }
            )
            HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
            LinearDropdownItem(
                text = model.t("删除", "Delete"), enabled = !model.busy, danger = true,
                modifier = Modifier.testTag("delete-skill"),
                onClick = { expanded = false; delete() }
            )
        }
    }
}

@Composable
private fun SkillDetail(model: AppModel, skill: Skill, wide: Boolean, edit: () -> Unit, delete: () -> Unit) {
    val hasSource = skill.source_ref.startsWith("https://") && safeMarkdownUrl(skill.source_ref) != null
    val hasIntro = wide || skill.tags.isNotEmpty() || skill.description.isNotBlank() || hasSource
    val hasBody = skill.content.isNotBlank()
    Column(
        Modifier.fillMaxSize().testTag("skill-detail").verticalScroll(rememberScrollState())
            .padding(
                start = if (wide) 32.dp else 18.dp,
                end = if (wide) 32.dp else 18.dp,
                top = if (wide) 24.dp else 14.dp,
                bottom = 32.dp
            ),
        verticalArrangement = Arrangement.spacedBy(18.dp)
    ) {
        if (wide || skill.tags.isNotEmpty()) Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (wide) Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(
                    skill.name, Modifier.weight(1f),
                    style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.SemiBold, color = linear.ink
                )
                SkillMoreMenu(model, skill.id, edit, delete)
            }
            SkillTags(skill.tags)
        }
        if (skill.description.isNotBlank()) Text(
            skill.description, color = linear.secondary,
            style = MaterialTheme.typography.bodyMedium
        )
        if (hasSource) {
            val uriHandler = LocalUriHandler.current
            LinearTextButton(
                onClick = {
                    runCatching { uriHandler.openUri(skill.source_ref) }.onFailure {
                        model.showOperationToast("无法打开来源", "Unable to open source", error = true)
                    }
                },
                colors = ButtonDefaults.textButtonColors(contentColor = linear.link),
                contentPadding = PaddingValues(horizontal = 0.dp, vertical = 4.dp)
            ) { Text(model.t("打开来源 ↗", "Open source ↗")) }
        }
        if (hasBody) {
            if (hasIntro) HorizontalDivider(color = linear.border)
            Box(Modifier.fillMaxWidth().testTag("skill-markdown")) { SharedMarkdown(model, skill.content, readingMode = true) }
        }
        if (skill.references.isNotEmpty()) {
            if (hasIntro || hasBody) HorizontalDivider(color = linear.border)
            SkillReferenceList(model, skill.references, skill.id)
        }
        if (hasIntro || hasBody || skill.references.isNotEmpty()) HorizontalDivider(color = linear.border)
        Column(Modifier.fillMaxWidth().testTag("skill-members"), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(model.t("使用派派", "Pais"), style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
            val members = model.workspace.bots.filter { skill.id in it.skills }
            if (members.isEmpty()) Text(
                model.t("暂无使用派派", "No Pais using this skill"),
                style = MaterialTheme.typography.bodySmall, color = linear.secondary
            )
            else members.forEach { member ->
                Text(model.memberName(member), style = MaterialTheme.typography.bodyMedium, color = linear.ink)
            }
        }
    }
}

@Composable
internal fun SkillEditor(model: AppModel, initial: Skill, close: () -> Unit) {
    var name by rememberSaveable { mutableStateOf(initial.name) }
    var description by rememberSaveable { mutableStateOf(initial.description) }
    var source by rememberSaveable { mutableStateOf(initial.source_ref.takeIf { it.startsWith("https://") }.orEmpty()) }
    var body by rememberSaveable { mutableStateOf(initial.content) }
    var fromLink by rememberSaveable { mutableStateOf(initial.source_ref.startsWith("https://")) }
    var scope by rememberSaveable { mutableStateOf(initial.scope) }
    var tags by rememberSaveable { mutableStateOf(initial.tags.joinToString(", ")) }
    var importError by rememberSaveable { mutableStateOf(false) }
    val context = LocalContext.current
    val coroutine = rememberCoroutineScope()
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null) coroutine.launch {
            val result = withContext(Dispatchers.IO) {
                runCatching {
                    context.contentResolver.openInputStream(uri)!!.use { stream ->
                        val bytes = stream.readNBytes(1_048_577)
                        require(bytes.size <= 1_048_576 && bytes.isNotEmpty() && 0.toByte() !in bytes)
                        String(bytes, Charsets.UTF_8)
                    }
                }
            }
            result.onSuccess { body = it; fromLink = false; importError = false }.onFailure { importError = true }
        }
    }
    val valid = name.isNotBlank() && if (fromLink) source.trim().startsWith("https://") else body.isNotBlank()
    val save = {
        model.saveSkill(
            initial.copy(
                name = name.trim(), description = description,
                source_ref = if (fromLink) source.trim() else initial.source_ref.takeIf { it.startsWith("recommended:") }.orEmpty(),
                content = body, scope = scope, tags = parseSkillTags(tags)
            )
        )
    }
    val fields: @Composable ColumnScope.() -> Unit = {
        Field(name, { name = it }, model.t("名称", "Name"))
        Field(description, { description = it }, model.t("描述", "Description"), 2)
        LinearInput(
            tags, { tags = it }, Modifier.fillMaxWidth().testTag("skill-tags-input"),
            label = { Text(model.t("标签（中英文逗号分隔）", "Tags (English or Chinese commas)")) },
            placeholder = { Text(model.t("设计，UI，通用", "Design, UI, General")) }, minLines = 1, maxLines = 3
        )
        Choice(
            model.t("适用范围", "Scope"), scope,
            listOf(
                "both" to model.t("派派与智能体", "Pais and agents"),
                "bot" to model.t("派派", "Pais"),
                "worker" to model.t("智能体", "Agents")
            ),
            { scope = it }
        )
        Choice(
            model.t("导入方式", "Import method"), fromLink,
            listOf(false to model.t("手动 / 文件", "Manual / file"), true to model.t("链接", "Link")),
            { fromLink = it }
        )
        if (fromLink) Field(source, { source = it }, model.t("链接地址", "Link URL"), keyboard = androidx.compose.ui.text.input.KeyboardType.Uri)
        else {
            LinearSecondaryButton(onClick = { picker.launch(arrayOf("text/*", "application/octet-stream")) }) {
                Text(model.t("选择文件", "Choose file"))
            }
            if (importError) Text(
                model.t("文件无法读取或超出 1 MiB。", "Unable to read file or it exceeds 1 MiB."),
                color = linear.danger, style = MaterialTheme.typography.bodySmall
            )
            Field(body, { body = it }, model.t("技能正文", "Skill content"), 5)
        }
    }
    val creating = initial.id.isBlank()
    var submitted by remember { mutableStateOf<Long?>(null) }
    var failure by remember { mutableStateOf<Throwable?>(null) }
    val completion = model.completionFor(submitted)
    LaunchedEffect(submitted, completion) {
        if (submitted != null && completion != null && completion.id == submitted) {
            submitted = null
            if (completion.failure == null) close() else {
                failure = completion.failure
                if (model.error === completion.failure) model.clearError()
            }
        }
    }
    Column(Modifier.fillMaxSize().imePadding().testTag(if (creating) "custom-skill-form" else "edit-skill-form")) {
        Column(
            Modifier.weight(1f).fillMaxWidth().verticalScroll(rememberScrollState()).padding(18.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
            content = {
                failure?.let { Text(model.errorText(it), color = linear.danger, style = MaterialTheme.typography.bodySmall) }
                fields()
            }
        )
        HorizontalDivider(color = linear.border)
        Row(Modifier.fillMaxWidth().padding(horizontal = 18.dp, vertical = 12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End)) {
            if (!creating) LinearTextButton(
                onClick = close, enabled = submitted == null,
                modifier = Modifier.testTag("cancel-skill-edit")
            ) { Text(model.t("取消", "Cancel")) }
            LinearPrimaryButton(
                onClick = {
                    if (submitted == null && !model.busy) {
                        failure = null
                        val prior = model.actionId
                        save()
                        if (model.actionId != prior) submitted = model.actionId
                    }
                },
                modifier = Modifier.testTag(if (creating) "create-custom-skill" else "save-skill-edit"),
                enabled = valid && !model.busy && submitted == null
            ) {
                Text(if (submitted != null) model.t("提交中…", "Submitting…") else if (creating) model.t("创建", "Create") else model.t("保存", "Save"))
            }
        }
    }
}

internal enum class DeviceActivity { Running, Standby, Offline, Paused }

internal fun Node.deviceActivity(workers: List<Worker>) = when {
    workPaused -> DeviceActivity.Paused
    !online -> DeviceActivity.Offline
    workers.any { it.node_id == node_id && it.active } -> DeviceActivity.Running
    else -> DeviceActivity.Standby
}

@Composable
internal fun NodeListCard(
    model: AppModel, node: Node, selected: Boolean, wide: Boolean,
    onAction: (NodeDetailAction) -> Unit, open: () -> Unit
) {
    val activity = if (node.isCloud && model.hosts?.sync?.baseline?.nodes?.get(node.node_id)?.workerEnabled == false)
        DeviceActivity.Paused else node.deviceActivity(model.workspace.workers)
    val running = !node.isCloud && activity == DeviceActivity.Running
    val (status, dot) = when (activity) {
        DeviceActivity.Running -> model.t("正在执行", "Running") to linear.running
        DeviceActivity.Standby -> model.t("待命", "Standby") to ProfileStyle.verified
        DeviceActivity.Paused -> model.t("已暂停使用", "Paused") to linear.weak
        DeviceActivity.Offline -> model.t("离线", "Offline") to linear.weak
    }
    Row(
        Modifier.fillMaxWidth().then(if (wide) Modifier.sidebarRow(true, selected)
            else Modifier.clip(LinearTokens.xl).background(ProfileStyle.card)),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Row(
            Modifier.weight(1f).testTag("node-row-" + node.node_id).clickable(onClick = open)
                .alpha(if (node.isCloud || node.online) 1f else .62f)
                .padding(start = if (wide) 10.dp else 14.dp, top = if (wide) 8.dp else 12.dp, bottom = if (wide) 8.dp else 12.dp),
            horizontalArrangement = Arrangement.spacedBy(if (wide) 9.dp else 12.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            Box(Modifier.size(if (wide) 28.dp else 36.dp)
                .background(if (running) linear.running.copy(alpha = .12f) else linear.secondary.copy(alpha = .1f),
                    RoundedCornerShape(if (wide) 8.dp else 10.dp)), contentAlignment = Alignment.Center) {
                NodeTypeIcon(node, Modifier.size(if (wide) 17.dp else 21.dp), if (running) linear.running else linear.secondary)
            }
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(model.nodeDisplayName(node), fontWeight = if (wide && selected) FontWeight.Bold else FontWeight.SemiBold,
                        style = if (wide) MaterialTheme.typography.bodyMedium else MaterialTheme.typography.bodyLarge,
                        color = if (wide && !selected) linear.muted else linear.ink, maxLines = 1, overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false).testTag("node-name-" + node.node_id))
                    if (!node.isCloud && model.nodeOperations?.localNode == node.node_id) {
                        Text(model.t("本机", "This device"), color = linear.railActiveFg,
                            style = MaterialTheme.typography.labelSmall, maxLines = 1,
                            modifier = Modifier.background(linear.railActiveFg.copy(alpha = .1f), RoundedCornerShape(5.dp))
                                .padding(horizontal = 5.dp, vertical = 1.dp))
                    }
                }
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Box(Modifier.size(7.dp).drawBehind {
                        if (running) drawCircle(dot.copy(alpha = .12f), size.width * .86f)
                    }.background(dot, CircleShape).testTag("node-status-" + node.node_id))
                    Text(status, color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                }
            }
        }
        if (!node.isCloud) NodeMoreMenu(model, node, model.nodeOperations, Modifier.padding(end = if (wide) 0.dp else 4.dp),
            quick = true, onAction = onAction)
    }
}

@Composable
internal fun NodeListAction(label: String, icon: @Composable () -> Unit, open: () -> Unit) {
    val wide = LocalWide.current
    Row(Modifier.fillMaxWidth().clip(if (wide) LinearTokens.md else ProfileStyle.shape)
        .background(if (wide) Color.Transparent else ProfileStyle.card)
        .clickable(role = androidx.compose.ui.semantics.Role.Button, onClick = open)
        .heightIn(min = if (wide) 48.dp else 56.dp).padding(horizontal = if (wide) 10.dp else 14.dp, vertical = 8.dp),
        horizontalArrangement = Arrangement.spacedBy(if (wide) 9.dp else 12.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.size(if (wide) 28.dp else 36.dp), contentAlignment = Alignment.Center) { icon() }
        Text(label, Modifier.weight(1f), style = if (wide) MaterialTheme.typography.bodyMedium else MaterialTheme.typography.bodyLarge,
            color = linear.ink, fontWeight = FontWeight.Medium)
        LinearChevronRight()
    }
}

@Composable
private fun PhysicalDevicesEmptyState(model: AppModel, action: @Composable () -> Unit = {}) {
    Box(Modifier.fillMaxSize().testTag("node-list-empty")) {
        val title = model.workspaceEmptyTitle(model.t("暂无设备", "No devices yet"))
        RiverEmpty(model, River.Crossing, title, Modifier.testTag("node-empty-content"), action = action)
    }
}

@Composable
internal fun DeviceGroup(
    padding: PaddingValues = PaddingValues(14.dp), spacing: Dp = 8.dp,
    content: @Composable ColumnScope.() -> Unit
) {
    Column(Modifier.fillMaxWidth().clip(LinearTokens.lg).background(linear.panel).padding(padding),
        verticalArrangement = Arrangement.spacedBy(spacing), content = content)
}

@Composable
internal fun DeviceSection(content: @Composable ColumnScope.() -> Unit) {
    DeviceGroup(PaddingValues(start = 14.dp), 0.dp, content)
}

@Composable
internal fun DeviceEmptyRow(label: String, modifier: Modifier = Modifier) {
    HorizontalDivider(Modifier.padding(end = 14.dp), color = linear.hairline)
    Box(modifier.fillMaxWidth().heightIn(min = 48.dp).padding(end = 14.dp, top = 8.dp, bottom = 8.dp),
        contentAlignment = Alignment.CenterStart) {
        Text(label, style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
    }
}

@Composable
internal fun DeviceHelpHeading(
    model: AppModel, node: Node, title: String, label: String, question: String, message: String,
    action: @Composable () -> Unit = {}
) {
    var open by remember(node.node_id) { mutableStateOf(false) }
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically) {
            Text(title, Modifier.weight(1f, fill = false),
                style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold),
                color = linear.ink)
            IconButton(onClick = { open = true }) {
                Box(Modifier.size(18.dp).border(1.4.dp, linear.secondary, CircleShape)
                    .clearAndSetSemantics { contentDescription = label }, contentAlignment = Alignment.Center) {
                    Text("?", style = MaterialTheme.typography.labelMedium, color = linear.secondary)
                }
            }
        }
        action()
    }
    if (open) AlertDialog(
        onDismissRequest = { open = false },
        title = { Text(question) },
        text = { Text(message) },
        confirmButton = { TextButton(onClick = { open = false }) { Text(model.t("关闭", "Close")) } }
    )
}

internal val LocalDeviceUse = staticCompositionLocalOf<MutableState<(() -> Unit)?>?> { null }

@Composable
fun NodeScreen(model: AppModel, wide: Boolean) {
    val client = model.hosts
    var adding by remember(client) { mutableStateOf(false) }
    if (adding && client != null) {
        HostAccessGuide(model.display.english(), client.sync, client.refreshing, client.failed, model::refreshHosts,
            client.extensions, guided = false) {
            client.sync.cancelAcquisition()
            adding = false
        }
    }
    if (model.foreground && !model.preview) {
        LaunchedEffect(model) { model.onDeviceListEntry() }
    }
    val selection: MutableState<String> = client?.selectedNode ?: rememberSaveable { mutableStateOf("") }
    var selected by selection
    var operation by remember { mutableStateOf<Pair<Node, NodeAction>?>(null) }
    var fileTarget by rememberSaveable { mutableStateOf<Pair<String, String>?>(null) }
    fun current(target: Node) = model.workspace.nodes.find { it.node_id == target.node_id && it.created_at == target.created_at }
    var manageAgents by remember { mutableStateOf(false) }
    var agentEditor by remember { mutableStateOf<NodeAgent?>(null) }
    var removeAgent by remember { mutableStateOf<NodeAgent?>(null) }
    var removeNode by remember { mutableStateOf<Node?>(null) }
    var renameNode by remember { mutableStateOf<Node?>(null) }
    var stunDialog by remember { mutableStateOf(false) }
    val ops = model.nodeOperations
    val attached = client?.sync?.baseline?.nodes.orEmpty()
    fun visible(n: Node) = n.isPhysical || attached[n.node_id]?.attached == true
    val node = model.workspace.nodes.find { it.node_id == selected && visible(it) }
    val owner = model.workspace.account?.let { it.subject to it.user_id }
    var updateOpen by remember(node?.node_id, node?.created_at, owner) { mutableStateOf(false) }
    var resetCardsAgent by remember(node?.node_id, node?.created_at, owner) { mutableStateOf<NodeAgent?>(null) }
    val filePicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        val target = model.workspace.nodes.find { (it.node_id to it.created_at) == fileTarget }
        fileTarget = null
        if (uri != null && target != null && ops != null) {
            if (ops.demo) model.showOperationToast("预览模式不会发送文件", "Files are not sent in preview")
            else if (target.canTransfer) ops.send(target.node_id, uri)
            else ops.targetUnavailable(target.node_id)
        }
    }
    fun chooseTree(uri: android.net.Uri?) {
        if (ops?.chooseTree(uri) == false) model.showOperationToast("无法使用所选目录", "Cannot use this folder", error = true)
    }
    val treePicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocumentTree()) { uri ->
        if (uri != null) chooseTree(uri)
    }
    fun selectAction(target: Node, action: NodeDetailAction) {
        client?.sync?.cancelAcquisition()
        when (action) {
            NodeDetailAction.ToggleUse -> model.changeDeviceWork(target, target.workPaused)
            NodeDetailAction.Update -> updateOpen = true
            NodeDetailAction.SendFile -> {
                fileTarget = target.node_id to target.created_at
                filePicker.launch(arrayOf("*/*"))
            }
            NodeDetailAction.ReceiveFolder -> treePicker.launch(ops?.tree?.let(android.net.Uri::parse))
            NodeDetailAction.ResetReceiveFolder -> chooseTree(null)
            NodeDetailAction.ConnectionSettings -> stunDialog = true
            NodeDetailAction.Terminal -> operation = target to NodeAction.Terminal
            NodeDetailAction.Desktop -> operation = target to NodeAction.Desktop
            NodeDetailAction.Rename -> renameNode = target
            NodeDetailAction.Delete -> removeNode = target
        }
    }
    val host = attached[node?.node_id]
    val cloudUse = remember(client, node?.node_id, node?.created_at) { mutableStateOf<(() -> Unit)?>(null) }
    val authorized = node != null && model.authorized(node)
    val displayed = node != null && model.displaysOwned(node)
    val canConfigure = client == null || host?.online == true && host.capabilities.configureAgents
    val canManageCli = client == null || canConfigure && host?.capabilities?.manageCli == true
    LaunchedEffect(client, node?.node_id, node?.created_at, host?.owned, host?.online) {
        if (client != null && host?.selfUpdate != true) updateOpen = false
        if (node?.node_id != selected) selected = ""
        operation = null; manageAgents = false; agentEditor = null; removeAgent = null; removeNode = null; renameNode = null; stunDialog = false
    }
    val action = operation
    val actionTarget = action?.first?.let(::current)
    if (action != null && actionTarget != null && ops != null) {
        ReportDetailVisibility(true)
        BackHandler { operation = null }
        NodeActionScreen(model, ops, actionTarget, action.second, wide) { operation = null }
        return
    }
    val canLogin = canManageCli && node?.canTerminal == true && (client == null || host?.owned == true)
    var login by remember(owner, ops, node?.node_id, node?.created_at) { mutableStateOf<String?>(null) }
    fun openLogin(engine: String) {
        if (canLogin && authorized) {
            manageAgents = false
            login = engine
        }
    }
    if (node != null && ops != null) login?.let { engine ->
        val revoked = node.owned != true || client != null && host?.owned != true
        if (revoked || node.online && !canLogin && node.agent_probes.none { it.engine == engine && it.ready }) {
            LaunchedEffect(engine) { login = null }
        } else ManagedLoginDialog(model, ops.remote, node, engine) { login = null }
    }
    Split(model, wide, node != null, { client?.sync?.cancelAcquisition(); selected = "" }, {
        val english = model.display.english()
        val nodes = remember(model.workspace.nodes, english, attached) {
            val order = java.text.Collator.getInstance(if (english) java.util.Locale.ENGLISH else java.util.Locale.CHINESE)
            fun label(node: Node) = model.nodeDisplayName(node)
            model.workspace.nodes.filter(::visible).sortedWith(compareBy(order) { node: Node -> label(node) }.thenBy { it.node_id })
        }
        val footer: @Composable () -> Unit = {
            if (client != null) {
                NodeListAction(model.t("添加设备", "Add device"), { DeviceIcon("desktop") }) {
                    client.sync.cancelAcquisition()
                    adding = true
                }
                client.extensions.Acquisition(HostSlot.NodeListBanner, client.sync, model::refreshHosts)
            }
        }
        if (nodes.isEmpty()) {
            if (wide) RiverEmpty(model, River.Drift, model.workspaceEmptyTitle(model.t("尚未接入设备", "No connected devices")), action = footer)
            else PhysicalDevicesEmptyState(model, footer)
        } else Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState())
            .padding(horizontal = if (wide) 8.dp else 14.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(if (wide) 2.dp else 10.dp)
        ) {
            nodes.forEach { n -> key(n.node_id, n.created_at) {
                NodeListCard(model, n, node?.node_id == n.node_id, wide, { selectAction(n, it) }) { client?.sync?.cancelAcquisition(); selected = n.node_id }
            } }
            footer()
        }
    }, {
        node?.let { n ->
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.TopCenter) {
                ScrollPage(
                    PaddingValues(
                        horizontal = if (wide) 32.dp else 16.dp,
                        vertical = if (wide) 24.dp else 14.dp
                    )
                ) {
                    Column(Modifier.widthIn(max = 750.dp).fillMaxWidth(),
                        verticalArrangement = Arrangement.spacedBy(16.dp)) {
                        if (wide) Row(
                            Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            Text(
                                model.nodeDisplayName(n), Modifier.weight(1f),
                                style = MaterialTheme.typography.headlineMedium, color = linear.ink,
                                maxLines = 1, overflow = TextOverflow.Ellipsis
                            )
                            NodeMoreMenu(model, n, ops, Modifier.padding(end = 12.dp), cloudUse = cloudUse.value) { selectAction(n, it) }
                        }
                        val transfers = ops?.activeTransfersFor(n).orEmpty()
                        val transferIssues = ops?.transferIssuesFor(n).orEmpty()
                        val details = attached[n.node_id]?.takeIf { it.owned && it.attached && !n.isCloud }
                        nodeDetailSections(n, details).forEach { section ->
                            when (section) {
                                NodeDetailSection.DeviceInfo -> {
                                    DeviceGroup {
                                        Heading(model.t("设备信息", "Device Info")) {
                                            val paused = n.workPaused || n.isCloud && host?.workerEnabled == false
                                            LinearStatus(
                                                if (paused) model.t("已暂停使用", "Paused") else if (n.online) model.t("设备在线", "Device online") else model.t("设备离线", "Device offline"),
                                                color = if (n.online && !paused) linear.success else linear.secondary, dot = true
                                            )
                                        }
                                        if (n.alias.isNotBlank() && n.displayName != n.name) {
                                            Text(
                                                model.t("原名称", "Original name") + " · " + n.name,
                                                style = MaterialTheme.typography.bodySmall, color = linear.secondary,
                                                modifier = Modifier.testTag("node-original-name"),
                                                maxLines = 1, overflow = TextOverflow.Ellipsis
                                            )
                                        }
                                        n.osVersion?.takeIf { it.isNotBlank() }?.let {
                                            Text(it, style = MaterialTheme.typography.bodySmall, color = linear.ink)
                                        }
                                        if (n.node_update?.compatibility == "update_required" && !n.updating)
                                            LinearStatus(model.t("版本过低需更新", "Update required"), color = linear.warning)
                                        if (n.updating || n.update_status == "failed" || (n.update_status == null && n.node_update?.result == "rolled_back")) {
                                            n.updateMessage(model)?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = linear.secondary) }
                                        }
                                        val parts = hardwareLine(n, model.display.english())?.parts.orEmpty()
                                        if (parts.isNotEmpty()) FlowRow(
                                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                                            verticalArrangement = Arrangement.spacedBy(6.dp)
                                        ) {
                                            parts.forEach { part ->
                                                LinearStatus(part.text, color = if (part.high) linear.warning else linear.secondary)
                                            }
                                        }
                                    }
                                    if (ops?.localNode == n.node_id) StorageEntry(model)
                                }
                                NodeDetailSection.Storage -> if (client == null || host?.owned == true) {
                                    DeviceDisks(n, model.display.english(), displayed && host?.online != false)
                                }
                                NodeDetailSection.Models -> if (client != null && details != null) HostModels(model, client, details)
                                NodeDetailSection.Secrets -> DeviceSecretsSection(model, n)
                                NodeDetailSection.ThirdPartyTools -> if (client == null || host?.owned == true) DeviceToolsSection(model, n)
                                NodeDetailSection.Agents -> if (client != null && (n.isCloud || !canConfigure)) {
                                    val section = client.extensions.managedAgentSection(n.node_id, client.sync)
                                    val agents = attached[n.node_id]?.agents.orEmpty().filter { it.enabled }
                                    if (section != null) key(client.sync.account, n.node_id) {
                                        CompositionLocalProvider(LocalDeviceUse provides cloudUse) { section() }
                                    }
                                    else if (agents.isNotEmpty()) Panel {
                                        Heading(model.t("智能体", "Agents"))
                                        agents.forEach { agent ->
                                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                                if (!n.isCloud) ServiceIcon(engineMark(agent.engine))
                                                Text(agent.name.ifBlank { if (n.isCloud) model.t("托管智能体", "Managed agent") else agent.engine })
                                            }
                                        }
                                    }
                                } else Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                                    DeviceHelpHeading(model, n, model.t("智能体", "Agents"),
                                        model.t("智能体使用说明", "About agents"),
                                        model.t("智能体有什么用？", "What do agents do?"),
                                        model.t("智能体按当前系统账号权限直接操作文件。停止任务不会撤销修改。",
                                            "Agents edit files with this account’s permissions. Stopping a task won’t undo changes.")
                                    ) {
                                        if (n.canManageExternalAgents()) DeviceAddAction(model.t("管理智能体", "Manage agents"), "manage-agents") { manageAgents = true }
                                    }
                                    val managed = if (n.canManageExternalAgents() && canManageCli) n.detailCLIs else emptyList()
                                    val detailAgents = n.detailAgents.filter { agent -> !canManageCli || n.agent_probes.none { it.managed && it.engine == agent.engine } }
                                    managed.forEach { probe ->
                                        Surface(shape = LinearTokens.lg, color = linear.panel) {
                                            ManagedCLIRow(model, n, probe, { openLogin(probe.engine) },
                                                { agentEditor = it }, { resetCardsAgent = it })
                                        }
                                    }
                                    if (detailAgents.isEmpty() && managed.isEmpty()) {
                                        val noCLI = n.canManageExternalAgents() && n.externalRegistrations.isEmpty() &&
                                            externalAgents.all { n.agentAvailability(it.first) == AgentAvailability.NotInstalled }
                                        Surface(
                                            Modifier.fillMaxWidth().testTag("device-agents-empty"),
                                            shape = LinearTokens.lg, color = linear.panel
                                        ) {
                                            Column(
                                                Modifier.heightIn(min = 72.dp).padding(14.dp),
                                                verticalArrangement = Arrangement.spacedBy(5.dp, Alignment.CenterVertically),
                                                horizontalAlignment = Alignment.CenterHorizontally
                                            ) {
                                                Text(if (noCLI) model.t("未检测到智能体", "No agents detected") else model.t("暂无智能体", "No agents"),
                                                    style = MaterialTheme.typography.bodyMedium, textAlign = TextAlign.Center)
                                                if (n.canManageExternalAgents()) Text(
                                                    model.t("点按右上角 + 添加智能体", "Tap + at the top right to add an agent"),
                                                    style = MaterialTheme.typography.bodySmall, color = linear.secondary, textAlign = TextAlign.Center
                                                )
                                            }
                                        }
                                    }
                                    detailAgents.forEach { agent ->
                                        val current = details?.hasModels != true && n.default_worker_engine == agent.engine
                                        val catalog = agentCatalog(n, agent)
                                        val effective = effectiveModel(catalog, agent.model)
                                        val thinking = effectiveThinking(catalog, effective, agent.thinking).takeIf { it.isNotEmpty() }
                                            ?.let { thinkingLabel(it, model.display.english()) }.orEmpty()
                                        val badges = buildList {
                                            if (current && detailAgents.size > 1) add(model.t("默认执行", "Default"))
                                            if (!agent.ready || !agent.enabled || agent.auth_status == "unauthenticated") add(agentStatus(model, agent))
                                        }
                                        NodeAgentCard(
                                            agent, agent.name.ifBlank { externalAgents.firstOrNull { it.first == agent.engine }?.second ?: agent.engine },
                                            effective.ifBlank { "—" }, thinking,
                                            badges, model.display.english(), displayed
                                        ) { close ->
                                            n.agent_probes.firstOrNull { it.engine == agent.engine && it.version.isNotBlank() }
                                                ?.let { VersionLabel(agent.name.ifBlank { agent.engine }, it.version) }
                                            LinearDropdownItem(
                                                text = model.t("模型设置", "Model"), enabled = !model.busy,
                                                onClick = { close(); agentEditor = agent }
                                            )
                                            if (agent.engine == "codex") LinearDropdownItem(
                                                text = model.t("查看重置卡", "View reset cards"),
                                                enabled = !model.busy && n.canViewCards(agent),
                                                onClick = { close(); resetCardsAgent = agent }
                                            )
                                            if (details?.hasModels != true && n.owned == true && detailAgents.size > 1 && !current && agent.enabled) LinearDropdownItem(
                                                text = model.t("设为默认", "Set as default"), enabled = !model.busy,
                                                onClick = { if (authorized) { close(); model.setDefaultWorker(n, agent.engine) } }
                                            )
                                            if (n.owned == true && !n.isCloud) {
                                                HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
                                                LinearDropdownItem(
                                                    text = model.t("删除", "Delete"), enabled = !model.busy, danger = true,
                                                    onClick = { close(); removeAgent = agent }
                                                )
                                            }
                                        }
                                    }
                                }
                            }
                        }
                        if (!n.isCloud && ops != null) TransferPanel(model, transfers, transferIssues, ops.localNode, ops::cancel, ops::dismissIssue)
                        if (!n.isCloud && host?.attached == true) client?.slot(HostSlot.NodeDetail)
                    }
                }
            }
            if (canConfigure && manageAgents && n.canManageExternalAgents()) {
                var submitted by remember { mutableStateOf<Long?>(null) }
                var scanning by remember { mutableStateOf(false) }
                var failure by remember { mutableStateOf<Throwable?>(null) }
                val completion = model.completionFor(submitted)
                LaunchedEffect(submitted, completion) {
                    if (submitted != null && completion != null) {
                        failure = completion.failure ?: model.error
                        if (failure != null && model.error === failure) model.clearError()
                        submitted = null
                        scanning = false
                    }
                }
                fun submit(scan: Boolean = false, action: () -> Unit) {
                    if (!authorized || submitted != null || model.busy) return
                    failure = null
                    val prior = model.actionId
                    action()
                    if (model.actionId != prior) {
                        submitted = model.actionId
                        scanning = scan
                    }
                }
                LinearDialog(
                    onDismissRequest = { if (!model.busy && submitted == null) manageAgents = false },
                    title = { Text(model.t("管理智能体", "Manage agents")) },
                    text = {
                        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            if (!n.online) Text(
                                model.t("设备离线，无法扫描或启用智能体。", "Device offline. Rescan and enabling are unavailable."),
                                style = MaterialTheme.typography.bodySmall, color = linear.secondary
                            )
                            externalAgents.forEachIndexed { idx, (engine, label) ->
                                if (idx > 0) HorizontalDivider(color = linear.floatingDivider)
                                val managed = n.agent_probes.firstOrNull { it.engine == engine && it.managed }
                                if (managed != null && canManageCli) {
                                    ManagedCLIRow(model, n, managed, { openLogin(engine) }) {
                                        manageAgents = false
                                        resetCardsAgent = it
                                    }
                                    return@forEachIndexed
                                }
                                val state = n.agentAvailability(engine)
                                val enabled = n.externalAgent(engine)?.enabled == true
                                Row(
                                    Modifier.fillMaxWidth().heightIn(min = 48.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(12.dp)
                                ) {
                                    ServiceIcon(engineMark(engine))
                                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                        Text(label,
                                            style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.Medium), color = linear.ink)
                                        Text(when (state) {
                                            AgentAvailability.Available -> model.t("可用", "Available")
                                            AgentAvailability.Unavailable -> model.t("请先在本机登录", "Sign in on this device first")
                                            AgentAvailability.NotInstalled -> model.t("未检测到", "Not detected")
                                        }, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                                    }
                                    LinearSwitch(
                                        checked = enabled,
                                        onCheckedChange = { value -> submit { model.toggleAgent(n, engine, value) } },
                                        enabled = displayed && n.canSetExternalAgent(engine, !enabled) && !model.busy && submitted == null,
                                        modifier = Modifier.testTag("agent-switch-$engine").semantics { contentDescription = label }
                                    )
                                }
                            }
                            failure?.let { Text(model.errorText(it), style = MaterialTheme.typography.bodySmall, color = linear.danger) }
                        }
                    },
                    dismissButton = {
                        if (client == null || host?.capabilities?.probeAgents == true) LinearTextButton(onClick = { submit(scan = true) { model.probeAgents(n) } },
                            enabled = displayed && n.online && !model.busy && submitted == null) {
                            Text(if (scanning) model.t("扫描中…", "Scanning…") else model.t("重新扫描", "Rescan"))
                        }
                    },
                    confirmButton = {
                        LinearPrimaryButton(onClick = { manageAgents = false }, enabled = !model.busy && submitted == null) { Text(model.t("完成", "Done")) }
                    }
                )
            }
            if (n.isCloud) return@let
            if (canConfigure) agentEditor?.let { a -> NodeAgentEditor(model, n, a) { agentEditor = null } }
            if (updateOpen && (client == null || host?.selfUpdate == true)) ClientUpdateSheet(model, n) { updateOpen = false }
            if (canManageCli) resetCardsAgent?.let { a ->
                val currentAgent = n.agents.firstOrNull { it.id == a.id && it.auth_status == a.auth_status }
                if (currentAgent == null || !n.canViewCards(currentAgent)) {
                    LaunchedEffect(a) { resetCardsAgent = null }
                } else CodexResetCardsSheet(model, n, currentAgent) { resetCardsAgent = null }
            }
            if (canConfigure) removeAgent?.let { a ->
                Confirm(model, model.t("删除智能体？", "Delete agent?"), a.name, { removeAgent = null }, { if (model.authorized(n)) model.removeAgent(n, a) })
            }
        }
    }, detailTitle = node?.let(model::nodeDisplayName).orEmpty(), page = Page.Nodes, actions = {
        if (!wide && node != null) NodeMoreMenu(model, node, ops, Modifier.padding(end = 12.dp), cloudUse = cloudUse.value) { selectAction(node, it) }
    }, emptyDetail = {
        if (model.workspace.nodes.none(::visible)) PhysicalDevicesEmptyState(model)
        else RiverEmpty(model, River.Lookout, model.t("选择一项", "Select an item"), Modifier.testTag("resource-detail-empty"))
    })

    if (stunDialog && ops != null) {
        var stun by remember { mutableStateOf(ops.stunConfig) }
        FormDialog(
            model, model.t("连接设置", "Connection settings"), { stunDialog = false }, validStunConfig(stun),
            save = { ops.updateStunConfig(stun) }
        ) {
            Field(stun, { stun = it }, model.t("STUN 地址（留空使用默认）", "STUN URLs (blank for defaults)"), 3)
            if (!validStunConfig(stun)) Text(model.t("请输入 STUN 地址，每行一个。", "Enter STUN URLs, one per line."), color = linear.danger, style = MaterialTheme.typography.bodySmall)
        }
    }
    renameNode?.let { pending ->
        if (current(pending)?.canRename == true) {
            RenameNodeDialog(model, pending) { renameNode = null }
        } else LaunchedEffect(pending) { renameNode = null }
    }
    removeNode?.let { pending ->
        if (current(pending)?.let(model.workspace::canDeleteNode) == true) {
            Confirm(
                model, model.t("删除此设备？", "Delete this device?"),
                model.nodeDisplayName(pending) + "\n" + model.t(
                    "将移除智能体；本机文件不受影响。设备下次登录时可重新注册。",
                    "Agents will be removed. Local files are unaffected. The device can register again at its next sign-in."
                ),
                { removeNode = null }, { if (model.authorized(pending)) model.deleteNode(pending.node_id) }
            )
        } else LaunchedEffect(pending) { removeNode = null }
    }
}

internal fun AppModel.displaysOwned(node: Node) = hosts == null || hosts?.sync?.deviceDisplay?.nodes?.get(node.node_id)?.owned == true
internal fun AppModel.authorized(node: Node) = hosts == null || hosts?.sync?.current?.nodes?.get(node.node_id)?.owned == true

@Composable
private fun RenameNodeDialog(model: AppModel, node: Node, close: () -> Unit) {
    var alias by rememberSaveable(node.node_id) { mutableStateOf(node.alias) }
    val valid = model.displaysOwned(node) && validNodeAlias(alias)
    FormDialog(
        model, model.t("修改设备名称", "Rename device"), close, valid = valid,
        save = { if (model.authorized(node)) model.renameNode(node, alias) }
    ) {
        LinearInput(
            alias, { alias = it },
            modifier = Modifier.fillMaxWidth().testTag("device-alias-input")
                .semantics { contentDescription = model.t("设备名称", "Device name") },
            enabled = !model.busy, singleLine = true, placeholder = { Text(node.name) }
        )
        if (!valid) Text(
            model.t("名称最多 60 个字符，不可包含控制字符或换行。", "Use at most 60 characters, with no control characters or line breaks."),
            color = linear.danger, style = MaterialTheme.typography.bodySmall
        )
    }
}
