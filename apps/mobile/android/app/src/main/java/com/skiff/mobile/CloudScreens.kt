package com.skiff.mobile

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.PersistableBundle
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Instant
import java.util.UUID

private fun AppModel.cloudTitle(role: CloudModelUse) = if (role == CloudModelUse.Chat) t("对话模型", "Chat model") else t("执行模型", "Execution model")

private fun AppModel.cloudError(code: CloudCode?) = when (code) {
    CloudCode.InvalidCallback -> t("请检查回调链接或授权码，然后重试。", "Check the callback link or authorization code, then try again.")
    CloudCode.InvalidSelection -> t("可用模型已变化，请重新选择。", "Available models changed. Choose again.")
    CloudCode.LoginMissing -> t("登录已过期，请重试。", "Sign-in expired. Try again.")
    CloudCode.AgentMissing -> t("此智能体已退出登录。", "This agent is already signed out.")
    CloudCode.SetupRequired -> t("请先完成云电脑设置。", "Finish setting up Cloud Computer first.")
    else -> t("暂时无法连接云电脑，请重试。", "Cloud Computer isn’t reachable right now. Try again.")
}

@Composable
internal fun PlatformCloudModels(model: AppModel, setup: CloudSetup) {
    if (setup.chat == null && setup.exec == null) return
    Surface(Modifier.fillMaxWidth().testTag("cloud-platform-models"), shape = LinearTokens.lg,
        color = linear.panel, border = linearBorder) {
        Column {
            @Composable fun row(role: CloudModelUse, selection: CloudSelection) {
                Row(Modifier.fillMaxWidth().padding(12.dp), horizontalArrangement = Arrangement.spacedBy(10.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Text(model.cloudTitle(role), Modifier.weight(1f), color = linear.muted)
                    Text(selection.model, color = linear.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
            setup.chat?.let { row(CloudModelUse.Chat, it) }
            if (setup.chat != null && setup.exec != null) HorizontalDivider(color = linear.border)
            setup.exec?.let { row(CloudModelUse.Execution, it) }
        }
    }
}

private class CloudDraft {
    var catalog by mutableStateOf<CloudCatalog?>(null)
    var step by mutableIntStateOf(1)
    var preferred by mutableStateOf<CloudEngine?>(null)
    var chat by mutableStateOf<CloudSelection?>(null)
    var exec by mutableStateOf<CloudSelection?>(null)
    var saving by mutableStateOf(false)
    var error by mutableStateOf<String?>(null)
    var login by mutableStateOf<LoginTarget?>(null)
    var confirm by mutableStateOf<CloudEngine?>(null)
    var refresh by mutableIntStateOf(0)
    var mutation = 0

    class LoginTarget(val engine: CloudEngine? = null)

    fun apply(next: CloudCatalog, onboarding: Boolean, resetChoices: Boolean = false) {
        catalog = next
        fun choice(role: CloudModelUse, draft: CloudSelection?, saved: CloudSelection?) = if (onboarding) {
            next.validated(draft.takeUnless { resetChoices }) ?: next.recommended(role, preferred) ?: next.validated(saved)
        } else next.validated(saved) ?: next.recommended(role)
        chat = choice(CloudModelUse.Chat, chat, next.setup.chat)
        exec = choice(CloudModelUse.Execution, exec, next.setup.exec)
        if (step > 1 && next.loggedIn.isEmpty()) step = 1
    }
}

@Composable
internal fun CloudPanel(model: AppModel, onboarding: Boolean) {
    val repo = model.cloudRepository ?: return
    val draft = remember(repo, onboarding) { CloudDraft() }
    fun active() = model.cloudRepository === repo
    fun mutate(chat: CloudSelection? = null, exec: CloudSelection? = null, complete: Boolean = false,
               remove: CloudEngine? = null, confirmed: Boolean = false) {
        if (draft.saving || !active()) return
        val catalog = draft.catalog ?: return
        val selectedChat = catalog.validated(chat ?: draft.chat)
        val selectedExec = catalog.validated(exec ?: draft.exec)
        if (remove == null && (selectedChat == null || selectedExec == null)) return
        draft.confirm = null
        draft.saving = true; draft.error = null; draft.mutation++
        model.cloudScope.launch {
            try {
                val next = if (remove != null) repo.removeCloudAgent(remove, confirmed)
                    else repo.saveCloudPreferences(requireNotNull(selectedChat), requireNotNull(selectedExec), complete)
                if (!active()) return@launch
                draft.apply(next, onboarding)
                model.applyCloudReceipt(repo, next.setup)
                if (complete) {
                    if (next.setup.needsSetup) draft.error = model.t("设置尚未完成，请检查模型后重试。",
                        "Setup isn’t complete. Check the models and try again.")
                    else if (next.setup.userManagedModels) model.openExistingCloudWelcome()
                }
            } catch (e: CancellationException) { throw e }
            catch (_: SessionExpired) { model.cloudSessionExpired(repo) }
            catch (e: Exception) {
                if (!active()) return@launch
                val code = CloudCode.from(e)
                when (code) {
                    CloudCode.ConfirmLast -> draft.confirm = remove
                    CloudCode.PlatformManaged, CloudCode.SetupRequired -> {
                        draft.login = null
                        model.refreshCloudWorkspace()
                        draft.refresh++
                    }
                    CloudCode.InvalidSelection, CloudCode.AgentMissing -> {
                        draft.error = model.cloudError(code)
                        draft.refresh++
                    }
                    else -> draft.error = model.cloudError(code)
                }
            } finally { draft.saving = false; draft.mutation++ }
        }
    }

    LaunchedEffect(repo, draft.refresh, model.cloudRefresh, model.workspace.cloudSetup) {
        if (draft.saving) return@LaunchedEffect
        val version = draft.mutation
        try {
            val next = repo.cloudAgents()
            if (!active() || draft.mutation != version) return@LaunchedEffect
            if (draft.catalog == null) draft.error = null
            draft.apply(next, onboarding)
            if (!next.setup.userManagedModels) {
                draft.login = null; draft.confirm = null
                model.applyCloudReceipt(repo, next.setup)
            }
        } catch (e: CancellationException) { throw e }
        catch (_: SessionExpired) { model.cloudSessionExpired(repo) }
        catch (e: Exception) {
            if (!active() || draft.mutation != version) return@LaunchedEffect
            val code = CloudCode.from(e)
            if (code == CloudCode.PlatformManaged) model.refreshCloudWorkspace()
            else draft.error = model.cloudError(code)
        }
    }
    if (onboarding) CloudWizard(model, draft) { mutate(complete = true) }
    else CloudManagement(model, draft,
        save = { role, selection -> if (role == CloudModelUse.Chat) mutate(chat = selection) else mutate(exec = selection) },
        remove = { engine ->
            if (draft.catalog?.needsRemoveConfirmation(engine) == true) draft.confirm = engine else mutate(remove = engine)
        })

    draft.login?.let { target ->
        key(target) {
            CloudLoginDialog(model, repo, draft.catalog?.installed.orEmpty().filterNot { it.loggedIn }, target.engine,
                dismiss = { draft.login = null }, modeChanged = {
                    draft.login = null
                    model.refreshCloudWorkspace()
                    draft.refresh++
                }) { engine, next ->
                if (!active()) return@CloudLoginDialog
                draft.mutation++
                draft.error = null
                draft.preferred = engine
                draft.apply(next, onboarding, resetChoices = onboarding && draft.step == 1)
                draft.login = null
                model.applyCloudReceipt(repo, next.setup)
            }
        }
    }
    draft.confirm?.let { engine ->
        LinearDialog(onDismissRequest = { draft.confirm = null },
            title = { Text(model.t("删除最后一个智能体？", "Remove the last agent?")) },
            text = { Text(model.t("删除最后一个智能体后，派派对话和云端执行功能将暂时不可用，需要重新登录智能体才能恢复使用。",
                "After removing the last agent, chat with Pai and cloud execution will be unavailable until you sign in to an agent again.")) },
            dismissButton = { LinearSecondaryButton({ draft.confirm = null }) { Text(model.t("取消", "Cancel")) } },
            confirmButton = { LinearDangerButton({ mutate(remove = engine, confirmed = true) }, Modifier.testTag("cloud-confirm-remove")) {
                Text(model.t("删除", "Remove"))
            } })
    }
}

@Composable
private fun CloudWizard(model: AppModel, draft: CloudDraft, complete: () -> Unit) {
    BoxWithConstraints(Modifier.fillMaxSize().background(linear.canvas).safeDrawingPadding().testTag("cloud-onboarding")) {
        val step = draft.step
        val catalog = draft.catalog
        val pinActions = step == 1 && !catalog?.installed.isNullOrEmpty() && maxHeight >= 300.dp
        val twoColumns = maxWidth >= 600.dp && (catalog?.installed?.size ?: 0) > 4
        val pageScroll = rememberScrollState()
        val page = if (pinActions) Modifier else Modifier.verticalScroll(pageScroll).heightIn(min = maxHeight)
        Box(Modifier.fillMaxSize().then(page).padding(24.dp), contentAlignment = Alignment.Center) {
            Column(Modifier.widthIn(max = 520.dp).fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(20.dp)) {
                val role = if (step == 2) CloudModelUse.Chat else CloudModelUse.Execution
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(if (step == 1) model.t("登录你要使用的智能体", "Sign in to the agent you want to use") else model.cloudTitle(role),
                        style = MaterialTheme.typography.headlineMedium, color = linear.ink)
                    when (step) {
                        1 -> Guidance(model.t("与派派对话或者云端执行任务时使用", "Used for chatting with Pai and running cloud tasks."))
                        2 -> Guidance(model.t("对话建议选响应快、性价比均衡的模型——平时和派派聊想法、拆任务更顺手，后续随时可在云电脑页修改。",
                            "Choose a fast, balanced model for chat — great for daily conversations and planning. You can change this anytime in Cloud Computer."))
                        3 -> Guidance(model.t("执行工作建议选能力更强的旗舰模型——写代码、排障和长链路工具操作更稳妥，后续随时可在云电脑页修改。",
                            "Choose a stronger flagship model for task execution — more reliable for coding, debugging, and multi-step work. You can change this anytime in Cloud Computer."))
                    }
                }
                if (catalog == null) CloudLoading(model, draft)
                else if (step == 1) {
                    if (catalog.installed.isEmpty()) {
                        Guidance(model.t("暂没有可登录的智能体。", "No agents are available to sign in."))
                        CloudRetry(model, draft)
                    } else {
                        CloudAgentList(
                            catalog.installed, modifier = if (pinActions) Modifier.weight(1f, fill = false) else Modifier,
                            twoColumns = twoColumns, scrollable = pinActions, signIn = model.t("登录", "Sign in")
                        ) { agent ->
                            draft.preferred = agent.engine
                            if (agent.loggedIn) draft.apply(catalog, onboarding = true, resetChoices = true)
                            else draft.login = CloudDraft.LoginTarget(agent.engine)
                        }
                    }
                } else {
                    ModelFields(model, role, catalog, if (step == 2) draft.chat else draft.exec, !draft.saving) {
                        if (step == 2) draft.chat = it else draft.exec = it
                    }
                }
                if (catalog != null && catalog.loggedIn.isNotEmpty() && catalog.selectable.isEmpty()) {
                    Guidance(model.t("已登录的智能体暂无可用模型。", "Signed-in agents don’t have any available models yet."))
                    CloudRetry(model, draft)
                }
                CloudError(draft.error)
                val canAdvance = when (step) {
                    1 -> catalog?.selectable?.isNotEmpty() == true
                    2 -> catalog?.validated(draft.chat) != null
                    else -> catalog?.validated(draft.chat) != null && catalog.validated(draft.exec) != null
                }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                    LinearSecondaryButton(
                        { if (step == 1) model.logout() else draft.step-- },
                        Modifier.weight(1f).heightIn(min = 48.dp).testTag(if (step == 1) "cloud-sign-out" else "cloud-back"),
                        enabled = !draft.saving, contentPadding = PaddingValues(8.dp)
                    ) {
                        Text(if (step == 1) model.t("退出登录", "Sign out") else model.t("上一步", "Back"), maxLines = 1)
                    }
                    LinearPrimaryButton(
                        { if (step < 3) draft.step++ else complete() },
                        Modifier.weight(2f).heightIn(min = 48.dp).testTag("cloud-next"),
                        enabled = canAdvance && !draft.saving
                    ) {
                        if (draft.saving) CircularProgressIndicator(Modifier.size(14.dp), color = LocalContentColor.current, strokeWidth = 2.dp)
                        Text(if (step == 3) model.t("开始使用", "Get Started") else model.t("下一步", "Next"), maxLines = 1)
                    }
                }
            }
        }
    }
}

@Composable
private fun CloudManagement(model: AppModel, draft: CloudDraft, save: (CloudModelUse, CloudSelection) -> Unit, remove: (CloudEngine) -> Unit) {
    Column(Modifier.fillMaxWidth().testTag("cloud-management"), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        val catalog = draft.catalog
        if (catalog == null) CloudLoading(model, draft)
        else if (catalog.setup.userManagedModels) {
            if (catalog.selectable.isNotEmpty()) BoxWithConstraints {
                @Composable fun card(role: CloudModelUse, modifier: Modifier = Modifier) {
                    Column(modifier, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Heading(model.cloudTitle(role))
                        ModelFields(model, role, catalog, if (role == CloudModelUse.Chat) draft.chat else draft.exec, !draft.saving) { save(role, it) }
                    }
                }
                if (maxWidth >= 620.dp) Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    card(CloudModelUse.Chat, Modifier.weight(1f)); card(CloudModelUse.Execution, Modifier.weight(1f))
                } else Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    card(CloudModelUse.Chat); card(CloudModelUse.Execution)
                }
            }
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                val addLabel = model.t("添加可用 Agent", "Add an agent")
                val canAdd = !draft.saving && catalog.installed.any { !it.loggedIn }
                Heading(model.t("已登录智能体", "Signed-in agents")) {
                    if (catalog.loggedIn.isNotEmpty()) CloudIcon("+", addLabel, "cloud-add-agent", canAdd) { draft.login = CloudDraft.LoginTarget() }
                }
                if (catalog.loggedIn.isEmpty()) Panel {
                    Guidance(model.t("派派对话和云端执行暂时不可用。", "Chat and cloud execution are unavailable."))
                    LinearSecondaryButton({ draft.login = CloudDraft.LoginTarget() }, Modifier.testTag("cloud-add-agent"), canAdd) { Text(addLabel) }
                } else Surface(Modifier.fillMaxWidth(), shape = LinearTokens.lg, border = linearBorder, color = linear.panel) {
                    Column {
                        catalog.loggedIn.forEachIndexed { i, agent ->
                            Row(Modifier.fillMaxWidth().padding(start = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                                Text(agent.name, Modifier.weight(1f), fontWeight = FontWeight.Medium, color = linear.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                var expanded by remember(agent.engine) { mutableStateOf(false) }
                                Box {
                                    CloudIcon("···", model.t("操作：${agent.name}", "Actions for ${agent.name}"),
                                        "cloud-actions-${agent.engine.wire}", !draft.saving) { expanded = true }
                                    LinearDropdownMenu(expanded, { expanded = false }) {
                                        LinearDropdownItem(model.t("删除", "Remove"), { expanded = false; remove(agent.engine) },
                                            Modifier.testTag("cloud-remove-${agent.engine.wire}"), danger = true)
                                    }
                                }
                            }
                            if (i != catalog.loggedIn.lastIndex) HorizontalDivider(color = linear.border)
                        }
                    }
                }
            }
        }
        CloudError(draft.error)
    }
}

@Composable private fun CloudIcon(symbol: String, label: String, tag: String, enabled: Boolean = true, click: () -> Unit) {
    IconButton(click, Modifier.size(44.dp).testTag(tag).semantics { contentDescription = label }, enabled = enabled) {
        Text(symbol, fontWeight = FontWeight.SemiBold, color = if (enabled) linear.ink else linear.weak)
    }
}

@Composable private fun Guidance(text: String) { Text(text, color = linear.muted, style = MaterialTheme.typography.bodySmall) }

@Composable private fun CloudError(text: String?) {
    if (text != null) Text(text, Modifier.testTag("cloud-error"), color = linear.danger, style = MaterialTheme.typography.bodySmall)
}

@Composable private fun CloudRetry(model: AppModel, draft: CloudDraft) {
    LinearSecondaryButton({ draft.error = null; draft.refresh++ }) { Text(model.t("重试", "Retry")) }
}

@Composable private fun CloudLoading(model: AppModel, draft: CloudDraft) {
    if (draft.error != null) CloudRetry(model, draft)
    else Box(Modifier.fillMaxWidth().height(48.dp), contentAlignment = Alignment.Center) {
        CircularProgressIndicator(Modifier.size(20.dp), color = linear.muted, strokeWidth = 2.dp)
    }
}

@Composable
private fun CloudAgentList(
    agents: List<CloudAgent>, modifier: Modifier = Modifier, twoColumns: Boolean = false,
    scrollable: Boolean = false, signIn: String? = null, choose: (CloudAgent) -> Unit
) {
    val columns = if (twoColumns) 2 else 1
    Surface(modifier.fillMaxWidth(), shape = LinearTokens.lg, border = linearBorder, color = linear.panel) {
        Column(if (scrollable) Modifier.verticalScroll(rememberScrollState()).testTag("cloud-agent-scroll") else Modifier) {
            agents.chunked(columns).forEachIndexed { index, agentsInRow ->
                if (index > 0) HorizontalDivider(color = linear.border)
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    agentsInRow.forEachIndexed { column, agent ->
                        if (column > 0) VerticalDivider(Modifier.height(44.dp), color = linear.border)
                        Row(Modifier.weight(1f).heightIn(min = 44.dp).testTag("cloud-engine-${agent.engine.wire}")
                            .clickable(role = Role.Button) { choose(agent) }.padding(horizontal = 12.dp),
                            horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                            Text("›_", color = linear.muted, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
                            Text(agent.name, Modifier.weight(1f), color = linear.ink, fontWeight = FontWeight.Medium, maxLines = 1)
                            when {
                                agent.loggedIn -> Text("✓", color = linear.success)
                                signIn != null -> Text(signIn, color = linear.link, style = MaterialTheme.typography.labelLarge, maxLines = 1)
                                else -> Text("›", color = linear.muted)
                            }
                        }
                    }
                    if (agentsInRow.size < columns) Spacer(Modifier.weight(1f))
                }
            }
        }
    }
}

@Composable
private fun ModelFields(model: AppModel, role: CloudModelUse, catalog: CloudCatalog, selection: CloudSelection?, enabled: Boolean, change: (CloudSelection) -> Unit) {
    val agent = catalog.selectable.firstOrNull { it.engine.wire == selection?.engine }
    val variant = agent?.models?.firstOrNull { it.id == selection?.model }
    val levels = variant?.supported_thinking_levels.orEmpty()
    val prefix = if (role == CloudModelUse.Chat) "cloud-chat" else "cloud-exec"
    fun level(value: String): String = thinkingLabel(value, model.display.english()).takeIf { it != "—" }
        ?: model.t("档位 ${levels.indexOf(value) + 1}", "Level ${levels.indexOf(value) + 1}")
    Surface(Modifier.fillMaxWidth(), shape = LinearTokens.lg, border = linearBorder, color = linear.panel) {
        Column {
            ModelOption(model.t("智能体", "Agent"), agent?.name ?: model.t("请选择", "Select"), prefix + "-engine", enabled,
                catalog.selectable.map { it.name to (it.engine.wire == selection?.engine) }) { index ->
                catalog.selection(role, catalog.selectable[index])?.let(change)
            }
            if (agent != null) {
                HorizontalDivider(color = linear.border)
                ModelOption(model.t("模型", "Model"), variant?.name ?: model.t("请选择", "Select"), prefix + "-model", enabled,
                    agent.models.map { it.name to (it.id == selection?.model) }) { index -> change(agent.selection(agent.models[index], selection?.thinking)) }
            }
            if (levels.isNotEmpty() && selection != null) {
                HorizontalDivider(color = linear.border)
                ModelOption(model.t("思考强度", "Thinking"), level(selection.thinking), prefix + "-thinking", enabled,
                    levels.map { level(it) to (it == selection.thinking) }) { index -> change(selection.copy(thinking = levels[index])) }
            }
        }
    }
}

@Composable
private fun ModelOption(label: String, value: String, tag: String, enabled: Boolean, options: List<Pair<String, Boolean>>, choose: (Int) -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    Box(Modifier.fillMaxWidth()) {
        Row(Modifier.fillMaxWidth().heightIn(min = 44.dp).testTag(tag)
            .clickable(enabled = enabled, role = Role.Button) { expanded = true }.padding(horizontal = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(label, color = linear.muted, style = MaterialTheme.typography.bodySmall)
            Text(value, Modifier.weight(1f), color = linear.ink, style = MaterialTheme.typography.bodySmall,
                textAlign = androidx.compose.ui.text.style.TextAlign.End, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text("⌄", color = linear.muted)
        }
        LinearDropdownMenu(expanded && enabled, { expanded = false }) {
            options.forEachIndexed { i, (title, selected) ->
                LinearDropdownItem(title, { expanded = false; choose(i) }, selected = selected)
            }
        }
    }
}

private class CloudLoginState(private val repo: Repository, private val scope: CoroutineScope, private val active: () -> Boolean) {
    enum class Issue { Failed, Expired, Canceled, Callback, Network }
    var engine by mutableStateOf<CloudEngine?>(null)
        private set
    var session by mutableStateOf<CloudLoginSession?>(null)
        private set
    var busy by mutableStateOf(false)
        private set
    var submitted by mutableStateOf(false)
        private set
    var issue by mutableStateOf<Issue?>(null)
        private set
    private var closed = false
    private var polls = 0
    private var networkFailures = 0

    fun start(engine: CloudEngine, accept: suspend (CloudLoginSession) -> Unit, modeChanged: () -> Unit, expired: () -> Unit) {
        if (closed || busy || !active()) return
        this.engine = engine
        busy = true; submitted = false; issue = null; session = null; polls = 0; networkFailures = 0
        // If the dialog leaves during POST, retrieve its session ID so it can still be canceled.
        scope.launch {
            try {
                val next = repo.startCloudLogin(engine)
                if (closed || !active()) {
                    if (active()) next.pendingId?.let { id -> cancel(id) }
                } else accept(next)
            } catch (e: CancellationException) { throw e }
            catch (_: SessionExpired) { expired() }
            catch (e: Exception) {
                if (!closed && active()) {
                    if (CloudCode.from(e) == CloudCode.PlatformManaged) modeChanged() else issue = Issue.Network
                }
            } finally { busy = false }
        }
    }

    fun update(next: CloudLoginSession) {
        if (closed) return
        networkFailures = 0
        session = next.takeIf { it.status == CloudLoginSession.Status.Pending }
        issue = when (next.status) {
            CloudLoginSession.Status.Failed -> Issue.Failed
            CloudLoginSession.Status.Expired -> Issue.Expired
            CloudLoginSession.Status.Canceled -> Issue.Canceled
            else -> issue
        }
    }

    fun receiptUnavailable() { if (!closed) issue = Issue.Network }
    fun usable() = !closed && active()

    suspend fun poll(accept: suspend (CloudLoginSession) -> Unit, modeChanged: () -> Unit, expired: () -> Unit) {
        while (usable()) {
            val previous = session ?: return
            val id = previous.pendingId ?: return
            delay(if (networkFailures > 0) minOf(15_000L, 2_000L shl minOf(networkFailures, 3)) else if (polls < 5) 2_000L else 4_000L)
            if (!usable() || session?.pendingId != id) return
            if (busy) continue
            if (previous.expiresAt <= Instant.now()) {
                session = null; issue = Issue.Expired
                scope.launch { cancel(id) }
                return
            }
            try {
                polls++
                val next = repo.cloudLogin(id)
                if (usable() && !busy && session?.pendingId == id) accept(next)
            } catch (e: CancellationException) { throw e }
            catch (_: SessionExpired) { expired(); return }
            catch (e: Exception) {
                if (!usable() || busy || session?.pendingId != id) continue
                when (CloudCode.from(e)) {
                    CloudCode.LoginMissing -> { session = null; issue = Issue.Expired }
                    CloudCode.PlatformManaged -> { modeChanged(); return }
                    else -> networkFailures++
                }
            }
        }
    }

    fun submit(callback: String, accept: suspend (CloudLoginSession) -> Unit, modeChanged: () -> Unit, expired: () -> Unit) {
        val id = session?.pendingId ?: return
        if (!usable() || busy || submitted || session?.flow != CloudLoginSession.Flow.CallbackUrl) return
        if (!CloudLoginSession.validCallback(callback)) { issue = Issue.Callback; return }
        busy = true; issue = null
        scope.launch {
            try {
                val next = try { repo.submitCloudCallback(id, callback) }
                catch (e: CloudFailure) { if (e.code == CloudCode.LoginNotPending) repo.cloudLogin(id) else throw e }
                if (usable()) { submitted = true; accept(next) }
            } catch (e: CancellationException) { throw e }
            catch (_: SessionExpired) { expired() }
            catch (e: Exception) {
                if (usable()) when (CloudCode.from(e)) {
                    CloudCode.InvalidCallback -> issue = Issue.Callback
                    CloudCode.LoginMissing -> { session = null; issue = Issue.Expired }
                    CloudCode.PlatformManaged -> modeChanged()
                    else -> issue = Issue.Network
                }
            } finally { busy = false }
        }
    }

    private suspend fun cancel(id: String) {
        if (active()) try { repo.cancelCloudLogin(id) }
        catch (e: CancellationException) { throw e }
        catch (_: Exception) { /* The server also bounds the lifetime of the session. */ }
    }

    fun close() {
        closed = true
        val id = session?.pendingId
        session = null; issue = null
        if (id != null) scope.launch { cancel(id) }
    }
}

@Composable
private fun CloudLoginDialog(model: AppModel, repo: Repository, agents: List<CloudAgent>, initialEngine: CloudEngine?,
                             dismiss: () -> Unit, modeChanged: () -> Unit, completed: suspend (CloudEngine, CloudCatalog) -> Unit) {
    val state = remember(repo) { CloudLoginState(repo, model.cloudScope) { model.cloudRepository === repo } }
    val context = LocalContext.current
    val clipboard = remember(context) { context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager }
    val clipLabel = remember { UUID.randomUUID().toString() }
    var callback by remember { mutableStateOf("") }
    var copied by remember { mutableStateOf(false) }
    fun clearClip() {
        if (copied && !model.preview && clipboard.primaryClipDescription?.label == clipLabel && android.os.Build.VERSION.SDK_INT >= 28)
            clipboard.clearPrimaryClip()
        copied = false
    }
    val expired = { model.cloudSessionExpired(repo) }
    suspend fun accept(next: CloudLoginSession) {
        if (!state.usable()) return
        if (next.status != CloudLoginSession.Status.Pending || next.flow != CloudLoginSession.Flow.CallbackUrl) callback = ""
        if (next.status != CloudLoginSession.Status.Completed) {
            if (next.deviceCode == null) clearClip()
            state.update(next)
            return
        }
        clearClip()
        val catalog = try { next.agents ?: repo.cloudAgents() }
        catch (e: CancellationException) { throw e }
        catch (_: SessionExpired) { expired(); return }
        catch (_: Exception) { state.update(next); state.receiptUnavailable(); return }
        if (state.usable()) {
            state.update(next)
            completed(next.engine, catalog)
        }
    }
    fun start(engine: CloudEngine) {
        callback = ""; clearClip()
        state.start(engine, ::accept, modeChanged, expired)
    }
    DisposableEffect(state) { onDispose { callback = ""; clearClip(); state.close() } }
    LaunchedEffect(state) { initialEngine?.let(::start) }
    LaunchedEffect(state, state.session?.pendingId, model.foreground) {
        if (model.foreground) state.poll(::accept, modeChanged, expired)
    }
    LaunchedEffect(copied) { if (copied) { delay(60_000); clearClip() } }
    Dialog(onDismissRequest = dismiss, properties = DialogProperties(usePlatformDefaultWidth = false,
        securePolicy = if (model.preview) SecureFlagPolicy.Inherit else SecureFlagPolicy.SecureOn)) {
        Surface(Modifier.widthIn(max = 510.dp).fillMaxWidth(0.92f), shape = LinearTokens.floating,
            color = linear.floating, border = linearFloatingBorder, tonalElevation = 0.dp) {
            Column {
                Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(state.engine?.title ?: model.t("添加可用 Agent", "Add an agent"), Modifier.weight(1f),
                        color = linear.ink, style = MaterialTheme.typography.titleMedium)
                    CloudIcon("×", model.t("取消", "Cancel"), "cloud-cancel-login", click = dismiss)
                }
                HorizontalDivider(color = linear.floatingDivider)
                Column(Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState()).padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(14.dp)) {
                    val session = state.session
                    val browser = session?.browserUrl
                    when {
                        state.engine == null -> CloudAgentList(agents) { start(it.engine) }
                        session != null && browser != null -> {
                            session.instructions?.let { Guidance(model.t(it.zh, it.en)) }
                            val code = session.deviceCode
                            if (code != null) Panel {
                                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                                    Text(code, Modifier.weight(1f).testTag("cloud-device-code"), fontFamily = FontFamily.Monospace, color = linear.ink)
                                    LinearTextButton({
                                        if (!model.preview) clipboard.setPrimaryClip(ClipData.newPlainText(clipLabel, code).apply {
                                            description.extras = PersistableBundle().apply { putBoolean("android.content.extra.IS_SENSITIVE", true) }
                                        })
                                        copied = true
                                    }, Modifier.testTag("cloud-copy-code")) {
                                        Text(if (copied) model.t("已复制", "Copied") else model.t("复制", "Copy"))
                                    }
                                }
                            }
                            LinearPrimaryButton({ if (!model.preview) runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(browser))) } },
                                Modifier.testTag("cloud-browser")) { Text(model.t("在浏览器中授权", "Authorize in browser")) }
                            if (session.flow == CloudLoginSession.Flow.CallbackUrl && !state.submitted) {
                                LinearInput(callback, { if (it.length <= 8192) callback = it }, Modifier.fillMaxWidth().testTag("cloud-callback"),
                                    singleLine = true, placeholder = { Text(model.t("回调链接或授权码", "Callback link or authorization code")) },
                                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
                                    visualTransformation = PasswordVisualTransformation())
                                LinearSecondaryButton({ val value = callback.trim(); callback = ""; state.submit(value, ::accept, modeChanged, expired) },
                                    Modifier.testTag("cloud-submit-callback"), !state.busy && CloudLoginSession.validCallback(callback.trim())) {
                                    Text(model.t("提交", "Submit"))
                                }
                            }
                            if (session.flow != CloudLoginSession.Flow.CallbackUrl || state.submitted || state.busy)
                                LoginStatus(model.t("等待授权…", "Waiting for authorization…"))
                        }
                        session != null || state.busy -> LoginStatus(model.t("正在准备授权页…", "Preparing the authorization page…"))
                    }
                    state.issue?.let { issue ->
                        val message = when (issue) {
                            CloudLoginState.Issue.Failed -> model.t("未能完成登录，请重试。", "Sign-in didn’t complete. Try again.")
                            CloudLoginState.Issue.Expired -> model.cloudError(CloudCode.LoginMissing)
                            CloudLoginState.Issue.Canceled -> model.t("登录已取消。", "Sign-in was canceled.")
                            CloudLoginState.Issue.Callback -> model.cloudError(CloudCode.InvalidCallback)
                            CloudLoginState.Issue.Network -> model.cloudError(CloudCode.Unavailable)
                        }
                        Text(message, Modifier.testTag("cloud-login-error"), color = linear.danger, style = MaterialTheme.typography.bodySmall)
                        val engine = state.engine
                        if (session == null && engine != null) LinearSecondaryButton({ start(engine) }, Modifier.testTag("cloud-retry-login"), enabled = !state.busy) {
                            Text(model.t("重试", "Retry"))
                        }
                    }
                }
            }
        }
    }
}

@Composable private fun LoginStatus(text: String) {
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = linear.muted)
        Guidance(text)
    }
}
