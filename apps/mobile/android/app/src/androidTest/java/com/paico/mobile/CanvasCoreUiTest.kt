package com.paico.mobile

import android.content.pm.ActivityInfo
import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.ui.semantics.SemanticsActions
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
            store.settings().edit().putString("appearance", "light").putBoolean("notification_permission_requested", true).commit()
            SecureSession(store).write(TokenSession(arg("token"), "fixture@example.test", System.currentTimeMillis() + 900_000,
                gateway.transport, gateway.clientId))
        }
    }
    @get:Rule(order = 2) val compose = createAndroidComposeRule<MainActivity>()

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
