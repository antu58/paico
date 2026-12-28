package com.paico.mobile

import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.zip.Inflater
import kotlin.math.pow
import kotlin.math.roundToInt

private fun ByteArray.u(i: Int) = this[i].toInt() and 255
private val toLinear = FloatArray(256) {
    val c = it / 255.0
    (if (c <= .04045) c / 12.92 else ((c + .055) / 1.055).pow(2.4)).toFloat()
}
private val display = IntArray(8193) {
    val c = it / 8192.0
    (255 * if (c <= .0031308) 12.92 * c else 1.055 * c.pow(1 / 2.4) - .055).roundToInt()
}

// The directory points to independent raw DEFLATE blocks. Only the current
// action, one optional ornament and one pair of frame buffers are live.
private class MotionPack(private val bytes: ByteArray, ornament: Boolean = false) {
    val view: ByteBuffer = ByteBuffer.wrap(bytes).order(ByteOrder.LITTLE_ENDIAN)
    private val directory = if (ornament) 1040 else 16
    fun word(i: Int) = view.getShort(i).toInt() and 65535
    val width = word(4)
    val height = word(6)
    val count = word(8)
    fun offset(i: Int) = view.getInt(directory + 4 * i)

    init {
        require(bytes.copyOfRange(0, 4).decodeToString() == if (ornament) "PMO1" else "PMA1")
        require(count > 0 && width.toLong() * height in 1..65536 &&
            offset(0) == directory + 4 * (count+1) && offset(count) == bytes.size)
    }

    fun unpack(inflater: Inflater, i: Int, out: ByteArray, skip: Int = 0) {
        require(i in 0 until count)
        val start = offset(i) + skip
        inflater.reset()
        inflater.setInput(bytes, start, offset(i+1)-start)
        require(inflater.inflate(out) == out.size)
    }

    fun palette() = FloatArray(1024) { i ->
        val alpha = bytes.u(16 + (i or 3)) / 255f
        if (i % 4 == 3) alpha else toLinear[bytes.u(16+i)] * alpha
    }
}

internal class PaiFrames(body: ByteArray, private val look: PaiAppearance, patch: ByteArray? = null) : AutoCloseable {
    private val clip = MotionPack(body)
    val width = clip.width
    val height = clip.height
    val count = clip.count
    val aspect = clip.word(12).toFloat()/clip.word(14)
    val extent = 1f + 26f/clip.word(14)
    private val n = width*height
    val pixels = IntArray(n)
    private val planes = ByteArray(8*n)
    private val scale = body.u(10)
    private val art = if (look.ornament > 0) MotionPack(requireNotNull(patch), true) else null
    private val swap = art != null && body.u(11) == look.ornament
    private val palette = art?.palette()
    private val indices = ByteArray(if (art == null) 0 else 2*art.width*art.height)
    private val pair = FloatArray(8)
    private val rgb = intArrayOf(look.rgb shr 16, look.rgb shr 8 and 255, look.rgb and 255)
    private val inflater = Inflater(true)

    override fun close() = inflater.end()

    private fun sample(art: MotionPack, u: Float, v: Float, visibility: Float) {
        val x = u * art.width - .5f
        val y = v * art.height - .5f
        if (x < 0 || y < 0 || x >= art.width-1 || y >= art.height-1) {
            pair.fill(0f)
            return
        }
        val dx = x - x.toInt()
        val dy = y - y.toInt()
        val colors = requireNotNull(palette)
        var pos = y.toInt()*art.width + x.toInt()
        for (side in 0..1) {
            val a = 4 * indices.u(pos)
            val b = 4 * indices.u(pos+1)
            val c = 4 * indices.u(pos+art.width)
            val d = 4 * indices.u(pos+art.width+1)
            for (k in 0..3) pair[side*4+k] = visibility *
                ((colors[a+k]*(1-dx) + colors[b+k]*dx)*(1-dy) + (colors[c+k]*(1-dx) + colors[d+k]*dx)*dy)
            pos += art.width * art.height
        }
    }

    fun frame(index: Int): Int {
        val offset = clip.offset(index)
        val delay = clip.word(offset)
        require(delay > 0)
        clip.unpack(inflater, index, planes, 32)
        for (i in 1 until planes.size) planes[i] = (planes[i] + planes[i-1]).toByte()
        art?.unpack(inflater, clip.word(offset + 4), indices)
        val visibility = clip.word(offset + 6) / 65535f
        val a = clip.view.getFloat(offset+8)
        val b = clip.view.getFloat(offset+12)
        val c = clip.view.getFloat(offset+16)
        val d = clip.view.getFloat(offset+20)
        val e = clip.view.getFloat(offset+24)
        val f = clip.view.getFloat(offset+28)
        var i = 0
        for (y in 0 until height) for (x in 0 until width) {
            if (art != null) sample(art, a*x+b*y+c, d*x+e*y+f, visibility)
            val body = planes.u(2*n+i)/255f
            val fixed = planes.u(6*n+i)/255f
            val front = pair[7]
            val lower = (1-front)*(1-fixed)
            val alpha = 1-lower*(1-body)*(1-pair[3])
            var pixel = (alpha*255).roundToInt()
            if (pixel != 0) {
                // The screen mask changes order only. Eyes stay behind the rim.
                val panel = swap && planes.u(7*n+i) > 0
                val fg = if (panel) 1-fixed else 1f
                val keep = scale*fixed*(if (panel) 1f else 1-front)
                for (k in 0..2) {
                    val tint = minOf(255, (rgb[k]*planes.u(i)+64)/128 + planes.u(n+i))
                    val base = toLinear[tint]*body + pair[k]*(1-body)
                    val value = base*lower + keep*toLinear[planes.u((3+k)*n+i)] + fg*pair[k+4]
                    pixel = (pixel shl 8) or display[minOf(8192, (8192*value/alpha).roundToInt())]
                }
            }
            pixels[i++] = pixel
        }
        return delay
    }
}
