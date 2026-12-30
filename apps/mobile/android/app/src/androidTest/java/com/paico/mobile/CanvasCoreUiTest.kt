package com.paico.mobile

import android.content.pm.ActivityInfo
import android.content.res.Configuration
import android.graphics.Bitmap
import android.os.SystemClock
import android.view.MotionEvent
import androidx.activity.ComponentActivity
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory
import androidx.test.espresso.Espresso
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonParser
import java.io.IOException
import java.net.URI
import java.util.concurrent.atomic.AtomicInteger
import org.junit.Assert.*
import org.junit.Assume.assumeTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.ExternalResource

/**
 * Opt-in on an isolated local Core. Pass synthetic token, bot, session, message, image, snapshot using
 * instrumentation -e arguments. Only action=save, retry or deliver may write the canvas. No external URLs.
 * The fixture has a heading, radius slider 0..24, A/B buttons, a static snapshot and an image.
 */
class CanvasCoreUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    @Test fun authenticatedSurface() {
        val args = InstrumentationRegistry.getArguments()
        assumeTrue(args.containsKey("token"))
        fun arg(key: String) = requireNotNull(args.getString(key))
        val gateway = Gateway()
        require(URI(gateway.transport).host == "127.0.0.1")
        val session = arg("session")
        val action = args.getString("action")
        val retry = action == "retry"
        var frozen: String? = null
        val synthetic = AppStorage.current(compose.activity)
        val dark = args.getString("theme") == "dark"
        synthetic.settings().edit().putString("language", if (dark) "en" else "zh")
            .putString("appearance", if (dark) "dark" else "light").commit()
        SecureSession(synthetic).write(TokenSession(arg("token"), "fixture@example.test", System.currentTimeMillis() + 900_000,
            gateway.transport, gateway.clientId))
        val network = HttpTransport(gateway)
        val posts = AtomicInteger()
        val puts = AtomicInteger()
        val reads = AtomicInteger()
        val lookups = AtomicInteger()
        val transport = Transport { path, method, body, headers ->
            val result = network.send(path, method, body, headers)
            when {
                path.endsWith("/canvas") && method == "PUT" -> puts.incrementAndGet()
                path.endsWith("/canvas") -> reads.incrementAndGet()
                path.contains("/messages?client_message_id=") -> {
                    lookups.incrementAndGet()
                    if (retry) throw IOException("Drop the exact lookup response")
                }
                path.endsWith("/chat") -> {
                    val sent = JsonParser.parseString(body!!).asJsonObject.rows("canvas_states").single()
                    assertEquals(arg("message"), sent.str("message_id"))
                    assertEquals(sent.str("edit_id"), result.value.asJsonObject.obj("message")!!.rows("canvas_ack").single().str("edit_id"))
                    assertEquals(202, result.status)
                    if (posts.incrementAndGet() == 1) {
                        frozen = body
                        throw IOException("Drop only the already-accepted chat receipt")
                    }
                    assertTrue(retry)
                    assertEquals(frozen, body)
                }
            }
            result
        }
        val model = compose.runOnUiThread {
            val app = compose.activity.application
            ViewModelProvider(compose.activity, viewModelFactory { initializer { AppModel(app, gateway, transport) } })[AppModel::class.java]
        }
        compose.waitUntil(20_000) { !model.loading && !model.busy && (model.workspace.canvasEnabled || model.error != null) }
        check(model.signedIn && model.workspace.canvasEnabled) { "No canvas workspace: " + model.error?.javaClass?.simpleName }
        compose.runOnUiThread {
            val light = android.view.WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS
            compose.activity.window.insetsController?.setSystemBarsAppearance(if (dark) 0 else light, light)
        }
        compose.setContent { LinearTheme(dark) { AppShell(model) } }
        compose.runOnIdle { model.openChat(arg("bot"), session) }
        compose.waitUntil(15_000) { model.viewedConversation == session && !model.busy }
        fun tag(name: String) = compose.onNodeWithTag(name, useUnmergedTree = true)
        fun shot(scene: String) { compose.waitForIdle(); canvasShot(scene) }
        fun open(name: String) {
            val resource = "resource-" + arg(name)
            val expand = hasTestTag("resource-open-" + arg(name))
            // A real drag releases the transcript's follow-bottom mode before jumping to an older row.
            tag("chat-history").performTouchInput { swipeDown() }
            compose.waitForIdle()
            tag("chat-history").performScrollToKey(arg(name))
            compose.waitUntil(10_000) {
                if (compose.onAllNodesWithTag(resource, true).fetchSemanticsNodes().isEmpty()) {
                    tag("chat-history").performScrollToKey(arg(name))
                }
                compose.onAllNodes(expand, true).fetchSemanticsNodes().isNotEmpty()
            }
            compose.onNode(expand, true).performScrollTo().performClick()
            tag("resource-fullscreen").assertIsDisplayed()
            compose.waitUntil(10_000) { compose.onAllNodesWithTag(if (name == "image") "resource-zoom" else "canvas-view", true)
                .fetchSemanticsNodes().isNotEmpty() }
            shot(name)
        }
        fun back() {
            Espresso.pressBack()
            tag("resource-fullscreen").assertDoesNotExist()
        }
        open("snapshot")
        back()
        open("image")
        tag("resource-zoom").performTouchInput { doubleClick() }
        compose.waitUntil(5_000) { compose.onAllNodes(hasStateDescription("200%"), true).fetchSemanticsNodes().size == 1 }
        shot("zoom")
        back()
        open("message")
        val key = CanvasKey(model.draftAccountScope, session, arg("message"), 1)
        val state = requireNotNull(model.canvasFor(session)).state
        val restored = checkNotNull(canvasState(checkNotNull(state.restore(key))))
        args.getString("expected")?.let { assertEquals(it.toInt(), restored.get("radius").asInt) }
        if (action == "save" || retry) {
            val radius = if (retry) {
                if (restored.get("radius")?.asInt == 15) 14f else 15f
            } else if (restored.get("radius")?.asInt == 21) 15f else 21f
            compose.onNode(hasTestTag("canvas-block-1") and hasAnyAncestor(hasTestTag("resource-fullscreen")), true)
                .performSemanticsAction(SemanticsActions.SetProgress) { it(radius) }
            compose.waitUntil(10_000) { puts.get() == 1 }
            shot("edited")
        }
        back()
        shot("links")
        assertTrue(reads.get() >= 3)
        if (action == "deliver" || retry) {
            compose.waitUntil(10_000) { model.canSubmitChat(arg("bot")) }
            compose.runOnIdle { model.send("就按我调好的继续", false, queue = true) }
            if (retry) {
                compose.waitUntil(15_000) { model.outbox.rows.singleOrNull()?.failed == true }
                assertEquals(1, posts.get())
                compose.runOnIdle { model.retrySend(model.outbox.rows.single().key) }
            }
            val count = if (retry) 2 else 1
            compose.waitUntil(15_000) { posts.get() == count && model.outbox.rows.isEmpty() }
            assertEquals(count, posts.get())
            assertEquals(1, lookups.get())
            assertTrue(state.freeze(LocalSend(model.draftAccountScope, model.selection, "next", emptyList(),
                false, null, false, null, 1)) {}.isEmpty())
        } else assertEquals(0, posts.get())
        assertEquals(if (action == "save" || retry) 1 else 0, puts.get())
        compose.runOnIdle { model.setActive(false) }
    }
}

private fun canvasShot(scene: String) {
    val instrument = InstrumentationRegistry.getInstrumentation()
    instrument.uiAutomation.waitForIdle(500, 5000)
    val image = instrument.uiAutomation.takeScreenshot()
    instrument.targetContext.openFileOutput("canvas-$scene.png", 0).use {
        check(image.compress(Bitmap.CompressFormat.PNG, 100, it))
    }
    image.recycle()
}

/** Real activity, synthetic login on the local gateway. Does not edit a canvas or submit a chat. */
class CanvasWindowUiTest {
    private val args get() = InstrumentationRegistry.getArguments()
    private fun arg(key: String) = requireNotNull(args.getString(key))

    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val login: ExternalResource = object : ExternalResource() {
        override fun before() {
            assumeTrue(args.containsKey("token"))
            val gateway = Gateway()
            require(URI(gateway.transport).host == "127.0.0.1")
            val store = AppStorage.current(InstrumentationRegistry.getInstrumentation().targetContext)
            store.settings().edit().putString("appearance", args.getString("theme") ?: "light")
                .putString("language", args.getString("language") ?: "zh").putBoolean("notification_permission_requested", true).commit()
            SecureSession(store).write(TokenSession(arg("token"), "fixture@example.test", System.currentTimeMillis() + 900_000,
                gateway.transport, gateway.clientId))
        }
    }
    @get:Rule(order = 2) val compose = createAndroidComposeRule<MainActivity>()

    // The local Core supplies an actual reply and two or more linked JPEGs,
    // plus an authorized work whose <time> mirrors the received minute.
    @Test fun replyTimeline() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val session = arg("session")
        val replyID = arg("reply")
        compose.waitUntil(20_000) { !model.loading && !model.busy && (model.workspace.canvasEnabled || model.error != null) }
        check(model.signedIn && model.workspace.canvasEnabled)
        compose.runOnIdle { model.openChat(arg("bot"), session) }
        compose.waitUntil(15_000) { model.viewedConversation == session && !model.busy &&
            model.book.sessions.firstOrNull { it.id == session }?.message(replyID)?.results?.isNotEmpty() == true }
        val reply = model.book.sessions.first { it.id == session }.message(replyID)!!
        val photos = reply.results.values.filter { it.isPhoto && reply.text.contains(it.card.path(it.item)) }
            .sortedBy { reply.text.indexOf(it.card.path(it.item)) }
        val series = reply.results.values.single { it.item.timeline != null }.item.timeline!!
        val points = series.rows("points")
        fun entry(n: String, page: Boolean = false) = hasTestTag(n) and
            (if (page) hasAnyAncestor(hasTestTag("resource-fullscreen")) else !hasAnyAncestor(hasTestTag("resource-fullscreen")))
        fun node(n: String, page: Boolean = false) = compose.onNode(entry(n, page), true)
        fun ready(n: String, page: Boolean = false) {
            compose.waitUntil(10_000) { compose.onAllNodes(entry(n, page), true).fetchSemanticsNodes().isNotEmpty() }
        }
        fun shot(n: String) {
            compose.waitForIdle()
            // Screenshots use SurfaceFlinger, which can still hold the preceding WebView or scroll frame.
            Thread.sleep(550)
            canvasShot("reply-$n")
        }
        fun frame(part: String) {
            val pixels = SemanticsMatcher("loaded image") {
                it.config.getOrElseNullable(androidx.compose.ui.semantics.SemanticsProperties.TestTag) { null }?.startsWith("result-image-") == true
            }
            compose.waitUntil(12_000) {
                compose.onAllNodes(hasAnyAncestor(hasTestTag("media-$part")) and pixels, true).fetchSemanticsNodes().isNotEmpty()
            }
        }
        fun display(n: String) = node(n).performScrollTo().assertIsDisplayed()
        fun time(page: Boolean = false) = node("media-time", page).fetchSemanticsNode().config[
            androidx.compose.ui.semantics.SemanticsProperties.Text].first().text
        fun follow(fragment: String) {
            fun matches(link: LinkAnnotation) = (link as? LinkAnnotation.Clickable)?.tag?.endsWith("#$fragment") == true
            val link = SemanticsMatcher("reply link #$fragment") { node ->
                node.config.getOrElseNullable(SemanticsProperties.Text) { null }?.any { text ->
                    text.getLinkAnnotations(0, text.length).any { matches(it.item) }
                } == true
            }
            compose.onNode(link, true).performScrollTo().performFirstLinkClick { matches(it.item) }
        }
        fun SemanticsNodeInteraction.scrub(from: Float, to: Float) {
            val bounds = assertIsDisplayed().fetchSemanticsNode().boundsInWindow
            val start = SystemClock.uptimeMillis()
            for (i in 0..18) {
                val action = when (i) {
                    0 -> MotionEvent.ACTION_DOWN
                    18 -> MotionEvent.ACTION_UP
                    else -> MotionEvent.ACTION_MOVE
                }
                val x = bounds.left + bounds.width * (from + (to - from) * i / 18)
                val event = MotionEvent.obtain(start, SystemClock.uptimeMillis(), action, x, bounds.center.y, 0)
                InstrumentationRegistry.getInstrumentation().sendPointerSync(event)
                event.recycle()
                SystemClock.sleep(16)
            }
        }
        node("chat-history").performTouchInput { swipeDown() }
        node("chat-history").performScrollToKey(replyID)
        ready("media-cover")
        display("media-cover")
        frame("cover")
        shot("cover")
        val initial = time()
        node("media-cover").performTouchInput { click(percentOffset(.5f, .35f)) }
        ready("resource-zoom", true)
        shot("cover-gallery")
        Espresso.pressBack()
        compose.mainClock.autoAdvance = false
        try {
            node("media-play").performClick()
            compose.waitUntil(4_000) { compose.mainClock.advanceTimeBy(120); time() != initial }
            compose.mainClock.advanceTimeBy(320)
            node("media-play").performClick()
            compose.mainClock.advanceTimeBy(100)
            val playing = time()
            assertNotEquals(initial, playing)
            compose.mainClock.advanceTimeBy(500)
            assertEquals(playing, time())
        } finally { compose.mainClock.autoAdvance = true }
        val playing = time()
        node("media-slider").scrub(.82f, .19f)
        compose.waitUntil(4_000) { time() != playing }
        frame("cover")
        shot("seek")
        val photo = photos.first()
        display("media-photo-${photo.item.id}")
        val image = hasAnyAncestor(hasTestTag("media-photo-${photo.item.id}")) and hasTestTag("result-image-${photo.item.id}")
        compose.waitUntil(10_000) { compose.onAllNodes(image, true).fetchSemanticsNodes().isNotEmpty() }
        shot("pair")
        compose.onNode(image, true).performClick()
        ready("resource-zoom", true)
        node("resource-zoom", true).performTouchInput { doubleClick() }
        compose.waitUntil(5_000) { compose.onAllNodes(hasStateDescription("200%"), true).fetchSemanticsNodes().isNotEmpty() }
        shot("zoom")
        node("media-next", true).performClick()
        ready("resource-zoom", true)
        node("resource-download", true).assertIsDisplayed()
        shot("next")
        node("resource-zoom", true).performTouchInput { swipeRight() }
        ready("resource-zoom", true)
        Espresso.pressBack()
        node("media-photo-${photo.item.id}").assertIsDisplayed()
        if ("#gallery)" in reply.text) {
            follow("gallery")
            ready("resource-zoom", true)
            shot("gallery")
            Espresso.pressBack()
        }
        val at = Regex("#at=([0-9]+)").find(reply.text)!!.groupValues[1].toInt()
        follow("at=$at")
        compose.waitUntil(5_000) { node("media-cover").isDisplayed() }
        assertEquals(String.format(java.util.Locale.ROOT, "%02d:%02d", at / 60, at % 60), time())
        frame("cover")
        shot("inline-time")
        display("media-plot")
        node("media-plot").performTouchInput { click(percentOffset(.75f, .50f)) }
        val afterTap = time()
        node("media-plot").performTouchInput { swipe(percentOffset(.72f,.54f), percentOffset(.22f,.42f), 280) }
        assertNotEquals(afterTap, time())
        frame("thumbnail")
        shot("plot")
        val beforeScroll = time()
        val top = node("media-plot").fetchSemanticsNode().boundsInWindow.top
        node("media-plot").performTouchInput { swipe(percentOffset(.65f, .86f), percentOffset(.65f, .15f), 430) }
        compose.waitForIdle()
        assertEquals(beforeScroll, time())
        assertTrue(node("media-plot").fetchSemanticsNode().boundsInWindow.top < top)
        shot("vertical")
        display("media-expand").performClick()
        display("media-expand").performClick()
        follow("table")
        val last = points.last().str("minute").toInt()
        display("media-at-$last")
        shot("rows")
        node("media-at-$last").performClick()
        compose.waitUntil(5_000) { node("media-cover").isDisplayed() }
        assertEquals(String.format(java.util.Locale.ROOT, "%02d:%02d", last / 60, last % 60), time())
        frame("cover")
        shot("jump")
        display("media-poster")
        frame("poster")
        node("media-poster").performTouchInput { click(center) }
        ready("artifact-page", true)
        val web = compose.runOnIdle {
            val key = checkNotNull(model.canvasWindow).key
            assertEquals(replyID, key.reply)
            val row = checkNotNull(key.row(model.book.sessions.first { it.id == session }))
            val host = checkNotNull(model.canvasFor(session))
            val held = host.acquire(row, row.resource!!.items.last(), replyID)
            checkNotNull(held.page).also { host.detach(held) }
        }
        fun checkMinute() {
            val expected = time(true)
            compose.waitUntil(7_000) {
                val result = java.util.concurrent.CompletableFuture<String>()
                compose.runOnUiThread { web.evaluateJavascript("document.querySelector('time')?.textContent") { result.complete(it) } }
                result.get(4, java.util.concurrent.TimeUnit.SECONDS) == "\"$expected\""
            }
            val painted = java.util.concurrent.CompletableFuture<Unit>()
            compose.runOnUiThread {
                web.postVisualStateCallback(1, object : android.webkit.WebView.VisualStateCallback() {
                    override fun onComplete(requestId: Long) {
                        web.postOnAnimation { web.postOnAnimation { painted.complete(Unit) } }
                    }
                })
            }
            painted.get(4, java.util.concurrent.TimeUnit.SECONDS)
            // Both test posters have a gradient. A WebView callback alone can precede the first composited frame.
            compose.waitUntil(7_000) {
                val screen = InstrumentationRegistry.getInstrumentation().uiAutomation.takeScreenshot()
                try {
                    screen.getPixel(screen.width / 2, screen.height / 3) != screen.getPixel(screen.width / 2, screen.height * 2 / 3)
                } finally { screen.recycle() }
            }
        }
        checkMinute()
        shot("page")
        val before = time(true)
        node("media-slider", true).scrub(.82f, .27f)
        compose.waitUntil(4_000) { time(true) != before }
        val selected = time(true)
        checkMinute()
        shot("synchronized")
        node("resource-download", true).performClick()
        compose.waitUntil(15_000) { model.notificationCenter.toasts.any { it.titleEn == "Saved to Downloads" } }
        Espresso.pressBack()
        node("media-poster").assertIsDisplayed()
        assertEquals(selected, time())
        shot("back")
        follow("time")
        compose.waitUntil(5_000) { node("media-cover").isDisplayed() }
        assertEquals(selected, time())
        frame("cover")
        shot("return")
        if (photos.size > 2) {
            display("media-photo-${photos[2].item.id}")
            frame("photo-${photos[2].item.id}")
            shot("tall")
            node("chat-history").performTouchInput { swipeUp() }
            shot("text")
        }
    }

    @Test fun rotateFullscreen() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val session = arg("session")
        val name = arg("kind")
        require(name in setOf("message", "image", "snapshot"))
        val message = arg(name)
        val draft = "Draft 718"
        compose.waitUntil(20_000) { !model.loading && !model.busy && (model.workspace.canvasEnabled || model.error != null) }
        check(model.signedIn && model.workspace.canvasEnabled)
        compose.runOnIdle { model.openChat(arg("bot"), session) }
        compose.waitUntil(15_000) { model.viewedConversation == session && !model.busy }
        compose.waitUntil(10_000) { model.canSubmitChat(arg("bot")) }
        compose.runOnIdle { model.updateComposerText(model.selection, draft) }
        fun tag(value: String) = compose.onNodeWithTag(value, true)
        fun shot(scene: String) {
            compose.waitForIdle()
            canvasShot("$name-$scene")
        }
        val resource = "resource-$message"
        val expand = hasTestTag("resource-open-$message")
        tag("chat-history").performTouchInput { swipeDown() }
        compose.waitForIdle()
        tag("chat-history").performScrollToKey(message)
        compose.waitUntil(10_000) {
            if (compose.onAllNodesWithTag(resource, true).fetchSemanticsNodes().isEmpty()) {
                tag("chat-history").performScrollToKey(message)
            }
            compose.onAllNodes(expand, true).fetchSemanticsNodes().isNotEmpty()
        }
        compose.onNode(expand, true).performScrollTo().performClick()
        tag("resource-fullscreen").assertIsDisplayed()
        compose.waitUntil(10_000) { compose.onAllNodesWithTag(if (name == "image") "resource-zoom" else "canvas-view", true)
            .fetchSemanticsNodes().isNotEmpty() }
        if (name == "image") tag("resource-zoom").performTouchInput { doubleClick() }
        val key = CanvasKey(model.draftAccountScope, session, message, 1)
        fun state() = model.canvasFor(session)?.state?.restore(key)
        val restored = state()
        if (name == "message") assertNotNull(restored)
        fun verify(scene: String) {
            shot(scene)
            tag("resource-fullscreen").assertIsDisplayed()
            if (name == "image") tag("resource-zoom").assert(hasStateDescription("200%"))
            assertEquals(restored, state())
            assertEquals(draft, model.composerText(model.selection))
        }
        fun rotate(orientation: Int, expected: Int, scene: String) {
            compose.activity.requestedOrientation = orientation
            compose.waitUntil(10_000) { compose.activity.resources.configuration.orientation == expected }
            compose.waitUntil(6_000) { compose.onAllNodesWithTag("resource-fullscreen", true)
                .fetchSemanticsNodes(atLeastOneRootRequired = false).isNotEmpty() }
            verify(scene)
        }
        val original = compose.activity.requestedOrientation
        try {
            verify("portrait")
            compose.runOnIdle { model.changeAppearance(Appearance.dark) }
            verify("dark")
            rotate(ActivityInfo.SCREEN_ORIENTATION_LANDSCAPE, Configuration.ORIENTATION_LANDSCAPE, "landscape")
            rotate(ActivityInfo.SCREEN_ORIENTATION_PORTRAIT, Configuration.ORIENTATION_PORTRAIT, "restored")
            Espresso.pressBack()
            tag("resource-fullscreen").assertDoesNotExist()
            tag(resource).assertIsDisplayed()
            assertEquals(draft, model.composerText(model.selection))
            assertEquals(restored, state())
            shot("back")
        } catch (error: Throwable) {
            canvasShot("$name-failure")
            throw error
        } finally {
            compose.activity.requestedOrientation = original
        }
    }
}
