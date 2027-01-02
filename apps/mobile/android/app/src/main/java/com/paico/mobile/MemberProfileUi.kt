package com.paico.mobile

import androidx.compose.animation.AnimatedContent
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.DialogProperties
import kotlinx.coroutines.delay

@Composable
internal fun MemberAddRow(title: String, icon: @Composable () -> Unit, action: @Composable () -> Unit) {
    Row(Modifier.fillMaxWidth().heightIn(min = 55.dp).padding(start = 16.dp, end = 8.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(11.dp)) {
        if (!LocalWide.current) icon()
        Text(title, Modifier.weight(1f), color = linear.ink, fontSize = 16.sp)
        action()
    }
}

@Composable
internal fun AppModel.MemberAddButton(label: String, tag: String, status: String?, enabled: Boolean = true, onClick: () -> Unit) {
    if (status != null) {
        Text(status, Modifier.padding(end = 8.dp), style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
        return
    }
    LinearTextButton(
        onClick = onClick, enabled = enabled,
        modifier = Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp).testTag(tag).semantics { contentDescription = label },
        contentPadding = PaddingValues(horizontal = 8.dp)
    ) {
        LinearPlus(LocalContentColor.current, 16.dp)
        Spacer(Modifier.width(4.dp))
        Text(t("新建", "New"), fontSize = 12.sp)
    }
}

internal fun AppModel.bindingStatus(member: Bot): String? = when {
    member.deletingAt.isNotEmpty() -> t("删除中…", "Deleting…")
    !preview && !toolNetworkAvailable -> t("离线", "Offline")
    loading -> t("加载中…", "Loading…")
    !signedIn -> t("暂不可用", "Unavailable")
    else -> null
}

internal enum class MemberEditor { Avatar, Name, Summary, Skills, Storage }

@Composable
internal fun MemberProfileFields(
    model: AppModel, member: Bot, deleteMember: () -> Unit, edit: (MemberEditor) -> Unit
) {
    val phone = !LocalWide.current
    var menu by remember(member.id) { mutableStateOf(false) }
    Column(
        Modifier.fillMaxWidth().testTag("member-profile").padding(if (phone) 16.dp else 0.dp),
        verticalArrangement = Arrangement.spacedBy(3.dp),
        horizontalAlignment = Alignment.CenterHorizontally
    ) {
        Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.CenterEnd) {
            Avatar(model, member, 56.dp, Modifier.align(Alignment.Center))
            if (member.deletingAt.isNotEmpty()) {
                Text(model.t("删除中…", "Deleting…"), style = MaterialTheme.typography.labelSmall, color = linear.secondary)
            } else Box {
                LinearIconAction(
                    glyph = "⋯",
                    description = model.t("派派更多操作", "More Pai actions"),
                    onClick = { menu = true },
                    enabled = !model.busy,
                    modifier = Modifier.testTag("member-more")
                )
                LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                    LinearDropdownItem(model.t("更换头像", "Change avatar"), { menu = false; edit(MemberEditor.Avatar) }, Modifier.testTag("member-avatar"))
                    LinearDropdownItem(text = model.t("修改名称", "Rename"), onClick = { menu = false; edit(MemberEditor.Name) })
                    LinearDropdownItem(text = model.t("编辑简介", "Edit summary"), onClick = { menu = false; edit(MemberEditor.Summary) })
                    HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
                    LinearDropdownItem(model.t("管理聊天记录与文件", "Manage chat history and files"),
                        { menu = false; edit(MemberEditor.Storage) }, Modifier.testTag("storage-manage"))
                    LinearDropdownItem(
                        text = model.t("删除", "Delete"),
                        danger = true,
                        onClick = { menu = false; deleteMember() }
                    )
                }
            }
        }
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally)) {
            val offline = model.hosts?.sync?.isOffline(member) == true
            val name = Modifier.weight(1f, fill = false).testTag("member-profile-name")
            Text(
                model.memberName(member),
                if (offline) name else name.paiStatus(model, member),
                style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold),
                maxLines = 1, overflow = TextOverflow.Ellipsis
            )
            if (offline) LinearStatus(model.t("离线", "Offline"))
        }
        if (member.summary.isNotBlank()) {
            Text(
                member.summary,
                Modifier.testTag("member-profile-summary"), textAlign = TextAlign.Center,
                color = linear.secondary,
                style = MaterialTheme.typography.bodySmall
            )
        }
    }
}

@Composable
internal fun MemberProfileEditDialog(model: AppModel, member: Bot, name: Boolean, close: () -> Unit) {
    var value by remember { mutableStateOf(if (name) model.memberName(member) else member.summary) }
    var submitted by remember { mutableStateOf<Long?>(null) }
    val completion = model.completionFor(submitted)
    val focus = remember { FocusRequester() }
    val valid = if (name) value.isNotBlank() && value.trim().length <= 60 else value.length <= 120
    fun save() {
        if (!valid || model.busy || submitted != null) return
        val baseline = model.workspace.bots.firstOrNull { it.id == member.id } ?: member
        val prior = model.actionId
        if (name && value.trim() == model.memberName(baseline)) { close(); return }
        model.saveBot(if (name) baseline.copy(name = value.trim()) else baseline.copy(summary = value), baseline)
        if (model.actionId != prior) submitted = model.actionId
    }
    LaunchedEffect(submitted, completion) {
        if (submitted != null && completion != null && submitted == completion.id) {
            submitted = null
            if (completion.failure == null) close()
        }
    }
    LinearDialog(
        onDismissRequest = { if (submitted == null) close() },
        title = { Text(if (name) model.t("修改名称", "Rename") else model.t("编辑简介", "Edit summary")) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                LinearInput(
                    value = value, onValueChange = { value = it },
                    modifier = Modifier.fillMaxWidth().testTag(if (name) "edit-member-name" else "edit-member-summary").focusRequester(focus),
                    singleLine = name, minLines = if (name) 1 else 3, maxLines = if (name) 1 else 5,
                    enabled = submitted == null && !model.busy, isError = !valid,
                    keyboardOptions = KeyboardOptions(imeAction = if (name) ImeAction.Done else ImeAction.Default),
                    keyboardActions = KeyboardActions(onDone = { if (name) save() })
                )
                if (!name) Text("${value.length}/120", style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                if (!valid) Text(
                    if (name) model.t("名称须为 1–60 个字符", "Name must contain 1–60 characters")
                    else model.t("简介最多 120 个字符", "Summary must be at most 120 characters"),
                    color = linear.danger, style = MaterialTheme.typography.labelSmall
                )
                LaunchedEffect(Unit) { focus.requestFocus() }
            }
        },
        confirmButton = { LinearPrimaryButton(onClick = ::save, enabled = valid && submitted == null && !model.busy) { Text(model.t("保存", "Save")) } },
        dismissButton = { LinearTextButton(onClick = close, enabled = submitted == null) { Text(model.t("取消", "Cancel")) } }
    )
}

@Composable
internal fun AddMemberSkillsDialog(model: AppModel, member: Bot, close: () -> Unit) {
    val baseline = remember(member.id) { member.skills }
    var chosen by remember(member.id) { mutableStateOf(baseline) }
    var query by rememberSaveable(member.id) { mutableStateOf("") }
    var submitted by remember { mutableStateOf<Long?>(null) }
    val completion = model.completionFor(submitted)
    val filtered = searchMemberSkills(model.workspace.userSkills, query)
    LaunchedEffect(submitted, completion) {
        if (submitted != null && completion != null && completion.id == submitted) {
            submitted = null
            if (completion.failure == null) close()
        }
    }
    KeyboardDismissDialog(
        onDismissRequest = { if (submitted == null) close() },
        properties = DialogProperties(usePlatformDefaultWidth = false)
    ) {
        BoxWithConstraints(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            val wide = maxWidth >= 768.dp
            Surface(
                modifier = if (wide) Modifier.widthIn(max = 600.dp).fillMaxWidth(0.86f).heightIn(max = 600.dp).testTag("member-skill-picker")
                else Modifier.fillMaxSize().testTag("member-skill-picker"),
                shape = if (wide) LinearTokens.floating else RoundedCornerShape(0.dp),
                color = linear.floating,
                border = if (wide) linearFloatingBorder else null,
                shadowElevation = if (wide) 12.dp else 0.dp,
                tonalElevation = 0.dp
            ) {
                Column(Modifier.fillMaxSize().imePadding()) {
                    LinearTopBar(
                        title = { Text(model.t("添加技能", "Add skills")) },
                        containerColor = linear.floating,
                        navigationIcon = {
                            LinearIconAction("×", model.t("关闭", "Close"), enabled = submitted == null, onClick = close)
                        },
                        actions = {
                            TextButton(
                                onClick = {
                                    if (submitted == null && !model.busy) {
                                        val prior = model.actionId
                                        model.changeBotSkills(member.id, baseline, chosen)
                                        if (model.actionId != prior) submitted = model.actionId
                                    }
                                },
                                enabled = submitted == null && !model.busy
                            ) {
                                Text(if (submitted == null) model.t("保存", "Save") else model.t("提交中…", "Submitting…"))
                            }
                        }
                    )
                    LinearInput(
                        query, { query = it },
                        Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp).testTag("member-skill-search"),
                        placeholder = { Text(model.t("搜索技能", "Search skills")) },
                        singleLine = true
                    )
                    if (filtered.isEmpty()) {
                        Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
                            Text(model.t("未找到技能", "No matching skills"), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                        }
                    } else {
                        LazyColumn(
                            Modifier.weight(1f).fillMaxWidth().testTag("member-skill-results"),
                            contentPadding = PaddingValues(horizontal = 12.dp)
                        ) {
                            items(filtered, key = { it.id }) { skill ->
                                val checked = skill.id in chosen
                                val enabled = submitted == null
                                Row(
                                    Modifier.fillMaxWidth().clip(LinearTokens.md).testTag("mount-skill-${skill.id}")
                                        .toggleable(value = checked, enabled = enabled, role = Role.Checkbox, onValueChange = {
                                            chosen = if (it) chosen + skill.id else chosen - skill.id
                                        })
                                        .padding(horizontal = 8.dp, vertical = 10.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp)
                                ) {
                                    Checkbox(checked = checked, onCheckedChange = null, enabled = enabled)
                                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        Text(skill.name, style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.Medium))
                                        if (skill.description.isNotBlank()) {
                                            Text(skill.description, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                                        }
                                    }
                                }
                                HorizontalDivider(color = linear.border)
                            }
                        }
                    }

                }
            }
        }
    }
}

@Composable
internal fun DeleteMemberDialog(model: AppModel, member: Bot, close: () -> Unit, deleted: () -> Unit) {
    var input by rememberSaveable(member.id) { mutableStateOf("") }
    var submitted by remember { mutableStateOf<Long?>(null) }
    var failure by remember { mutableStateOf<Throwable?>(null) }
    var succeeded by remember { mutableStateOf(false) }
    var startedAt by remember { mutableLongStateOf(0L) }
    val completion = model.completionFor(submitted)
    val english = model.display.english()
    val phrase = memberDeletionPhrase(member.name, english)
    val allowed = model.preview || model.hosts?.sync?.deviceDisplay?.bots?.get(member.id)?.name == member.name
    val deleting = submitted != null
    val phase = memberDeletionPhase(deleting, succeeded, failure != null)
    LaunchedEffect(submitted, completion) {
        if (submitted != null && completion != null && submitted == completion.id) {
            delay((250 - (android.os.SystemClock.elapsedRealtime() - startedAt)).coerceAtLeast(0))
            submitted = null
            if (completion.failure == null) {
                succeeded = true
                deleted()
            } else {
                failure = completion.failure
                if (model.error === completion.failure) model.clearError()
            }
        }
    }
    LaunchedEffect(succeeded) {
        if (succeeded) {
            delay(400)
            close()
        }
    }
    LinearDialog(
        onDismissRequest = { if (!deleting) close() },
        title = { Text(model.t("删除派派「${member.name}」", "Delete Pai \"${member.name}\"")) },
        text = {
            AnimatedContent(phase, label = "Member deletion phase") { state ->
                when (state) {
                    MemberDeletionPhase.Deleting, MemberDeletionPhase.Accepted -> {
                        Column(
                            Modifier.fillMaxWidth().heightIn(min = 156.dp),
                            verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
                            horizontalAlignment = Alignment.CenterHorizontally
                        ) {
                            if (state == MemberDeletionPhase.Deleting) {
                                CircularProgressIndicator(Modifier.size(28.dp), strokeWidth = 2.dp, color = LinearTokens.accent)
                                Text(model.t("正在提交…", "Submitting…"), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                            } else {
                                Text(
                                    model.t("已受理", "Request accepted"),
                                    color = linear.ink, style = MaterialTheme.typography.titleMedium,
                                    modifier = Modifier.testTag("member-delete-accepted")
                                )
                            }
                        }
                    }
                    MemberDeletionPhase.Confirm, MemberDeletionPhase.Failed -> Column(
                        Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
                        verticalArrangement = Arrangement.spacedBy(12.dp)
                    ) {
                        val focus = LocalFocusManager.current
                        val keyboard = LocalSoftwareKeyboardController.current
                        Text(
                            model.t(
                                "将删除该派派和全部话题、配置、连接器和定时任务，销毁长期记忆，并清空所有设备上的对应聊天记录和缓存，无法恢复。离线设备下次上线时补清。其他派派不受影响。",
                                "This permanently deletes this Pai, all topics, settings, connectors, schedules and long-term memory. Its messages and cached files will be cleared on all devices, including offline devices when they reconnect. Other Pais are unaffected."
                            ),
                            style = MaterialTheme.typography.bodySmall,
                            color = linear.secondary
                        )
                        Text(
                            model.t("请在下方输入「$phrase」以确认删除", "Type \"$phrase\" below to confirm"),
                            style = MaterialTheme.typography.bodySmall,
                            color = linear.ink
                        )
                        LinearInput(
                            value = input, onValueChange = { input = it },
                            modifier = Modifier.fillMaxWidth().testTag("delete-member-phrase"),
                            enabled = !deleting, singleLine = true,
                            placeholder = { Text(phrase) },
                            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done, autoCorrectEnabled = false),
                            keyboardActions = KeyboardActions(onDone = { keyboard?.hide(); focus.clearFocus() })
                        )
                        failure?.let { Text(model.errorText(it), color = linear.danger, style = MaterialTheme.typography.bodySmall) }
                    }
                }
            }
        },
        confirmButton = {
            if (succeeded) LinearPrimaryButton(onClick = close) { Text(model.t("完成", "Done")) }
            else if (deleting) Spacer(Modifier.height(40.dp))
            else LinearDangerButton(
                onClick = {
                    if (allowed && !model.busy && submitted == null && memberDeletionConfirmed(input, member.name, english)) {
                        failure = null
                        startedAt = android.os.SystemClock.elapsedRealtime()
                        val prior = model.actionId
                        model.deleteBot(member.id)
                        if (model.actionId != prior) submitted = model.actionId
                    }
                },
                enabled = allowed && !deleting && !model.busy && memberDeletionConfirmed(input, member.name, english),
                modifier = Modifier.testTag("confirm-delete-member")
            ) { Text(model.t("删除", "Delete")) }
        },
        dismissButton = { if (!deleting && !succeeded) LinearTextButton(onClick = close) { Text(model.t("取消", "Cancel")) } }
    )
}
