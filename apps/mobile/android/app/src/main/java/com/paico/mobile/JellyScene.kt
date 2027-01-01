package com.paico.mobile

import java.io.InputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.Base64
import java.util.zip.GZIPInputStream
import kotlin.math.*

// The installed offline editor is the single source for the evaluated Blender meshes.
// Only the gzip payload is read. The chat never creates a WebView or runs script.
internal fun jellyGeometry(editor: InputStream): ByteArray {
    val encoded = editor.bufferedReader().useLines { lines ->
        lines.first { it.contains("Uint8Array.from(atob('") }.substringAfter("atob('").substringBefore("')")
    }
    return GZIPInputStream(Base64.getDecoder().decode(encoded).inputStream()).use { it.readBytes() }
}

internal class JellyMesh(val kind: Int, val vertices: FloatArray, val indices: ShortArray) {
    // Position, normal, sRGB pigment, contact occlusion, fractional bind station.
    companion object { const val stride = 11 }
    val arm = if (kind == 1) JellyArm(vertices) else null
}

/** Read only the chosen ornament (including shared sphere instances), plus the four
 * short arms, bell and eyes. All buffers stay immutable after upload. */
internal class JellyScene(packed: ByteArray, val look: PaiAppearance) {
    val meshes = mutableListOf<JellyMesh>()
    val arms get() = meshes.mapNotNull { it.arm }
    private val data = ByteBuffer.wrap(packed).order(ByteOrder.LITTLE_ENDIAN)
    private fun word() = data.short.toInt() and 65535
    private fun align() { data.position((data.position() + 3) and -4) }
    private fun skip(n: Int) { data.position(data.position() + n); align() }

    private fun delta(size: Int): ShortArray {
        val values = ShortArray(size * 3)
        for (axis in 0..2) {
            var v = 0
            for (i in 0 until size) {
                v += data.short
                values[3 * i + axis] = v.toShort()
            }
        }
        align()
        return values
    }

    init {
        var sphere: JellyMesh? = null
        var shadow = 0
        while (data.hasRemaining()) {
            val kind = word()
            val count = word()
            val length = word()
            val mode = word()
            if (kind == 99) {
                if (++shadow == look.ornament) {
                    val bell = meshes.single { it.kind == 0 }.vertices
                    require(count * JellyMesh.stride == bell.size)
                    for (i in 0 until count) bell[i * JellyMesh.stride + 9] = 1f - (data.get().toInt() and 255) / 255f
                    align()
                } else skip(count)
                continue
            }
            val keep = kind < 3 || kind == look.ornament + 2
            if (!keep && mode != 1) {
                skip(3)
                if (mode != 0) skip(48)
                if (mode != 2) { skip(count * 6); skip(count * 3); skip(length * 2) }
                continue
            }
            val colors = ByteArray(if (kind < 3) count * 3 else 3)
            data.get(colors)
            align()
            val transform = if (mode == 0) null else FloatArray(12) { data.float }
            val mesh = if (mode == 2) checkNotNull(sphere) else {
                val positions = delta(count)
                val normals = ByteArray(count * 3)
                data.get(normals)
                align()
                val vertices = FloatArray(count * JellyMesh.stride)
                for (i in 0 until count) {
                    val base = i * JellyMesh.stride
                    for (a in 0..2) {
                        vertices[base + a] = positions[i * 3 + a] / 12000f
                        vertices[base + 3 + a] = normals[i + count * a] / 127f
                        vertices[base + 6 + a] = (colors[if (kind < 3) i + count * a else a].toInt() and 255) / 255f
                    }
                    vertices[base + 9] = 1f
                }
                JellyMesh(kind, vertices, delta(length / 3))
            }
            if (mode == 1) sphere = mesh
            if (keep) meshes += if (transform == null) mesh else instance(kind, mesh, transform, colors)
        }
        require(arms.size == 4 && arms.count { it.front } == 2 && shadow >= look.ornament)
        meshes += keyboard()
    }

    private fun instance(kind: Int, source: JellyMesh, m: FloatArray, rgb: ByteArray): JellyMesh {
        val p = source.vertices
        val v = p.copyOf()
        val s = FloatArray(3) { i -> m[i].pow(2) + m[i + 4].pow(2) + m[i + 8].pow(2) }
        for (i in p.indices step JellyMesh.stride) {
            for (j in 0..2) {
                val r = j * 4
                v[i + j] = m[r] * p[i] + m[r + 1] * p[i + 1] + m[r + 2] * p[i + 2] + m[r + 3]
                v[i + 3 + j] = m[r] * p[i + 3] / s[0] + m[r + 1] * p[i + 4] / s[1] + m[r + 2] * p[i + 5] / s[2]
                v[i + 6 + j] = (rgb[j].toInt() and 255) / 255f
            }
        }
        return JellyMesh(kind, v, source.indices)
    }

    private val camera = JellyTransform.camera(look.yaw, look.tilt) * JellyTransform.artist.inverse()
    var body = JellyTransform.pose(); private set
    var deck = JellyTransform.pose(); private set
    fun animate(clock: JellyTimeline) {
        val stage = clock.stage() * camera
        val rigid = clock.body(look.ornament == 6 || look.ornament == 8) * JellyTransform.bind
        body = stage * rigid
        val board = if (clock.typing.reach > 0f) {
            val h = 1f - clock.typing.show
            deck = stage * clock.typing.plane * JellyTransform.pose(x = .32f*h, z = -.15f*h, roll = -.12f*h)
            rigid.inverse() * clock.typing.plane
        } else null
        for (mesh in meshes) mesh.arm?.pose(clock, board)
    }
}

/** Bind in model space (Z up, face toward -Y), never in silhouette space. */
internal class JellyArm(points: FloatArray) {
    val bones = FloatArray(16 * 16)
    private val x0: Float
    private val y0: Float
    private val z0 = .105f
    private val length: Float
    val front: Boolean
    val cradle: Boolean
    private val side: Float

    init {
        var x = 0f
        var y = 0f
        var n = 0
        var lo = 3f
        for (i in points.indices step JellyMesh.stride) {
            val z = points[i + 2]
            if (z > .16f) { x += points[i]; y += points[i + 1]; n++ }
            lo = min(lo, z)
        }
        require(n > 0 && lo < 0f)
        x0 = x / n
        y0 = y / n
        length = z0 - lo - .101f
        side = sign(x0)
        front = y0 < 0f
        cradle = front && side < 0f
        for (i in points.indices step JellyMesh.stride)
            points[i + 10] = ((z0 - points[i + 2]) / length).coerceIn(0f, 1f) * 15f
    }

    fun pose(f: JellyTimeline, board: JellyTransform?) {
        val phase = 2.3f * f.time + side * 1.3f + if (front) 0f else 1.15f
        val dx = f.drift * (.017f * sin(phase) + side * .012f - if (front) 0f else .087f) +
            .022f * f.doze + .016f * f.flop * side + x0 * f.wake * (if (front) .4f else .2f) +
            if (front) 0f else .088f * f.typing.lag
        val dy = .018f * f.drift * cos(phase) - .026f * f.flop + y0 * f.wake * (if (front) .4f else .2f)
        val dz = -.011f * f.drift * (1f + sin(phase)) - .04f * f.wake
        val reach = if (cradle) f.reach else 0f
        val typing = if (front && board != null) f.typing.path(Point3(x0,y0,z0), side, board) else null
        for (k in 0..15) {
            val u = k / 15f
            val v = 1f - u
            val u2 = u * u
            var x = dx * u2
            var y = dy * u2
            var z = dz * u2
            val down = length - 2f * dz * u
            val along = 2f * dy * u
            var pitch = atan2(along, down)
            var bend = -atan2(2f * dx * u, hypot(down, along))
            if (typing != null) {
                val w = f.typing.reach
                val p = typing.sample(u, false)
                val t = typing.sample(u, true)
                x = mix(x, p.x - x0, w)
                y = mix(y, p.y - y0, w)
                z = mix(z, p.z - z0 + length * u, w) - .71f*w*(1-w)*step(0f,.57f,u)
                val a = atan2(t.y, -t.z)
                pitch = mix(pitch, if (a > PI*.75) a - 2f*PI.toFloat() else a, w)
                bend = mix(bend, -atan2(t.x, hypot(t.y, t.z)), w)
            }
            if (reach > 0f) {
                // Extend below the lip before curling up. Reverse on interruption.
                fun point(a: Float, b: Float, c: Float, d: Float) =
                    v*v*v*a + 3*v*v*u*b + 3*v*u2*c + u2*u*d
                fun tangent(a: Float, b: Float, c: Float, d: Float) =
                    3f * (v*v*(b-a) + 2f*v*u*(c-b) + u2*(d-c))
                val x3 = -.565f + .075f * f.taps
                val y3 = -1.055f + .036f * f.taps
                val z3 = mix(-.344f, .085f, f.lift) + .073f * f.taps
                val y2 = mix(-.835f, -1.178f, f.lift)
                val z2 = mix(-.505f, -.582f, f.lift)
                x = mix(x, point(x0,x0,-.974f,x3) - x0 + .032f*u2*u2, reach)
                y = mix(y, point(y0,y0,y2,y3) - y0 + .043f*u.pow(1.6f), reach)
                z = mix(z, point(z0,-.448f,z2,z3) - z0 + length*u, reach)
                val tx = tangent(x0,x0,-.974f,x3)
                val ty = tangent(y0,y0,y2,y3)
                val tz = tangent(z0,-.448f,z2,z3)
                val curl = atan2(ty, -tz)
                pitch = mix(pitch, if (curl > 0f) curl - 2f * PI.toFloat() else curl, reach)
                bend = mix(bend, -atan2(tx, hypot(ty, tz)), reach)
            }
            // T(bind + delta) Rx Ry T(-bind), column-major for uniformMatrix4fv.
            val i = k * 16
            val c = cos(pitch); val s = sin(pitch)
            val a = cos(bend); val b = sin(bend)
            val zBind = z0 - length * u
            bones[i] = a; bones[i+1] = s*b; bones[i+2] = -c*b
            bones[i+5] = c; bones[i+6] = s
            bones[i+8] = b; bones[i+9] = -s*a; bones[i+10] = c*a
            bones[i+12] = x + x0 - a*x0 - b*zBind
            bones[i+13] = y + y0 - s*b*x0 - c*y0 + s*a*zBind
            bones[i+14] = z + zBind + c*b*x0 - s*y0 - c*a*zBind
            bones[i+15] = 1f
        }
    }
}
