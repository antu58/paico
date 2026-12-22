package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch

@Composable
internal fun CloudRow(label: String, value: String, tag: String = "", open: (() -> Unit)? = null) {
    Row(Modifier.fillMaxWidth().heightIn(min = 52.dp)
        .then(if (tag.isBlank()) Modifier else Modifier.testTag(tag))
        .then(if (open == null) Modifier else Modifier.clickable(onClick = open))
        .padding(horizontal = 15.dp, vertical = 9.dp), verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        Text(label, style = MaterialTheme.typography.bodyMedium, color = linear.ink)
        Text(value, Modifier.weight(1f), color = linear.secondary, style = MaterialTheme.typography.bodySmall,
            textAlign = TextAlign.End)
        if (open != null) LinearChevronRight(color = linear.secondary, size = 14.dp)
    }
}

@Composable
internal fun CloudPanel(model: AppModel) {
    val repo = model.cloudRepository ?: return
    val summary = repo.cloudDirectory.execution
    val scope = rememberCoroutineScope()
    var writing by remember(summary) { mutableStateOf(false) }
    var editing by remember(summary) { mutableStateOf<CloudAccount?>(null) }
    LaunchedEffect(summary, summary.generation, model.foreground) {
        if (!model.foreground) return@LaunchedEffect
        try { summary.read { repo.executionAgents() } }
        catch (_: SessionExpired) { model.cloudSessionExpired(repo) }
    }
    val data = summary.value
    val agents = data?.agents
    val rows = agents?.map { item ->
        val value = item.effective
        val detail = when (value.status) {
            "invalid" -> model.t("需重新选择", "Choose again")
            "unverified" -> model.t("暂时无法核实", "Could not verify")
            else -> model.effort(value.thinking)
        }
        CloudAgentRow(item.id, value.source.displayName, value.source.kind,
            value.model.ifBlank { model.t("暂无可用模型", "No models available") }, detail, item.enabled)
    }
    CloudAgentList(model.display.english(), rows, data?.primary, summary.failed,
        writing || !model.foreground || !summary.verified && !summary.failed, { summary.invalidate() },
        { id -> editing = agents?.find { it.id == id }?.effective?.source }) { enabled, next ->
        if (data != null && summary.verified && !writing && model.cloudRepository === repo) {
            writing = true
            scope.launch {
                try { repo.updateExecutionAgent(data.change(enabled, next)) }
                catch (e: CancellationException) { throw e }
                catch (_: SessionExpired) { model.cloudSessionExpired(repo) }
                catch (_: Exception) {
                    if (model.cloudRepository === repo)
                        model.showOperationToast("未能确认更改，请核对后重试。", "Could not confirm the change. Review and retry.", error = true)
                } finally {
                    writing = false
                    summary.invalidate()
                }
            }
        }
    }
    editing?.let { source ->
        val current = agents?.find { it.id == source.id }?.effective
        key(summary, source.id) {
            CloudPicker(model, repo, summary, null, current?.source?.displayName ?: source.displayName,
                current, listOfNotNull(current?.source), "execution") { editing = null }
        }
    }
}

@Composable
internal fun SourceIcon(kind: String) {
    when (kind) {
        "oauth_google" -> EngineBrand("google")
        "oauth_openai" -> EngineBrand("openai-codex")
        "oauth_github_copilot" -> EngineBrand("github")
        "api_key" -> Icon(painterResource(R.drawable.ic_engine_key), null, Modifier.size(20.dp), tint = linear.ink)
        else -> PageGlyph(Page.Bots, 20.dp, linear.ink)
    }
}

private fun AppModel.effort(value: CloudThinking) = when (value.state) {
    "auto", "explicit" -> thinkingLabel(value.value, display.english())
    "unsupported" -> t("不可调节", "Not adjustable")
    "provider_default" -> t("需选择", "Choose a level")
    else -> t("暂时未知", "Unknown")
}

@Composable
internal fun CloudChoice(model: AppModel, bot: String) {
    val repo = model.cloudRepository ?: return
    val directory = repo.cloudDirectory
    val summary = directory.summary(bot)
    val title = model.t("对话模型", "Chat model")
    var open by remember(summary) { mutableStateOf(false) }
    LaunchedEffect(summary, summary.generation, model.foreground) {
        if (!model.foreground) return@LaunchedEffect
        try {
            summary.read {
                repo.cloudAgents(bot).also {
                    if (it.revision.isBlank() || it.effective?.status !in listOf("ready", "unconfigured", "invalid"))
                        throw CloudFailure(CloudCode.Unavailable)
                }
            }
        } catch (_: SessionExpired) { model.cloudSessionExpired(repo) }
    }
    val current = summary.value?.effective
    val detail = when (current?.status) {
        "ready" -> current.source.displayName + " · " + current.model
        "invalid" -> model.t("需重新选择", "Choose again")
        "unconfigured" -> model.t("暂无可用模型", "No models available")
        else -> if (summary.failed) model.t("无法读取，点按重试", "Could not load. Tap to retry.")
            else model.t("加载中…", "Loading…")
    }
    Row(Modifier.fillMaxWidth().testTag("cloud-override")
        .clickable { summary.revalidate(); open = true }
        .padding(horizontal = 16.dp, vertical = 12.dp), verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        SourceIcon(current?.source?.kind.orEmpty())
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            if (!LocalWide.current) Text(title, color = linear.ink, fontSize = 16.sp)
            Text(detail, color = linear.ink, style = MaterialTheme.typography.bodyMedium)
            if (current?.status == "ready") {
                Text(model.t("思考强度　", "Thinking effort  ") + model.effort(current.thinking),
                    style = MaterialTheme.typography.bodySmall, color = linear.secondary)
            }
            if (summary.failed && current != null)
                Text(model.t("上次结果，点按重试", "Last result. Tap to retry."), color = linear.secondary)
        }
        LinearChevronRight(color = linear.weak, size = 14.dp)
    }
    if (open) key(summary) {
        CloudPicker(model, repo, summary, bot, title, current, summary.value?.accounts.orEmpty(), summary.value?.revision.orEmpty()) { open = false }
    }
}

@Composable
private fun CloudPicker(model: AppModel, repo: Repository, summary: CloudRead<*>, bot: String?,
                        title: String, current: EffectiveModel?, accounts: List<CloudAccount>, revision: String, close: () -> Unit) {
    val scope = rememberCoroutineScope()
    var draft by remember { mutableStateOf<CloudSelection?>(null) }
    var baseline by remember { mutableStateOf<EffectiveModel?>(null) }
    var busy by remember { mutableStateOf(false) }
    var force by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    val choice = draft ?: current?.selection
    val account = accounts.find { it.id == choice?.account_id }
    val chat = bot != null
    val directory = repo.cloudDirectory
    val rows = if (account != null) directory.models(chat, account.id, revision) else null
    var reconciled by remember(rows) { mutableStateOf(false) }
    LaunchedEffect(rows, rows?.generation, summary.verified, model.foreground) {
        if (rows != null && account != null && summary.verified && model.foreground) {
            try {
                rows.read {
                    try {
                        repo.cloudModels(account.id, chat, force.also { force = false }).also { reconciled = false }
                    } catch (e: CloudFailure) {
                        if (!chat && !reconciled && e.code in listOf(CloudCode.AgentMissing, CloudCode.Conflict,
                                CloudCode.AccountChanged, CloudCode.InvalidSelection)) {
                            reconciled = true
                            summary.invalidate()
                        }
                        throw e
                    }
                }
            } catch (_: SessionExpired) { model.cloudSessionExpired(repo) }
        }
    }
    val models = rows?.value.orEmpty()
    val selected = models.firstOrNull { it.id == choice?.model }
    val conflict = draft != null && baseline != current
    val locked = busy || !summary.verified || !model.foreground
    val valid = !locked && !conflict && rows?.verified == true && draft != null && choice != null && choice.account_id == account?.id &&
        selected?.accepts(choice) == true && (choice != current?.selection || current.inherited || current.thinking.state == "auto")
    fun edit(next: CloudSelection) {
        if (draft == null) baseline = current
        draft = next
        error = ""
    }
    fun refresh() {
        reconciled = false
        force = true
        rows?.invalidate()
        summary.invalidate()
    }
    fun save() {
        if (!valid || busy || model.cloudRepository !== repo || !summary.verified || rows?.verified != true) return
        if (!summary.fresh || !rows.fresh) {
            rows.revalidate()
            summary.invalidate()
            error = model.t("设置已刷新，请确认后保存。", "Settings refreshed. Confirm before saving.")
            return
        }
        busy = true
        error = ""
        scope.launch {
            try {
                if (chat) repo.saveCloud(choice, bot) else repo.updateExecutionAgent(choice.wire())
                currentCoroutineContext().ensureActive()
                if (model.cloudRepository !== repo || directory !== repo.cloudDirectory) return@launch
                summary.invalidate()
                if (bot != null) model.cloudOverrideSaved(bot, choice) else model.refreshCloudWorkspace()
                close()
            } catch (e: CancellationException) { throw e }
            catch (e: SessionExpired) { model.cloudSessionExpired(repo) }
            catch (e: Exception) {
                if (CloudCode.from(e) in listOf(CloudCode.InvalidSelection, CloudCode.AgentMissing, CloudCode.AccountChanged, CloudCode.Conflict)) {
                    error = model.t("可用模型已变化，请重新选择。", "Available models changed. Choose again.")
                    refresh()
                } else {
                    error = model.t("保存失败，请重试。", "Could not save. Try again.")
                    if (!chat) summary.invalidate()
                }
            } finally { busy = false }
        }
    }
    CloudForm(model, title, close, valid, busy, ::save) {
        if (chat && accounts.isNotEmpty()) {
            SourceMenu(model, accounts, account, locked) {
                if (it != account) {
                    force = false
                    edit(if (it.id == current?.source?.id) current.selection else CloudSelection(it.id, ""))
                }
            }
        }
        if (models.isNotEmpty() && account != null) key(account.id) {
            var search by remember { mutableStateOf("") }
            val filtered = models.filter { it.id.contains(search.trim(), ignoreCase = true) }
            EngineHeading(model.t("模型", "Model"))
            if (models.size > 4) LinearInput(search, { search = it }, Modifier.fillMaxWidth().testTag("cloud-search"),
                singleLine = true, enabled = !busy, keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                placeholder = { Text(model.t("搜索模型", "Search models")) })
            if (filtered.isEmpty()) Text(model.t("没有匹配的模型", "No matching models"), color = linear.secondary)
            else LazyColumn(Modifier.fillMaxWidth().heightIn(max = 192.dp).clip(ProfileStyle.shape),
                state = rememberLazyListState(filtered.indexOfFirst { it == selected }.coerceAtLeast(0))) {
                items(filtered, key = { it.id }) { item ->
                    val checked = item == selected
                    Row(Modifier.fillMaxWidth().background(if (checked) linear.selectionBg else linear.panel)
                        .testTag("cloud-model-${account.id}-${item.id}").heightIn(min = 48.dp)
                        .selectable(checked, enabled = !locked && rows?.verified == true, role = Role.RadioButton) {
                            if (!checked || draft == null) edit(item.choose(account.id, current))
                        }.padding(horizontal = 14.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text(item.id, Modifier.weight(1f), color = linear.ink, style = MaterialTheme.typography.bodyMedium)
                        if (checked) Text("✓", color = linear.ink)
                    }
                }
            }
        }
        val unavailable = summary.failed || summary.verified && (summary.value == null || !chat && account == null) || rows?.failed == true
        val retryable = unavailable || selected?.known == false || (rows?.verified == true && models.isEmpty())
        when {
            unavailable -> Text(model.t("无法读取模型", "Could not load models"), color = linear.danger)
            locked && !busy || rows != null && !rows.verified -> CircularProgressIndicator(Modifier.size(20.dp), color = linear.secondary)
            accounts.isEmpty() || rows != null && models.isEmpty() ->
                Text(model.t("暂无可用模型", "No models available"), color = linear.secondary)
            account == null && current?.status == "invalid" || selected == null && !choice?.model.isNullOrBlank() ->
                Text(model.t("原选择已不可用，请重新选择。", "Previous selection unavailable. Choose again."), color = linear.danger)
            selected != null && choice != null -> {
                ProfileCard(model.t("思考强度", "Thinking effort")) {
                    when {
                        selected.fixed || !selected.known -> Text(
                            if (selected.fixed) model.t("不可调节", "Not adjustable") else model.t("暂时未知", "Unknown"),
                            Modifier.testTag("cloud-thinking").padding(14.dp), color = linear.weak)
                        else -> FlowRow(Modifier.fillMaxWidth().padding(4.dp)) {
                            selected.levels.forEach { level ->
                                val checked = choice.thinking == level
                                Box(Modifier.weight(1f).widthIn(min = 48.dp).heightIn(min = 48.dp)
                                    .then(if (checked) Modifier.background(linear.selectionBg, LinearTokens.md) else Modifier)
                                    .testTag("thinking-$level").selectable(checked, !locked, Role.RadioButton) {
                                        edit(choice.copy(thinking = level))
                                    }.padding(5.dp), contentAlignment = Alignment.Center) {
                                    Text(thinkingLabel(level, model.display.english()), color = linear.ink,
                                        style = MaterialTheme.typography.bodyMedium)
                                }
                            }
                        }
                    }
                }
                if (selected.known && !selected.fixed && !selected.accepts(choice))
                    Text(model.t("请选择思考强度", "Choose a thinking level"), color = linear.secondary)
            }
        }
        if (retryable) LinearTextButton(::refresh, enabled = !busy) {
            Text(if (models.isEmpty() && rows?.verified == true) model.t("刷新", "Refresh") else model.t("重试", "Retry"))
        }
        if (conflict) {
            Text(model.t("设置已在其他设备更新", "Settings changed on another device"), color = linear.secondary)
            LinearTextButton({ baseline = current }, enabled = !locked) { Text(model.t("保留编辑", "Keep edits")) }
        }
        if (error.isNotEmpty()) Text(error, color = linear.danger)
    }
}

@Composable
private fun SourceMenu(model: AppModel, accounts: List<CloudAccount>, source: CloudAccount?,
                       locked: Boolean, choose: (CloudAccount) -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    EngineHeading(model.t("来源", "Source"))
    Box {
        Row(Modifier.fillMaxWidth().background(linear.panel, ProfileStyle.shape).testTag("cloud-source")
            .clickable(!locked) { expanded = true }.heightIn(min = 48.dp).padding(horizontal = 14.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            if (source != null) SourceIcon(source.kind)
            Text(source?.displayName ?: model.t("请选择来源", "Choose a source"), Modifier.weight(1f), color = linear.ink)
            LinearChevronDown()
        }
        LinearDropdownMenu(expanded && !locked, { expanded = false }) {
            accounts.forEach { item ->
                DropdownMenuItem(text = { Text(item.displayName, color = linear.ink) },
                    leadingIcon = { SourceIcon(item.kind) }, modifier = Modifier.testTag("cloud-source-${item.id}"),
                    trailingIcon = if (source == item) ({ Text("✓", color = linear.ink) }) else null,
                    onClick = { expanded = false; choose(item) })
            }
        }
    }
}
