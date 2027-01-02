package com.paico.mobile

import kotlin.math.*

internal fun mix(a: Float, b: Float, t: Float) = a + (b - a) * t
internal fun step(a: Float, b: Float, value: Float): Float {
    val u = ((value - a) / (b - a)).coerceIn(0f, 1f)
    return u * u * (3 - 2 * u)
}
internal fun arc(t: Float, a: Float, b: Float, c: Float, d: Float) = step(a,b,t) - step(c,d,t)

/** Time advances only while visible. Identity and rendering lifetime are independent:
 * a replaced SurfaceTexture resumes this clock, not a new swim-in. */
internal class JellyTimeline(initial: PaiMotion?) {
    private var mode = initial
    private var fromWork = if (mode == PaiMotion.Work) 1f else 0f
    private var fromThink = if (mode == PaiMotion.Ponder) 1f else 0f
    // Only device execution returns to the bind pose. Fade out the ambient
    // motion too: parking on an arbitrary idle frame can freeze a blink or tilt.
    private var fromDrift = if (mode == PaiMotion.Device) 0f else 1f
    var drift = fromDrift
        private set
    private var changed = -1f
    private var thinkingSince = .68f
    private var workingSince = .69f
    val typing = JellyTyping()
    private var idleSince = 0f
    private var lastPoke = -1f
    private var leavingDoze = 0f
    private var interrupted = -1f
    private var handX = 0f
    private var handY = 0f
    private var dragging = false
    var time = 0f
        private set
    var yaw = 0f
        private set
    var pitch = 0f
        private set
    var work = fromWork
        private set
    private var think = fromThink
    val thinkTime get() = max(0f, time - thinkingSince)
    private val nap get() = if (mode == null) time - idleSince - 60f else -1f
    private val age get() = time - lastPoke
    private val cycle get() = thinkTime % 4f
    private val cradle get() = think * (1f - step(.84f,.92f,work)) * arc(cycle, .49f, 1.49f, 2.8f, 3.57f)
    val reach get() = step(0f, .52f, cradle)
    val lift get() = step(.48f, 1f, cradle)
    val taps get() = arc(cycle, 1.59f, 1.76f, 1.78f, 1.98f) + arc(cycle, 2.10f, 2.27f, 2.30f, 2.52f)
    val doze get() = .38f * arc(nap, .22f, .93f, .94f, 1.34f) + arc(nap, 1.55f, 3.28f, 5.27f, 5.53f) +
        leavingDoze * (1 - step(0f, .42f, time - interrupted))
    val wake get() = arc(nap, 5.27f, 5.47f, 5.47f, 6.15f)
    val swim get() = 2.1f * (1 - step(-.04f, .47f, time)) - .091f * arc(time, .34f, .49f, .49f, .71f)
    val flop get() = sin(time * PI.toFloat() / .34f) * (1 - step(.22f, .7f, time))
    private val poke get() = if (age < .72f) sin(age * 16f) * exp(-age * 5f) * 1.75f else 0f
    private val glance get() = think * arc(cycle, .02f, .57f, 2.78f, 3.36f)
    private val idea get() = think * arc(cycle, 2.80f, 3.10f, 3.13f, 3.57f)
    val eyeX get() = -.027f * typing.lead + .004f * drift * sin(time * 1.93f) + work * (.012f - .047f * typing.check + .076f * typing.sweep +
        .011f * (typing.right.fall - typing.left.fall)) - .048f * glance + .042f * idea
    val eyeY get() = typing.drive * (.058f - .05f * typing.check) + .07f * glance + .035f * idea +
        work * (-.064f + .096f * typing.check - .012f * typing.beat * (1 - typing.drive))
    val blink: Float get() {
        fun lid(v: Float, c: Float) = 1 - step(.015f, .12f, abs(v - c))
        val normal = drift * (1 - think) * max(lid(time % 4.91f, 2.26f), lid(time % 8.18f, 6.42f))
        val quick = max(max(lid(nap, 6.21f), lid(nap, 6.54f)), lid(age, .18f))
        return (max(normal, quick) * (1 - typing.drive * typing.check) +
            typing.drive * (.12f + .385f * typing.squeeze - .12f * typing.check) + doze * 1.25f + think * arc(cycle, 2.26f, 2.49f, 2.53f, 2.79f) +
            poke * .48f).coerceIn(0f, 1f)
    }
    private val jointView get() = step(.015f, .58f, work)
    fun stage() = JellyTransform.pose(y = swim + .138f * work + .105f * max(0f, pitch) * work,
        pitch = pitch * .095f * jointView, yaw = yaw * .59f * jointView)
    fun body(hat: Boolean): JellyTransform {
        val room = if (hat) work else 0f
        val late = typing.rock + typing.lag
        val beat = typing.beat * (1 - typing.drive)
        val lift = typing.drive * (if (hat) .011f else .044f) - .094f * typing.pulse + .023f * late
        val y = .027f * drift * sin(time * 2.12f) + glance * .04f + idea * .057f - .033f * doze +
            .097f * wake + .068f * poke * (1f - .68f * room) + .03f * think - .092f * room +
            .16f * max(0f, pitch) * think + lift + work * (.034f * typing.check - .019f * beat - .031f * typing.nod)
        val tilt = pitch * (1 - jointView) * (1 - .38f * think) + .24f * doze - .05f * glance - .046f * flop +
            work * (.102f - .136f * typing.check + .079f * typing.nod + .017f * beat) +
            .094f * typing.pulse + typing.drive * (-.08f + .074f * typing.check)
        val roll = think * (.21f * arc(cycle, .6f, 1.5f, 2.8f, 3.46f) - .091f * arc(cycle, 2.84f, 3.44f, 3.46f, 3.97f)) -
            .32f * doze + .065f * wake + .014f * drift * sin(time * 1.36f) + .032f * poke + .238f * typing.rock - .049f * typing.lag
        return JellyTransform.pose(x = -.097f * typing.lead, y = y, pitch = tilt,
            yaw = yaw * (1 - jointView) + .044f * work * typing.sweep - .045f * late, roll = roll)
    }
    val wobble get() = .038f * drift * sin(time * 2.12f - .7f) - flop * .13f + poke * .11f +
        .115f * typing.lag - work * .026f * typing.nod + doze * .063f

    private fun interrupt() {
        leavingDoze = doze
        interrupted = time
        idleSince = time
    }

    fun pose(next: PaiMotion?) {
        if (mode == next) return
        interrupt()
        if (next == PaiMotion.Ponder && think < .01f) thinkingSince = time
        if (next == PaiMotion.Work && work < .01f) workingSince = time + .46f
        changed = time
        fromWork = work
        fromThink = think
        fromDrift = drift
        mode = next
    }

    fun poke() { interrupt(); lastPoke = time }
    fun drag(x: Float, y: Float) {
        if (!dragging) interrupt()
        dragging = true
        handX = x; handY = y
    }
    fun release() {
        if (!dragging) return
        dragging = false
        handX = 0f; handY = 0f
        idleSince = time
    }

    fun step(delta: Float) {
        val dt = delta.coerceIn(0f, .08f)
        time += dt
        val spring = 1f - exp(-dt * if (dragging) 24f else 11f)
        yaw = mix(yaw, handX, spring)
        pitch = mix(pitch, handY, spring)
        if (!dragging && abs(yaw) + abs(pitch) <= .001f) {
            yaw = 0f
            pitch = 0f
        }
        val u = step(0f, .52f, time - changed)
        work = mix(fromWork, if (mode == PaiMotion.Work) 1f else 0f, u)
        think = mix(fromThink, if (mode == PaiMotion.Ponder) 1f else 0f, u)
        drift = mix(fromDrift, if (mode == PaiMotion.Device) 0f else 1f, u)
        if (work > 0f || typing.reach > 0f)
            typing.update(max(0f, time - workingSince), work * step(.26f, .69f, time))
    }

    val sleeping get() = nap >= 3.28f && nap < 5.27f
    fun wakeFromSleep() {
        // Round past the suspended interval, even on a zero-delta first pulse.
        if (sleeping) time = idleSince + 65.271f
    }
    // Null means parked until the next external event. Zero means next display pulse.
    val delayMillis: Long? get() = when {
        dragging || yaw != 0f || pitch != 0f || age < .72f ||
            time < .71f || time - changed < .52f || time - interrupted < .42f -> 0L
        mode == PaiMotion.Device -> null
        mode != null -> 0L
        sleeping -> ((5.27f - nap) * 1000).toLong().coerceAtLeast(1)
        nap >= 8f -> null
        nap >= 0f -> 0L
        else -> 42L
    }
}
