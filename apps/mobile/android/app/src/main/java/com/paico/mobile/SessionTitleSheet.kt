@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.paico.mobile

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

internal fun AppModel.titleLabel() = t("编辑话题标题", "Edit topic title")

@Composable
internal fun EditTitleItem(model: AppModel, row: Conversation, dismiss: () -> Unit) {
    if (model.canEditTitle(row)) LinearDropdownItem(model.titleLabel(), {
        dismiss()
        model.editTitle(row)
    }, Modifier.testTag("session-title-edit-${row.id}"))
}

@Composable
internal fun SessionTitleMenu(model: AppModel, row: Conversation?, details: (() -> Unit)? = null) {
    if (details == null && (row == null || !model.canEditTitle(row))) return
    var menu by remember(row?.id) { mutableStateOf(false) }
    Box {
        LinearIconAction("⋯", model.t("会话操作", "Conversation actions"), Modifier.testTag("session-title-menu")) { menu = true }
        LinearDropdownMenu(menu, { menu = false }) {
            if (details != null) LinearDropdownItem(model.t("详情", "Details"), { menu = false; details() })
            if (row != null) EditTitleItem(model, row) { menu = false }
        }
    }
}

@Composable
internal fun SessionTitleSheet(model: AppModel, editor: SessionTitleEditor) {
    val t = model::t
    val latest = editor.current()?.title ?: return
    val conflict = latest != editor.original
    val focus = remember { FocusRequester() }
    val announce = Modifier.semantics { liveRegion = LiveRegionMode.Polite }
    val close = { if (!editor.saving) model.closeTitleEditor() }
    DisposableEffect(editor) {
        onDispose { if (model.titleEditor === editor) model.closeTitleEditor() }
    }
    ModalBottomSheet(onDismissRequest = close, containerColor = linear.floating, sheetGesturesEnabled = !editor.saving,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true,
            confirmValueChange = { it != SheetValue.Hidden || !editor.saving })) {
        ToastDialogHost()
        Column(Modifier.fillMaxWidth().imePadding().dismissKeyboardOnBlankTap()) {
            LinearTopBar(
                title = { Text(model.titleLabel(), style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                containerColor = linear.floating,
                navigationIcon = {
                    LinearIconAction("×", t("取消", "Cancel"), Modifier.testTag("session-title-cancel"),
                        enabled = !editor.saving, onClick = close)
                },
                actions = {
                    if (editor.saving) Text(t("保存中…", "Saving…"), announce.padding(end = 12.dp))
                    else TextButton({ editor.save(latest) }, enabled = editor.canSave,
                        modifier = Modifier.testTag(if (conflict) "session-title-overwrite" else "session-title-save")) {
                        Text(if (conflict) t("覆盖", "Overwrite") else t("保存", "Save"))
                    }
                }
            )
            Column(Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState())
                .padding(horizontal = 16.dp).padding(bottom = 16.dp)) {
                OutlinedTextField(
                    value = editor.input, onValueChange = editor::edit,
                    modifier = Modifier.fillMaxWidth().focusRequester(focus).testTag("session-title-input")
                        .semantics { contentDescription = model.titleLabel() },
                    readOnly = editor.saving, singleLine = true, shape = LinearTokens.md,
                    placeholder = { Text(t("输入话题标题", "Enter a topic title")) },
                    trailingIcon = {
                        Text("${editor.count}/60", Modifier.padding(horizontal = 10.dp), style = MaterialTheme.typography.labelSmall,
                            color = if (editor.count > 60) linear.danger else linear.muted)
                    },
                    colors = OutlinedTextFieldDefaults.colors(
                        focusedBorderColor = linear.strongBorder, unfocusedBorderColor = linear.border,
                        focusedContainerColor = linear.userBubble, unfocusedContainerColor = linear.userBubble,
                        focusedTextColor = linear.ink, unfocusedTextColor = linear.ink),
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done)
                )
                LaunchedEffect(editor) { focus.requestFocus() }
                FlowRow(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.Center) {
                    if (editor.generating) {
                        Row(announce.heightIn(min = 48.dp).padding(horizontal = 8.dp),
                            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            ActivitySpinner()
                            Text(t("正在生成…", "Generating…"), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                        }
                        LinearTextButton(editor::cancel, Modifier.testTag("session-title-stop")) { Text(t("取消生成", "Stop")) }
                    } else {
                        LinearTextButton(editor::generate, Modifier.testTag("session-title-generate"), enabled = editor.enabled,
                            colors = ButtonDefaults.textButtonColors(contentColor = linear.link)) {
                            Text("✧", Modifier.clearAndSetSemantics {})
                            Spacer(Modifier.width(5.dp))
                            Text(if (editor.canUndo) t("重新生成", "Regenerate") else t("AI 生成标题", "Generate with AI"))
                        }
                        if (editor.canUndo) LinearTextButton(editor::undo, Modifier.testTag("session-title-undo")) {
                            Text(t("撤销生成", "Undo"))
                        }
                    }
                }
                (editor.failure ?: editor.validation)?.let {
                    Text(t(it.zh, it.en), announce.padding(bottom = 6.dp), style = MaterialTheme.typography.bodySmall, color = linear.danger)
                }
                if (conflict) Text(t("标题已在其他设备更改，最新标题为「$latest」", "Title changed on another device to “$latest”."),
                    announce, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
            }
        }
    }
}
