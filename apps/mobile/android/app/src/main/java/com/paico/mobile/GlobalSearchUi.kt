@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.paico.mobile

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.DialogProperties
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

@Composable
internal fun GlobalSearchAction(model: AppModel, compact: Boolean = false) {
    val label = model.t("全局搜索", "Search workspace")
    val color = linear.secondary
    Box(
        Modifier.size(48.dp)
            .clip(LinearTokens.md)
            .testTag("global-search-open")
            .clickable(role = Role.Button) {
                model.focusSearch = true
                if (compact) model.globalSearchOpen = true else model.page = Page.Search
            }
            .semantics { contentDescription = label },
        contentAlignment = Alignment.Center
    ) {
        Canvas(Modifier.size(if (compact) 17.dp else 18.dp)) {
            val stroke = 1.65.dp.toPx()
            val center = Offset(size.width * 0.42f, size.height * 0.42f)
            drawCircle(color, size.width * 0.29f, center, style = Stroke(stroke))
            drawLine(
                color, Offset(size.width * 0.64f, size.height * 0.64f),
                Offset(size.width * 0.87f, size.height * 0.87f), stroke, StrokeCap.Round
            )
        }
    }
}

private fun SearchScope.label(model: AppModel) = when (this) {
    SearchScope.All -> model.t("全部", "All")
    SearchScope.Messages -> model.t("消息", "Messages")
    SearchScope.Sessions -> model.t("会话", "Chats")
    SearchScope.Tasks -> model.t("任务", "Tasks")
}

private fun searchChannelLabel(model: AppModel, value: String?) = when (value) {
    "manual" -> model.t("工作台", "Workspace")
    "feishu", "wechat", "webhook" -> connectorKindLabel(model, value)
    else -> model.t("全部渠道", "All channels")
}

@Composable
private fun SearchChip(
    tag: String, label: String, active: Boolean, enabled: Boolean = true,
    removable: Boolean = false, tab: Boolean = false, onClick: () -> Unit
) {
    val tint = if (active) linear.ink else linear.secondary
    Box(Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp).testTag(tag)
        .semantics { selected = active }.clickable(enabled, role = if (tab) Role.Tab else Role.Button, onClick = onClick),
        contentAlignment = Alignment.Center) {
        Row(Modifier.then(if (active && !tab) Modifier.background(linear.selectionBg, LinearTokens.sm) else Modifier)
            .padding(horizontal = 10.dp, vertical = 7.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(label, Modifier.widthIn(max = 144.dp), maxLines = 1, overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.labelLarge, color = tint,
                fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal)
            if (removable) Text("×", Modifier.padding(start = 7.dp), style = MaterialTheme.typography.labelLarge, color = tint)
        }
        if (tab && active) Spacer(Modifier.align(Alignment.BottomCenter).size(22.dp, 2.dp).background(linear.link))
    }
}

@Composable
private fun SearchFilters(
    model: AppModel, options: SearchOptions, inDialog: Boolean, close: () -> Unit, apply: (SearchOptions) -> Unit
) {
    var draft by remember { mutableStateOf(options) }
    val content: @Composable ColumnScope.() -> Unit = {
        Text(model.t("范围", "Scope"), style = MaterialTheme.typography.titleMedium)
        FlowRow {
            SearchScope.entries.forEach { item ->
                SearchChip("search-filter-${item.wire}", item.label(model), draft.scope == item) {
                    draft = draft.copy(scope = item)
                }
            }
        }
        Text(model.t("派派", "Pai"), style = MaterialTheme.typography.titleMedium)
        FlowRow {
            SearchChip("search-member-all", model.t("全部派派", "All Pais"), draft.botId == null) {
                draft = draft.copy(botId = null)
            }
            model.workspace.bots.filter { it.deletingAt.isEmpty() }.forEach { bot ->
                SearchChip("search-member-${bot.id}", model.memberName(bot), draft.botId == bot.id) {
                    draft = draft.copy(botId = bot.id)
                }
            }
        }
        Text(model.t("渠道", "Channel"), style = MaterialTheme.typography.titleMedium)
        FlowRow {
            (listOf(null) + searchChannels).forEach { value ->
                SearchChip("search-channel-${value ?: "all"}", searchChannelLabel(model, value), draft.connector == value) {
                    draft = draft.copy(connector = value)
                }
            }
        }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
            LinearTextButton({ draft = SearchOptions(options.query) }, Modifier.heightIn(min = 48.dp)) {
                Text(model.t("重置", "Reset"))
            }
            LinearPrimaryButton({ apply(draft) }, Modifier.weight(1f).heightIn(min = 48.dp).testTag("search-apply")) {
                Text(model.t("应用", "Apply"))
            }
        }
    }
    val title = model.t("筛选", "Filters")
    if (inDialog) {
        // Keep filters in the same safe pane as the results on hinged devices.
        BackHandler(onBack = close)
        Column(Modifier.fillMaxSize()) {
            LinearTopBar(title = { Text(title) }, containerColor = Color.Transparent,
                navigationIcon = {
                    LinearIconAction("‹", model.t("返回", "Back"), Modifier.testTag("search-filter-close"), onClick = close)
                })
            Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp), content = content)
        }
    } else DeviceSheet(model, title, close, closeTag = "search-filter-close", content = content)
}

@Composable
private fun FilterAction(model: AppModel, active: Boolean, enabled: Boolean, open: () -> Unit) {
    val tint = if (active) linear.link else linear.secondary
    val label = model.t("筛选", "Filters")
    val state = if (active) model.t("已筛选", "Applied") else model.t("未筛选", "Not applied")
    IconButton(open, Modifier.size(48.dp).testTag("search-filters").semantics {
        contentDescription = label
        stateDescription = state
    }, enabled = enabled) {
        FilterGlyph(tint)
    }
}

@Composable
internal fun FilterGlyph(tint: Color) {
    Canvas(Modifier.size(22.dp)) {
        val s = size.width / 24
        for ((x, y) in listOf(14f to 7f, 9f to 17f)) {
            drawLine(tint, Offset(3*s, y*s), Offset((x-2.6f)*s, y*s), 1.8f*s, StrokeCap.Round)
            drawLine(tint, Offset((x+2.6f)*s, y*s), Offset(21*s, y*s), 1.8f*s, StrokeCap.Round)
            drawCircle(tint, 2.6f*s, Offset(x*s, y*s), style = Stroke(1.8f*s))
        }
    }
}

// The phone page and the wide dialog share one cursor, including when a window changes size.
internal class SearchSession(private val state: MutableState<SearchOptions>, val list: LazyListState) {
    var returnPage = Page.Bots
    var result by mutableStateOf<Result<SearchResponse>?>(null)
    var retry by mutableIntStateOf(0)
    var selected by mutableStateOf<String?>(null)
    var options: SearchOptions
        get() = state.value
        set(value) {
            if (value != state.value) {
                selected = null
                list.requestScrollToItem(0)
            }
            state.value = value
        }
}

@Composable
internal fun rememberSearchSession(model: AppModel): SearchSession {
    val state = rememberSaveable(stateSaver = listSaver<SearchOptions, Any?>(
        save = { listOf(it.query, it.scope, it.botId, it.connector) },
        restore = { SearchOptions(it[0] as String, it[1] as SearchScope, it[2] as String?, it[3] as String?) }
    )) { mutableStateOf(SearchOptions("")) }
    val list = rememberLazyListState()
    val session = remember { SearchSession(state, list) }
    // One request across the phone page and tablet dialog, including an in-flight resize.
    val request = if (model.globalSearchOpen || model.page == Page.Search) session.options.copy(scope = SearchScope.All) else null
    LaunchedEffect(request, session.retry) {
        session.result = null
        if (request?.valid != true) return@LaunchedEffect
        delay(225)
        session.result = try {
            Result.success(model.search(request))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Result.failure(e)
        }
    }
    return session
}

@Composable
internal fun GlobalSearchScreen(model: AppModel, session: SearchSession, wide: Boolean) {
    ReportDetailVisibility(false)
    if (!wide) GlobalSearchBody(model, session, modifier = Modifier.background(linear.canvas).testTag("global-search-screen"))
}

@Composable
internal fun GlobalSearchDialog(model: AppModel, session: SearchSession, safePane: PaddingValues) {
    val close: () -> Unit = { model.globalSearchOpen = false }
    KeyboardDismissDialog(onDismissRequest = close, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        BoxWithConstraints(Modifier.fillMaxSize().padding(safePane), contentAlignment = Alignment.Center) {
            val wide = maxWidth >= 768.dp
            val color = if (wide) linear.floating else linear.canvas
            Surface(
                modifier = (if (wide) Modifier.width(minOf(720.dp, maxWidth * .86f)).fillMaxHeight(.82f)
                    else Modifier.fillMaxSize()).testTag("global-search-dialog"),
                shape = if (wide) LinearTokens.floating else RoundedCornerShape(0.dp),
                color = color, border = if (wide) linearFloatingBorder else null,
                shadowElevation = if (wide) 14.dp else 0.dp, tonalElevation = 0.dp
            ) {
                GlobalSearchBody(model, session, close = close, floating = wide)
            }
        }
    }
}

@Composable
private fun GlobalSearchBody(
    model: AppModel, session: SearchSession, modifier: Modifier = Modifier, close: (() -> Unit)? = null, floating: Boolean = false
) {
    val options = session.options
    val (query, scope, botId, channel) = options
    var showFilters by remember { mutableStateOf(false) }
    var opening by remember { mutableStateOf(false) }
    var openError by remember { mutableStateOf<String?>(null) }
    val bot = model.workspace.bots.find { it.id == botId && it.deletingAt.isEmpty() }
    LaunchedEffect(botId, bot) {
        if (botId != null && bot == null) session.options = session.options.copy(botId = null)
    }
    val filtered = scope != SearchScope.All || bot != null || channel != null
    val list = session.list
    val failure = session.result?.isFailure == true
    val actions = rememberCoroutineScope()
    val focus = remember { FocusRequester() }
    val keyboard = LocalSoftwareKeyboardController.current
    val focusManager = LocalFocusManager.current
    fun dismissKeyboard() {
        keyboard?.hide()
        focusManager.clearFocus()
    }
    fun setOptions(next: SearchOptions) {
        session.options = next
        openError = null
    }
    fun choose(hit: SearchHit) {
        if (opening) return
        opening = true
        openError = null
        dismissKeyboard()
        actions.launch {
            try {
                model.openSearchHit(hit)
                session.selected = hit.stableId
                if (hit !is SearchHit.TaskHit) model.searchConversation = model.selection
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (e is ApiFailure && e.status in setOf(403, 404)) {
                    openError = model.t("该结果已不存在或无法访问，已刷新搜索。", "This result is no longer available. Search refreshed.")
                    session.retry++
                } else openError = model.t("暂时无法打开，请重试。", "Couldn't open the result. Try again.")
            } finally { opening = false }
        }
    }
    if (showFilters) {
        SearchFilters(model, options, close != null, { showFilters = false }) {
            setOptions(it)
            showFilters = false
        }
        if (close != null) return
    }
    val shortHeight = with(LocalDensity.current) { 405.dp.roundToPx() }
    var short by remember { mutableStateOf(false) }
    Column(modifier.fillMaxSize().imePadding().onSizeChanged { short = it.height < shortHeight }) {
        val filter = @Composable {
            FilterAction(model, filtered, !opening) { dismissKeyboard(); showFilters = true }
        }
        if (close == null) PageTopBar(model, pageTitle(model, Page.Search), back = { model.page = session.returnPage }) { filter() }
        else LinearTopBar(
            title = { Text(model.t("搜索", "Search")) },
            containerColor = if (floating) linear.floating else linear.canvas,
            navigationIcon = { LinearIconAction("‹", model.t("关闭搜索", "Close search"), onClick = close) },
            actions = { filter() }
        )
        LinearInput(
            value = query,
            onValueChange = { setOptions(options.copy(query = it)) },
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp)
                .fillMaxWidth().focusRequester(focus).testTag("global-search-query"),
            enabled = !opening, singleLine = true,
            placeholder = { Text(model.t("搜索消息、会话、任务", "Search messages, chats, tasks"),
                maxLines = 1, overflow = TextOverflow.Ellipsis) },
            trailingIcon = if (query.isNotEmpty() && !opening) ({
                LinearIconAction("×", model.t("清空搜索", "Clear search"), modifier = Modifier.size(48.dp).testTag("global-search-clear")) {
                    setOptions(options.copy(query = ""))
                }
            }) else null,
            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
            keyboardActions = KeyboardActions(onSearch = { dismissKeyboard() })
        )
        LaunchedEffect(Unit) {
            if (model.focusSearch) {
                model.focusSearch = false
                focus.requestFocus()
                keyboard?.show()
            }
        }
        val result = session.result?.getOrNull()
        val hasResults = result != null && result.hits(scope).isNotEmpty()
        val tabs = !short && result != null && result.count(SearchScope.All) > 0
        if ((filtered && !tabs) || bot != null || channel != null) Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Row(Modifier.weight(1f).horizontalScroll(rememberScrollState()).testTag("search-filter-row"),
                horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                if (!tabs && scope != SearchScope.All) SearchChip("search-clear-scope", scope.label(model), true, !opening, removable = true) {
                    setOptions(options.copy(scope = SearchScope.All))
                }
                if (bot != null) SearchChip("search-clear-member", model.memberName(bot), true, !opening, removable = true) {
                    setOptions(options.copy(botId = null))
                }
                if (channel != null) SearchChip("search-clear-channel", searchChannelLabel(model, channel), true, !opening, removable = true) {
                    setOptions(options.copy(connector = null))
                }
            }
            LinearTextButton({ setOptions(SearchOptions(query)) }, Modifier.heightIn(min = 48.dp).testTag("search-clear-filters"), enabled = !opening) {
                Text(model.t("清除", "Clear all"))
            }
        }
        if (opening || (options.valid && !failure && result == null)) LinearProgressBar(Modifier.fillMaxWidth().testTag("search-progress"))
        openError?.let {
            Text(it, Modifier.padding(horizontal = 16.dp, vertical = 8.dp).testTag("search-open-error"),
                color = linear.danger, style = MaterialTheme.typography.bodySmall)
        }
        if (tabs) {
            Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 12.dp)) {
                SearchScope.entries.forEach { item ->
                    SearchChip("search-scope-${item.wire}", "${item.label(model)} ${result.count(item)}", scope == item, !opening, tab = true) {
                        setOptions(options.copy(scope = item))
                    }
                }
            }
        }
        when {
            options.normalized.isEmpty() -> RiverEmpty(model, River.Lookout, model.t("想找什么？", "What are you looking for?"),
                Modifier.weight(1f).testTag("search-empty"))
            !options.valid -> EmptyState(model.t("请输入 1–200 个字符", "Enter 1–200 characters"), Modifier.weight(1f).testTag("search-length-error"))
            failure -> Column(
                Modifier.weight(1f).fillMaxWidth(), verticalArrangement = Arrangement.Center,
                horizontalAlignment = Alignment.CenterHorizontally
            ) {
                Text(model.t("搜索失败，请重试", "Couldn't search. Try again."), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                LinearTextButton(onClick = { session.retry++ }, modifier = Modifier.testTag("search-retry")) { Text(model.t("重试", "Retry")) }
            }
            result == null -> Spacer(Modifier.weight(1f))
            !hasResults -> RiverEmpty(model, River.Drift,
                if (filtered) model.t("没有符合条件的结果", "No matching results") else model.t("没有找到相关内容", "No results"),
                Modifier.weight(1f).testTag("search-no-results"),
                if (filtered) null else model.t("换个关键词试试", "Try another keyword"))
            else -> {
                LazyColumn(Modifier.weight(1f).fillMaxWidth().testTag("search-results"),
                    state = list, contentPadding = PaddingValues(bottom = 16.dp)) {
                    scope.groups.forEach { group ->
                        val hits = result.hits(group)
                        if (hits.isNotEmpty()) {
                            if (scope == SearchScope.All) item("heading-${group.wire}") {
                                Text("${group.label(model)}  ${result.count(group)}",
                                    Modifier.padding(start = 16.dp, top = 16.dp, bottom = 2.dp),
                                    color = linear.secondary, style = MaterialTheme.typography.labelLarge)
                            }
                            items(hits, key = { it.stableId }) { hit -> SearchResultRow(model, hit, !opening, session.selected == hit.stableId) { choose(hit) } }
                            if (result.hasMore[group.wire] == true) item("more-${group.wire}") {
                                Text(model.t("仅显示前 ${hits.size} 条，请缩小关键词", "Showing the first ${hits.size}. Narrow your search."),
                                    Modifier.padding(horizontal = 16.dp, vertical = 10.dp),
                                    style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                            }
                        }
                    }
                }
            }
        }
    }
}

private fun searchDate(model: AppModel, value: String): String = runCatching {
    val locale = if (model.display.english()) Locale.ENGLISH else Locale.SIMPLIFIED_CHINESE
    DateTimeFormatter.ofPattern(if (model.display.english()) "MMM d, HH:mm" else "M月d日 HH:mm", locale)
        .withZone(ZoneId.systemDefault()).format(Instant.parse(value))
}.getOrDefault("")

@Composable
private fun SearchResultRow(model: AppModel, hit: SearchHit, enabled: Boolean, isSelected: Boolean, open: () -> Unit) {
    val title: String
    val snippet: String
    val source: String
    val time: String
    val bot: Bot?
    val titleHit = hit is SearchHit.SessionHit || (hit is SearchHit.TaskHit && hit.matchedField == "title" && hit.snippet == hit.title)
    fun currentTitle(botId: String, id: String, fallback: String) =
        model.book.sessions.find { it.id == id && it.botId == botId && it.hasTitleTarget(model.workspaceAccount?.user_id) }
            ?.title?.ifBlank { fallback } ?: fallback
    fun attribution(name: String, connector: String, closedAt: String, author: String? = null) =
        listOfNotNull(author, name, searchChannelLabel(model, connector.ifBlank { "manual" }),
            if (closedAt.isNotBlank()) model.t("已关闭", "Closed") else null).joinToString(" · ")
    when (hit) {
        is SearchHit.MessageHit -> {
            bot = model.workspace.bots.find { it.id == hit.botId }
            title = currentTitle(hit.botId, hit.sessionId, hit.sessionTitle).ifBlank { model.t("新会话", "New conversation") }
            snippet = hit.snippet
            source = attribution(hit.botName, hit.connector, hit.closedAt, if (hit.role == "user") model.t("你", "You") else null)
            time = hit.createdAt
        }
        is SearchHit.SessionHit -> {
            bot = model.workspace.bots.find { it.id == hit.botId }
            title = currentTitle(hit.botId, hit.id, hit.title)
            snippet = hit.preview
            source = attribution(hit.botName, hit.connector, hit.closedAt)
            time = hit.lastMessageAt
        }
        is SearchHit.TaskHit -> {
            bot = model.workspace.bots.find { it.id == hit.botId }
            title = hit.title
            snippet = if (titleHit) "" else hit.snippet
            source = listOfNotNull(hit.code.takeUnless { hit.matchedField == "code" },
                taskStatusLabel(model, hit.status), bot?.let(model::memberName)).joinToString(" · ")
            time = hit.updatedAt
        }
    }
    val emphasis = SpanStyle(color = linear.link, fontWeight = FontWeight.SemiBold)
    Row(Modifier.fillMaxWidth().testTag("search-hit-${hit.stableId}")
        .semantics { selected = isSelected }.background(if (isSelected) linear.selectionBg else Color.Transparent)
        .clickable(enabled = enabled, onClick = open)
        .padding(horizontal = 16.dp, vertical = 11.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        if (bot != null) Avatar(model, bot, size = 24.dp)
        else PageGlyph(if (hit is SearchHit.TaskHit) Page.Tasks else Page.Bots, size = 24.dp, tint = linear.secondary)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                val originalTitle = hit !is SearchHit.SessionHit || hit.title == title
                Text(searchAnnotated(title, if (titleHit && originalTitle) hit.ranges else emptyList(), emphasis), Modifier.weight(1f),
                    style = MaterialTheme.typography.titleMedium, color = linear.ink,
                    maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(searchDate(model, time), style = MaterialTheme.typography.labelSmall, color = linear.secondary, maxLines = 1)
            }
            if (snippet.isNotBlank()) Text(searchAnnotated(snippet, if (titleHit) emptyList() else hit.ranges, emphasis),
                color = linear.muted, style = MaterialTheme.typography.bodyMedium,
                maxLines = if (titleHit) 2 else 3, overflow = TextOverflow.Ellipsis)
            Text(source, color = linear.secondary, style = MaterialTheme.typography.labelMedium)
        }
    }
    HorizontalDivider(Modifier.padding(start = 52.dp, end = 16.dp), color = linear.hairline)
}
