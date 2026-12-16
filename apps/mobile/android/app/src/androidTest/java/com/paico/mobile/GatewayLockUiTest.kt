package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class GatewayLockUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createEmptyComposeRule()

    @Test fun launchIgnoresLegacyGatewayAndDefaultsToSystemDisplay() {
        val context = InstrumentationRegistry.getInstrumentation().targetContext
        val prefs = AppStorage.current(context).settings()
        val store = SecureSession(context)
        val local = Gateway("http://10.0.2.2:28130", "skiff-local-cli")
        val previousLanguage = prefs.getString("language", null)
        val previousAppearance = prefs.getString("appearance", null)
        try {
            prefs.edit().putString("gateway", local.transport).putString("client_id", local.clientId)
                .remove("language").remove("appearance").commit()
            store.write(TokenSession("old-access", "fixture@example.test", Long.MAX_VALUE,
                local.transport, local.clientId, "old-refresh", Long.MAX_VALUE))
            ActivityScenario.launch(MainActivity::class.java).use { scenario ->
                lateinit var model: AppModel
                scenario.onActivity { model = ViewModelProvider(it)[AppModel::class.java] }
                compose.waitUntil(10_000) { !model.loading && !model.busy }
                compose.runOnIdle {
                    assertEquals(Gateway(), model.gateway)
                    assertEquals(DisplaySettings(), model.display)
                    assertFalse(model.signedIn)
                    assertFalse(model.retryRestore)
                    assertNull(model.error)
                }
                assertNull(store.read())
                compose.onNodeWithText(model.t("语言", "Language")).assertIsDisplayed().performClick()
                compose.onNodeWithText(model.t("跟随系统", "System")).assertIsDisplayed().performClick()
                compose.onNodeWithText(model.t("服务器", "Server"), substring = true).assertDoesNotExist()

                // An explicitly injected test model can still target the emulator gateway,
                // without reading preferences or changing the production Activity's model.
                scenario.onActivity { activity ->
                    val factory = object : ViewModelProvider.Factory {
                        @Suppress("UNCHECKED_CAST")
                        override fun <T : ViewModel> create(modelClass: Class<T>): T =
                            AppModel(activity.application, local) as T
                    }
                    val fixture = ViewModelProvider(activity, factory)["test-gateway", AppModel::class.java]
                    assertEquals(local, fixture.gateway)
                    assertEquals(Gateway(), model.gateway)
                }
            }
        } finally {
            store.clear()
            prefs.edit().remove("gateway").remove("client_id")
                .putString("language", previousLanguage).putString("appearance", previousAppearance).commit()
        }
    }
}
