package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.core.view.WindowCompat
import androidx.compose.runtime.SideEffect
import androidx.compose.material3.TextButton
import androidx.compose.material3.Text
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.SocketPolicy
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

abstract class SeatFixture {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    protected fun showSeat(model: AppModel) {
        compose.setContent {
            val dark = model.display.dark(false)
            SideEffect {
                val window = compose.activity.window
                WindowCompat.getInsetsController(window, window.decorView).apply {
                    isAppearanceLightStatusBars = !dark
                    isAppearanceLightNavigationBars = !dark
                }
            }
            LinearTheme(dark) { AuthStateContent(model) }
        }
    }

    protected fun captureSeat(name: String, light: Boolean) {
        compose.runOnIdle {
            val window = compose.activity.window
            val bars = WindowCompat.getInsetsController(window, window.decorView)
            assertEquals(light, bars.isAppearanceLightStatusBars)
            assertEquals(light, bars.isAppearanceLightNavigationBars)
        }
        // SystemUI animates icon contrast independently of Compose's test clock.
        android.os.SystemClock.sleep(400)
        captureUxScreenshot(name)
    }
}

class SeatLoginUiTest : SeatFixture() {
    @Test fun subscription() = render(4, true)
    @Test fun noExtension() = render(2, false)
    @Test fun highestLimit() = render(20, true)

    @Test fun seatPostIsNeverReplayed() = kotlinx.coroutines.runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0"))
            server.enqueue(MockResponse().setResponseCode(204))
            val http = HttpTransport(Gateway(server.url("/").toString()))
            val failure = runCatching {
                http.send("$SEAT_PATH/cancel", "POST", "{}", mapOf("Cache-Control" to "no-store"))
            }.exceptionOrNull()
            assertEquals(503, (failure as ApiFailure).status)
            assertEquals(1, server.requestCount)
        }
    }

    @Test fun activationAnd423IsolateTheRealWorkspace() {
        val app = compose.activity.application
        val gateway = Gateway("http://127.0.0.1:1")
        SecureSession(compose.activity).write(TokenSession("fixture", "fixture@example.test",
            System.currentTimeMillis() + 900_000, gateway.transport, gateway.clientId))
        val seat = json("status" to "pending", "attempt_id" to "attempt", "used" to 2, "limit" to 2,
            "devices" to listOf(json("seat_id" to "idle", "name" to "Browser", "kind" to "web", "seat_state" to "active",
                "connected" to true, "busy" to false, "recommended" to true)))
        val paths = mutableListOf<String>()
        val transport = Transport { path, _, _, _ ->
            paths += path
            when (path) {
                "/api/me" -> HttpReply(json("subject" to "s", "user_id" to "u", "seat" to seat))
                "$SEAT_PATH/swap" -> HttpReply(json("status" to "active", "attempt_id" to "attempt", "activation_id" to "receipt"))
                else -> throw ApiFailure(423, json("error" to "seat_pending"))
            }
        }
        val model = compose.runOnUiThread {
            ViewModelProvider(compose.activity, viewModelFactory {
                initializer { AppModel(app, gateway, transport) }
            })[AppModel::class.java].apply { setActive(false) }
        }
        compose.waitUntil(10_000) { !model.loading && model.seatLogin?.snapshot != null }
        assertNull(model.activeRepository)
        assertEquals(listOf("/api/me"), paths)
        compose.runOnIdle {
            val login = requireNotNull(model.seatLogin)
            login.swap(login.snapshot!!.devices.single())
            assertTrue(model.signedIn)
            assertNotNull(model.activeRepository)
            assertNotNull(model.hosts)
            model.setActive(true)
        }
        compose.waitUntil(10_000) { !model.signedIn && model.seatLogin?.snapshot != null }
        assertNull(model.activeRepository)
        assertNull(model.hosts)
        assertEquals("/api/me", paths.last())
        assertEquals(1, paths.count { it == "$SEAT_PATH/swap" })
    }

    // ComponentActivity does not run MainActivity's edge-to-edge setup.
    private fun render(limit: Int, extension: Boolean) {
        val app = compose.activity.application
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setSocketPolicy(SocketPolicy.NO_RESPONSE))
            val gateway = Gateway(server.url("/").toString())
            SecureSession(compose.activity).write(TokenSession("fixture", "fixture@example.test",
                System.currentTimeMillis() + 900_000, gateway.transport, gateway.clientId))
            val seat = json("status" to "pending", "attempt_id" to "attempt", "used" to limit, "limit" to limit,
                "devices" to (1..limit).map { index ->
                    json("seat_id" to "id-$index", "name" to "Device $index", "kind" to if (index == 1) "web" else "desktop",
                        "seat_state" to "active", "connected" to (index == limit), "busy" to (index == limit),
                        "last_used_at" to "2025-11-11T10:22:00Z", "recommended" to (index == 1))
                })
            val paths = mutableListOf<String>()
            val transport = Transport { path, _, _, _ ->
                // The signed-out screen loads providers independently of the completed seat flow.
                if (path.startsWith("/oauth2/login-options?") && paths.lastOrNull() == "/api/logout") {
                    return@Transport HttpReply(json("login_options" to emptyList<String>()))
                }
                paths += path
                when (path) {
                    "/api/me" -> HttpReply(json("subject" to "s", "user_id" to "u", "seat" to seat))
                    "/api/v1/seats" -> HttpReply(seat)
                    "/api/v1/seats/swap" -> HttpReply(seat.deepCopy().apply {
                        add("waiting", json("seat_id" to "id-$limit", "name" to "Device $limit", "reservation_id" to "wait"))
                    })
                    "/api/v1/seats/cancel", "/api/logout" -> HttpReply(json(), 204)
                    else -> error("Business request before activation")
                }
            }
            var late: (() -> Unit)? = null
            var slotModel: AppModel? = null
            val model = compose.runOnUiThread {
                ViewModelProvider(compose.activity, viewModelFactory {
                    initializer {
                        AppModel(app, gateway, transport, seatSubscription = if (!extension) null else { close, confirmed ->
                            slotModel = ViewModelProvider(compose.activity)[AppModel::class.java]
                            late = confirmed
                            TextButton(close) { Text("Close") }
                            TextButton(confirmed) { Text("Confirm") }
                        })
                    }
                })[AppModel::class.java].apply { changeLanguage(Language.zh); changeAppearance(Appearance.light) }
            }
            showSeat(model)
            compose.waitUntil(10_000) { !model.loading && !model.busy }
            assertNull(model.activeRepository)
            assertFalse(model.signedIn)
            fun shot(name: String) {
                for (language in listOf(Language.en, Language.zh)) for (theme in listOf(Appearance.dark, Appearance.light)) {
                    compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(theme) }
                    captureSeat("fixture-seat-$limit-$name-$language-$theme", theme == Appearance.light)
                }
            }
            if (limit == 20 || !extension) compose.onNodeWithText("升级套餐").assertDoesNotExist()
            if (limit < 20) {
                shot("home")
                if (extension) {
                    val count = paths.size
                    compose.onNodeWithText("升级套餐").performClick()
                    compose.onNodeWithText("Close").performClick()
                    assertSame(model, slotModel)
                    compose.runOnIdle { late!!() }
                    assertEquals(count, paths.size)
                    compose.onNodeWithText("升级套餐").performClick()
                    compose.onNodeWithText("Confirm").performClick()
                    compose.waitUntil { paths.size > count }
                    assertEquals("/api/v1/seats", paths.last())
                    assertFalse(model.signedIn)
                }
                compose.onNodeWithText("退出一台设备以继续").performClick()
                compose.onNodeWithContentDescription("返回").performClick()
                assertFalse(paths.any { it.endsWith("/cancel") || it.endsWith("/swap") })
                compose.onNodeWithText("退出一台设备以继续").performClick()
            } else compose.onNodeWithContentDescription("返回").assertDoesNotExist()
            compose.onNodeWithText("选择要退出的设备").assertIsDisplayed()
            shot("choose")
            compose.onNodeWithText("Device $limit").performScrollTo().performClick()
            compose.onNodeWithText("取消").performClick()
            assertFalse(paths.any { it.endsWith("/cancel") || it.endsWith("/swap") })
            compose.onNodeWithText("Device $limit").performClick()
            compose.onNodeWithText("该设备有正在执行的任务", substring = true).assertIsDisplayed()
            shot("confirm")
            compose.onNodeWithText("等待任务完成后退出").performClick()
            compose.waitUntil { paths.last().endsWith("/swap") }
            shot("waiting")
            compose.onNodeWithText("取消登录").performClick()
            compose.waitUntil(10_000) { model.seatLogin == null }
            val count = paths.size
            compose.runOnIdle { late?.invoke() }
            assertEquals(count, paths.size)
            assertEquals(listOf("/api/v1/seats/cancel", "/api/logout"), paths.takeLast(2))
            assertNull(model.activeRepository)
        }
    }
}
