package com.paico.mobile

import android.graphics.Bitmap
import android.graphics.pdf.PdfRenderer
import android.media.MediaDataSource
import android.media.MediaPlayer
import android.os.Handler
import android.os.HandlerThread
import android.os.ParcelFileDescriptor
import android.os.ProxyFileDescriptorCallback
import android.os.storage.StorageManager
import android.system.ErrnoException
import android.system.OsConstants
import android.view.SurfaceHolder
import android.view.SurfaceView
import androidx.compose.foundation.layout.*
import androidx.compose.material3.Slider
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import kotlinx.coroutines.*
import java.io.IOException
import kotlin.math.roundToInt

@Composable
internal fun FilePdf(model: AppModel, ranges: PreviewRanges?, fail: (Exception) -> Unit, local: java.io.File? = null) {
    val storage = LocalContext.current.getSystemService(StorageManager::class.java)
    var pages by remember { mutableIntStateOf(0) }
    var index by remember { mutableIntStateOf(0) }
    var image by remember { mutableStateOf<Bitmap?>(null) }
    LaunchedEffect(ranges, local) {
        try {
            withContext(Dispatchers.IO) {
                suspend fun render(fd: ParcelFileDescriptor) {
                    PdfRenderer(fd).use { pdf ->
                        require(pdf.pageCount > 0)
                        pages = pdf.pageCount
                        snapshotFlow { index }.collect { i ->
                            pdf.openPage(i).use { page ->
                                val scale = 2560f / maxOf(page.width, page.height).coerceAtLeast(1)
                                val bitmap = Bitmap.createBitmap((page.width * scale).roundToInt(),
                                    (page.height * scale).roundToInt(), Bitmap.Config.ARGB_8888)
                                bitmap.eraseColor(android.graphics.Color.WHITE)
                                page.render(bitmap, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                                ensureActive()
                                if (index == i) image = bitmap
                            }
                        }
                    }
                }
                if (local != null) {
                    ParcelFileDescriptor.open(local, ParcelFileDescriptor.MODE_READ_ONLY).use { render(it) }
                    return@withContext
                }
                requireNotNull(ranges)
                val worker = HandlerThread("PdfReader").apply { start() }
                try {
                    val callback = object : ProxyFileDescriptorCallback() {
                        override fun onGetSize() = ranges.size
                        override fun onRelease() = ranges.close()
                        override fun onRead(offset: Long, size: Int, data: ByteArray): Int = try {
                            var done = 0
                            while (done < size && offset + done < ranges.size)
                                done += ranges.read(offset + done, data, done, size - done)
                            done
                        } catch (e: Exception) {
                            launch(Dispatchers.Main) { fail(e) }
                            throw ErrnoException("read", OsConstants.EIO)
                        }
                    }
                    storage.openProxyFileDescriptor(ParcelFileDescriptor.MODE_READ_ONLY, callback, Handler(worker.looper)).use { render(it) }
                } finally { worker.quitSafely() }
            }
        } catch (e: CancellationException) { throw e }
        catch (e: Exception) { fail(e) }
    }
    Column(Modifier.fillMaxSize(), horizontalAlignment = Alignment.CenterHorizontally) {
        Box(Modifier.weight(1f)) {
            image?.let { ZoomableImage(it.asImageBitmap(), model.t("第 ${index + 1} 页", "Page ${index + 1}"), remember(index) { ImageViewport() }) }
                ?: FileLoading()
        }
        if (pages > 1) Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            LinearIconAction("‹", model.t("上一页", "Previous page"), Modifier.testTag("pdf-prev"), image != null && index > 0) { image = null; index-- }
            Text("${index + 1} / $pages", color = linear.secondary)
            LinearIconAction("‹", model.t("下一页", "Next page"), Modifier.testTag("pdf-next").rotate(180f), image != null && index + 1 < pages) { image = null; index++ }
        }
    }
}

@Composable
internal fun FileVideo(model: AppModel, ranges: PreviewRanges, fail: (Exception) -> Unit) {
    val scope = rememberCoroutineScope()
    val player = remember { MediaPlayer() }
    var playing by remember { mutableStateOf(false) }
    var duration by remember { mutableIntStateOf(0) }
    var position by remember { mutableIntStateOf(0) }
    var seeking by remember { mutableStateOf<Float?>(null) }
    var ratio by remember { mutableFloatStateOf(16f / 9) }
    DisposableEffect(player) {
        val source = object : MediaDataSource() {
            override fun getSize() = ranges.size
            override fun readAt(position: Long, buffer: ByteArray, offset: Int, size: Int): Int = try {
                ranges.read(position, buffer, offset, size)
            } catch (e: Exception) {
                scope.launch { fail(e) }
                throw IOException()
            }
            override fun close() = ranges.close()
        }
        player.setOnErrorListener { _, _, _ -> fail(ApiFailure(415, json("code" to "UNSUPPORTED"))); true }
        player.setOnPreparedListener {
            if (it.videoWidth < 1 || it.videoHeight < 1 || it.duration < 1) fail(IllegalArgumentException())
            else {
                ratio = it.videoWidth.toFloat() / it.videoHeight
                duration = it.duration
                it.seekTo(0)
            }
        }
        player.setOnCompletionListener { playing = false; position = duration }
        try {
            player.setDataSource(source)
            player.prepareAsync()
        } catch (e: Exception) { fail(e) }
        onDispose {
            ranges.close()
            player.release()
        }
    }
    LaunchedEffect(playing) {
        while (playing) {
            position = player.currentPosition.coerceIn(0, duration)
            delay(250)
        }
    }
    Column(Modifier.fillMaxSize()) {
        Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
            AndroidView(modifier = Modifier.aspectRatio(ratio), factory = { context ->
                SurfaceView(context).apply {
                    holder.addCallback(object : SurfaceHolder.Callback {
                        override fun surfaceCreated(holder: SurfaceHolder) = player.setDisplay(holder)
                        override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) = Unit
                        override fun surfaceDestroyed(holder: SurfaceHolder) = Unit
                    })
                }
            })
            if (duration == 0) FileLoading()
        }
        if (duration > 0) Row(Modifier.fillMaxWidth().padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            LinearTextButton({
                if (playing) player.pause() else player.start()
                playing = !playing
            }, Modifier.heightIn(min = 48.dp).testTag(if (playing) "video-pause" else "video-play")) {
                Text(if (playing) model.t("暂停", "Pause") else model.t("播放", "Play"))
            }
            Slider(seeking ?: position.toFloat(), { seeking = it }, Modifier.weight(1f).testTag("video-seek"),
                valueRange = 0f..duration.toFloat(), onValueChangeFinished = {
                    seeking?.let {
                        position = it.toInt()
                        player.seekTo(position.toLong(), MediaPlayer.SEEK_CLOSEST)
                    }
                    seeking = null
                })
            fun time(ms: Int) = "%d:%02d".format(ms / 60000, ms / 1000 % 60)
            Text("${time(seeking?.toInt() ?: position)} / ${time(duration)}", style = LinearTokens.mono, color = linear.secondary)
        }
    }
}
