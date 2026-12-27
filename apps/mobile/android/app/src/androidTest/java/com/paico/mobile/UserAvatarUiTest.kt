package com.paico.mobile

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.media.ExifInterface
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class UserAvatarUiTest {
    @get:Rule(order = 0) val temporary = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createComposeRule()
    private val instrumentation get() = InstrumentationRegistry.getInstrumentation()

    private fun shell(command: String) = ParcelFileDescriptor.AutoCloseInputStream(
        instrumentation.uiAutomation.executeShellCommand(command)
    ).use { it.readBytes().toString(Charsets.UTF_8).trim() }

    private fun capture(name: String) {
        if (InstrumentationRegistry.getArguments().getString("userAvatarScreenshots") != "true") return
        compose.waitForIdle()
        runCatching { instrumentation.uiAutomation.waitForIdle(120, 2500) }
        SystemClock.sleep(350)
        val directory = "$screenshotRoot/paico-user-avatar-android-shots"
        shell("mkdir -p $directory")
        val path = "$directory/$name.png"
        shell("screencap -p $path")
        check((shell("stat -c %s $path").toLongOrNull() ?: 0) > 1000)
    }

    private fun sampleAvatarBitmap(width: Int = 800, height: Int = 600, bgHex: String = "#4F5FD4"): Bitmap {
        val bitmap = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bitmap)
        val paint = Paint(Paint.ANTI_ALIAS_FLAG)
        paint.color = Color.parseColor(bgHex)
        canvas.drawRect(0f, 0f, width.toFloat(), height.toFloat(), paint)
        paint.color = Color.parseColor("#E6EAFF")
        canvas.drawCircle(width / 2f, height * 0.42f, minOf(width, height) * 0.22f, paint)
        paint.color = Color.parseColor("#B5C0FF")
        canvas.drawCircle(width / 2f, height * 0.88f, minOf(width, height) * 0.34f, paint)
        return bitmap
    }

    @Test fun exifRotationCenterCropAndScaleRespectLimit() {
        val wide = sampleAvatarBitmap(width = 900, height = 600)
        val prepared = encodePreparedAvatarBitmap(wide, orientation = ExifInterface.ORIENTATION_ROTATE_90)
        assertEquals("image/png", prepared.mimeType)
        assertTrue(prepared.bytes.size <= MAX_USER_AVATAR_UPLOAD_BYTES)
        val decoded = BitmapFactory.decodeByteArray(prepared.bytes, 0, prepared.bytes.size)
        try {
            assertNotNull(decoded)
            assertEquals(MAX_USER_AVATAR_DIMENSION, decoded.width)
            assertEquals(MAX_USER_AVATAR_DIMENSION, decoded.height)
        } finally {
            decoded.recycle()
        }
    }

    @Test fun profileCardsAndAvatarMenu() {
        val prepared = encodePreparedAvatarBitmap(sampleAvatarBitmap())
        ActivityScenario.launch(MainActivity::class.java).use { scenario ->
            lateinit var model: AppModel
            scenario.onActivity { model = ViewModelProvider(it)[AppModel::class.java] }
            compose.waitUntil(10_000) { !model.loading && !model.busy }
            compose.runOnIdle {
                model.changeLanguage(Language.zh)
                model.enterPreview(PreviewEndpoint(false))
            }
            compose.waitUntil(10_000) { model.preview && model.workspace.account != null && !model.busy }
            compose.runOnIdle {
                model.page = Page.Me
                model.uploadUserAvatarBytes(prepared.bytes, prepared.mimeType, prepared.filename)
            }
            compose.waitUntil(5_000) { !model.userAvatarBusy && model.workspace.profile?.hasCustomAvatar == true }
            compose.waitUntil(8_000) { compose.onAllNodesWithText("头像已更新").fetchSemanticsNodes().isEmpty() }
            kotlinx.coroutines.runBlocking {
                check(model.preview)
                model.accountRequest("/api/reauth", "POST", json("verification_code" to "123456"))
                model.accountRequest("/api/me/personal-access-tokens/preview-token", "DELETE")
            }
            fun tag(name: String) = compose.onNodeWithTag(name)
            for (theme in listOf(Appearance.light, Appearance.dark)) {
                compose.runOnIdle { model.changeAppearance(theme) }
                tag("me-identity").performScrollTo()
                tag("pai-engine").assertDoesNotExist()
                tag("me-avatar-change").assertDoesNotExist()
                capture("android-${theme.name}-me")
                tag("me-signout").assertDoesNotExist()
                compose.onNodeWithText("版本").performScrollTo()
                capture("android-${theme.name}-preferences")
                tag("me-identity").performScrollTo().performClick()
                tag("account-nickname").assertIsDisplayed()
                tag("account-edit-email").assertIsDisplayed()
                tag("account-edit-phone").assertIsDisplayed()
                compose.onNodeWithText("暂无访问令牌").assertIsDisplayed()
                capture("android-${theme.name}-account")
                tag("account-avatar-menu").performClick()
                tag("account-avatar-change").assertIsDisplayed()
                tag("account-avatar-reset").assertIsDisplayed()
                capture("android-${theme.name}-menu")
                androidx.test.espresso.Espresso.pressBack()
                compose.onNodeWithContentDescription("返回").performClick()
            }
        }
    }

    @Test fun userAvatarPreviewUploadResetCacheAndScreenshots() {
        val context = instrumentation.targetContext
        check(BuildConfig.UI_TEST_STORAGE && context.packageName == EXPECTED_UI_TEST_APP_ID)
        val prepared = encodePreparedAvatarBitmap(sampleAvatarBitmap())

        ActivityScenario.launch(MainActivity::class.java).use { scenario ->
            lateinit var model: AppModel
            scenario.onActivity { model = ViewModelProvider(it)[AppModel::class.java] }
            compose.enterPreviewIfSignedOut(model)

            // 1. Default avatar on Me page (Chinese + Light)
            compose.runOnIdle {
                model.changeLanguage(Language.zh)
                model.changeAppearance(Appearance.light)
                model.page = Page.Me
            }
            compose.onNodeWithTag("me-avatar-default", useUnmergedTree = true).assertIsDisplayed()
            compose.onNodeWithTag("me-avatar-change").assertDoesNotExist()
            compose.onNodeWithTag("me-avatar-reset").assertDoesNotExist()
            capture("android-me-zh-light-default")

            // 2. Upload custom avatar -> Me page + disk cache update immediately
            compose.runOnIdle { model.uploadUserAvatarBytes(prepared.bytes, prepared.mimeType, prepared.filename) }
            compose.waitUntil(5_000) {
                !model.userAvatarBusy && model.workspace.profile?.hasCustomAvatar == true
            }
            val sha = requireNotNull(model.workspace.profile?.avatar_sha256)
            assertTrue(model.userAvatarCache.avatarFile("preview", sha).isFile)
            compose.onNodeWithTag("me-avatar-custom", useUnmergedTree = true).assertIsDisplayed()
            compose.onNodeWithTag("me-avatar-reset").assertDoesNotExist()
            capture("android-me-zh-light-custom")

            // 3. Dark theme (Chinese) on Me page (and tablet rail + menu if wide)
            compose.runOnIdle { model.changeAppearance(Appearance.dark) }
            compose.onNodeWithTag("me-avatar-custom", useUnmergedTree = true).assertIsDisplayed()
            val wide = compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty()
            if (wide) {
                compose.onNodeWithTag("tablet-rail-avatar-custom", useUnmergedTree = true).assertIsDisplayed()
                compose.onNodeWithTag("tablet-user-menu-trigger").performClick()
                compose.onNodeWithTag("tablet-menu-avatar-custom", useUnmergedTree = true).assertDoesNotExist()
                capture("android-tablet-zh-dark-menu")
                compose.onNodeWithTag("tablet-user-Account").performClick()
                compose.onNodeWithTag("account-center").assertIsDisplayed()
                compose.waitUntil(5_000) {
                    compose.onAllNodesWithTag("account-avatar-custom", useUnmergedTree = true)
                        .fetchSemanticsNodes().isNotEmpty()
                }
                capture("android-tablet-zh-dark-account")
                return@use
            }
            capture("android-me-zh-dark-custom")

            // 4. English + Light on Me page
            compose.runOnIdle {
                model.changeLanguage(Language.en)
                model.changeAppearance(Appearance.light)
            }
            compose.onNodeWithText("Change avatar").assertDoesNotExist()
            compose.onNodeWithText("Reset to default").assertDoesNotExist()
            capture("android-me-en-light-custom")

            // 5. Open Account Center -> custom avatar and actions shown in Dark + English
            compose.runOnIdle { model.changeAppearance(Appearance.dark) }
            compose.onNodeWithTag("me-identity").performClick()
            compose.onNodeWithTag("account-center").assertIsDisplayed()
            compose.waitUntil(5_000) {
                compose.onAllNodesWithTag("account-avatar-custom", useUnmergedTree = true)
                    .fetchSemanticsNodes().isNotEmpty()
            }
            compose.onNodeWithTag("account-avatar-custom", useUnmergedTree = true).assertIsDisplayed()
            compose.onNodeWithTag("account-avatar-menu").performClick()
            compose.onNodeWithTag("account-avatar-change").assertIsDisplayed()
            compose.onNodeWithTag("account-avatar-reset").assertIsDisplayed()
            capture("android-account-en-dark-custom")

            // 6. Chinese + Light in Account Center
            compose.runOnIdle {
                model.changeLanguage(Language.zh)
                model.changeAppearance(Appearance.light)
            }
            compose.onNodeWithText("更换头像").assertIsDisplayed()
            compose.onNodeWithText("恢复默认头像").assertIsDisplayed()
            capture("android-account-zh-light-custom")

            // 7. Reset to default from Account Center -> reverts UI and cleans cached disk file
            compose.onNodeWithTag("account-avatar-reset").performClick()
            compose.waitUntil(5_000) {
                !model.userAvatarBusy && model.workspace.profile?.hasCustomAvatar == false
            }
            compose.onNodeWithTag("account-avatar-default", useUnmergedTree = true).assertIsDisplayed()
            compose.onNodeWithTag("account-avatar-reset").assertDoesNotExist()
            assertFalse(model.userAvatarCache.avatarFile("preview", sha).exists())

            // 8. Invalid upload shows human-readable error message
            compose.runOnIdle { model.uploadUserAvatarBytes("not-an-image".toByteArray(), "image/png") }
            compose.waitUntil(5_000) { !model.userAvatarBusy && model.userAvatarError.isNotBlank() }
            compose.onNodeWithTag("account-avatar-error").assertIsDisplayed()

            // 9. Re-upload then sign out -> private avatar cache directory completely wiped
            compose.runOnIdle { model.uploadUserAvatarBytes(prepared.bytes, prepared.mimeType, prepared.filename) }
            compose.waitUntil(5_000) { !model.userAvatarBusy && model.workspace.profile?.hasCustomAvatar == true }
            assertTrue(model.userAvatarCache.avatarFile("preview", sha).isFile)
            compose.runOnIdle { model.logout() }
            compose.waitUntil(5_000) { !model.signedIn }
            assertFalse(model.storage.userAvatars.exists())
        }
    }
}
