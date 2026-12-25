package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.animation.core.*
import androidx.compose.runtime.*
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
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
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withLink
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import org.commonmark.ext.gfm.strikethrough.StrikethroughExtension
import org.commonmark.ext.gfm.tables.TableBlock
import org.commonmark.ext.gfm.tables.TableCell
import org.commonmark.ext.gfm.tables.TableHead
import org.commonmark.ext.gfm.tables.TablesExtension
import org.commonmark.ext.task.list.items.TaskListItemsExtension
import org.commonmark.node.*
import org.commonmark.node.Node as MarkdownNode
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

/** Only explicit taps on absolute web URLs may leave the app. No HTML, image fetches, or embedded browser. */
internal fun safeMarkdownUrl(value: String): String? = runCatching {
    val uri = URI(value)
    value.takeIf {
        uri.scheme?.lowercase() in setOf("http", "https") && !uri.host.isNullOrBlank() &&
            uri.userInfo == null && !value.any { ch -> ch.isISOControl() }
    }
}.getOrNull()

private fun AnnotatedString.Builder.appendInline(node: MarkdownNode, link: SpanStyle, inlineCode: SpanStyle) {
    fun children() = node.children().forEach { appendInline(it, link, inlineCode) }
    when (node) {
        is org.commonmark.node.Text -> append(node.literal)
        is SoftLineBreak, is HardLineBreak -> append("\n")
        is Emphasis -> withStyle(SpanStyle(fontStyle = FontStyle.Italic)) { children() }
        is StrongEmphasis -> withStyle(SpanStyle(fontWeight = FontWeight.SemiBold)) { children() }
        is Code -> withStyle(inlineCode) { append(" ${node.literal} ") }
        is Link -> {
            val url = safeMarkdownUrl(node.destination)
            if (url == null) children()
            else withLink(LinkAnnotation.Url(url, TextLinkStyles(style = link))) { children() }
        }
        // HTML is inert plain text; image alt text is rendered without retrieving the image.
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
    if (!streaming || value.isEmpty()) {
        Text(value, modifier, style = style, color = linear.ink, fontWeight = weight, softWrap = wrap)
        return
    }
    var layout by remember { mutableStateOf<TextLayoutResult?>(null) }
    val color = if (linear.dark) Color(0xFF8E98FF) else Color(0xFF5E6AD2)
    val pulse = if (android.animation.ValueAnimator.areAnimatorsEnabled()) {
        rememberInfiniteTransition(label = "cursor").animateFloat(1f, .36f,
            infiniteRepeatable(tween(780), RepeatMode.Reverse), label = "opacity")
    } else null
    Text(value, modifier.drawWithContent {
        drawContent()
        val result = layout ?: return@drawWithContent
        val end = result.layoutInput.text.text.trimEnd().length
        if (end == 0) return@drawWithContent
        val caret = result.getCursorRect(end)
        val width = 2.dp.toPx()
        val height = caret.height * .72f
        drawRoundRect(color, Offset(caret.left + 1.dp.toPx(), caret.center.y - height / 2),
            Size(width, height), CornerRadius(width / 2), alpha = pulse?.value ?: 1f)
    }, style = style, color = linear.ink, fontWeight = weight, softWrap = wrap, onTextLayout = { layout = it })
}

@Composable
private fun InlineMarkdown(node: MarkdownNode, modifier: Modifier = Modifier, bold: Boolean = false, streaming: Boolean = false) {
    val link = SpanStyle(color = linear.link, textDecoration = TextDecoration.Underline)
    val inlineCode = SpanStyle(fontFamily = FontFamily.Monospace, fontSize = 12.5.sp, background = linear.raised)
    val rendered = remember(node, link, inlineCode) { buildAnnotatedString { appendInline(node, link, inlineCode) } }
    MarkdownLine(rendered, streaming, modifier, weight = if (bold) FontWeight.SemiBold else null)
}

// References and container blocks may change preceding paragraphs.
internal class StreamingMarkdown {
    private var prefix = ""
    private val sealedBlocks = mutableListOf<MarkdownNode>()
    private val complex = Regex("^(?:[ \\t>]|[-+*]\\s|\\d+[.)]\\s|`{3}|~{3})|<|\\[", RegexOption.MULTILINE)

    fun blocks(source: String): List<MarkdownNode> {
        if (!source.startsWith(prefix)) { prefix = ""; sealedBlocks.clear() }
        val tail = source.substring(prefix.length)
        if (complex.containsMatchIn(tail)) return parseMarkdown(source).children().toList()
        val end = tail.lastIndexOf("\n\n")
        if (end >= 0) {
            val complete = tail.substring(0, end + 2)
            sealedBlocks.addAll(parseMarkdown(complete).children())
            prefix += complete
        }
        return sealedBlocks + parseMarkdown(source.substring(prefix.length)).children()
    }
}

@Composable
internal fun SharedMarkdown(note: String, readingMode: Boolean = false, streaming: Boolean = false) {
    val parser = if (streaming) remember { StreamingMarkdown() } else null
    val blocks = remember(note, streaming) { parser?.blocks(note) ?: parseMarkdown(note).children().toList() }
    var paused by remember(note) { mutableStateOf(false) }
    if (streaming) LaunchedEffect(note) { delay(2000); paused = true }
    SelectionContainer {
        Column(verticalArrangement = Arrangement.spacedBy(if (readingMode) 10.dp else 7.dp)) {
            blocks.forEachIndexed { index, block -> MarkdownBlock(block, readingMode, streaming && !paused && index == blocks.lastIndex) }
        }
    }
}

@Composable
internal fun MarkdownBlock(node: MarkdownNode, readingMode: Boolean, streaming: Boolean) {
    when (node) {
        is Heading -> {
            val link = SpanStyle(color = linear.link, textDecoration = TextDecoration.Underline)
            val inlineCode = SpanStyle(fontFamily = FontFamily.Monospace, background = linear.raised)
            val rendered = remember(node, link, inlineCode) { buildAnnotatedString { appendInline(node, link, inlineCode) } }
            val headingStyle = if (readingMode) when (node.level) {
                1 -> MaterialTheme.typography.headlineSmall
                2 -> MaterialTheme.typography.titleLarge
                else -> MaterialTheme.typography.titleMedium
            } else when (node.level) {
                1 -> MaterialTheme.typography.titleLarge
                else -> MaterialTheme.typography.titleMedium
            }
            MarkdownLine(rendered, streaming, style = headingStyle, weight = FontWeight.SemiBold)
        }
        is Paragraph -> InlineMarkdown(node, streaming = streaming)
        is BulletList, is OrderedList -> {
            val start = if (node is OrderedList) node.markerStartNumber ?: 1 else 0
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                node.children().forEachIndexed { index, item ->
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(
                            if (node is OrderedList) "${start + index}." else "•",
                            color = linear.secondary,
                            style = MaterialTheme.typography.bodyMedium
                        )
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            item.children().forEach { MarkdownBlock(it, readingMode, streaming && item.next == null && it.next == null) }
                        }
                    }
                }
            }
        }
        is FencedCodeBlock -> MarkdownCode(node.literal, streaming)
        is IndentedCodeBlock -> MarkdownCode(node.literal, streaming)
        is BlockQuote -> Row(Modifier.height(IntrinsicSize.Min), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Box(Modifier.width(2.dp).fillMaxHeight().clip(LinearTokens.xs).background(linear.strongBorder))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                node.children().forEach { MarkdownBlock(it, readingMode, streaming && it.next == null) }
            }
        }
        is ThematicBreak -> HorizontalDivider(color = linear.border)
        is HtmlBlock -> MarkdownLine(AnnotatedString(node.literal.trimEnd()), streaming, style = MaterialTheme.typography.bodyMedium)
        is TableBlock -> MarkdownTable(node, streaming)
        else -> node.children().forEach { MarkdownBlock(it, readingMode, streaming && it.next == null) }
    }
}

@Composable
private fun MarkdownCode(value: String, streaming: Boolean) {
    Surface(color = linear.panel, shape = LinearTokens.md, border = linearBorder, tonalElevation = 0.dp) {
        Box(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 12.dp, vertical = 10.dp)) {
            MarkdownLine(AnnotatedString(value.trimEnd('\n')), streaming, style = LinearTokens.mono, wrap = false)
        }
    }
}

@Composable
private fun MarkdownTable(table: TableBlock, streaming: Boolean) {
    Surface(color = linear.canvas, shape = LinearTokens.md, border = linearBorder, tonalElevation = 0.dp) {
        Column(Modifier.horizontalScroll(rememberScrollState())) {
            table.children().forEach { section ->
                section.children().forEach { row ->
                    Row(Modifier.height(IntrinsicSize.Min)) {
                        row.children().forEach { cell ->
                            Surface(
                                modifier = Modifier.fillMaxHeight(),
                                color = if (section is TableHead) linear.panel else linear.canvas,
                                border = linearBorder,
                                tonalElevation = 0.dp
                            ) {
                                InlineMarkdown(cell, Modifier.width(132.dp).padding(8.dp), bold = section is TableHead,
                                    streaming = streaming && section.next == null && row.next == null && cell.next == null)
                            }
                        }
                    }
                }
            }
        }
    }
}
