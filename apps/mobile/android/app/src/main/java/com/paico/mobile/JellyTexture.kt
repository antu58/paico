package com.paico.mobile

import android.content.Context
import android.graphics.SurfaceTexture
import android.os.Handler
import android.os.HandlerThread
import android.os.SystemClock
import android.util.Log
import android.view.Choreographer
import android.view.TextureView

/** Unlike a SurfaceView this transparent texture is composited *inside* the
 * Compose hierarchy, below the activity sheet and alongside the native controls. */
internal class JellyTexture(
    context: Context, private val look: PaiAppearance, private val clock: JellyTimeline,
    private val failed: () -> Unit
) : TextureView(context), TextureView.SurfaceTextureListener {
    private var visible = false
    private var enabled = false
    private var current: PaiMotion? = null
    private var diameter = 0f
    @Volatile private var renderer: Renderer? = null
    @Volatile var frames = 0L
        private set
    val parked get() = renderer?.parked ?: true

    init {
        isOpaque = false
        importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
        surfaceTextureListener = this
    }

    fun update(motion: PaiMotion?, active: Boolean, diameterPx: Float) {
        if (current == motion && enabled == active && diameter == diameterPx) return
        current = motion
        enabled = active
        diameter = diameterPx
        sync()
    }

    override fun onVisibilityAggregated(isVisible: Boolean) {
        super.onVisibilityAggregated(isVisible)
        visible = isVisible
        sync()
    }

    private fun sync() {
        renderer?.update(current, visible && enabled, width, height, diameter)
    }

    fun poke() { renderer?.interact { poke() } }
    fun drag(x: Float, y: Float) { renderer?.interact { drag(x, y) } }
    fun releaseDrag() { renderer?.interact { release() } }

    override fun onSurfaceTextureAvailable(texture: SurfaceTexture, width: Int, height: Int) {
        try {
            renderer = Renderer(texture)
            sync()
        } catch (error: Throwable) {
            if (error is VirtualMachineError && error !is OutOfMemoryError) throw error
            Log.w("PaiPortrait", "Renderer unavailable: ${error.javaClass.simpleName}")
            failed()
        }
    }
    override fun onSurfaceTextureSizeChanged(texture: SurfaceTexture, width: Int, height: Int) = sync()
    override fun onSurfaceTextureUpdated(texture: SurfaceTexture) = Unit
    override fun onSurfaceTextureDestroyed(texture: SurfaceTexture): Boolean {
        renderer?.destroy() ?: texture.release()
        renderer = null
        return false // The GL thread releases the texture after detaching the EGL window.
    }

    private inner class Renderer(val texture: SurfaceTexture) : Choreographer.FrameCallback {
        @Volatile var parked = true
            private set
        private val thread = HandlerThread("Pai portrait").apply { start() }
        private val handler = Handler(thread.looper)
        private val gl = JellyGl()
        private lateinit var scene: JellyScene
        private val pulses by lazy { Choreographer.getInstance() }
        private var last = 0L
        private var running = false
        private var pending = false
        private var broken = false
        @Volatile private var disposed = false
        private val wake = Runnable { guarded { clock.wakeFromSleep(); request() } }

        // Surface teardown can briefly overlap the next GL worker. Only render
        // threads take this lock; UI input and visibility changes just enqueue.
        private inline fun guarded(block: () -> Unit): Unit = synchronized(clock) {
            if (disposed || broken) return
            try { block() } catch (error: Throwable) {
                if (error is VirtualMachineError && error !is OutOfMemoryError) throw error
                broken = true
                stop()
                gl.close()
                Log.w("PaiPortrait", "Rendering unavailable: ${error.javaClass.simpleName}")
                post { if (renderer === this) failed() }
            }
        }

        fun update(next: PaiMotion?, active: Boolean, width: Int, height: Int, size: Float) {
            handler.post {
                guarded {
                    if (!active || !running) clock.release()
                    stop()
                    clock.pose(next)
                    if (active && width > 0 && height > 0 && size > 0f) {
                        if (!::scene.isInitialized) {
                            scene = JellyScene(context.assets.open("editor.html").use(::jellyGeometry), look)
                            if (disposed) return@guarded
                            gl.open(texture, scene)
                        }
                        gl.size(width, height, size)
                        running = true
                        request()
                    }
                }
            }
        }

        fun interact(action: JellyTimeline.() -> Unit) {
            handler.post {
                guarded {
                    clock.action()
                    if (running) {
                        handler.removeCallbacks(wake)
                        if (pending) pulses.removeFrameCallback(this)
                        pending = false
                        request()
                    }
                }
            }
        }

        private fun request(delay: Long = 0L) {
            if (!running || pending || disposed) return
            pending = true
            parked = false
            pulses.postFrameCallbackDelayed(this, delay)
        }

        override fun doFrame(frameTimeNanos: Long) {
            pending = false
            if (!running) return
            guarded {
                clock.step(if (last == 0L) 0f else (frameTimeNanos - last) / 1_000_000_000f)
                last = frameTimeNanos
                gl.render(scene, clock)
                frames++
                val delay = clock.delayMillis
                when {
                    delay == null -> { last = 0; parked = true }
                    clock.sleeping -> { last = 0; parked = true; handler.postDelayed(wake, delay) }
                    else -> request((delay - (SystemClock.uptimeMillis() - frameTimeNanos / 1_000_000)).coerceAtLeast(0L))
                }
            }
        }

        private fun stop() {
            running = false
            handler.removeCallbacks(wake)
            if (pending) pulses.removeFrameCallback(this)
            pending = false
            last = 0L
            parked = true
        }

        fun destroy() {
            disposed = true
            handler.post {
                stop()
                try { gl.close() } finally {
                    texture.release()
                    thread.quitSafely()
                }
            }
        }
    }
}
