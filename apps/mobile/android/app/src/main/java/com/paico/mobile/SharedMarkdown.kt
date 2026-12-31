package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.TextButton
import androidx.compose.ui.Alignment
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.foundation.clickable
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.animation.core.*
import androidx.compose.runtime.*
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.TextStyle
import kotlinx.coroutines.delay
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withLink
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.paico.mobile.LinearTokens.replyBody
import org.commonmark.ext.gfm.strikethrough.StrikethroughExtension
import org.commonmark.ext.gfm.tables.TableBlock
import org.commonmark.ext.gfm.tables.TableCell
import org.commonmark.ext.gfm.tables.TablesExtension
import org.commonmark.ext.task.list.items.TaskListItemsExtension
import org.commonmark.node.*
import org.commonmark.node.Node as MarkdownNode
import org.commonmark.parser.IncludeSourceSpans
import org.commonmark.parser.Parser
import java.net.URI

private val markdownParser = Parser.builder().extensions(listOf(TablesExtension.create())).build()
internal fun parseMarkdown(text: String): MarkdownNode = markdownParser.parse(text)
private fun MarkdownNode.children(): Sequence<MarkdownNode> = generateSequence(firstChild) { it.next }

private val summaryParser = Parser.builder().extensions(listOf(
    TablesExtension.create(), StrikethroughExtension.create(), TaskListItemsExtension.create()
)).build()
private val compactList = Regex("""((`+).*?\2(?!`))|(?<=[ \t])(?:[-+*]|[0-9]{1,9}[.)])[ \t]+(?:\[[ xX]\][ \t]+|(?=(?:\*\*[^*]+\*\*|__[^_]+__)[ \t]*[:：]))""")
private val compactFence = Regex("""(`{3,})([A-Za-z][\w.+-]*)[ \t]+([^`]+?)\1(?!`)""")
private val summaryWhitespace = Regex("""[\p{Z}\t-\r\u0085]+""")

private val summaryFileUrl = Regex("""(?i)file://[^\s<>]+""")

internal fun markdownSummary(source: String): String {
    if (source.isEmpty()) return ""
    // Stored receipts may have lost line breaks. Only recover unmistakable list markers.
    val markdown = if ('\n' in source || '\r' in source) source else source
        .replace(compactList, "$1")
        .replace(compactFence, "\n\n$1$2\n$3\n$1\n\n")
    return buildString { appendSummary(summaryParser.parse(markdown)) }.replace(summaryFileUrl, "").replace(summaryWhitespace, " ").trim()
}

private fun StringBuilder.appendSummary(node: MarkdownNode) {
    when (node) {
        is org.commonmark.node.Text -> append(node.literal)
        is Code -> append(node.literal)
        is FencedCodeBlock -> append(node.literal).append(' ')
        is IndentedCodeBlock -> append(node.literal).append(' ')
        is HtmlInline -> append(node.literal)
        is HtmlBlock -> append(node.literal).append(' ')
        is SoftLineBreak, is HardLineBreak -> append(' ')
        else -> {
            node.children().forEach { appendSummary(it) }
            if (node is Block || node is TableCell) append(' ')
        }
    }
}

internal val LocalChatMarkdown = staticCompositionLocalOf<AppModel?> { null }
internal val LocalTaskLink = staticCompositionLocalOf<((String) -> Unit)?> { null }

private val taskLink = Regex("[Tt][Aa][Ss][Kk]:([Tt]-[0-9]+)")
internal fun markdownTaskCode(value: String) = taskLink.matchEntire(value)?.groupValues?.get(1)?.uppercase()

internal val LocalResultLinks = staticCompositionLocalOf<ResultLinks?> { null }

private val chatImage = Regex("""/api/(?:v1/attachments/[a-zA-Z0-9_-]+/content|(?:[a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]+\.(?:png|jpe?g|gif|webp))""")

internal fun chatImagePath(source: String, origin: String): String? =
    source.removePrefix(origin).takeIf(chatImage::matches)

/** Only explicit taps on absolute web URLs may leave the app. */
internal fun safeMarkdownUrl(value: String): String? = runCatching {
    val uri = URI(value)
    value.takeIf {
        uri.scheme?.lowercase() in setOf("http", "https") && !uri.host.isNullOrBlank() &&
            uri.userInfo == null && !value.any { ch -> ch.isISOControl() }
    }
}.getOrNull()

private val LocalReply = staticCompositionLocalOf { false }
private val replyCodeStyle = SpanStyle(fontFamily = FontFamily.Monospace, fontSize = 12.sp)
private fun MarkdownNode.plainText() = (firstChild as? org.commonmark.node.Text)?.takeIf { it.next == null }?.literal

private fun AnnotatedString.Builder.appendInline(node: MarkdownNode, link: SpanStyle, inlineCode: SpanStyle, strong: SpanStyle,
                                                  results: ResultLinks? = null, openTask: ((String) -> Unit)? = null) {
    fun children() = node.children().forEach { appendInline(it, link, inlineCode, strong, results, openTask) }
    when (node) {
        is org.commonmark.node.Text -> append(node.literal)
        is SoftLineBreak, is HardLineBreak -> append("\n")
        is Emphasis -> withStyle(SpanStyle(fontStyle = FontStyle.Italic)) { children() }
        is StrongEmphasis -> withStyle(strong) { children() }
        is Code -> withStyle(inlineCode) { append(" ${node.literal} ") }
        is Link -> {
            val file = results?.resolve(node.destination)
            val code = markdownTaskCode(node.destination)
            val url = safeMarkdownUrl(node.destination)
            val styles = TextLinkStyles(style = link)
            when {
                code != null && openTask != null -> withLink(LinkAnnotation.Clickable(code, styles) { openTask(code) }) {
                    children()
                    append(" ↗")
                }
                file != null -> withLink(LinkAnnotation.Clickable(node.destination, styles) { results.activate(file, node.destination) }) {
                    val part = node.destination.substringAfter('#', "")
                    val current = results.players[node.destination.substringBefore('#')]?.takeIf { part == "time" }
                    if (current != null) append(current.time) else children()
                    if (part != "time" && !part.startsWith("at=")) append(" ↗")
                }
                url != null -> withLink(LinkAnnotation.Url(url, styles)) { children() }
                else -> children()
            }
        }
        is org.commonmark.node.Image -> {
            pushStringAnnotation("image", node.destination)
            val start = length
            children()
            if (length == start) append("\uFFFC")
            pop()
        }
        is HtmlInline -> append(node.literal)
        else -> children()
    }
}

// Use the measured insertion point so a full last line cannot wrap the mark onto a new line.
@Composable
private fun MarkdownLine(
    value: AnnotatedString, streaming: Boolean, modifier: Modifier = Modifier,
    style: TextStyle = MaterialTheme.typography.bodyLarge, weight: FontWeight? = null, wrap: Boolean = true
) {
    val ink = if (style.color == Color.Unspecified) linear.ink else style.color
    val code = LocalReply.current && value.spanStyles.any { it.item.fontFamily == FontFamily.Monospace }
    if ((!streaming && !code) || value.isEmpty()) {
        Text(value, modifier, style = style, color = ink, fontWeight = weight, softWrap = wrap)
        return
    }
    var layout by remember { mutableStateOf<TextLayoutResult?>(null) }
    val tint = linear.replyCodeBg
    val color = if (linear.dark) Color(0xFF8E98FF) else Color(0xFF5E6AD2)
    val pulse = if (streaming && android.animation.ValueAnimator.areAnimatorsEnabled()) {
        rememberInfiniteTransition(label = "cursor").animateFloat(1f, .36f,
            infiniteRepeatable(tween(780), RepeatMode.Reverse), label = "opacity")
    } else null
    Text(value, modifier.drawWithCache {
        val result = layout
        // Keep paths selectable and wrap them normally. Cache one tint per visual line.
        val chips = if (!code || result == null) emptyList() else buildList<Rect> {
            for (span in result.layoutInput.text.spanStyles) {
                if (span.item.fontFamily != FontFamily.Monospace || span.start >= span.end) continue
                for (line in result.getLineForOffset(span.start)..result.getLineForOffset(span.end - 1)) {
                    val start = maxOf(span.start, result.getLineStart(line))
                    val end = minOf(span.end, result.getLineEnd(line))
                    if (end <= start) continue
                    val first = result.getBoundingBox(start)
                    val last = result.getBoundingBox(end - 1)
                    val baseline = result.getLineBaseline(line)
                    add(Rect(minOf(first.left, last.left), baseline - 12.sp.toPx(),
                        maxOf(first.right, last.right), baseline + 4.sp.toPx()))
                }
            }
        }
        val end = if (streaming) result?.layoutInput?.text?.text?.trimEnd()?.length ?: 0 else 0
        val caret = if (end > 0) result?.getCursorRect(end) else null
        onDrawWithContent {
            chips.forEach { drawRoundRect(tint, it.topLeft, it.size, CornerRadius(4.dp.toPx())) }
            drawContent()
            if (caret != null) {
                val width = 2.dp.toPx()
                val height = caret.height * .72f
                drawRoundRect(color, Offset(caret.left + 1.dp.toPx(), caret.center.y - height / 2),
                    Size(width, height), CornerRadius(width / 2), alpha = pulse?.value ?: 1f)
            }
        }
    }, style = style, color = ink, fontWeight = weight, softWrap = wrap, onTextLayout = { layout = it })
}

@Composable
private fun InlineMarkdown(node: MarkdownNode, modifier: Modifier = Modifier, weight: FontWeight? = null, streaming: Boolean = false,
    style: TextStyle = MaterialTheme.typography.bodyLarge, wrap: Boolean = true) {
    val reply = LocalReply.current
    // An appended row gives all cells new CommonMark nodes, even unchanged plain values.
    val plain = node.plainText()
    if (reply && plain != null) {
        MarkdownLine(remember(plain) { AnnotatedString(plain) }, streaming, modifier, style, weight, wrap)
        return
    }
    val link = SpanStyle(color = linear.link, textDecoration = TextDecoration.Underline)
    val inlineCode = if (reply) replyCodeStyle.copy(color = linear.replyCode)
        else SpanStyle(fontFamily = FontFamily.Monospace, fontSize = if (node is Heading) style.fontSize else 12.5.sp, background = linear.raised)
    val strong = SpanStyle(fontWeight = FontWeight.SemiBold, color = if (reply) linear.ink else Color.Unspecified)
    val results = LocalResultLinks.current
    val model = LocalChatMarkdown.current
    val openTask = if (model != null) LocalTaskLink.current else null
    fun render() = buildAnnotatedString { appendInline(node, link, inlineCode, strong, results, openTask) }
    val rendered = if (results?.players?.isNotEmpty() == true) render()
        else remember(node, link, inlineCode, strong, results, openTask) { render() }
    val images = rendered.imageGroups(results)
    if (model == null || images.isEmpty()) {
        MarkdownLine(rendered, streaming, modifier, style, weight, wrap)
        return
    }
    val wide = LocalConfiguration.current.screenWidthDp >= 600
    Column(modifier, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        var start = 0
        for (group in images) {
            val first = group.first().start
            if (first > start && rendered.text.substring(start, first).isNotBlank())
                MarkdownLine(rendered.subSequence(start, first), false, style = style, weight = weight, wrap = wrap)
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(if (wide) 12.dp else 8.dp)) {
                for (image in group) {
                    val alt = rendered.text.substring(image.start, image.end)
                    val file = results?.resolve(image.item)
                    val player = results?.players?.get(image.item.substringBefore('#'))
                    val box = if (file?.isPhoto == true) Modifier.testTag("media-photo-${file.item.id}") else Modifier
                    Column(box.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        when {
                            file == null -> ChatMarkdownImage(model, image.item, alt)
                            player != null && image.item.substringAfter('#') in setOf("cover", "chart", "poster") ->
                                TimelinePart(model, results, player, image.item, alt) { results.activate(file, image.item) }
                            file.isPhoto -> {
                                ResultImage(model, file, alt, radius = if (group.size == 2) 10 else 12) { results.open(file, null) }
                                if (alt != "\uFFFC" && alt != file.item.name && alt.isNotBlank())
                                    Text(alt, fontSize = if (wide) 12.sp else 11.sp, color = linear.muted)
                            }
                            else -> Text("${file.item.filename} ↗", Modifier.clickable { results.open(file, player) }, color = linear.link)
                        }
                    }
                }
            }
            start = group.last().end
        }
        if (start < rendered.length && rendered.text.substring(start).isNotBlank())
            MarkdownLine(rendered.subSequence(start, rendered.length), streaming, style = style, weight = weight, wrap = wrap)
    }
}

// Source spans distinguish blank lines inside a list or fence from top-level boundaries.
private val blockParser = Parser.builder().extensions(listOf(TablesExtension.create()))
    .includeSourceSpans(IncludeSourceSpans.BLOCKS).build()

internal class StreamingMarkdown {
    private var prefix = ""
    private val sealedBlocks = mutableListOf<MarkdownNode>()

    fun blocks(source: String): List<MarkdownNode> {
        if (!source.startsWith(prefix)) { prefix = ""; sealedBlocks.clear() }
        val tail = source.substring(prefix.length)
        // A late reference definition can change an earlier link.
        if ('[' in tail) return parseMarkdown(source).children().toList()
        val open = blockParser.parse(tail).children().toList()
        val result = sealedBlocks + open
        val last = open.lastOrNull() ?: return result
        val start = last.sourceSpans.firstOrNull()?.inputIndex ?: return result
        if (last is Paragraph && tail.endsWith("\n\n")) {
            sealedBlocks.addAll(open)
            prefix = source
        } else if (start >= 2 && tail.regionMatches(start - 2, "\n\n", 0, 2) &&
            (tail[start].isLetter() || tail.indexOf('\n', start) >= 0)) {
            sealedBlocks.addAll(open.dropLast(1))
            prefix += tail.take(start)
        }
        return result
    }
}

// Keep the user's blank lines in plain text; reuse the same parsed blocks when opening the reader.
internal fun messageBlocks(source: String): List<MarkdownNode> {
    val blocks = parseMarkdown(source).children().toList()
    if (blocks.all { block -> block is Paragraph && block.children().all {
            it is org.commonmark.node.Text || it is SoftLineBreak || it is HardLineBreak
        } }) return listOf(Paragraph().apply { appendChild(org.commonmark.node.Text(source)) })
    return blocks
}

@Composable
internal fun SharedMarkdown(model: AppModel, note: String, readingMode: Boolean = false, streaming: Boolean = false, reply: Boolean = false) {
    val parser = if (streaming) remember { StreamingMarkdown() } else null
    val blocks = remember(note, streaming) { parser?.blocks(note) ?: parseMarkdown(note).children().toList() }
    var paused by remember(note) { mutableStateOf(false) }
    if (streaming) LaunchedEffect(note) { delay(2000); paused = true }
    MarkdownDocument(model, blocks, readingMode, streaming && !paused, reply)
}

@Composable
internal fun MarkdownDocument(model: AppModel, blocks: List<MarkdownNode>, readingMode: Boolean = false,
                              streaming: Boolean = false, reply: Boolean = false) {
    CompositionLocalProvider(LocalReply provides reply) {
        SelectionContainer {
            Column(verticalArrangement = Arrangement.spacedBy(if (reply) 13.dp else if (readingMode) 10.dp else 7.dp)) {
                blocks.forEachIndexed { index, block ->
                    MarkdownBlock(model, block, readingMode, streaming && index == blocks.lastIndex)
                }
            }
        }
    }
}

@Composable
internal fun MarkdownBlock(model: AppModel, node: MarkdownNode, readingMode: Boolean, streaming: Boolean) {
    val reply = LocalReply.current
    when (node) {
        is Heading -> {
            val wide = LocalConfiguration.current.screenWidthDp >= 600
            val headingStyle = if (reply) replyBody.copy(fontSize = if (node.level == 1) 17.sp else if (wide) 16.sp else 15.sp,
                lineHeight = 24.sp) else if (readingMode) when (node.level) {
                1 -> MaterialTheme.typography.headlineSmall
                2 -> MaterialTheme.typography.titleLarge
                else -> MaterialTheme.typography.titleMedium
            } else when (node.level) {
                1 -> MaterialTheme.typography.titleLarge
                else -> MaterialTheme.typography.titleMedium
            }
            if (reply && node.level in 2..3) {
                val next = generateSequence(node.next) { it.next }.takeWhile { it !is Heading }
                    .flatMap { it.children() }.filterIsInstance<org.commonmark.node.Image>().firstOrNull()
                Row(Modifier.padding(top = if (node.previous == null) 0.dp else 5.dp), horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    if (next?.destination?.endsWith("#chart") == true)
                        Icon(painterResource(R.drawable.ic_timeline_chart), null, Modifier.size(18.dp), tint = linear.secondary)
                    else FileGlyph(image = next != null && !next.destination.endsWith("#poster"))
                    InlineMarkdown(node, streaming = streaming, style = headingStyle, weight = FontWeight.SemiBold)
                }
            } else InlineMarkdown(node, streaming = streaming, style = headingStyle, weight = FontWeight.SemiBold)
        }
        is Paragraph -> {
            val warning = reply && (node.firstChild as? org.commonmark.node.Text)?.literal?.startsWith("⚠") == true
            val style = when {
                !reply -> MaterialTheme.typography.bodyLarge
                warning -> replyBody.copy(color = linear.replyWarning, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                node.parent is ListItem -> replyBody.copy(color = linear.replyMuted)
                node.parent is BlockQuote -> replyBody.copy(color = linear.replyMuted, fontSize = 12.5.sp, lineHeight = 20.25.sp)
                LocalConfiguration.current.screenWidthDp >= 600 -> replyBody.copy(color = linear.replyText, fontSize = 15.sp, lineHeight = 26.7.sp)
                else -> replyBody.copy(color = linear.replyText)
            }
            val modifier = if (warning) Modifier.fillMaxWidth().background(linear.replyWarningBg, LinearTokens.sm)
                .padding(horizontal = 10.dp, vertical = 6.dp) else Modifier
            InlineMarkdown(node, modifier, streaming = streaming, style = style)
        }
        is BulletList, is OrderedList -> {
            val start = if (node is OrderedList) node.markerStartNumber ?: 1 else 0
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                node.children().forEachIndexed { index, item ->
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(
                            if (node is OrderedList) "${start + index}." else "•",
                            color = if (reply) linear.replyMarker else linear.secondary,
                            style = if (reply) replyBody else MaterialTheme.typography.bodyMedium
                        )
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            item.children().forEach { MarkdownBlock(model, it, readingMode, streaming && item.next == null && it.next == null) }
                        }
                    }
                }
            }
        }
        is FencedCodeBlock -> MarkdownCode(model, node.literal, streaming, node.info.orEmpty())
        is IndentedCodeBlock -> MarkdownCode(model, node.literal, streaming)
        is BlockQuote -> Row(Modifier.height(IntrinsicSize.Min).then(if (reply) Modifier.background(linear.panel) else Modifier),
            horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Box(Modifier.width(2.dp).fillMaxHeight().clip(LinearTokens.xs).background(if (reply) linear.railActiveFg else linear.strongBorder))
            Column(Modifier.weight(1f).then(if (reply) Modifier.padding(vertical = 4.dp).padding(end = 10.dp) else Modifier),
                verticalArrangement = Arrangement.spacedBy(4.dp)) {
                node.children().forEach { MarkdownBlock(model, it, readingMode, streaming && it.next == null) }
            }
        }
        is ThematicBreak -> HorizontalDivider(color = linear.border)
        is HtmlBlock -> MarkdownLine(AnnotatedString(node.literal.trimEnd()), streaming, style = MaterialTheme.typography.bodyMedium)
        is TableBlock -> MarkdownTable(model, node, streaming)
        else -> node.children().forEach { MarkdownBlock(model, it, readingMode, streaming && it.next == null) }
    }
}

@Composable
private fun MarkdownCode(model: AppModel, value: String, streaming: Boolean, info: String = "") {
    val reply = LocalReply.current
    val code = if (reply) value.removeSuffix("\n") else value.trimEnd('\n')
    Surface(color = linear.panel, shape = if (reply) LinearTokens.workspaceRow else LinearTokens.md, border = linearBorder) {
        Column {
            if (reply) {
                Row(Modifier.fillMaxWidth().padding(start = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(info.trim().takeWhile { !it.isWhitespace() }.ifEmpty { model.t("代码", "Code") },
                        Modifier.weight(1f), fontSize = 11.sp, color = linear.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    IconButton({ model.copyText(code) }) {
                        Icon(painterResource(R.drawable.ic_copy), model.t("复制代码", "Copy code"), Modifier.size(17.dp), tint = linear.secondary)
                    }
                }
                HorizontalDivider(color = linear.replyLine)
            }
            Box(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState())
                .padding(horizontal = if (reply) 11.dp else 12.dp, vertical = if (reply) 9.dp else 10.dp)) {
                val style = if (reply) LinearTokens.mono.copy(color = linear.replyText, fontSize = 12.sp, lineHeight = 18.sp) else LinearTokens.mono
                MarkdownLine(AnnotatedString(code), streaming, style = style, wrap = false)
            }
        }
    }
}

private fun MarkdownNode.cellText(): String {
    return (plainText() ?: buildString { appendSummary(this@cellText) }).trim().replace('\t', ' ')
}

internal fun TableBlock.tableText() = children().flatMap { it.children() }.joinToString("\n") { row ->
    row.children().joinToString("\t") { it.cellText() }
}

private val number = Regex("""[+-]?(?:\d+|\d{1,3}(?:,\d{3})+)(?:\.\d+)?[%％]?""")
internal fun numericColumn(values: Sequence<String>): Boolean {
    var found = false
    for (value in values) {
        if (value.isBlank()) continue
        if (!number.matches(value.trim())) return false
        found = true
    }
    return found
}

@Composable
private fun MarkdownTable(model: AppModel, table: TableBlock, streaming: Boolean) {
    val reply = LocalReply.current
    val rows = remember(table) { table.children().flatMap { it.children() }.map { it.children().toList() }.toList() }
    val numeric = remember(rows, reply) {
        if (!reply) emptySet() else rows.first().indices.filterTo(mutableSetOf()) { col ->
            numericColumn(rows.asSequence().drop(1).map { it.getOrNull(col)?.cellText().orEmpty() })
        }
    }
    val count = rows.size - 1
    var expanded by remember { mutableStateOf(false) }
    var full by remember { mutableStateOf(false) }
    @Composable fun CopyButton() {
        IconButton({ model.copyText(table.tableText()) }) {
            Icon(painterResource(R.drawable.ic_copy), model.t("复制表格", "Copy table"), Modifier.size(17.dp), tint = linear.secondary)
        }
    }
    @Composable fun Content(large: Boolean) {
        val style = when {
            !reply -> if (large) MaterialTheme.typography.titleLarge else MaterialTheme.typography.bodyLarge
            large -> MaterialTheme.typography.titleLarge.copy(color = linear.replyText, fontWeight = FontWeight.Normal)
            else -> replyBody.copy(color = linear.replyText, fontSize = 12.5.sp, lineHeight = 20.25.sp)
        }
        val header = if (!reply) style else style.copy(color = linear.secondary,
            fontSize = if (large) 15.sp else 11.5.sp, lineHeight = if (large) 22.5.sp else 18.63.sp)
        val widths = tableWidths(rows, style, header, large)
        val width = widths.fold(0.dp) { a, b -> a + b }
        Column(Modifier.width(width)) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                CopyButton()
                if (!large) IconButton({ full = true }) {
                    Icon(painterResource(R.drawable.ic_table_expand), model.t("全屏查看表格", "View table full screen"),
                        Modifier.size(19.dp), tint = linear.secondary)
                }
            }
            TableGrid(rows, widths, width, style, header, numeric, if (large || expanded) rows.size else 11, streaming)
            if (!large && count > 10) TextButton({ expanded = !expanded }, Modifier.fillMaxWidth().heightIn(min = 48.dp)) {
                Text(if (expanded) model.t("收起", "Collapse") else model.t("展开全部 $count 行", "Show all $count rows"), color = linear.secondary)
            }
        }
    }
    Content(false)
    if (full) ResourceFullscreen(model.t("表格", "Table"), model.t("关闭", "Close"), { full = false }) {
        Box(Modifier.verticalScroll(rememberScrollState()).padding(horizontal = 16.dp).padding(bottom = 16.dp),
            contentAlignment = Alignment.TopCenter) { Content(true) }
    }
}

@Composable
private fun tableWidths(rows: List<List<MarkdownNode>>, style: TextStyle, header: TextStyle, large: Boolean): List<Dp> {
    val reply = LocalReply.current
    val measure = rememberTextMeasurer(cacheSize = if (reply) 64 else 8)
    val density = LocalDensity.current
    return remember(rows, style, header, large, reply, measure, density) {
        val bold = style.copy(fontWeight = FontWeight.SemiBold)
        fun width(cell: MarkdownNode?, font: TextStyle, limit: Int): Int {
            if (!reply || cell == null || cell.plainText() != null)
                return measure.measure(cell?.cellText().orEmpty().take(limit), font, softWrap = false).size.width
            // Clipboard text omits the spaces and monospace metrics of inline code.
            val text = buildAnnotatedString { appendInline(cell, SpanStyle(), replyCodeStyle, SpanStyle(fontWeight = FontWeight.SemiBold)) }
            return measure.measure(text.subSequence(0, minOf(limit, text.length)), font, softWrap = false).size.width
        }
        rows.first().indices.map { col ->
            with(density) {
                val measured = rows.take(32).maxOf { row -> width(row.getOrNull(col), bold, 32) }.toDp()
                val maxWidth = if (large) 420.dp else 280.dp
                if (!reply) (measured + 26.dp).coerceIn(80.dp, maxWidth)
                else {
                    val title = width(rows.first()[col], header.copy(fontWeight = FontWeight.SemiBold), Int.MAX_VALUE)
                    maxOf((measured + 22.dp).coerceIn(56.dp, maxWidth), title.toDp() + 22.dp)
                }
            }
        }
    }
}

@Composable
private fun TableGrid(rows: List<List<MarkdownNode>>, widths: List<Dp>, width: Dp, style: TextStyle, header: TextStyle,
    numeric: Set<Int>, limit: Int, streaming: Boolean) {
    val reply = LocalReply.current
    val padding = if (reply) PaddingValues(horizontal = 10.dp, vertical = 6.dp) else PaddingValues(horizontal = 12.dp, vertical = 9.dp)
    val scroll = rememberScrollState()
    Surface(color = linear.canvas, shape = LinearTokens.md, border = linearBorder, tonalElevation = 0.dp) {
        Box {
            Column(Modifier.horizontalScroll(scroll).width(width)) {
                rows.take(limit).forEachIndexed { index, row ->
                    if (index != 0) HorizontalDivider(color = if (reply) linear.replyLine else linear.hairline)
                    Row(Modifier.fillMaxWidth().background(if (index == 0) linear.panel else linear.canvas)) {
                        row.forEachIndexed { column, cell ->
                            val base = if (index == 0) header else style
                            val cellStyle = if (column in numeric) base.copy(textAlign = TextAlign.Right, fontFeatureSettings = "tnum") else base
                            InlineMarkdown(cell, Modifier.width(widths[column]).padding(padding), style = cellStyle,
                                weight = if (index == 0) FontWeight.SemiBold else null, wrap = !reply || index != 0,
                                streaming = streaming && index == rows.lastIndex && column == row.lastIndex)
                        }
                    }
                }
            }
            if (scroll.canScrollForward) {
                val fade = Brush.horizontalGradient(listOf(Color.Transparent, linear.canvas.copy(alpha = .94f)))
                Box(Modifier.matchParentSize().wrapContentWidth(Alignment.End).width(22.dp).background(fade))
            }
        }
    }
}
