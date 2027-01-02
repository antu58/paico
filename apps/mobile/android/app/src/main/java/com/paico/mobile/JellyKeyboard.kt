package com.paico.mobile

import kotlin.math.*

internal data class Point3(val x: Float, val y: Float, val z: Float) {
    operator fun plus(p: Point3) = Point3(x + p.x, y + p.y, z + p.z)
    operator fun minus(p: Point3) = Point3(x - p.x, y - p.y, z - p.z)
    operator fun times(k: Float) = Point3(x * k, y * k, z * k)
}

/** Rigid transforms in the editor's E-camera space. All matrices uploaded column major. */
internal class JellyTransform(private val x: Point3, private val y: Point3, val z: Point3, val origin: Point3) {
    fun rotate(p: Point3) = Point3(x.x*p.x + y.x*p.y + z.x*p.z, x.y*p.x + y.y*p.y + z.y*p.z, x.z*p.x + y.z*p.y + z.z*p.z)
    operator fun times(p: Point3) = rotate(p) + origin
    operator fun times(m: JellyTransform) = JellyTransform(rotate(m.x), rotate(m.y), rotate(m.z), this * m.origin)
    fun inverse(): JellyTransform {
        val a = Point3(x.x,y.x,z.x); val b = Point3(x.y,y.y,z.y); val c = Point3(x.z,y.z,z.z)
        return JellyTransform(a,b,c, a * -origin.x + b * -origin.y + c * -origin.z)
    }
    fun array() = floatArrayOf(x.x,x.y,x.z,0f, y.x,y.y,y.z,0f, z.x,z.y,z.z,0f, origin.x,origin.y,origin.z,1f)

    companion object {
        fun pose(x: Float = 0f, y: Float = 0f, z: Float = 0f, pitch: Float = 0f, yaw: Float = 0f, roll: Float = 0f): JellyTransform {
            val a = cos(pitch); val b = sin(pitch); val c = cos(yaw); val d = sin(yaw); val e = cos(roll); val f = sin(roll)
            return JellyTransform(Point3(c*e,c*f,-d), Point3(b*d*e-a*f,b*d*f+a*e,b*c),
                Point3(a*d*e+b*f,a*d*f-b*e,a*c), Point3(x,y,z))
        }

        fun camera(yaw: Int, tilt: Int): JellyTransform {
            val h = yaw * PI.toFloat() / 18000f; val v = tilt * PI.toFloat() / 18000f
            return JellyTransform(Point3(cos(h),-sin(h)*sin(v),sin(h)*cos(v)),
                Point3(sin(h),cos(h)*sin(v),-cos(h)*cos(v)), Point3(0f,cos(v),sin(v)), Point3(0f,0f,0f))
        }

        val artist = camera(-3300, -1600)
        // EYE - 8 * forward, with the chat rig's anchor offset.
        val anchor = pose(y = .084f, z = .07f)
        val bind = anchor * artist * pose(.07606628f,.11713231f,-.4870659f)
    }
}

internal class JellyTyping {
    private val strokes = floatArrayOf(.146f,.318f,.485f,.649f,.827f,.995f,1.156f,1.325f)
    var drive = 0f; private set
    var rock = 0f; private set
    var lag = 0f; private set
    var lead = 0f; private set
    var pulse = 0f; private set
    var squeeze = 0f; private set
    var reach = 0f; private set
    var show = 0f; private set
    var check = 0f; private set
    var nod = 0f; private set
    var sweep = 0f; private set
    var plane = JellyTransform.pose(); private set
    val beat get() = left.press + right.press
    class Hand {
        var fall = 0f
        var press = 0f
        var high = 0f
    }
    val left = Hand()
    val right = Hand()

    fun update(t: Float, amount: Float) {
        val s = t % 1.776f
        val sign = if ((t / 1.776f).toInt() % 2 == 0) 1 else -1
        show = step(.54f, .982f, amount)
        reach = step(.03f, .68f, amount)
        drive = step(.32f,.99f,amount)
        check = arc(s,1.354f,1.51f,1.576f,1.748f)
        nod = arc(s,1.57f,1.678f,1.687f,1.775f)
        sweep = sign * .33f * check
        squeeze = arc(s,.396f,.524f,.616f,.743f) + arc(s,1.077f,1.22f,1.277f,1.429f)
        pulse = drive * (arc(s,.112f,.218f,.238f,.415f) + arc(s,.455f,.552f,.584f,.741f) +
            arc(s,.792f,.886f,.921f,1.082f) + arc(s,1.125f,1.223f,1.265f,1.433f))
        fun wave(p: Float): Float {
            val phase = 2f * PI.toFloat() * (p-.212f) / .674f
            val strength = drive * step(0f,.156f,p) * (1 - step(1.27f,1.656f,p))
            return strength * sign * (cos(phase)*(.83f+.19f*cos(PI.toFloat()*(p-.214f)/.674f))+.085f*sin(phase*2))
        }
        rock = wave(s)
        lag = wave(s-.086f) - rock
        lead = wave(s+.04f)
        left.fall = 0f; left.press = 0f; left.high = 0f
        right.fall = 0f; right.press = 0f; right.high = 0f
        for (i in strokes.indices) {
            val hand = if ((if (i % 2 == 0) -1 else 1) * sign < 0) left else right
            val other = if (hand === left) right else left
            val v = s - strokes[i] + .019f
            hand.fall += arc(v,-.118f,-.017f,.062f,.159f) * step(.92f,.98f,amount)
            hand.press += arc(v,-.017f,.016f,.026f,.062f) * step(.98f,1f,amount)
            val accent = if (i == 0 || i == 4 || i == 7) 1f else .75f
            other.high += drive * accent * arc(v,-.118f,.009f,.026f,.156f)
        }
        plane = JellyTransform.pose(.866f, -.791f + .008f * sin(t * 2.2f), 1.481f, -.91f, .51f, .015f)
    }

    // Cubic Hermite chain in model space. End tangent follows the key normal;
    // the fully bound cap extends .101 past the last joint along that tangent.
    fun path(start: Point3, side: Float, board: JellyTransform): TypingPath {
        val hand = if (side < 0f) left else right
        val flick = hand.high * (1 - hand.fall)
        val lift = (1 - hand.fall) * (.11f + .012f*check + .052f*drive + .248f*hand.high) - TRAVEL*hand.press
        fun deck(dx: Float, y: Float, z: Float) = board * Point3(side * (PITCH + dx*flick), y, z)
        val points = arrayOf(start, Point3(start.x, start.y - .116f, if (side > 0) -.167f else -.226f),
            Point3(start.x - if (side > 0) .004f else .04f, -.854f, if (side > 0) -.187f else -.251f),
            deck(.043f,.48f,.122f+.155f*flick), deck(.084f,.229f+.046f*flick,.217f+lift*.54f+.060f*flick),
            deck(.063f,.054f*flick,.137f+lift))
        return TypingPath(points, board.z)
    }
}

internal class TypingPath(private val p: Array<Point3>, normal: Point3) {
    private val m = Array(6) { j -> when (j) {
        0 -> Point3(0f,0f,-.38f)
        5 -> normal * -.231f
        else -> (p[j+1] - p[j-1]) * .5f
    } }
    fun sample(u: Float, tangent: Boolean): Point3 {
        val i = min(4, (u*5).toInt())
        val r = u*5 - i; val s = 1 - r
        fun component(a: Float, b: Float, c: Float, d: Float) = if (tangent)
            (b-a)*6*r*s + c*s*(1-3*r) + d*r*(3*r-2)
        else a*s*s*(1+2*r) + b*r*r*(1+2*s) + c*r*s*s - d*s*r*r
        return Point3(component(p[i].x,p[i+1].x,m[i].x,m[i+1].x),
            component(p[i].y,p[i+1].y,m[i].y,m[i+1].y), component(p[i].z,p[i+1].z,m[i].z,m[i+1].z))
    }
}

private const val PITCH = .307f
internal const val TRAVEL = .041f
internal const val KEYBOARD = 11

/** One indexed mesh, including bevels and key caps; the last attribute selects key travel. */
internal fun keyboard(): JellyMesh {
    val vertices = FloatArray(15 * 5 * 28 * JellyMesh.stride)
    val faces = ShortArray(15 * 10 * 28 * 3)
    var index = 0
    var face = 0
    fun triangle(a: Int, b: Int, c: Int) {
        faces[face++] = a.toShort(); faces[face++] = b.toShort(); faces[face++] = c.toShort()
    }
    fun solid(w: Float, d: Float, r: Float, bottom: Float, top: Float, bevel: Float, colors: IntArray,
              col: Int = 0, row: Int = 0) {
        val heights = floatArrayOf(bottom,bottom + bevel*.57f,top - bevel,top - bevel*.28f,top)
        val insets = floatArrayOf(bevel*.64f,0f,0f,bevel*.27f,bevel)
        for (k in 0..4) {
            val base = index / JellyMesh.stride
            for (i in 0..3) for (j in 0..6) {
                val a = PI.toFloat() * .5f * (i+j/6f)
                val x = (w/2-r) * (if (i == 0 || i == 3) 1 else -1) + (r-insets[k])*cos(a)
                val y = (d/2-r) * (if (i < 2) 1 else -1) + (r-insets[k])*sin(a)
                val shade = 1 + (.035f*sin(a)-.045f*cos(a)) * (if (k == 4) .22f else 1f)
                vertices[index] = x + col*PITCH; vertices[index+1] = y + row*.223f; vertices[index+2] = heights[k]
                vertices[index+5] = 1f
                for (c in 0..2) vertices[index+6+c] = ((colors[k] shr ((2-c)*8)) and 255) * shade / 255f
                vertices[index+9] = if (top > 0) 1f else 0f
                vertices[index+10] = if (row == 0 && abs(col) == 1) col.toFloat() else 0f
                index += JellyMesh.stride
            }
            for (i in 0..27) {
                val a = base + i; val b = base + (i + 1) % 28
                if (k == 0) triangle(base,b,a) else {
                    triangle(a-28,b-28,b); triangle(a-28,b,a)
                }
                if (k == 4) triangle(base,a,b)
            }
        }
    }
    solid(1.681f,.767f,.131f,-.106f,-.056f,.018f, intArrayOf(0x5C6695,0x7B88BF,0xA7B4E2,0xCBD5FF,0x616FA9))
    solid(1.618f,.718f,.111f,-.063f,-.048f,.005f, intArrayOf(0x5E6398,0x5D67A3,0x7078AF,0x7D88C2,0x3F4B8A))
    for (row in -1..1) for (col in -2..2) {
        if (row == -1 && abs(col) == 1) continue
        val space = row == -1 && col == 0
        solid(if (space) .884f else .252f,.169f,.048f,-.054f,.036f,.018f,
            if (space) intArrayOf(0x8592D5,0x9EAAE1,0xB0C1EF,0xDAE8FF,0xD1E0FF)
            else intArrayOf(0x9199C0,0xA6B1DA,0xC1CCEE,0xFFFFFF,0xF7FAFF), col, row)
    }
    return JellyMesh(KEYBOARD, vertices, faces)
}
