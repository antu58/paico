@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.skiff.mobile

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.testTag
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
            .clickable(role = Role.Button) { model.globalSearchOpen = true }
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
    SearchScope.Projects -> model.t("项目", "Projects")
}

private fun searchChannelLabel(model: AppModel, value: String?) = when (value) {
    "manual" -> model.t("工作台", "Workspace")
    "feishu", "wechat", "webhook" -> connectorKindLabel(model, value)
    else -> model.t("全部渠道", "All channels")
}

@Composable
private fun SearchFilter(
    tag: String, text: String, selected: Boolean, enabled: Boolean,
    options: List<Pair<String?, String>>, onSelect: (String?) -> Unit
) {
    var expanded by remember { mutableStateOf(false) }
    Box {
        LinearFilterPill(
            label = text, selected = selected, enabled = enabled,
            trailingChevron = true,
            onClick = { expanded = true },
            modifier = Modifier.testTag("search-filter-$tag")
        )
        LinearDropdownMenu(expanded = expanded, onDismissRequest = { expanded = false }, modifier = Modifier.heightIn(max = 320.dp)) {
            options.forEach { (value, label) ->
                LinearDropdownItem(
                    text = label, enabled = enabled,
                    modifier = Modifier.testTag("search-$tag-${value ?: "all"}"),
                    onClick = { expanded = false; onSelect(value) }
                )
            }
        }
    }
}

@Composable
internal fun GlobalSearchScreen(model: AppModel, wide: Boolean = false) {
    ReportDetailVisibility(false)
    Column(
        Modifier.fillMaxSize().background(linear.canvas).imePadding().testTag("global-search-screen")
    ) {
        if (!wide) {
            PageTopBar(model, pageTitle(model, Page.Search))
        }
        GlobalSearchBody(model = model, autoFocus = false, modifier = Modifier.fillMaxWidth().weight(1f))
    }
}

@Composable
internal fun GlobalSearchDialog(model: AppModel) {
    val close: () -> Unit = { model.globalSearchOpen = false }
    KeyboardDismissDialog(onDismissRequest = close, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        BoxWithConstraints(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            val wide = maxWidth >= 768.dp
            Surface(
                modifier = if (wide) Modifier.widthIn(max = 720.dp).fillMaxWidth(0.86f).fillMaxHeight(0.82f).testTag("global-search-dialog")
                else Modifier.fillMaxSize().testTag("global-search-dialog"),
                shape = if (wide) LinearTokens.floating else RoundedCornerShape(0.dp),
                color = if (wide) linear.floating else linear.canvas,
                border = if (wide) linearFloatingBorder else null,
                shadowElevation = if (wide) 14.dp else 0.dp,
                tonalElevation = 0.dp
            ) {
                Column(Modifier.fillMaxSize().imePadding()) {
                    LinearTopBar(
                        title = { Text(model.t("搜索", "Search")) },
                        windowInsets = WindowInsets(0, 0, 0, 0),
                        containerColor = if (wide) linear.floating else linear.canvas,
                        navigationIcon = { LinearIconAction("‹", model.t("关闭搜索", "Close search"), modifier = Modifier.size(48.dp), onClick = close) }
                    )
                    GlobalSearchBody(model = model, autoFocus = true, modifier = Modifier.fillMaxWidth().weight(1f))
                }
            }
        }
    }
}

@Composable
private fun GlobalSearchBody(model: AppModel, autoFocus: Boolean, modifier: Modifier = Modifier) {
    var query by rememberSaveable { mutableStateOf("") }
    var scope by rememberSaveable { mutableStateOf(SearchScope.All) }
    var botId by rememberSaveable { mutableStateOf<String?>(null) }
    var channel by rememberSaveable { mutableStateOf<String?>(null) }
    var retry by remember { mutableIntStateOf(0) }
    var opening by remember { mutableStateOf(false) }
    var openError by remember { mutableStateOf<String?>(null) }
    val search = SearchOptions(query, scope, botId, channel)
    var response by remember(search, retry) { mutableStateOf<SearchResponse?>(null) }
    var failure by remember(search, retry) { mutableStateOf<Throwable?>(null) }
    var loading by remember(search, retry) { mutableStateOf(search.valid) }
    val actions = rememberCoroutineScope()
    val focus = remember { FocusRequester() }
    val keyboard = LocalSoftwareKeyboardController.current
    val focusManager = LocalFocusManager.current
    LaunchedEffect(search, retry) {
        if (!search.valid) return@LaunchedEffect
        try {
            delay(225)
            response = model.search(search)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failure = e
        } finally {
            loading = false
        }
    }
    fun choose(hit: SearchHit) {
        if (opening) return
        opening = true
        openError = null
        keyboard?.hide()
        focusManager.clearFocus()
        actions.launch {
            try {
                model.openSearchHit(hit)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (e is ApiFailure && e.status in setOf(403, 404)) {
                    openError = model.t("该结果已不存在或无法访问，已刷新搜索。", "This result is no longer available. Search refreshed.")
                    retry++
                } else openError = model.t("暂时无法打开，请重试。", "Couldn't open this result. Try again.")
            } finally { opening = false }
        }
    }
    Column(modifier) {
        LinearInput(
            value = query,
            onValueChange = { query = it; openError = null },
            modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp)
                .fillMaxWidth().focusRequester(focus).testTag("global-search-query"),
            enabled = !opening, singleLine = true,
            placeholder = { Text(model.t("搜索消息、会话、项目", "Search messages, chats, projects"), maxLines = 1) },
            trailingIcon = if (query.isNotEmpty() && !opening) ({
                LinearIconAction("×", model.t("清空搜索", "Clear search"), modifier = Modifier.size(48.dp).testTag("global-search-clear")) { query = ""; openError = null }
            }) else null,
            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
            keyboardActions = KeyboardActions(onSearch = { keyboard?.hide(); focusManager.clearFocus() })
        )
        if (autoFocus) {
            LaunchedEffect(Unit) { focus.requestFocus() }
        }
        Row(
            Modifier.fillMaxWidth().horizontalScroll(rememberScrollState())
                .padding(start = 14.dp, end = 14.dp, bottom = 10.dp)
                .testTag("search-filter-row"),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            SearchScope.entries.forEach { item ->
                val count = response?.takeIf { scope == SearchScope.All || scope == item }?.count(item)
                LinearFilterPill(
                    label = item.label(model) + (count?.let { " $it" } ?: ""),
                    selected = item == scope,
                    enabled = !opening,
                    onClick = { scope = item; openError = null },
                    modifier = Modifier.testTag("search-scope-${item.wire}")
                )
            }
            Spacer(Modifier.width(2.dp))
            SearchFilter(
                "member",
                botId?.let { model.memberName(it) }.orEmpty().ifBlank { model.t("全部派派", "All Pais") },
                botId != null, !opening,
                listOf(null to model.t("全部派派", "All Pais")) + model.workspace.bots.map { it.id to model.memberName(it) }
            ) { botId = it; openError = null }
            SearchFilter(
                "channel",
                searchChannelLabel(model, channel),
                channel != null, !opening,
                listOf(null, "manual", "feishu", "wechat", "webhook").map { it to searchChannelLabel(model, it) }
            ) { channel = it; openError = null }
        }
        HorizontalDivider(color = linear.border)
        if (loading || opening) LinearProgressBar(Modifier.fillMaxWidth().testTag("search-progress"))
        openError?.let {
            Text(
                it, Modifier.padding(horizontal = 14.dp, vertical = 10.dp).testTag("search-open-error"),
                color = linear.danger, style = MaterialTheme.typography.bodySmall
            )
        }
        val result = response
        when {
            search.normalized.isEmpty() -> EmptyState(model.t("搜索工作台", "Search your workspace"), Modifier.weight(1f).testTag("search-empty"))
            !search.valid -> EmptyState(model.t("请输入 1–200 个字符", "Enter 1–200 characters"), Modifier.weight(1f).testTag("search-length-error"))
            failure != null -> Column(
                Modifier.weight(1f).fillMaxWidth(),
                verticalArrangement = Arrangement.Center,
                horizontalAlignment = Alignment.CenterHorizontally
            ) {
                Text(model.t("搜索失败，请重试", "Couldn't search. Try again."), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                LinearTextButton(onClick = { retry++ }, modifier = Modifier.testTag("search-retry")) { Text(model.t("重试", "Retry")) }
            }
            result == null -> Spacer(Modifier.weight(1f))
            result.hits(scope).isEmpty() -> EmptyState(model.t("未找到结果", "No results"), Modifier.weight(1f).testTag("search-no-results"))
            else -> LazyColumn(
                Modifier.weight(1f).fillMaxWidth().testTag("search-results"),
                contentPadding = PaddingValues(bottom = 16.dp)
            ) {
                scope.groups.forEach { group ->
                    val hits = result.hits(group)
                    if (hits.isNotEmpty()) {
                        item("heading-${group.wire}") {
                            Text(
                                "${group.label(model)} · ${result.count(group)}",
                                Modifier.padding(horizontal = 16.dp, vertical = 10.dp), color = linear.secondary,
                                style = MaterialTheme.typography.labelMedium, fontWeight = FontWeight.SemiBold
                            )
                        }
                        items(hits, key = { it.stableId }) { hit -> SearchResultRow(model, hit, !opening) { choose(hit) } }
                        if (result.hasMore[group.wire] == true) item("more-${group.wire}") {
                            Text(
                                model.t("仅显示前 ${hits.size} 条，请缩小关键词", "Showing the first ${hits.size}. Narrow your search."),
                                Modifier.padding(horizontal = 16.dp, vertical = 10.dp),
                                style = MaterialTheme.typography.bodySmall, color = linear.secondary
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun SearchHighlighted(text: String, ranges: List<SearchRange>, title: Boolean = false) {
    val style = SpanStyle(
        color = linear.link, background = linear.link.copy(alpha = 0.14f),
        fontWeight = FontWeight.SemiBold
    )
    Text(
        searchAnnotated(text, ranges, style),
        style = if (title) MaterialTheme.typography.titleSmall else MaterialTheme.typography.bodySmall,
        color = linear.ink,
        modifier = Modifier.fillMaxWidth()
    )
}

private fun searchDate(model: AppModel, value: String): String = runCatching {
    val locale = if (model.display.english()) Locale.ENGLISH else Locale.SIMPLIFIED_CHINESE
    DateTimeFormatter.ofPattern(if (model.display.english()) "MMM d, HH:mm" else "M月d日 HH:mm", locale)
        .withZone(ZoneId.systemDefault()).format(Instant.parse(value))
}.getOrDefault("")

@Composable
private fun SearchSourceBadges(model: AppModel, connector: String, closedAt: String) {
    if (connector in listOf("feishu", "wechat", "webhook")) LinearStatus(searchChannelLabel(model, connector))
    if (closedAt.isNotBlank()) LinearStatus(model.t("已关闭", "Closed"))
}

@Composable
private fun SearchResultRow(model: AppModel, hit: SearchHit, enabled: Boolean, open: () -> Unit) {
    Column(
        Modifier.fillMaxWidth().testTag("search-hit-${hit.stableId}").clickable(enabled = enabled, onClick = open)
            .padding(horizontal = 16.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp)
    ) {
        when (hit) {
            is SearchHit.MessageHit -> {
                Text(
                    "${hit.botName} · ${hit.sessionTitle.ifBlank { model.t("新会话", "New conversation") }}",
                    style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis, color = linear.ink
                )
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    SearchSourceBadges(model, hit.connector, hit.closedAt)
                    Text(
                        if (hit.role == "user") model.t("你", "You") else model.t("派派", "Pai"),
                        style = MaterialTheme.typography.labelSmall, color = linear.secondary
                    )
                    Spacer(Modifier.weight(1f))
                    Text(searchDate(model, hit.createdAt), style = MaterialTheme.typography.labelSmall, color = linear.secondary, maxLines = 1)
                }
                SearchHighlighted(hit.snippet, hit.ranges)
            }
            is SearchHit.SessionHit -> {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        hit.botName, style = MaterialTheme.typography.labelMedium,
                        color = linear.secondary, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis
                    )
                    SearchSourceBadges(model, hit.connector, hit.closedAt)
                    Text(searchDate(model, hit.lastMessageAt), style = MaterialTheme.typography.labelSmall, color = linear.secondary, maxLines = 1)
                }
                SearchHighlighted(hit.title, hit.ranges, title = true)
                if (hit.preview.isNotBlank()) Text(
                    hit.preview, color = linear.secondary, style = MaterialTheme.typography.bodySmall,
                    maxLines = 2, overflow = TextOverflow.Ellipsis
                )
            }
            is SearchHit.ProjectHit -> {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    LinearStatus(hit.code)
                    Text(hit.name, modifier = Modifier.weight(1f), style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    val field = when (hit.matchedField) {
                        "code" -> model.t("编号", "Code")
                        "task_code" -> model.t("任务编号", "Task code")
                        "name" -> model.t("名称", "Name")
                        "description" -> model.t("简介", "Description")
                        "context_note" -> model.t("共享档案", "Shared notes")
                        else -> ""
                    }
                    if (field.isNotBlank()) LinearStatus(field)
                }
                SearchHighlighted(hit.snippet, hit.ranges)
            }
        }
    }
    HorizontalDivider(Modifier.padding(horizontal = 16.dp), color = linear.border)
}
