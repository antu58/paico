package com.paico.mobile

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.*
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.*
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.google.gson.JsonObject
import kotlinx.coroutines.delay
import java.text.NumberFormat
import java.util.Locale
import kotlin.math.abs
import kotlin.math.roundToInt

internal val ChatResult.isPhoto get() = item.previewKind == "image" &&
    item.mime_type in setOf("image/png", "image/jpeg", "image/gif", "image/webp")

internal fun AnnotatedString.imageGroups(results: ResultLinks?): List<List<AnnotatedString.Range<String>>> {
    val groups = mutableListOf<List<AnnotatedString.Range<String>>>()
    for (image in getStringAnnotations("image", 0, length)) {
        val previous = groups.lastOrNull()?.singleOrNull()
        if (previous != null && results?.files?.get(previous.item)?.isPhoto == true &&
            results.files[image.item]?.isPhoto == true && text.substring(previous.end, image.start).isBlank())
            groups[groups.lastIndex] = listOf(previous, image)
        else groups.add(listOf(image))
    }
    return groups
}

internal class ResultLinks(
    val files: Map<String, ChatResult>,
    val reveal: (BringIntoViewRequester) -> Unit = {},
    val open: (ChatResult, MediaPlayhead?) -> Unit
) {
    val players = buildMap {
        for ((path, file) in files) {
            val item = file.item
            if (item.timeline != null && item.isHTML && item.mime_type == "text/html" &&
                canvasMode(item.canvas) == "standalone") {
                runCatching { MediaPlayhead(item.timeline, files.values.filter { it.isPhoto }) }
                    .getOrNull()?.let { put(path, it) }
            }
        }
    }

    fun resolve(url: String): ChatResult? {
        files[url]?.let { return it }
        val path = url.substringBefore('#')
        val file = files[path]?.takeIf { it.item.timeline != null } ?: return null
        val part = url.substringAfter('#')
        if (part in setOf("cover", "chart", "poster", "time", "gallery", "table")) return file
        val minute = part.removePrefix("at=").toIntOrNull() ?: return null
        return file.takeIf { part == "at=$minute" && players[path]?.range?.contains(minute) == true }
    }

    fun activate(file: ChatResult, url: String) {
        val player = players[url.substringBefore('#')] ?: return open(file, null)
        player.playing = false
        val part = url.substringAfter('#', "")
        when {
            part == "cover" || part == "gallery" -> open(player.frame, null)
            part == "table" -> { player.table = true; reveal(player.rows) }
            part == "time" -> reveal(player.cover)
            part.startsWith("at=") -> { player.seek(part.drop(3).toInt()); reveal(player.cover) }
            else -> open(file, player)
        }
    }
}

private fun clock(n: Int) = String.format(Locale.ROOT, "%02d:%02d", n / 60, n % 60)

// Only numbers and frame IDs from the same reply enter chat. The page can
// receive a selected minute, but never controls native navigation or reads.
internal class MediaPlayhead(line: JsonObject, photos: List<ChatResult>) {
    data class Point(val minute: Int, val value: Double, val label: String, val image: ChatResult?)
    val unit = line.getAsJsonPrimitive("unit").also { require(it.isString && it.asString.isNotBlank()) }.asString
    val points = line.rows("points").map { p ->
        val minute = p.get("minute").toString().toInt().also { require(it in 0..1439) }
        val value = p.getAsJsonPrimitive("value").also { require(it.isNumber && it.asDouble.isFinite()) }.asDouble
        val image = p.get("image")?.let { id ->
            require(id.isJsonPrimitive && id.asJsonPrimitive.isString)
            photos.first { it.item.id == id.asString }
        }
        Point(minute, value, p.str("label"), image)
    }
    val range = points.first().minute..points.last().minute
    val cover = BringIntoViewRequester()
    val rows = BringIntoViewRequester()
    var minute by mutableIntStateOf(line.get("initial").toString().toInt())
        private set
    var playing by mutableStateOf(false)
    var table by mutableStateOf(false)
    init {
        require(points.size > 1 && points.first().image != null && points.last().image != null &&
            points.zipWithNext().all { (a,b) -> a.minute < b.minute } && minute in range)
    }
    private val frames = points.filter { it.image != null }
    val frame get() = frames.minBy { abs(it.minute - minute) }.image!!
    val time get() = clock(minute)
    val value get(): Double {
        val i = points.indexOfFirst { it.minute >= minute }.coerceAtLeast(1)
        val a = points[i - 1]
        val b = points[i]
        val t = (minute - a.minute).toDouble() / (b.minute - a.minute)
        val blend = t * t * (3 - 2 * t)
        return (1 - blend) * a.value + blend * b.value
    }
    val format = NumberFormat.getNumberInstance().apply {
        maximumFractionDigits = if (points.all { it.value % 1.0 == 0.0 }) 0 else 2
    }
    fun seek(value: Int) {
        playing = false
        minute = value.coerceIn(range)
    }
    fun toggle() {
        if (minute == range.last) minute = range.first
        playing = !playing
    }
    suspend fun play() {
        val step = ((range.last - range.first) / 192f).roundToInt().coerceAtLeast(1)
        while (playing) {
            delay(90)
            if (playing) {
                minute = minOf(range.last, minute + step)
                if (minute == range.last) playing = false
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun TimelineControls(model: AppModel, player: MediaPlayhead, page: Boolean = false) {
    if ((model.canvasWindow?.player === player) == page) {
        LaunchedEffect(player, player.playing, model.foreground) {
            if (model.foreground) player.play() else player.playing = false
        }
        DisposableEffect(player) { onDispose { player.playing = false } }
    }
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
        LinearIconAction(if (player.playing) "Ⅱ" else "▶", if (player.playing) model.t("暂停", "Pause") else model.t("播放", "Play"),
            Modifier.testTag("media-play"), tint = linear.ink, onClick = player::toggle)
        Slider(player.minute.toFloat(), { player.seek(it.roundToInt()) },
            Modifier.weight(1f).testTag("media-slider").semantics { stateDescription = player.time },
            valueRange = player.range.first.toFloat()..player.range.last.toFloat(),
            thumb = { Box(Modifier.size(14.dp).background(linear.link, RoundedCornerShape(50))) },
            track = {
                val position = (player.minute - player.range.first).toFloat() / (player.range.last - player.range.first)
                Box(Modifier.fillMaxWidth().height(4.dp).background(linear.border, RoundedCornerShape(50))) {
                    Box(Modifier.fillMaxWidth(position).fillMaxHeight().background(linear.link, RoundedCornerShape(50)))
                }
            })
        Text(player.time, Modifier.testTag("media-time"), color = linear.ink, fontSize = 12.sp, fontWeight = FontWeight.Medium)
        val label = player.points.minBy { abs(it.minute - player.minute) }.label
        if (label.isNotEmpty()) Text(label, Modifier.widthIn(max = 82.dp), fontSize = 11.sp, maxLines = 1, color = linear.muted)
    }
}

@Composable
internal fun TimelinePart(model: AppModel, links: ResultLinks, player: MediaPlayhead, url: String, title: String, open: () -> Unit) {
    val wide = LocalConfiguration.current.screenWidthDp >= 600
    val ratio = if (wide) 2.35f else 1.57f
    when (url.substringAfter('#')) {
        "chart" -> TimelineChart(model, player, links.reveal, wide) {
            Box(Modifier.width(if (wide) 86.dp else 69.dp).testTag("media-thumbnail")) {
                ResultImage(model, player.frame, title, player = player, ratio = 1.9f, radius = 7, open = open)
            }
        }
        "poster" -> Box(Modifier.fillMaxWidth().testTag("media-poster")) {
            ResultImage(model, player.frame, title, player = player, ratio = ratio, open = open)
            Text("$title ↗", Modifier.align(Alignment.BottomStart).fillMaxWidth()
                .background(Brush.verticalGradient(listOf(Color.Transparent, Color.Black.copy(alpha = .58f))),
                    RoundedCornerShape(bottomStart = 12.dp, bottomEnd = 12.dp)).padding(16.dp),
                color = Color.White, fontWeight = FontWeight.SemiBold, fontSize = 20.sp)
        }
        else -> Column(Modifier.bringIntoViewRequester(player.cover).testTag("media-cover")) {
            ResultImage(model, player.frame, title, player = player, ratio = ratio, open = open)
            TimelineControls(model, player)
        }
    }
}

@Composable
private fun TimelineChart(model: AppModel, player: MediaPlayhead, reveal: (BringIntoViewRequester) -> Unit, wide: Boolean,
                          thumbnail: @Composable () -> Unit) {
    val reading = player.format.format(player.value)
    val start = player.range.first
    val length = player.range.last - start
    val steps = minOf(4, length)
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(5.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(9.dp)) {
            thumbnail()
            Text(reading, Modifier.testTag("media-reading"), fontWeight = FontWeight.SemiBold, fontSize = if (wide) 28.sp else 25.sp, color = linear.ink)
            Text(player.unit, Modifier.weight(1f), fontSize = 12.sp, color = linear.muted)
            IconButton({ player.table = !player.table }, Modifier.testTag("media-expand").semantics { selected = player.table }) {
                Icon(painterResource(R.drawable.ic_timeline_table), model.t("数据表", "Data table"), Modifier.size(18.dp), tint = linear.secondary)
            }
        }
        TimelinePlot(player, player.time + " · " + reading, wide)
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            for (i in 0..steps) Text(clock(start + (length * i.toFloat() / steps).roundToInt()), fontSize = 11.sp, color = linear.muted)
        }
        if (player.table) Column(Modifier.fillMaxWidth().bringIntoViewRequester(player.rows).padding(top = 8.dp)) {
            Row(Modifier.padding(vertical = 9.dp)) {
                Text(model.t("时间","Time"), Modifier.width(72.dp), color = linear.muted, fontSize = 12.sp)
                Text(model.t("说明","Note"), Modifier.weight(1f), color = linear.muted, fontSize = 12.sp)
                Text(player.unit, color = linear.muted, fontSize = 12.sp)
            }
            for (point in player.points) {
                HorizontalDivider(color = linear.border)
                Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).clickable {
                    player.seek(point.minute)
                    reveal(player.cover)
                }.testTag("media-at-${point.minute}"), verticalAlignment = Alignment.CenterVertically) {
                    Text(clock(point.minute), Modifier.width(72.dp), fontSize = 13.sp, color = linear.link, textDecoration = TextDecoration.Underline)
                    Text(point.label, Modifier.weight(1f), fontSize = 13.sp, color = linear.ink)
                    Text(player.format.format(point.value), color = linear.ink, fontSize = 13.sp,
                        fontWeight = if (point.minute == player.minute) FontWeight.SemiBold else FontWeight.Normal)
                }
            }
        }
    }
}

@Composable
private fun TimelinePlot(player: MediaPlayhead, caption: String, wide: Boolean) {
    val low = player.points.minOf { it.value }
    val high = player.points.maxOf { it.value }
    val start = player.range.first
    val duration = player.range.last - start
    fun fraction(minute: Int) = (minute - start).toFloat() / duration
    fun scrub(x: Float, width: Int) = player.seek(start + ((x / width.coerceAtLeast(1)).coerceIn(0f, 1f) * duration).roundToInt())
    val accent = linear.link
    val grid = linear.strongBorder
    val background = linear.canvas
    BoxWithConstraints(Modifier.fillMaxWidth().height(if (wide) 174.dp else 150.dp).testTag("media-plot")
        .semantics { contentDescription = player.unit; stateDescription = caption }
        .pointerInput(player) { detectTapGestures { scrub(it.x, size.width) } }
        .pointerInput(player) { detectHorizontalDragGestures { change, _ -> scrub(change.position.x, size.width) } }
        .pointerInput(player) {
            awaitPointerEventScope {
                while (true) {
                    val event = awaitPointerEvent()
                    if (event.type == PointerEventType.Move && event.changes.first().type == PointerType.Mouse)
                        scrub(event.changes.first().position.x, size.width)
                }
            }
        }) {
        Canvas(Modifier.fillMaxSize()) {
            fun position(minute: Int, value: Double): Offset {
                val relative = if (high == low) .5 else (value - low) / (high - low)
                return Offset(size.width * fraction(minute), size.height * (.94f - .7f * relative.toFloat()))
            }
            val marker = position(player.minute, player.value)
            for (y in listOf(.24f,.47f,.70f,.94f)) drawLine(grid, Offset(0f, y * size.height), Offset(size.width, y * size.height),
                .7.dp.toPx(), pathEffect = PathEffect.dashPathEffect(floatArrayOf(3.dp.toPx(), 4.dp.toPx())))
            val curve = Path()
            var previous: Offset? = null
            for (point in player.points) {
                val next = position(point.minute, point.value)
                val last = previous
                if (last == null) curve.moveTo(next.x, next.y) else {
                    val dx = (next.x - last.x) / 3
                    curve.cubicTo(last.x + dx, last.y, next.x - dx, next.y, next.x, next.y)
                }
                previous = next
            }
            drawPath(curve, accent, style = Stroke(2.3.dp.toPx()))
            curve.lineTo(size.width, size.height * .94f)
            curve.lineTo(0f, size.height * .94f)
            drawPath(curve, Brush.verticalGradient(listOf(accent.copy(alpha = .22f), accent.copy(alpha = .015f))))
            drawLine(accent.copy(alpha = .7f), Offset(marker.x, 24.dp.toPx()), Offset(marker.x, size.height * .97f), 1.dp.toPx())
            drawCircle(background, 6.dp.toPx(), marker)
            drawCircle(accent, 4.dp.toPx(), marker)
        }
        val width = minOf(116.dp, maxWidth)
        Box(Modifier.width(width).offset(x = (maxWidth * fraction(player.minute) - width / 2).coerceIn(0.dp, maxWidth - width)),
            contentAlignment = Alignment.Center) {
            Text(caption, Modifier.background(linear.ink, RoundedCornerShape(50)).padding(horizontal = 9.dp, vertical = 4.dp),
                fontSize = 11.sp, color = linear.canvas, maxLines = 1)
        }
    }
}
