package com.skiff.mobile

import android.content.Context
import android.graphics.Bitmap
import android.graphics.Color
import android.opengl.EGL14.*
import android.opengl.EGLConfig
import android.opengl.GLES20.*
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.os.SystemClock
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.concurrent.atomic.AtomicBoolean

/**
 * One GLES2 context/program/FBO for the entire process. No surface, WebView or GL thread
 * is created for static avatars. Invisible targets unregister; the frame loop then stops.
 */
internal object SoftAvatarGlRenderer {
    private const val MAX_SIZE = 512
    private const val FRAME_MS = 40L // 25 fps; never queue a backlog of frames
    private val main by lazy { Handler(Looper.getMainLooper()) }
    private val thread by lazy { HandlerThread("soft-avatar-gl").apply { start() } }
    private val gl by lazy { Handler(thread.looper) }
    @Volatile private var unsupported = false
    private var engine: Engine? = null
    private val targets = linkedSetOf<Target>()
    private var scheduled = false

    internal class Target(
        val avatar: SoftAvatar, val size: Int, initialState: SoftAvatarState,
        val onFrame: (Bitmap) -> Unit, val onFailure: () -> Unit
    ) {
        @Volatile var state = initialState
        @Volatile var active = true
        val pending = AtomicBoolean(false)
        val pixels = IntArray(size * size)
        // Only the UI thread writes these presentation buffers; keep the previous
        // frame intact while Compose swaps to the next frame.
        private val frames by lazy { Array(2) { Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888) } }
        private var nextFrame = 0

        fun deliver() {
            try {
                if (active) {
                    val frame = frames[nextFrame]
                    frame.setPixels(pixels, 0, size, 0, 0, size, size)
                    nextFrame = 1 - nextFrame
                    onFrame(frame)
                }
            } finally { pending.set(false) }
        }

        fun close() {
            active = false
            gl.post {
                targets.remove(this)
                if (targets.isEmpty()) {
                    gl.removeCallbacks(tick)
                    scheduled = false
                }
            }
        }
    }

    fun register(context: Context, avatar: SoftAvatar, size: Int, state: SoftAvatarState,
                 onFrame: (Bitmap) -> Unit, onFailure: () -> Unit): Target? {
        if (unsupported) return null
        val target = Target(avatar, size.coerceIn(1, MAX_SIZE), state, onFrame, onFailure)
        val assets = context.applicationContext.assets
        gl.post {
            if (!target.active) return@post
            if (unsupported) {
                main.post { if (target.active) onFailure() }
                return@post
            }
            targets.add(target)
            try {
                if (engine == null) {
                    val shader = assets.open(SoftAvatarCatalog.ROOT + "avatar.frag.glsl")
                        .bufferedReader().use { it.readText() }
                    engine = Engine().apply { try { initialize(shader) } catch (e: Exception) { release(); throw e } }
                }
                schedule(0)
            } catch (_: Exception) { fallback() }
        }
        return target
    }

    private fun schedule(delay: Long) {
        if (!scheduled && targets.isNotEmpty() && !unsupported) {
            scheduled = true
            gl.postDelayed(tick, delay)
        }
    }

    private val tick = Runnable { renderFrame() }
    private fun renderFrame() {
        scheduled = false
        val start = SystemClock.uptimeMillis()
        try {
            val renderer = requireNotNull(engine)
            // All visible picker cells and the one active chat placement share the
            // same timestamp. Slow drivers run at their sustainable frame rate.
            val time = (start % 3_600_000L) / 1000f
            val rendered = ArrayList<Target>(targets.size)
            for (target in targets) {
                if (!target.active || !target.pending.compareAndSet(false, true)) continue
                renderer.draw(target, time)
                rendered.add(target)
            }
            // Present the entire picker batch together. Posting one update per
            // tile would keep Compose recomposing continuously on slow drivers.
            if (rendered.isNotEmpty()) main.post { rendered.forEach(Target::deliver) }
            val elapsed = SystemClock.uptimeMillis() - start
            // Fast GPUs hit 25 fps; a slow/software driver gets explicit time
            // to let the UI thread breathe instead of spinning at full load.
            val pause = if (elapsed <= FRAME_MS) (FRAME_MS - elapsed).coerceAtLeast(4)
                        else elapsed.coerceIn(16, 120)
            schedule(pause)
        } catch (_: Exception) { fallback() }
    }

    private fun fallback() {
        unsupported = true
        gl.removeCallbacks(tick)
        scheduled = false
        runCatching { engine?.release() }
        engine = null
        targets.forEach { target -> main.post { if (target.active) target.onFailure() } }
        targets.clear()
    }

    private class Engine {
        private var display = EGL_NO_DISPLAY
        private var context = EGL_NO_CONTEXT
        private var surface = EGL_NO_SURFACE
        private var program = 0
        private var texture = 0
        private var fbo = 0
        private var position = -1
        private val uniforms = mutableMapOf<String, Int>()
        private val quad = ByteBuffer.allocateDirect(8 * 4).order(ByteOrder.nativeOrder()).asFloatBuffer()
            .apply { put(floatArrayOf(-1f, -1f, 1f, -1f, -1f, 1f, 1f, 1f)); rewind() }
        private val rgba = ByteBuffer.allocateDirect(MAX_SIZE * MAX_SIZE * 4).order(ByteOrder.LITTLE_ENDIAN)
        private val raw = IntArray(MAX_SIZE * MAX_SIZE)

        fun initialize(fragment: String) {
            display = eglGetDisplay(EGL_DEFAULT_DISPLAY)
            check(display != EGL_NO_DISPLAY && eglInitialize(display, IntArray(2), 0, IntArray(2), 0))
            val configs = arrayOfNulls<EGLConfig>(1)
            val count = IntArray(1)
            check(eglChooseConfig(display, intArrayOf(
                EGL_SURFACE_TYPE, EGL_PBUFFER_BIT, EGL_RENDERABLE_TYPE, EGL_OPENGL_ES2_BIT,
                EGL_RED_SIZE, 8, EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_ALPHA_SIZE, 8, EGL_NONE
            ), 0, configs, 0, 1, count, 0) && count[0] > 0)
            val config = requireNotNull(configs[0])
            context = eglCreateContext(display, config, EGL_NO_CONTEXT, intArrayOf(EGL_CONTEXT_CLIENT_VERSION, 2, EGL_NONE), 0)
            check(context != EGL_NO_CONTEXT)
            surface = eglCreatePbufferSurface(display, config, intArrayOf(EGL_WIDTH, 1, EGL_HEIGHT, 1, EGL_NONE), 0)
            check(surface != EGL_NO_SURFACE && eglMakeCurrent(display, surface, surface, context))
            val vertex = compile(GL_VERTEX_SHADER, "attribute vec2 position; void main(){gl_Position=vec4(position,0.0,1.0);}")
            try {
                val fragmentId = compile(GL_FRAGMENT_SHADER, fragment)
                try {
                    program = glCreateProgram()
                    glAttachShader(program, vertex)
                    glAttachShader(program, fragmentId)
                    glLinkProgram(program)
                    val status = IntArray(1)
                    glGetProgramiv(program, GL_LINK_STATUS, status, 0)
                    check(status[0] == GL_TRUE)
                } finally { glDeleteShader(fragmentId) }
            } finally { glDeleteShader(vertex) }
            glUseProgram(program)
            position = glGetAttribLocation(program, "position")
            check(position >= 0)
            listOf("res", "time", "shape", "wide", "tall", "irr", "st", "tint", "shadowTint", "accentTint", "blushTint")
                .forEach { name -> uniforms[name] = glGetUniformLocation(program, name).also { check(it >= 0) } }
            val id = IntArray(1)
            glGenTextures(1, id, 0); texture = id[0]
            glBindTexture(GL_TEXTURE_2D, texture)
            glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST)
            glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_NEAREST)
            glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, MAX_SIZE, MAX_SIZE, 0, GL_RGBA, GL_UNSIGNED_BYTE, null)
            glGenFramebuffers(1, id, 0); fbo = id[0]
            glBindFramebuffer(GL_FRAMEBUFFER, fbo)
            glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, texture, 0)
            check(glCheckFramebufferStatus(GL_FRAMEBUFFER) == GL_FRAMEBUFFER_COMPLETE)
            glEnableVertexAttribArray(position)
            glVertexAttribPointer(position, 2, GL_FLOAT, false, 0, quad)
            glDisable(GL_BLEND) // shader output is straight RGBA, not already premultiplied
            glDisable(GL_DITHER)
            glEnable(GL_SCISSOR_TEST)
            glClearColor(0f, 0f, 0f, 0f)
            check(glGetError() == GL_NO_ERROR)
        }

        private fun compile(type: Int, source: String): Int {
            val shader = glCreateShader(type)
            glShaderSource(shader, source)
            glCompileShader(shader)
            val status = IntArray(1)
            glGetShaderiv(shader, GL_COMPILE_STATUS, status, 0)
            if (status[0] != GL_TRUE) {
                glDeleteShader(shader)
                error("Soft avatar shader unavailable")
            }
            return shader
        }

        private fun uniform(name: String, value: Float) = glUniform1f(uniforms.getValue(name), value)
        private fun color(name: String, hex: String) {
            val color = Color.parseColor(hex)
            glUniform3f(uniforms.getValue(name), Color.red(color) / 255f, Color.green(color) / 255f, Color.blue(color) / 255f)
        }

        fun draw(target: Target, time: Float) {
            val n = target.size
            val avatar = target.avatar
            glViewport(0, 0, n, n)
            glScissor(0, 0, n, n)
            glClear(GL_COLOR_BUFFER_BIT)
            glUniform2f(uniforms.getValue("res"), n.toFloat(), n.toFloat())
            uniform("time", time)
            uniform("shape", avatar.shape.toFloat())
            uniform("wide", avatar.width)
            uniform("tall", avatar.height)
            uniform("irr", avatar.irregular)
            uniform("st", target.state.shaderValue.toFloat())
            color("tint", avatar.tint); color("shadowTint", avatar.shadow)
            color("accentTint", avatar.accent); color("blushTint", avatar.blush)
            glDrawArrays(GL_TRIANGLE_STRIP, 0, 4)
            rgba.clear()
            glReadPixels(0, 0, n, n, GL_RGBA, GL_UNSIGNED_BYTE, rgba)
            check(glGetError() == GL_NO_ERROR)
            rgba.asIntBuffer().get(raw, 0, n * n)
            // GL rows start at the bottom; Android rows start at the top. setPixels
            // accepts straight ARGB and performs the one required premultiplication.
            for (y in 0 until n) {
                val from = (n - 1 - y) * n
                val to = y * n
                for (x in 0 until n) {
                    val pixel = raw[from + x]
                    target.pixels[to + x] = (pixel and 0xff00ff00.toInt()) or
                        ((pixel and 0x000000ff) shl 16) or ((pixel ushr 16) and 0x000000ff)
                }
            }
        }

        fun release() {
            if (context != EGL_NO_CONTEXT && eglGetCurrentContext() == context) {
                glDeleteFramebuffers(1, intArrayOf(fbo), 0)
                glDeleteTextures(1, intArrayOf(texture), 0)
                glDeleteProgram(program)
            }
            if (display != EGL_NO_DISPLAY) {
                eglMakeCurrent(display, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT)
                if (surface != EGL_NO_SURFACE) eglDestroySurface(display, surface)
                if (context != EGL_NO_CONTEXT) eglDestroyContext(display, context)
                eglTerminate(display)
            }
            eglReleaseThread()
        }
    }
}
