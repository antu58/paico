@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.skiff.mobile

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import java.time.Instant

private data class ProjectTile(
    val id: String, val group: Boolean, val code: String, val name: String, val description: String,
    val createdAt: String, val botIds: List<String>, val members: List<ProjectMember>,
    val tasks: List<ProjectActiveTask> = emptyList(), val project: Project? = null
) {
    val key get() = if (group) "g:$id" else "p:$id"
    fun hasVisibleWork(workspace: Workspace): Boolean = when {
        project != null && project.hasStructuredTasks(workspace) ->
            project.resolvedActiveTasks(workspace).isNotEmpty() || project.resolvedIndependentActivities(workspace).isNotEmpty()
        else -> tasks.isNotEmpty()
    }
}

private fun Project.tile() = ProjectTile(id, false, code, name, description, created_at, bot_ids, members, active_tasks, this)
private fun Group.tile() = ProjectTile(id, true, code, name, description, created_at, bot_ids, members)

private fun List<ProjectTile>.newestFirst() = sortedWith(compareByDescending<ProjectTile> {
    runCatching { Instant.parse(it.createdAt) }.getOrDefault(Instant.MIN)
}.thenByDescending { it.key })

@Composable
fun ProjectScreen(model: AppModel, wide: Boolean) {
    var selected by rememberSaveable { mutableStateOf("") }
    var backGroup by rememberSaveable { mutableStateOf("") }
    var newProject by rememberSaveable { mutableStateOf(false) }
    var newGroup by rememberSaveable { mutableStateOf(false) }
    var createMenu by remember { mutableStateOf(false) }
    var showingTasks by rememberSaveable { mutableStateOf(false) }
    val selectionKey = selected
    val project = model.workspace.projects.find { "p:" + it.id == selectionKey }
    val group = model.workspace.groups.find { "g:" + it.id == selectionKey }
    val navigation = model.projectNavigation
    LaunchedEffect(navigation) {
        navigation?.let { (id, kind) ->
            showingTasks = false
            val parentId = if (kind == "project") model.workspace.projects.find { it.id == id }?.group_id else null
            backGroup = parentId?.takeIf { selected == "g:$it" }.orEmpty()
            selected = if (kind == "project_group") "g:$id" else "p:$id"
            model.consumeProjectNavigation()
        }
    }
    fun goBack() {
        selected = backGroup.takeIf { selected.startsWith("p:") && model.workspace.groups.any { g -> g.id == it } }
            ?.let { "g:$it" }.orEmpty()
        backGroup = ""
    }
    LaunchedEffect(selectionKey, project, group) {
        if (selected == selectionKey && selectionKey.isNotBlank() && project == null && group == null) goBack()
    }
    ReportDetailVisibility(project != null || group != null || showingTasks)
    BackHandler(project != null || group != null || showingTasks) {
        if (showingTasks) showingTasks = false else goBack()
    }
    if (showingTasks) {
        AllProjectTasksScreen(model) { showingTasks = false }
    } else if (project == null && group == null) {
        val tiles = (model.workspace.groups.map { it.tile() } +
            model.workspace.standaloneProjects.map { it.tile() }).newestFirst()
        Column(Modifier.fillMaxSize().background(linear.canvas)) {
            if (wide) {
                Row(
                    Modifier.fillMaxWidth().height(52.dp).padding(horizontal = 24.dp).testTag("page-top-bar"),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween
                ) {
                    Text(pageTitle(model, Page.Projects), style = MaterialTheme.typography.headlineSmall, color = linear.ink)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                        ProjectTasksEntry(model) { showingTasks = true }
                        LinearSecondaryButton(
                            onClick = { newGroup = true }, enabled = !model.busy,
                            modifier = Modifier.height(36.dp),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)
                        ) { Text(model.t("新建项目组", "New group"), style = MaterialTheme.typography.bodySmall) }
                        LinearPrimaryButton(
                            onClick = { newProject = true }, enabled = !model.busy,
                            modifier = Modifier.height(36.dp),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)
                        ) { Text(model.t("新建项目", "New project"), style = MaterialTheme.typography.bodySmall) }
                    }
                }
                HorizontalDivider(color = linear.border)
            } else {
                PageTopBar(model, pageTitle(model, Page.Projects)) {
                    ProjectTasksEntry(model) { showingTasks = true }
                    Box {
                        LinearIconAction("+", model.t("新建", "Create")) { createMenu = true }
                        LinearDropdownMenu(expanded = createMenu, onDismissRequest = { createMenu = false }) {
                            LinearDropdownItem(
                                text = model.t("新建项目", "New project"),
                                enabled = !model.busy,
                                onClick = { createMenu = false; newProject = true }
                            )
                            LinearDropdownItem(
                                text = model.t("新建项目组", "New group"),
                                enabled = !model.busy,
                                onClick = { createMenu = false; newGroup = true }
                            )
                        }
                    }
                }
            }
            if (tiles.isEmpty()) {
                EmptyState(model.t("暂无项目", "No projects yet"), Modifier.weight(1f).testTag("project-list-empty"))
            } else {
                LazyVerticalGrid(
                    columns = GridCells.Adaptive(if (wide) 240.dp else 164.dp),
                    modifier = Modifier.fillMaxWidth().weight(1f),
                    contentPadding = PaddingValues(
                        horizontal = if (wide) 24.dp else 14.dp,
                        vertical = if (wide) 22.dp else 14.dp
                    ),
                    horizontalArrangement = Arrangement.spacedBy(if (wide) 14.dp else 10.dp),
                    verticalArrangement = Arrangement.spacedBy(if (wide) 16.dp else 10.dp)
                ) {
                    items(tiles, key = { it.key }, span = { tile ->
                        GridItemSpan(if (tile.hasVisibleWork(model.workspace)) minOf(2, maxLineSpan) else 1)
                    }) { tile ->
                        ProjectCard(model, tile) { selected = tile.key; backGroup = "" }
                    }
                }
            }
        }
    } else {
        val tile = project?.tile() ?: requireNotNull(group).tile()
        key(tile.key) {
            ProjectDetail(
                model, project, group, wide, onBack = { goBack() },
                openGroup = { selected = "g:$it"; backGroup = "" },
                openChild = { child -> backGroup = group?.id.orEmpty(); selected = "p:$child" }
            )
        }
    }
    if (newProject) NewProjectDialog(model, null) { newProject = false }
    if (newGroup) NewGroupDialog(model) { newGroup = false }
}

@Composable
private fun ProjectTasksEntry(model: AppModel, open: () -> Unit) {
    LinearTextButton(onClick = open, modifier = Modifier.testTag("project-all-tasks")) {
        Text(model.t("任务", "Tasks"), maxLines = 1)
    }
}

@Composable
private fun ProjectCard(model: AppModel, tile: ProjectTile, open: () -> Unit) {
    val hasWork = tile.hasVisibleWork(model.workspace)
    Surface(
        onClick = open, shape = LinearTokens.lg,
        border = linearBorder, color = linear.navigation, tonalElevation = 0.dp,
        modifier = Modifier.fillMaxWidth().heightIn(min = 180.dp).testTag("project-tile-${tile.id}")
    ) {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Surface(
                    shape = LinearTokens.pill,
                    color = if (tile.group) LinearTokens.accent.copy(alpha = 0.10f) else linear.raised,
                    border = BorderStroke(
                        1.dp,
                        if (tile.group) LinearTokens.accent.copy(alpha = 0.38f) else linear.strongBorder
                    ),
                    tonalElevation = 0.dp
                ) {
                    Text(
                        tile.code,
                        Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
                        style = LinearTokens.mono.copy(fontSize = MaterialTheme.typography.labelSmall.fontSize),
                        color = if (tile.group) linear.link else linear.secondary,
                        maxLines = 1
                    )
                }
                LinearStatus(
                    if (tile.group) model.t("项目组", "Group") else model.t("项目", "Project"),
                    color = if (tile.group) linear.link else linear.secondary
                )
            }
            Text(
                tile.name,
                style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold),
                color = linear.ink,
                maxLines = 2, minLines = if (hasWork) 1 else 2,
                overflow = TextOverflow.Ellipsis
            )
            Text(
                tile.description,
                color = linear.secondary,
                style = MaterialTheme.typography.bodySmall,
                maxLines = 2, minLines = if (hasWork) 1 else 2,
                overflow = TextOverflow.Ellipsis
            )
            StackedMembers(model, tile)
            val project = tile.project
            if (project != null && project.hasStructuredTasks(model.workspace)) {
                ProjectTasksSection(model, project, compact = true, openAll = open)
            } else {
                CompactTaskList(model, tile.tasks)
            }
        }
    }
}

@Composable
private fun CompactTaskList(model: AppModel, tasks: List<ProjectActiveTask>) {
    tasks.take(2).forEach { task -> key(task.worker_id) { ActiveTaskRow(model, task) } }
    if (tasks.size > 2) Text(
        model.t("另有 ${tasks.size - 2} 项", "+${tasks.size - 2} more"),
        color = linear.secondary, style = MaterialTheme.typography.labelSmall
    )
}

@Composable
private fun ActiveTaskRow(model: AppModel, task: ProjectActiveTask) {
    val statusColor = when (task.status) {
        "waiting_user" -> linear.danger
        "running" -> linear.running
        else -> linear.secondary
    }
    val session = task.session_id
    Surface(
        Modifier.fillMaxWidth(),
        shape = LinearTokens.md, color = linear.panel, border = linearBorder, tonalElevation = 0.dp
    ) {
        val action = if (session == null) Modifier else Modifier.clickable(role = Role.Button) {
            model.openSourceConversation(task.bot_id, session)
        }
        Row(
            Modifier.fillMaxWidth().then(action).testTag("active-task-${task.worker_id}").padding(9.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            Box(Modifier.padding(top = 5.dp).size(6.dp).background(statusColor, CircleShape))
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(statusText(model, task.status), color = statusColor, style = MaterialTheme.typography.labelSmall)
                Text(
                    task.title, fontWeight = FontWeight.Medium, style = MaterialTheme.typography.bodySmall,
                    color = linear.ink, maxLines = 2, overflow = TextOverflow.Ellipsis
                )
                if (task.description.isNotBlank()) Text(
                    task.description, color = linear.secondary,
                    style = MaterialTheme.typography.labelSmall, maxLines = 1, overflow = TextOverflow.Ellipsis
                )
                Text(
                    listOf(task.bot_name, model.nodeDisplayName(task.node_id, task.node_name).orEmpty()).filter { it.isNotBlank() }.joinToString(" · "),
                    color = linear.secondary, style = MaterialTheme.typography.labelSmall,
                    maxLines = 1, overflow = TextOverflow.Ellipsis
                )
            }
        }
    }
}

@Composable
private fun StackedMembers(model: AppModel, tile: ProjectTile) {
    val ids = (tile.botIds + tile.members.map { it.bot_id }).distinct()
    Row(horizontalArrangement = Arrangement.spacedBy(3.dp), verticalAlignment = Alignment.CenterVertically) {
        // The tightened PNGs include about 6% of transparency on each side.
        // Overlap only those transparent margins, not the mascots themselves.
        Row(horizontalArrangement = Arrangement.spacedBy((-2).dp), verticalAlignment = Alignment.CenterVertically) {
            ids.take(3).forEach { id ->
                val bot = model.workspace.bots.find { it.id == id }
                val name = bot?.name ?: tile.members.find { it.bot_id == id }?.name.orEmpty()
                Avatar(model, name, bot?.avatarId.orEmpty(), bot?.avatar_file_id.orEmpty(), bot?.avatar_filename.orEmpty(), size = 28.dp)
            }
        }
        if (ids.size > 3) Surface(
            shape = LinearTokens.pill, border = BorderStroke(1.5.dp, linear.navigation), color = linear.selected,
            modifier = Modifier.size(28.dp), tonalElevation = 0.dp
        ) {
            Box(contentAlignment = Alignment.Center) {
                Text("+${ids.size - 3}", maxLines = 1, style = MaterialTheme.typography.labelSmall, color = linear.muted)
            }
        }
    }
}

@Composable
private fun ProjectDetail(
    model: AppModel, project: Project?, group: Group?, wide: Boolean, onBack: () -> Unit,
    openGroup: (String) -> Unit, openChild: (String) -> Unit
) {
    val tile = project?.tile() ?: requireNotNull(group).tile()
    LaunchedEffect(project?.id) { project?.let { model.refreshProjectTasks(it.id) } }
    val kind = if (tile.group) "project_group" else "project"
    var editProfile by remember { mutableStateOf(false) }
    var editContext by remember { mutableStateOf(false) }
    var addMembers by remember { mutableStateOf(false) }
    var editRelation by remember { mutableStateOf<ProjectMember?>(null) }
    var unlink by remember { mutableStateOf<ProjectMember?>(null) }
    var move by remember { mutableStateOf(false) }
    var delete by remember { mutableStateOf(false) }
    var addChild by remember { mutableStateOf(false) }
    var moveChild by remember { mutableStateOf(false) }
    val parent = project?.let { p -> model.workspace.groups.find { it.id == p.group_id } }
    val directIds = if (group != null) group.direct_bot_ids.toSet() else tile.botIds.toSet()
    val directMembers = tile.members.filter { !tile.group || it.direct || it.bot_id in directIds }.map { it.bot_id }.toSet() + directIds
    val contextNote = project?.context_note ?: group?.context_note.orEmpty()

    Column(Modifier.fillMaxSize().background(linear.canvas).testTag("project-detail-${tile.id}")) {
        PageTopBar(model, tile.name, back = onBack, bell = wide) {
            Text(
                tile.code, modifier = Modifier.padding(horizontal = 8.dp).testTag("project-detail-code"),
                style = LinearTokens.mono, color = linear.secondary, maxLines = 1
            )
            LinearTextButton(onClick = { editProfile = true }, enabled = !model.busy) { Text(model.t("编辑", "Edit")) }
        }
        Box(Modifier.fillMaxWidth().weight(1f), contentAlignment = Alignment.TopCenter) {
            Column(
                Modifier.widthIn(max = 750.dp).fillMaxWidth().verticalScroll(rememberScrollState())
                    .padding(horizontal = if (wide) 28.dp else 16.dp, vertical = 16.dp),
                verticalArrangement = Arrangement.spacedBy(14.dp)
            ) {
                Panel {
                    LinearStatus(
                        if (tile.group) model.t("项目组", "Project group") else model.t("项目", "Project"),
                        color = if (tile.group) linear.link else linear.secondary
                    )
                    if (tile.description.isNotBlank()) Text(tile.description, color = linear.secondary, style = MaterialTheme.typography.bodyMedium)
                    if (project != null) {
                        if (parent != null) Text(
                            parent.name, modifier = Modifier.clickable { openGroup(parent.id) },
                            color = linear.link, style = MaterialTheme.typography.bodySmall
                        )
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            if (project.group_id.isNullOrBlank()) LinearSecondaryButton(
                                onClick = { model.saveGroup(Group(id = "", name = "", project_ids = listOf(project.id))) },
                                enabled = !model.busy
                            ) { Text(model.t("升级为项目组", "Upgrade to group")) }
                            if (model.workspace.groups.isNotEmpty() || !project.group_id.isNullOrBlank()) {
                                LinearSecondaryButton(onClick = { move = true }, enabled = !model.busy) {
                                    Text(model.t("调整所属项目组", "Move project"))
                                }
                            }
                        }
                    }
                }
                if (project != null) Panel {
                    Heading(model.t("任务", "Tasks"))
                    if (!project.hasStructuredTasks(model.workspace)) {
                        tile.tasks.forEach { task -> key(task.worker_id) { ActiveTaskRow(model, task) } }
                    }
                    ProjectTasksSection(model, project)
                }
                Panel {
                    Heading(model.t("共享信息", "Shared information")) {
                        LinearTextButton(onClick = { editContext = true }, enabled = !model.busy) {
                            Text(model.t("编辑共享信息", "Edit shared information"))
                        }
                    }
                    if (contextNote.isBlank()) SectionEmptyState(model.t("暂无共享信息", "No shared information"))
                    else SharedMarkdown(contextNote)
                }
                Panel {
                    Heading(model.t("关联派派", "Pais")) {
                        LinearTextButton(
                            onClick = { addMembers = true },
                            enabled = !model.busy && model.workspace.bots.any { it.id !in directMembers }
                        ) { Text(model.t("添加派派", "Link Pais")) }
                    }
                    if (tile.members.isEmpty()) SectionEmptyState(model.t("暂无关联派派", "No Pais"))
                    tile.members.forEach { member ->
                        key(member.bot_id) {
                            ProjectMemberRow(
                                model, member, member.bot_id in directMembers,
                                edit = { editRelation = member }, remove = { unlink = member }
                            )
                        }
                    }
                }
                if (project != null) ProjectDevicesSection(model, project)
                if (group != null) Panel {
                    Heading(model.t("子项目", "Projects"))
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        LinearSecondaryButton(onClick = { addChild = true }, enabled = !model.busy) { Text(model.t("新建子项目", "New project")) }
                        LinearSecondaryButton(onClick = { moveChild = true }, enabled = !model.busy && model.workspace.standaloneProjects.isNotEmpty()) {
                            Text(model.t("移入项目", "Move project in"))
                        }
                    }
                    val children = model.workspace.projects.filter { it.group_id == group.id }.map { it.tile() }.newestFirst()
                    if (children.isEmpty()) SectionEmptyState(model.t("暂无子项目", "No projects"), Modifier.testTag("group-children-empty"))
                    children.forEach { child ->
                        Surface(
                            onClick = { openChild(child.id) }, modifier = Modifier.fillMaxWidth(),
                            shape = LinearTokens.md, border = linearBorder, color = linear.canvas, tonalElevation = 0.dp
                        ) {
                            Column {
                                Row(Modifier.fillMaxWidth().padding(12.dp), verticalAlignment = Alignment.CenterVertically) {
                                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                        Text(child.code, style = LinearTokens.mono, color = linear.secondary)
                                        Text(child.name, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.Medium))
                                        if (child.description.isNotBlank()) Text(
                                            child.description, color = linear.secondary,
                                            style = MaterialTheme.typography.bodySmall, maxLines = 2, overflow = TextOverflow.Ellipsis
                                        )
                                    }
                                    LinearChevronRight(color = linear.secondary, size = 14.dp)
                                }
                                val childProject = child.project
                                if (childProject != null && childProject.hasStructuredTasks(model.workspace)) {
                                    Column(
                                        Modifier.padding(start = 12.dp, end = 12.dp, bottom = 12.dp),
                                        verticalArrangement = Arrangement.spacedBy(6.dp)
                                    ) {
                                        ProjectTasksSection(model, childProject, compact = true, openAll = { openChild(child.id) })
                                    }
                                } else if (child.tasks.isNotEmpty()) Column(
                                    Modifier.padding(start = 12.dp, end = 12.dp, bottom = 12.dp),
                                    verticalArrangement = Arrangement.spacedBy(6.dp)
                                ) { CompactTaskList(model, child.tasks) }
                            }
                        }
                    }
                }
                LinearTextButton(
                    onClick = { delete = true }, enabled = !model.busy,
                    colors = ButtonDefaults.textButtonColors(contentColor = linear.danger)
                ) {
                    Text(if (tile.group) model.t("删除项目组", "Delete group") else model.t("删除项目", "Delete project"))
                }
            }
        }
    }
    if (editProfile) {
        var name by remember { mutableStateOf(tile.name) }
        var description by remember { mutableStateOf(tile.description) }
        FormDialog(
            model, if (tile.group) model.t("编辑项目组", "Edit group") else model.t("编辑项目", "Edit project"),
            { editProfile = false }, validName(name),
            save = {
                project?.let { model.saveProject(it.copy(name = name.trim(), description = description.trim())) }
                group?.let { model.saveGroup(it.copy(name = name.trim(), description = description.trim())) }
            }
        ) {
            Text(tile.code, color = linear.secondary, style = LinearTokens.mono)
            Field(name, { name = it }, model.t("名称", "Name"))
            Field(description, { description = it }, model.t("简短描述", "Description"), 3)
        }
    }
    if (editContext) {
        var note by remember { mutableStateOf(contextNote) }
        FormDialog(
            model, model.t("编辑共享信息", "Edit shared information"), { editContext = false },
            note.toByteArray(Charsets.UTF_8).size <= 1_048_576,
            save = {
                project?.let { model.saveProject(it.copy(context_note = note)) }
                group?.let { model.saveGroup(it.copy(context_note = note)) }
            }
        ) { Field(note, { note = it }, model.t("共享信息", "Shared information"), 8) }
    }
    if (addMembers) AddMembersDialog(model, directMembers, close = { addMembers = false }) { members ->
        model.memberRels(kind, tile.id, members)
    }
    editRelation?.let { member ->
        var description by remember(member.bot_id) { mutableStateOf(member.relation_description) }
        FormDialog(
            model, model.t("编辑关系描述", "Edit relationship"), { editRelation = null },
            description.codePointCount(0, description.length) <= 1000,
            save = { model.memberRel(kind, tile.id, member.bot_id, description.trim()) }
        ) {
            Text(model.memberName(member.bot_id, member.name), style = MaterialTheme.typography.titleSmall)
            Field(description, { description = it }, model.t("关系描述", "Relationship description"), 4)
        }
    }
    unlink?.let { member ->
        Confirm(model, model.t("移除关联？", "Remove relationship?"), member.name, { unlink = null }) {
            model.memberRel(kind, tile.id, member.bot_id, null)
        }
    }
    if (move && project != null) MoveProjectDialog(model, project) { move = false }
    if (addChild && group != null) NewProjectDialog(model, group.id) { addChild = false }
    if (moveChild && group != null) MoveIntoGroupDialog(model, group.id) { moveChild = false }
    if (delete) Confirm(
        model,
        if (tile.group) model.t("删除项目组？", "Delete group?") else model.t("删除项目？", "Delete project?"),
        if (tile.group) model.t(
            "组内项目将恢复独立，并同步更新关联派派的记忆；派派及会话不受影响。",
            "Its projects become standalone and linked Pais’ memory is updated. Pais and conversations are retained."
        ) else model.t(
            "将同步更新关联派派的记忆；不会删除派派和会话。",
            "Linked Pais’ memory is updated; Pais and conversations are retained."
        ),
        { delete = false },
        { if (tile.group) model.removeGroup(tile.id) else model.removeProject(tile.id) }
    )
}

@Composable
private fun ProjectMemberRow(model: AppModel, member: ProjectMember, direct: Boolean, edit: () -> Unit, remove: () -> Unit) {
    val bot = model.workspace.bots.find { it.id == member.bot_id }
    var menu by remember { mutableStateOf(false) }
    Row(Modifier.fillMaxWidth().padding(vertical = 2.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        Avatar(model, member.name, bot?.avatarId.orEmpty(), bot?.avatar_file_id.orEmpty(), bot?.avatar_filename.orEmpty(), size = 32.dp)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(model.memberName(member.bot_id, member.name), style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.Medium), maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (member.relation_description.isNotBlank()) {
                Text(member.relation_description, color = linear.secondary, style = MaterialTheme.typography.bodySmall)
            } else if (!direct) {
                Text(model.t("子项目派派", "Project Pai"), color = linear.secondary, style = MaterialTheme.typography.labelSmall)
            }
        }
        if (direct) Box {
            LinearIconAction(
                glyph = "⋯",
                description = model.t("管理关联", "Manage relationship"),
                onClick = { menu = true },
                enabled = !model.busy,
                modifier = Modifier.size(34.dp)
            )
            LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                LinearDropdownItem(text = model.t("编辑关系描述", "Edit relationship"), onClick = { menu = false; edit() })
                HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
                LinearDropdownItem(text = model.t("移除关联", "Remove relationship"), danger = true, onClick = { menu = false; remove() })
            }
        }
    }
}

private fun validName(name: String) = name.trim().let { it.isNotBlank() && it.codePointCount(0, it.length) <= 80 }
private fun validRelations(selected: Map<String, String>) = selected.values.all { it.codePointCount(0, it.length) <= 1000 }
private fun chosenMembers(selected: Map<String, String>, bots: List<Bot>) = bots.filter { it.id in selected }.map {
    ProjectMember(bot_id = it.id, relation_description = selected[it.id].orEmpty().trim())
}

@Composable
internal fun NewProjectDialog(model: AppModel, groupId: String? = null, close: () -> Unit) {
    var name by remember { mutableStateOf("") }
    var description by remember { mutableStateOf("") }
    var members by remember { mutableStateOf(emptyMap<String, String>()) }
    FormDialog(
        model, model.t("新建项目", "New project"), close, validName(name) && validRelations(members),
        saveLabel = model.t("创建项目", "Create project"),
        save = {
            model.saveProject(
                Project(
                    id = "", name = name.trim(), description = description.trim(), group_id = groupId,
                    members = chosenMembers(members, model.workspace.bots)
                )
            )
        }
    ) {
        Field(name, { name = it }, model.t("名称", "Name"))
        Field(description, { description = it }, model.t("简短描述（选填）", "Description (optional)"), 3)
        Text(model.t("关联派派（选填）", "Pais (optional)"), style = MaterialTheme.typography.labelLarge, color = linear.ink)
        MemberSelection(model, emptySet(), members) { members = it }
    }
}

@Composable
internal fun NewGroupDialog(model: AppModel, close: () -> Unit) {
    var name by remember { mutableStateOf("") }
    var description by remember { mutableStateOf("") }
    var chosen by remember { mutableStateOf(emptySet<String>()) }
    var query by remember { mutableStateOf("") }
    val available = model.workspace.standaloneProjects
    val selected = available.filter { it.id in chosen }.map { it.id }
    FormDialog(
        model, model.t("新建项目组", "New group"), close,
        (validName(name) || (name.isBlank() && selected.isNotEmpty())),
        saveLabel = model.t("创建项目组", "Create group"),
        save = { model.saveGroup(Group(id = "", name = name.trim(), description = description.trim(), project_ids = selected)) }
    ) {
        Field(name, { name = it }, if (selected.isEmpty()) model.t("名称", "Name") else model.t("名称（选填）", "Name (optional)"))
        Field(description, { description = it }, model.t("简短描述（选填）", "Description (optional)"), 3)
        Text(model.t("合并已有项目（${selected.size}）", "Merge existing projects (${selected.size})"), style = MaterialTheme.typography.labelLarge, color = linear.ink)
        Field(query, { query = it }, model.t("搜索项目", "Search projects"))
        val filtered = available.filter { it.id in chosen || it.matchesProject(query) }
        if (filtered.isEmpty()) SectionEmptyState(model.t("暂无匹配的项目", "No matching projects"))
        filtered.forEach { p ->
            Row(
                Modifier.fillMaxWidth().heightIn(min = 42.dp).toggleable(
                    value = p.id in chosen, role = Role.Checkbox,
                    onValueChange = { checked -> chosen = if (checked) chosen + p.id else chosen - p.id }
                ),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Checkbox(p.id in chosen, onCheckedChange = null, modifier = Modifier.padding(end = 8.dp))
                Column(Modifier.weight(1f)) {
                    Text(p.name, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodyMedium)
                    Text(p.code, style = LinearTokens.mono, color = linear.secondary)
                }
            }
        }
    }
}

private fun Project.matchesProject(query: String): Boolean = listOf(name, code, description).any { it.contains(query.trim(), ignoreCase = true) }

@Composable
private fun MemberSelection(model: AppModel, excluded: Set<String>, selected: Map<String, String>, change: (Map<String, String>) -> Unit) {
    var query by remember { mutableStateOf("") }
    Field(query, { query = it }, model.t("搜索派派", "Search Pais"))
    val bots = model.workspace.bots.filter { bot ->
        bot.id !in excluded && (bot.id in selected || listOf(model.memberName(bot), bot.summary).any { it.contains(query.trim(), true) })
    }
    if (bots.isEmpty()) SectionEmptyState(model.t("暂无匹配的派派", "No matching Pais"))
    bots.forEach { bot ->
        key(bot.id) {
            Row(
                Modifier.fillMaxWidth().heightIn(min = 42.dp).toggleable(
                    value = bot.id in selected, role = Role.Checkbox,
                    onValueChange = { checked -> change(if (checked) selected + (bot.id to "") else selected - bot.id) }
                ),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                Checkbox(bot.id in selected, onCheckedChange = null)
                Avatar(model, bot.name, bot.avatarId, bot.avatar_file_id, bot.avatar_filename, size = 28.dp)
                Column(Modifier.weight(1f)) {
                    Text(model.memberName(bot), maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodyMedium)
                    if (bot.summary.isNotBlank()) Text(
                        bot.summary, style = MaterialTheme.typography.labelSmall,
                        color = linear.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis
                    )
                }
            }
            if (bot.id in selected) Field(
                selected[bot.id].orEmpty(), { change(selected + (bot.id to it)) },
                model.t("关系描述", "Relationship description"), 2
            )
        }
    }
}

@Composable
private fun AddMembersDialog(model: AppModel, excluded: Set<String>, close: () -> Unit, save: (List<ProjectMember>) -> Unit) {
    var selected by remember { mutableStateOf(emptyMap<String, String>()) }
    val members = chosenMembers(selected.filterKeys { it !in excluded }, model.workspace.bots)
    FormDialog(
        model, model.t("添加派派", "Link Pais"), close, members.isNotEmpty() && validRelations(selected),
        saveLabel = model.t("添加", "Add"), save = { save(members) }
    ) { MemberSelection(model, excluded, selected) { selected = it } }
}

@Composable
private fun MoveProjectDialog(model: AppModel, project: Project, close: () -> Unit) {
    var group by remember { mutableStateOf(project.group_id.orEmpty()) }
    val options = listOf("" to model.t("独立项目", "Standalone")) +
        model.workspace.groups.map { it.id to (it.code + " · " + it.name) }
    FormDialog(
        model, model.t("调整所属项目组", "Move project"), close,
        group != project.group_id.orEmpty() && options.any { it.first == group },
        save = { model.saveProject(project.copy(group_id = group.ifBlank { null })) }
    ) { Choice(model.t("项目组", "Group"), group, options, { group = it }) }
}

@Composable
private fun MoveIntoGroupDialog(model: AppModel, groupId: String, close: () -> Unit) {
    var query by remember { mutableStateOf("") }
    var id by remember { mutableStateOf("") }
    val project = model.workspace.standaloneProjects.find { it.id == id }
    FormDialog(
        model, model.t("移入项目", "Move project in"), close, project != null,
        save = { project?.let { model.saveProject(it.copy(group_id = groupId)) } }
    ) {
        Field(query, { query = it }, model.t("搜索项目", "Search projects"))
        val matches = model.workspace.standaloneProjects.filter { it.id == id || it.matchesProject(query) }
        if (matches.isEmpty()) SectionEmptyState(model.t("暂无匹配的项目", "No matching projects"))
        matches.forEach { p ->
            Row(
                Modifier.fillMaxWidth().heightIn(min = 42.dp).selectable(
                    selected = id == p.id, role = Role.RadioButton, onClick = { id = p.id }
                ),
                verticalAlignment = Alignment.CenterVertically
            ) {
                RadioButton(selected = id == p.id, onClick = null, modifier = Modifier.padding(end = 8.dp))
                Column {
                    Text(p.name, style = MaterialTheme.typography.bodyMedium)
                    Text(p.code, style = LinearTokens.mono, color = linear.secondary)
                }
            }
        }
    }
}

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
        modelName in catalog?.ids.orEmpty() && thinking in supportedThinking(catalog, modelName, true).map { it.first },
        save = { model.configureAgent(node, initial, modelName, thinking) }
    ) {
        if (catalog == null || catalog.ids.isEmpty()) {
            LinearTextButton(onClick = { model.refresh() }, enabled = !model.busy) {
                Text(model.t("重新加载", "Reload"))
            }
        }
        AgentModelThinkingFields(
            model.display.english(), catalog, modelName, thinking,
            { modelName = it }, { thinking = it }, enabled = !model.busy
        )
    }
}
