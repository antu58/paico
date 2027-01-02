package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.DialogProperties
import kotlinx.coroutines.*

private fun mediaSize(bytes: Long) = storageSize(bytes).replace("iB","B")

@Composable
internal fun StorageEntry(model: AppModel) {
    var open by remember(model.activeRepository) { mutableStateOf(false) }
    ProfileCard {
        StorageRow(model.t("存储与缓存", "Storage and cache"), mediaSize(model.media.bytes), "storage-entry", { open = true })
    }
    if (open) StorageScreen(model) { open = false }
}

@Composable
private fun StorageRow(
    name: String, size: String, tag: String, open: () -> Unit, subtitle: String = "",
    singleLine: Boolean = false, icon: (@Composable () -> Unit)? = null
) {
    val minHeight = when {
        singleLine -> 48.dp
        icon == null -> 58.dp
        else -> 68.dp
    }
    Row(Modifier.fillMaxWidth().heightIn(min = minHeight).testTag(tag)
        .clickable(role = Role.Button, onClick = open).padding(horizontal = 16.dp, vertical = if (singleLine) 0.dp else 8.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        icon?.invoke()
        Column(Modifier.weight(1f)) {
            Text(name, color = linear.ink, fontSize = if (icon == null) 15.sp else 16.sp,
                maxLines = if (singleLine) 1 else 2, overflow = TextOverflow.Ellipsis)
            if (!singleLine && subtitle.isNotBlank()) Text(subtitle, color = linear.secondary, fontSize = 13.sp)
        }
        if (singleLine && subtitle.isNotBlank()) Text(subtitle, color = linear.secondary, fontSize = 13.sp, maxLines = 1)
        Text(size, style = MaterialTheme.typography.bodyMedium.copy(fontFeatureSettings = "tnum"), color = linear.secondary)
        LinearChevronRight(color = linear.secondary, size = 14.dp)
    }
}

@Composable
internal fun StorageScreen(model: AppModel, initial: String? = null, close: () -> Unit) {
    var bot by remember { mutableStateOf(initial) }
    var id by remember { mutableStateOf<String?>(null) }
    val members = model.workspaceBots.filter { it.deletingAt.isBlank() }
    val member = members.find { it.id == bot }
    val session = id?.let(model.topics::session)?.takeIf { it.botId == bot && it.deletingAt.isEmpty() }
    val pages = rememberSaveableStateHolder()
    fun back() {
        if (id != null) id = null else if (bot != initial) bot = null else close()
    }
    LaunchedEffect(member, session) {
        if (bot != null && member == null) { if (initial != null) close() else bot = null }
        if (session == null) id = null
    }
    KeyboardDismissDialog(onDismissRequest = ::back, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        ToastDialogHost()
        Column(Modifier.fillMaxSize().background(ProfileStyle.canvas).safeDrawingPadding().testTag("storage-screen"),
            horizontalAlignment = Alignment.CenterHorizontally) {
            PageTopBar(model, if (member == null) model.t("存储与缓存", "Storage and cache")
                else model.t("聊天记录与文件", "Chat history and files"), ::back, ProfileStyle.canvas)
            pages.SaveableStateProvider(id ?: bot ?: "home") {
                Column(Modifier.widthIn(max = 680.dp).fillMaxWidth().verticalScroll(rememberScrollState())
                    .padding(horizontal = 16.dp, vertical = 12.dp)) {
                    when {
                        member == null -> StorageHome(model, members) { bot = it }
                        session == null -> StorageTopics(model, member) { id = it }
                        else -> StorageDetail(model, member, session)
                    }
                }
            }
        }
    }
}

@Composable
private fun StorageHome(model: AppModel, members: List<Bot>, open: (String) -> Unit) {
    val scope = rememberCoroutineScope()
    var clearing by remember { mutableStateOf(false) }
    val bytes = model.media.bytes
    ProfileCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(model.t("本机临时缓存", "Local temporary cache"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold)
            Text(mediaSize(bytes), fontSize = 28.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.testTag("storage-size"))
            Text(model.t("小图、轻量 HTML 等浏览副本。清理不影响正常使用和其他设备。",
                "Small images and lightweight HTML viewed here. Clearing these copies won’t affect normal use or other devices."),
                color = linear.secondary, fontSize = 13.sp)
            LinearPrimaryButton({
                val rows = model.book.sessions
                clearing = true
                scope.launch {
                    try {
                        val freed = mediaSize(withContext(Dispatchers.IO) { model.media.clear(rows) })
                        model.showOperationToast("已释放 $freed，聊天文字已保留", "Freed $freed. Messages kept.")
                    } catch (e: CancellationException) { throw e }
                    catch (_: Exception) { model.showOperationToast("未完成清理，请稍后再试", "Couldn’t clear the cache. Try again later.", true) }
                    finally { clearing = false }
                }
            }, Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("storage-clear"), enabled = bytes > 0 && !clearing) {
                Text(if (bytes == 0L) model.t("暂无缓存", "No cached files") else model.t("清理临时缓存", "Clear temporary cache"))
            }
        }
    }
    Spacer(Modifier.height(28.dp))
    Row(Modifier.padding(bottom = 12.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(model.t("聊天记录与文件", "Chat history and files"), Modifier.weight(1f), fontSize = 17.sp, fontWeight = FontWeight.SemiBold)
        Text("0 B", color = linear.secondary)
    }
    ProfileCard {
        if (members.isEmpty()) Text(model.t("暂无派派", "No Pais"), Modifier.padding(16.dp), color = linear.secondary)
        members.forEachIndexed { index, member ->
            if (index > 0) ProfileDivider(true)
            val count = model.book.sessions.count { it.managedBy(model, member.id) }
            StorageRow(model.memberName(member), "0 B", "storage-member-${member.id}", { open(member.id) },
                model.t("$count 个话题", "$count topic" + if (count == 1) "" else "s")) { Avatar(model, member, 38.dp) }
        }
    }
}

private fun Conversation.managedBy(model: AppModel, bot: String) = botId == bot && isMain != null && deletingAt.isEmpty() &&
    connectorKind.isEmpty() && externalChatId.isEmpty() && (userId.isEmpty() || userId == model.workspaceAccount?.user_id)

@Composable
private fun StorageTopics(model: AppModel, member: Bot, open: (String) -> Unit) {
    val topics = model.topics
    for (archived in listOf(false, true)) key(archived) {
        ObserveTopics(model, member.id, archived)
        val key = topics.key(member.id, archived)
        val list = topics.list(member.id, archived)
        if (list?.more == true && key !in topics.pending && key !in topics.failures)
            LaunchedEffect(list) { topics.load(member.id, archived, next = true) }
        if (key in topics.failures) LinearTextButton({ topics.load(member.id, archived, next = list?.more == true) }) {
            Text(model.t("无法加载话题，点此重试", "Couldn’t load topics. Retry"))
        }
    }
    Row(Modifier.padding(bottom = 20.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Avatar(model, member, 54.dp)
        Text(model.memberName(member), fontSize = 22.sp, fontWeight = FontWeight.Medium)
    }
    val rows = model.book.sessions.filter { it.managedBy(model, member.id) }.sortedByDescending { it.isMain == true }
    ProfileCard {
        rows.forEachIndexed { index, row ->
            if (index > 0) ProfileDivider()
            StorageRow(sessionTitle(model, row), "0 B", "storage-topic-${row.id}", { open(row.id) },
                if (row.topicStatus == "archived") model.t("已归档", "Archived") else "", singleLine = true)
        }
    }
}

@Composable
private fun StorageDetail(model: AppModel, member: Bot, row: Conversation) {
    var request by remember(model.activeRepository, row) { mutableStateOf<SessionCleanup?>(null) }
    Text(model.memberName(member), color = linear.secondary, fontSize = 13.sp)
    Text(sessionTitle(model, row), Modifier.padding(top = 4.dp, bottom = 20.dp), fontSize = 22.sp, fontWeight = FontWeight.Medium)
    // Android is a viewer. A phone may never ask the creator's computer to free space.
    ProfileCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(model.t("本机文件缓存", "Local file cache"), fontSize = 17.sp, fontWeight = FontWeight.SemiBold)
            Text("0 B", fontSize = 28.sp, fontWeight = FontWeight.SemiBold)
            Text(model.t("仅限本机临时工作区。不影响其他设备、聊天文字、项目或文档原件。",
                "Only this device’s temporary workspace. Messages, personal files, projects and other devices are unaffected."),
                color = linear.secondary, fontSize = 13.sp)
            LinearSecondaryButton({}, Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("storage-files"), enabled = false) {
                Text(model.t("暂无缓存", "No cached files"))
            }
        }
    }
    Spacer(Modifier.height(32.dp))
    ProfileCard {
        val history = row.messages.isNotEmpty() || row.preview.isNotBlank() || !row.beforeCursor.isNullOrBlank() ||
            row.historyPending && row.revision != row.historyClearedThrough
        Row(Modifier.fillMaxWidth().heightIn(min = 58.dp).testTag("storage-history")
            .clickable(enabled = history && !model.busy, role = Role.Button) { model.requestHistoryClear(row) { request = it } }
            .padding(16.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(if (history) model.t("清空聊天记录", "Clear chat history") else model.t("暂无聊天记录", "No chat history"),
                Modifier.weight(1f), color = if (history) linear.danger else linear.secondary)
            Text(model.t("所有设备", "All devices"), color = linear.secondary, fontSize = 13.sp)
        }
    }
    request?.let { SessionCleanupDialog(model, it) { request = null } }
}
