package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.SecureFlagPolicy
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import java.net.URI
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

@Composable
internal fun McpScreen(model: AppModel, wide: Boolean) {
    val api = model.mcp ?: return
    val owner = model.workspace.account?.user_id ?: return
    key(api, owner) {
        val t = model::t
        val scope = rememberCoroutineScope()
        var rows by remember { mutableStateOf<List<McpServer>?>(null) }
        var selected by remember { mutableStateOf<McpServer?>(null) }
        var editor by remember { mutableStateOf<McpServer?>(null) }
        var adding by remember { mutableStateOf(false) }
        val editing = adding || editor != null
        fun closeEditor() {
            editor = null
            adding = false
        }
        var deleting by remember { mutableStateOf(false) }
        var busy by remember { mutableStateOf(false) }
        var error by remember { mutableStateOf("") }
        var stale by remember { mutableStateOf(setOf<String>()) }
        var reload by remember { mutableStateOf(false) }
        var revision by remember { mutableIntStateOf(0) }
        fun run(refresh: Boolean = false, work: suspend () -> Unit) {
            if (busy || model.mcp !== api || model.workspace.account?.user_id != owner) return
            revision++
            busy = true
            error = ""
            scope.launch {
                try { work() }
                catch (e: CancellationException) { throw e }
                catch (e: Exception) {
                    ensureActive()
                    error = e.mcpMessage(t)
                    if (refresh) selected?.let { stale += it.id }
                    if (e is ApiFailure && (e.status == 404 || e.status == 409 && e.body.str("code") != "MCP_NAME_CONFLICT")) {
                        closeEditor()
                        reload = true
                    }
                } finally { busy = false }
            }
        }
        fun publish(next: List<McpServer>) {
            stale = stale.filterTo(mutableSetOf()) { id ->
                val lastSync = rows?.find { it.id == id }?.tools_synced_at
                next.any { it.id == id && it.tools_synced_at == lastSync }
            }
            rows = next
            selected = next.find { it.id == selected?.id }
            reload = false
        }
        fun load() = run { publish(api.list()) }
        fun update(row: McpServer) {
            val old = rows.orEmpty()
            rows = if (old.any { it.id == row.id }) old.map { if (it.id == row.id) row else it } else old + row
            if (selected?.id == row.id || editing) selected = row
            closeEditor()
        }
        LaunchedEffect(model.foreground) {
            if (!model.foreground || editing || deleting || busy) return@LaunchedEffect
            if (rows == null) return@LaunchedEffect load()
            val ticket = revision
            try {
                val next = api.list()
                ensureActive()
                if (ticket == revision && !editing && !deleting && model.mcp === api && rows != next) publish(next)
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { /* Keep the last directory on a transient read failure. */ }
        }
        val detail = selected
        val idle = !busy && !reload
        val menu: @Composable RowScope.() -> Unit = {
            var open by remember { mutableStateOf(false) }
            Box {
                LinearIconAction("⋯", t("更多", "More"), Modifier.testTag("mcp-more"), enabled = idle) { open = true }
                LinearDropdownMenu(open, { open = false }) {
                    LinearDropdownItem(t("编辑", "Edit"), { open = false; error = ""; editor = detail }, Modifier.testTag("mcp-edit"))
                    LinearDropdownItem(t("删除", "Delete"), { open = false; deleting = true },
                        Modifier.testTag("mcp-delete"), danger = true)
                }
            }
        }
        val feedback: @Composable () -> Unit = {
            if (busy && !editing) LinearProgressIndicator(Modifier.fillMaxWidth())
            if (!editing && error.isNotBlank()) {
                McpError(error)
                if (reload || rows.isNullOrEmpty()) {
                    TextButton(::load, Modifier.testTag("mcp-retry")) { Text(t("重新加载", "Reload")) }
                }
            }
        }
        val placeholder: @Composable () -> Unit = {
            Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically)) {
                feedback()
                if (!busy && error.isEmpty() && rows != null) {
                    PageGlyph(Page.Mcp, 32.dp, linear.secondary)
                    val empty = rows.isNullOrEmpty()
                    Text(if (empty) t("暂无 MCP 服务", "No MCP servers yet") else t("选择一个服务", "Select a server"),
                        style = MaterialTheme.typography.titleMedium, color = linear.ink)
                    if (empty) Text(t("启用后，所有派派都能按需使用", "Once enabled, all Pais can use it as needed."),
                        color = linear.secondary, textAlign = TextAlign.Center, style = MaterialTheme.typography.bodyMedium)
                }
            }
        }
        Split(model, wide, detail != null, {
            if (!busy) {
                selected = null
                if (!reload) error = ""
            }
        }, {
            if (!wide && rows.isNullOrEmpty()) placeholder()
            else Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 8.dp, vertical = 6.dp),
                verticalArrangement = Arrangement.spacedBy(2.dp)) {
                if (!wide) feedback()
                rows.orEmpty().forEach { row ->
                    val active = row.id == detail?.id
                    Row(Modifier.fillMaxWidth().sidebarRow(wide, active),
                        verticalAlignment = Alignment.CenterVertically) {
                        Column(Modifier.weight(1f).testTag("mcp-row").clickable(enabled = idle) {
                            error = ""; selected = row
                        }.padding(10.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(row.name, color = if (wide && !active) linear.muted else linear.ink,
                                style = MaterialTheme.typography.titleSmall, fontWeight = if (wide && active) FontWeight.Bold else null,
                                maxLines = 1, overflow = TextOverflow.Ellipsis)
                            Row {
                                Text(URI(row.url).host, Modifier.weight(1f, fill = false), color = linear.secondary,
                                    style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                Text(" · " + toolCount(row, model), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                            }
                            if (row.id in stale) Text(t("刷新失败", "Refresh failed"), color = linear.danger,
                                style = MaterialTheme.typography.bodySmall)
                        }
                        LinearSwitch(row.enabled, { enabled ->
                            run { update(api.save(row, mcpBody(row, row.name, row.url, enabled, null))) }
                        }, Modifier.size(48.dp).testTag("mcp-enabled").semantics { contentDescription = row.name }, idle)
                    }
                }
            }
        }, {
            if (detail != null) key(detail.id) {
                Column(Modifier.fillMaxSize().background(ProfileStyle.canvas), horizontalAlignment = Alignment.CenterHorizontally) {
                    if (wide) PageTopBar(model, detail.name, containerColor = ProfileStyle.canvas, actions = menu)
                    Column(Modifier.widthIn(max = 640.dp).fillMaxWidth().verticalScroll(rememberScrollState()).padding(15.dp),
                        verticalArrangement = Arrangement.spacedBy(14.dp)) {
                        feedback()
                        McpDetails(model, detail, idle, detail.id in stale) {
                            run(refresh = true) {
                                update(api.refresh(detail.id))
                                stale -= detail.id
                            }
                        }
                    }
                }
            }
        }, detailTitle = detail?.name.orEmpty(), page = Page.Mcp, actions = {
            if (wide || detail == null) {
                LinearIconAction("+", t("添加服务", "Add server"), Modifier.testTag("mcp-add"), enabled = idle && rows != null) {
                    error = ""; adding = true
                }
            } else menu()
        }, emptyDetail = placeholder)
        if (editing) McpEditor(model, editor, busy, error, { error = ""; closeEditor() }) { name, url, enabled, headers ->
            run {
                val input = mcpBody(editor, name, url, enabled, headers)
                val saved = api.save(editor, input)
                if (input.has("url") || input.has("headers")) stale -= saved.id
                update(saved)
            }
        }
        if (deleting && detail != null) {
            val close = { deleting = false }
            LinearDialog(close, { Text(t("删除「${detail.name}」？", "Delete “${detail.name}”?")) },
                { Text(t("所有派派都将无法再使用此服务。", "All Pais will lose access to this server.")) },
                { LinearDangerButton({
                    close()
                    run {
                        api.delete(detail.id)
                        rows = rows.orEmpty().filterNot { it.id == detail.id }
                        selected = null
                    }
                }, Modifier.testTag("mcp-confirm")) { Text(t("删除", "Delete")) } },
                { TextButton(close, Modifier.testTag("mcp-cancel")) { Text(t("取消", "Cancel")) } })
        }
    }
}

@Composable
private fun McpError(message: String) {
    Text(message, Modifier.testTag("mcp-error").semantics { liveRegion = LiveRegionMode.Polite },
        color = linear.danger, style = MaterialTheme.typography.bodyMedium)
}

private fun toolCount(row: McpServer, model: AppModel) = row.tools.size.let {
    model.t("$it 个工具", if (it == 1) "1 tool" else "$it tools")
}

@Composable
private fun McpDetails(model: AppModel, row: McpServer, idle: Boolean, stale: Boolean, refresh: () -> Unit) {
    ProfileCard {
        Column(Modifier.padding(15.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(row.url, color = linear.ink, style = MaterialTheme.typography.bodyMedium)
            val date = runCatching {
                Instant.parse(row.tools_synced_at).atZone(ZoneId.systemDefault()).format(DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm"))
            }.getOrDefault("—")
            Text(model.t("上次同步 $date", "Last synced $date"), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
        }
    }
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(toolCount(row, model), Modifier.weight(1f).padding(start = 12.dp), color = linear.secondary)
        TextButton(refresh, Modifier.testTag("mcp-refresh"), enabled = idle) { Text(model.t("检测可用工具", "Discover tools")) }
    }
    if (stale) Text(model.t("刷新失败，显示上次同步的工具。", "Refresh failed. Showing the last synced tools."),
        Modifier.testTag("mcp-stale"), color = linear.secondary)
    if (row.tools.isEmpty()) Text(model.t("暂无工具", "No tools"), Modifier.padding(horizontal = 12.dp), color = linear.secondary)
    else ProfileCard {
        row.tools.forEachIndexed { index, tool ->
            if (index > 0) ProfileDivider()
            Column(Modifier.padding(horizontal = 15.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(tool.name, color = linear.ink, style = MaterialTheme.typography.titleSmall)
                if (tool.description.isNotBlank()) key(tool) {
                    var expanded by remember { mutableStateOf(false) }
                    var overflow by remember { mutableStateOf(false) }
                    Text(tool.description, maxLines = if (expanded) Int.MAX_VALUE else 3, overflow = TextOverflow.Ellipsis,
                        onTextLayout = { if (!expanded) overflow = it.hasVisualOverflow },
                        color = linear.secondary, style = MaterialTheme.typography.bodyMedium)
                    if (overflow) TextButton({ expanded = !expanded }, Modifier.testTag("mcp-expand")) {
                        Text(if (expanded) model.t("收起", "Show less") else model.t("展开", "Show more"))
                    }
                }
            }
        }
    }
}

private enum class HeaderMode { Keep, Replace, Clear }

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun McpEditor(model: AppModel, original: McpServer?, busy: Boolean, error: String, close: () -> Unit,
                      save: (String, String, Boolean, List<Pair<String, String>>?) -> Unit) {
    val t = model::t
    var name by remember { mutableStateOf(original?.name.orEmpty()) }
    var url by remember { mutableStateOf(original?.url.orEmpty()) }
    var enabled by remember { mutableStateOf(original?.enabled ?: true) }
    var mode by remember { mutableStateOf(HeaderMode.Keep) }
    var confirm by remember { mutableStateOf(false) }
    val stored = original?.header_names.orEmpty()
    val fields = remember { mutableStateListOf<Pair<String, String>>() }
    val changedTarget = url.trim() != original?.url
    val probe = changedTarget || mode != HeaderMode.Keep
    val changed = probe || name.trim() != original?.name || enabled != original?.enabled
    fun reset() {
        mode = HeaderMode.Keep
        fields.clear()
    }
    fun clearValues() {
        fields.indices.forEach { fields[it] = fields[it].first to "" }
    }
    LaunchedEffect(model.foreground) { if (!model.foreground) clearValues() }
    val saving by rememberUpdatedState(busy)
    ModalBottomSheet(onDismissRequest = { if (!busy) close() }, containerColor = linear.floating,
        properties = ModalBottomSheetProperties(securePolicy = if (fields.isEmpty()) SecureFlagPolicy.Inherit else SecureFlagPolicy.SecureOn),
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true, confirmValueChange = { !saving || it != SheetValue.Hidden })) {
        Column(Modifier.fillMaxWidth().imePadding().dismissKeyboardOnBlankTap()) {
            LinearTopBar(title = { Text(if (original == null) t("添加服务", "Add server") else t("编辑服务", "Edit server")) },
                navigationIcon = { LinearIconAction("×", t("取消", "Cancel"), enabled = !busy, onClick = close) },
                containerColor = linear.floating, actions = {
                    if (busy) Text(if (probe) t("正在检测…", "Checking…") else t("保存中…", "Saving…"),
                        Modifier.padding(end = 12.dp).semantics { liveRegion = LiveRegionMode.Polite })
                    else TextButton({
                        save(name.trim(), url.trim(), enabled, when (mode) {
                            HeaderMode.Keep -> null
                            HeaderMode.Clear -> emptyList()
                            HeaderMode.Replace -> fields.toList().ifEmpty { return@TextButton }
                        })
                        clearValues()
                    }, Modifier.testTag("mcp-save"), enabled = changed && name.isNotBlank() && url.isNotBlank() &&
                        fields.all { it.first.isNotBlank() && it.second.isNotEmpty() } &&
                        !(mode == HeaderMode.Keep && stored.isNotEmpty() && changedTarget)) { Text(t("保存", "Save")) }
                })
            if (error.isNotEmpty()) Box(Modifier.padding(horizontal = 16.dp)) {
                val hint = if (fields.any { it.second.isEmpty() }) t(" 请重新输入认证值。", " Re-enter header values.") else ""
                McpError(error + hint)
            }
            Column(Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState()).padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)) {
                LinearInput(name, { name = it }, Modifier.fillMaxWidth().testTag("mcp-name"),
                    enabled = !busy, singleLine = true, label = { Text(t("名称", "Name")) })
                LinearInput(url, { if (it != url) reset(); url = it }, Modifier.fillMaxWidth().testTag("mcp-url"),
                    enabled = !busy, singleLine = true, label = { Text(t("公网 HTTPS 地址", "Public HTTPS URL")) },
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri))
                val label = t("启用", "Enabled")
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(label, Modifier.weight(1f), color = linear.ink)
                    LinearSwitch(enabled, { enabled = it }, Modifier.size(48.dp).semantics { contentDescription = label }, !busy)
                }
                Text(t("认证头", "Authentication headers"), color = linear.ink, style = MaterialTheme.typography.titleSmall)
                if (stored.isNotEmpty()) {
                    Text(stored.joinToString(), color = linear.secondary)
                    if (changedTarget && mode == HeaderMode.Keep)
                        Text(t("更改地址后，请全部替换或清空认证头。", "Replace all headers or clear them for the new URL."),
                            color = linear.secondary, style = MaterialTheme.typography.bodySmall)
                    var menu by remember { mutableStateOf(false) }
                    val labels = mapOf(HeaderMode.Keep to t("不修改", "Keep"), HeaderMode.Replace to t("全部替换", "Replace all"),
                        HeaderMode.Clear to t("清空", "Clear all"))
                    Box {
                        TextButton({ menu = true }, Modifier.testTag("mcp-mode"), enabled = !busy) {
                            Text(labels.getValue(mode) + " ▾")
                        }
                        LinearDropdownMenu(menu, { menu = false }) {
                            labels.forEach { (next, text) ->
                                LinearDropdownItem(text, {
                                    menu = false
                                    if (next == HeaderMode.Clear) confirm = true
                                    else if (mode != next) {
                                        reset()
                                        mode = next
                                        if (mode == HeaderMode.Replace) fields.add("Authorization" to "")
                                    }
                                }, Modifier.testTag("mcp-$next"), selected = mode == next, enabled = !changedTarget || next != HeaderMode.Keep)
                            }
                        }
                    }
                }
                fields.forEachIndexed { index, (key, value) ->
                    val reveal = remember { BringIntoViewRequester() }
                    LaunchedEffect(Unit) { reveal.bringIntoView() }
                    Row(verticalAlignment = Alignment.Bottom) {
                        LinearInput(key, { fields[index] = it to value }, Modifier.weight(1f).testTag("mcp-key-$index"),
                            enabled = !busy, singleLine = true, label = { Text(t("头名称", "Header name")) })
                        if (stored.isEmpty() || fields.size > 1) {
                            LinearIconAction("×", t("移除认证头", "Remove header"), enabled = !busy) {
                                fields.removeAt(index)
                                if (fields.isEmpty()) reset()
                            }
                        }
                    }
                    LinearInput(value, { fields[index] = key to it },
                        Modifier.fillMaxWidth().bringIntoViewRequester(reveal).testTag("mcp-value-$index"),
                        enabled = !busy, singleLine = true, label = { Text(t("认证值", "Header value")) },
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                        visualTransformation = PasswordVisualTransformation())
                }
                if ((stored.isEmpty() || mode == HeaderMode.Replace) && fields.size < 8)
                    TextButton({
                        fields.add((if (fields.isEmpty()) "Authorization" else "") to "")
                        mode = HeaderMode.Replace
                    }, Modifier.testTag("mcp-add-header"), enabled = !busy) {
                        Text(t("添加认证头", "Add header"), Modifier.fillMaxWidth())
                    }
            }
        }
    }
    if (confirm) Confirm(model, t("清空认证头？", "Clear all headers?"),
        t("保存后，此服务将不再使用认证头。", "Saving will remove all authentication headers from this server."),
        { confirm = false }, { reset(); mode = HeaderMode.Clear })
}
