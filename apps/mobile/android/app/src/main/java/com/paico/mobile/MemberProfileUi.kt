package com.paico.mobile

import androidx.compose.animation.AnimatedContent
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.selection.selectable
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.DialogProperties
import kotlinx.coroutines.delay

@Composable
internal fun MemberAddRow(title: String, icon: @Composable () -> Unit, action: @Composable () -> Unit) {
    Row(Modifier.fillMaxWidth().heightIn(min = 55.dp).padding(start = 16.dp, end = 8.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(11.dp)) {
        icon()
        Text(title, Modifier.weight(1f), color = linear.ink, fontSize = 16.sp)
        action()
    }
}

@Composable
internal fun MemberAddButton(model: AppModel, label: String, tag: String, enabled: Boolean = true, onClick: () -> Unit) {
    TextButton(onClick, Modifier.testTag(tag).semantics { contentDescription = label }, enabled = enabled) {
        Text(model.t("＋ 添加", "＋ Add"), color = if (enabled) linear.railActiveFg else linear.weak)
    }
}

@Composable
internal fun MemberProfileFields(model: AppModel, member: Bot, deleteMember: () -> Unit) {
    val phone = !LocalWide.current
    var avatarPicker by remember(member.id) { mutableStateOf(false) }
    var menu by remember(member.id) { mutableStateOf(false) }
    var editing by remember(member.id) { mutableStateOf<String?>(null) }
    Row(
        Modifier.fillMaxWidth().testTag("member-profile").padding(if (phone) 16.dp else 0.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        Box(
            Modifier.testTag("member-avatar")
                .clickable(enabled = !model.busy, role = Role.Button) { avatarPicker = true }
                .semantics { contentDescription = model.t("更换头像", "Change avatar") }
        ) {
            Avatar(model, member.name, member.avatarId, member.avatar_file_id, member.avatar_filename, if (phone) 60.dp else 50.dp, variant = AvatarVariant.Circle)
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    model.memberName(member),
                    Modifier.weight(1f).testTag("member-profile-name"),
                    style = (if (phone) MaterialTheme.typography.titleLarge else MaterialTheme.typography.titleMedium).copy(fontWeight = FontWeight.SemiBold),
                    maxLines = if (phone) Int.MAX_VALUE else 1, overflow = TextOverflow.Ellipsis
                )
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
                        LinearDropdownItem(text = model.t("修改名称", "Rename"), onClick = { menu = false; editing = "name" })
                        LinearDropdownItem(text = model.t("编辑简介", "Edit summary"), onClick = { menu = false; editing = "summary" })
                        if (!member.protected) {
                            HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
                            LinearDropdownItem(
                                text = model.t("删除", "Delete"),
                                danger = true,
                                onClick = { menu = false; deleteMember() }
                            )
                        }
                    }
                }
            }
            if (member.summary.isNotBlank()) {
                Text(
                    member.summary,
                    Modifier.testTag("member-profile-summary"),
                    color = linear.secondary,
                    style = MaterialTheme.typography.bodySmall
                )
            }
        }
    }
    member.memory_change?.label(model.display.english())?.let {
        if (phone) {
            ProfileDivider()
            Row(Modifier.padding(horizontal = 16.dp).heightIn(min = 45.dp), verticalAlignment = Alignment.CenterVertically) {
                PageGlyph(Page.Schedules, 16.dp, linear.secondary)
                Text(it, Modifier.padding(start = 6.dp), fontSize = 13.sp, color = linear.secondary)
            }
        } else Text(it, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
    }
    if (avatarPicker) MemberAvatarPicker(model, member) { avatarPicker = false }
    editing?.let { field ->
        val name = field == "name"
        MemberProfileEditDialog(model, member, name) { editing = null }
    }
}

@Composable
private fun MemberProfileEditDialog(model: AppModel, member: Bot, name: Boolean, close: () -> Unit) {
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
private fun MemberAvatarPicker(model: AppModel, member: Bot, close: () -> Unit) {
    val baseline = remember(member.id) { member }
    val selectedBefore = model.softAvatarCatalog.normalize(baseline.avatarId)
    val choices = model.avatars.filter { member.protected || it.id != SoftAvatarCatalog.ELLA_ID }
    var avatar by remember(member.id) { mutableStateOf(selectedBefore) }
    FormDialog(
        model, model.t("更换头像", "Change avatar"), close,
        avatar != selectedBefore && choices.any { it.id == avatar },
        save = { model.saveBot(baseline.copy(avatar = avatar), baseline) },
        toastFeedback = true
    ) {
        choices.groupBy { model.softAvatarCatalog.isPai(it.id) }.forEach { (pai, group) ->
            Text(if (pai) model.t("派派组", "Pais") else model.t("精灵组", "Spirits"),
                style = MaterialTheme.typography.titleSmall, color = linear.paiHeading,
                modifier = Modifier.padding(top = if (pai) LocalToastHeight.current.value else 8.dp))
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                group.forEach { asset ->
                    val selected = avatar == asset.id
                    val name = model.softAvatarCatalog.name(asset.id)
                    Box(
                        Modifier.size(48.dp)
                            .selectable(selected, role = Role.RadioButton) { avatar = asset.id }
                            .testTag("avatar-option-${asset.id}")
                            .semantics { contentDescription = if (model.display.english()) asset.id.removePrefix("mascot:") else name },
                        contentAlignment = Alignment.Center
                    ) {
                        Avatar(model, name, asset.id, asset.file_id, asset.filename, size = 48.dp, variant = AvatarVariant.Circle)
                        if (selected) Text("✓", color = androidx.compose.ui.graphics.Color.White,
                            style = MaterialTheme.typography.labelSmall, modifier = Modifier.align(Alignment.BottomEnd)
                                .offset(4.dp, 4.dp)
                                .background(linear.canvas, RoundedCornerShape(50)).padding(2.dp)
                                .size(18.dp).background(LinearTokens.accent, RoundedCornerShape(50))
                                .wrapContentSize(Alignment.Center))
                    }
                }
            }
        }
    }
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
    if (member.protected) return
    var input by rememberSaveable(member.id) { mutableStateOf("") }
    var submitted by remember { mutableStateOf<Long?>(null) }
    var failure by remember { mutableStateOf<Throwable?>(null) }
    var succeeded by remember { mutableStateOf(false) }
    var startedAt by remember { mutableLongStateOf(0L) }
    val completion = model.completionFor(submitted)
    val english = model.display.english()
    val phrase = memberDeletionPhrase(member.name, english)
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
                                "删除后将永久清空该派派的全部记忆与配置、全部历史会话、会话内上传的图片与文件（同时释放云空间），以及项目关联与渠道绑定。已创建的项目本身不会被删除，此操作不可撤销。",
                                "Permanently removes all memory and settings, conversation history, uploaded chat images and files (freeing cloud storage), plus project and connector links for this Pai. Existing projects are not deleted. This action cannot be undone."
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
                    if (!model.busy && submitted == null && memberDeletionConfirmed(input, member.name, english)) {
                        failure = null
                        startedAt = android.os.SystemClock.elapsedRealtime()
                        val prior = model.actionId
                        model.deleteBot(member.id)
                        if (model.actionId != prior) submitted = model.actionId
                    }
                },
                enabled = !deleting && !model.busy && memberDeletionConfirmed(input, member.name, english),
                modifier = Modifier.testTag("confirm-delete-member")
            ) { Text(model.t("删除", "Delete")) }
        },
        dismissButton = { if (!deleting && !succeeded) LinearTextButton(onClick = close) { Text(model.t("取消", "Cancel")) } }
    )
}
