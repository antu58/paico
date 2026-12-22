package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch

private fun AppModel.recommendation() = t("跟随平台推荐", "Follow platform recommendation")
private fun AppModel.level(value: String) = if (value.isBlank()) t("默认", "Default")
    else thinkingLabel(value, display.english()).takeUnless { it == "—" } ?: value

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
    var revision by remember { mutableIntStateOf(0) }
    var catalog by remember(repo) { mutableStateOf<CloudCatalog?>(null) }
    var failed by remember(repo) { mutableStateOf(false) }
    LaunchedEffect(repo, revision, model.cloudRefresh) {
        failed = false
        try {
            val result = repo.cloudAgents()
            currentCoroutineContext().ensureActive()
            catalog = result
        } catch (e: CancellationException) { throw e }
        catch (e: Exception) {
            if (e is SessionExpired) model.cloudSessionExpired(repo)
            failed = true
        }
    }
    ProfileCard(model.t("执行设置", "Execution settings")) {
        val data = catalog
        if (failed) {
            LinearTextButton({ revision++ }, Modifier.padding(horizontal = 12.dp)) {
                Text(model.t("加载失败，重试", "Loading failed. Retry"))
            }
        } else if (data == null) CircularProgressIndicator(Modifier.padding(14.dp).size(20.dp), color = linear.muted)
        else CloudChoice(model, data.exec, inherited = data.execInherited, accounts = data.accounts) {
            catalog = null
            revision++
            model.refreshCloudWorkspace()
        }
    }
}

@Composable
internal fun CloudChoice(model: AppModel, current: CloudSelection?, bot: String? = null,
                         inherited: Boolean = current == null, accounts: List<CloudAccount>? = null,
                         saved: () -> Unit = {}) {
    val repo = model.cloudRepository ?: return
    var open by remember(repo, bot) { mutableStateOf(false) }
    val title = if (bot == null) model.t("执行模型", "Execution model") else model.t("对话模型", "Chat model")
    val thinking = model.t("思考强度", "Thinking effort")
    val explicit = current?.takeUnless { inherited || bot != null }
    var capabilities by remember(repo, explicit, accounts, model.cloudRefresh) { mutableStateOf<List<CloudModel>?>(null) }
    LaunchedEffect(repo, explicit, accounts, model.cloudRefresh) {
        if (explicit == null) return@LaunchedEffect
        try {
            val rows = if (accounts.orEmpty().any { it.id == explicit.account_id }) repo.cloudModels(explicit.account_id) else emptyList()
            currentCoroutineContext().ensureActive()
            capabilities = rows
        } catch (e: CancellationException) { throw e }
        catch (e: SessionExpired) { model.cloudSessionExpired(repo) }
        catch (_: Exception) { /* The picker reloads the directory on demand. */ }
    }
    val selected = capabilities?.find { it.id == current?.model }
    val unavailable = capabilities != null && selected == null
    val label = when {
        unavailable -> model.t("需重新选择", "Choose again")
        current == null && bot == null -> if (inherited) model.t("暂无推荐", "No recommendation") else model.t("需重新选择", "Choose again")
        inherited -> model.recommendation()
        current == null -> model.t("需重新选择", "Choose again")
        else -> current.model
    }
    if (bot == null) {
        CloudRow(title, label, "cloud-exec") { open = true }
        ProfileDivider()
        val effort = when {
            current == null || unavailable -> "—"
            selected != null && selected.thinking.isEmpty() -> model.t("不支持", "Not supported")
            else -> model.level(current.thinking)
        }
        CloudRow(thinking, effort, "exec-thinking",
            if (selected?.thinking.isNullOrEmpty()) null else ({ open = true }))
    } else if (!LocalWide.current) {
        Row(Modifier.fillMaxWidth().heightIn(min = 55.dp).testTag("cloud-override").clickable { open = true }
            .padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(11.dp)) {
            PageGlyph(Page.Bots, 20.dp, linear.ink)
            Text(title, color = linear.ink, fontSize = 16.sp)
            Text(label, Modifier.weight(1f),
                textAlign = TextAlign.End,
                color = linear.secondary, fontSize = 15.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
            LinearChevronRight(color = linear.weak, size = 14.dp)
        }
    } else Box(Modifier.background(linear.floating, LinearTokens.md)) {
        CloudRow(model.t("此派派", "This Pai"), label, "cloud-override") { open = true }
    }
    if (!open) return
    var value by remember { mutableStateOf(current.takeUnless { inherited }) }
    var busy by remember { mutableStateOf(false) }
    var retry by remember { mutableIntStateOf(0) }
    var error by remember { mutableStateOf("") }
    var directory by remember(repo, accounts, retry, model.cloudRefresh) { mutableStateOf<CloudDirectory?>(null) }
    val scope = rememberCoroutineScope()
    LaunchedEffect(repo, accounts, retry, model.cloudRefresh) {
        try {
            val result = repo.directory(repo.cloudAgents().accounts, retry > 0)
            currentCoroutineContext().ensureActive()
            directory = result
        } catch (e: CancellationException) { throw e }
        catch (e: Exception) {
            if (e is SessionExpired) model.cloudSessionExpired(repo)
            directory = CloudDirectory(emptyList(), true)
        }
    }
    val options = directory?.options.orEmpty()
    val option = options.find { it.matches(value) }
    val levels = option?.model?.thinking.orEmpty()
    val valid = directory != null && (value == null || option != null &&
        (value?.thinking.isNullOrBlank() || value?.thinking in levels))
    fun select(next: CloudSelection?) {
        value = next
        error = ""
    }
    fun save() {
        if (!valid || busy || model.cloudRepository !== repo) return
        val choice = value
        busy = true
        error = ""
        scope.launch {
            try {
                repo.saveCloud(choice, bot)
                currentCoroutineContext().ensureActive()
                if (model.cloudRepository !== repo) return@launch
                if (bot != null) model.cloudOverrideSaved(bot, choice) else saved()
                open = false
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                if (e is SessionExpired) model.cloudSessionExpired(repo)
                if (CloudCode.from(e) in listOf(CloudCode.InvalidSelection, CloudCode.AgentMissing, CloudCode.AccountChanged)) {
                    error = model.t("可用模型已变化，请重新选择。", "Available models changed. Choose again.")
                    retry++
                } else error = model.t("保存失败，请重试。", "Could not save. Try again.")
            } finally { busy = false }
        }
    }
    CloudForm(model, title, { open = false }, valid, busy, ::save) {
        @Composable fun choice(label: String, selected: Boolean, tag: String, choose: () -> Unit) {
            Row(Modifier.fillMaxWidth().background(if (selected) linear.selectionBg else ProfileStyle.card)
                .testTag(tag).clickable(!busy, onClick = choose).heightIn(min = 48.dp).padding(horizontal = 14.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Text(label, Modifier.weight(1f), color = linear.ink, style = MaterialTheme.typography.bodyMedium)
                if (selected) Text("✓", color = linear.ink)
            }
        }
        ProfileCard {
            choice(model.recommendation(), value == null, "cloud-inherit") { select(null) }
            options.forEach { row ->
                ProfileDivider()
                choice(row.label(options), row == option, "cloud-model-${row.account.id}-${row.model.id}") {
                    if (row != option || !valid) select(CloudSelection(row.account.id, row.model.id))
                }
            }
        }
        val data = directory
        if (data == null) CircularProgressIndicator(Modifier.size(20.dp), color = linear.secondary)
        else if (data.incomplete || options.isEmpty()) {
            Text(when {
                !data.incomplete -> model.t("暂无可用模型", "No models available")
                options.isEmpty() -> model.t("模型加载失败", "Failed to load models")
                else -> model.t("部分模型加载失败", "Some models could not be loaded")
            }, color = linear.secondary)
            LinearTextButton({ retry++ }, enabled = !busy) {
                Text(if (data.incomplete) model.t("重试", "Retry") else model.t("刷新", "Refresh"))
            }
        } else if (!valid && error.isBlank()) Text(model.t("原选择已不可用，请重新选择。", "Previous selection unavailable. Choose again."), color = linear.danger)
        if (error.isNotEmpty()) Text(error, color = linear.danger)
        ProfileCard(thinking) {
            if (levels.isEmpty()) CloudRow(if (value == null) model.recommendation()
                else if (option == null) "—" else model.t("不支持", "Not supported"), "", "cloud-thinking")
            else FlowRow(Modifier.fillMaxWidth().padding(4.dp)) {
                (listOf("") + levels).forEach { level ->
                    Box(Modifier.weight(1f).widthIn(min = 48.dp).heightIn(min = 48.dp)
                        .then(if (value?.thinking == level) Modifier.background(linear.selectionBg, LinearTokens.md) else Modifier)
                        .testTag("thinking-$level").clickable(!busy) { select(value?.copy(thinking = level)) }.padding(5.dp),
                        contentAlignment = Alignment.Center) {
                        Text(model.level(level), color = linear.ink, style = MaterialTheme.typography.bodyMedium)
                    }
                }
            }
        }
    }
}
