import groovy.json.JsonOutput
import groovy.json.JsonSlurper
import java.net.URI

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
}

val localFile = rootProject.layout.projectDirectory.file("../../../skiff.local.json")
val localConfig = providers.fileContents(localFile).asText.orNull?.let {
    JsonSlurper().parseText(it) as Map<*, *>
}
fun setting(property: String, field: String, fallback: String) =
    providers.gradleProperty(property).orNull?.trim()?.takeIf { it.isNotEmpty() }
        ?: (localConfig?.get(field) as String?)?.trim()?.takeIf { it.isNotEmpty() }
        ?: fallback

val appId = setting("skiffApplicationId", "android_application_id", "com.paico.app")
val gatewayOrigin = setting("skiffGatewayOrigin", "gateway_origin", "https://paico.example.com").trimEnd('/')
require(appId.matches(Regex("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z][A-Za-z0-9_]*)+"))) { "Invalid application ID" }
require(URI(gatewayOrigin).run {
    scheme in listOf("https", "http") && host != null && rawUserInfo == null &&
        rawQuery == null && rawFragment == null && path.isNullOrEmpty()
}) { "Invalid gateway origin" }

// Package the shared editor, preview and animated avatars, never the source scene or tooling.
val jellyAssets = layout.buildDirectory.dir("generated/jellyAssets")
val syncJellyEditor by tasks.registering(Sync::class) {
    from(rootProject.file("../../../packages/jelly-avatar/editor.html"))
    from(rootProject.file("../../../packages/jelly-avatar/first-pai.png"))
    from(rootProject.file("../../../packages/jelly-avatar/motion")) { into("motion") }
    into(jellyAssets)
}
tasks.named("preBuild") { dependsOn(syncJellyEditor) }

// Use the server's canonical portraits only in the instrumentation APK.
val testPhotos = layout.buildDirectory.dir("generated/testPhotos")
val syncTestPhotos by tasks.registering(Sync::class) {
    from(rootProject.file("../../../server/assets/default-photos.json"))
    into(testPhotos)
}
tasks.matching { it.name == "preUiTestAndroidTestBuild" }.configureEach { dependsOn(syncTestPhotos) }

android {
    namespace = "com.paico.mobile"
    compileSdk {
        version = release(36) {
            minorApiLevel = 1
        }
    }

    defaultConfig {
        applicationId = appId
        buildConfigField("String", "DEFAULT_GATEWAY_ORIGIN", JsonOutput.toJson(gatewayOrigin))
        buildConfigField("String", "BASE_APPLICATION_ID", JsonOutput.toJson(appId))
        minSdk = 30
        targetSdk = 36
        versionCode = 38
        versionName = "1.0.7"

        // Keep instrumentation in its own APK with the fail-closed runner.
        testApplicationId = "$appId.test"
        testInstrumentationRunner = "com.paico.mobile.IsolatedAndroidJUnitRunner"
        buildConfigField("boolean", "UI_TEST_STORAGE", "false")
    }

    buildTypes {
        create("uiTest") {
            initWith(getByName("debug"))
            applicationIdSuffix = ".uitest"
            matchingFallbacks += "debug"
            buildConfigField("boolean", "UI_TEST_STORAGE", "true")
        }
        release {
            isMinifyEnabled = false
        }
        // Preserve the approved 8-bit RGB launcher artwork byte-for-byte;
        // AAPT crunching may otherwise change the PNG color type.
        configureEach { isCrunchPngs = false }
    }
    // Instrumentation must never target the installed production package/UID.
    testBuildType = "uiTest"
    for (set in listOf("main", "test", "androidTest")) {
        sourceSets.getByName(set).kotlin.directories.add("edition/$set")
    }
    sourceSets.getByName("main").assets.directories.add(jellyAssets.get().asFile.path)
    sourceSets.getByName("androidTest").assets.directories.add("../../../../packages/protocol/testdata/host-v1")
    sourceSets.getByName("androidTest").assets.directories.add("../../../../tests/fixtures/chat/markdown")
    sourceSets.getByName("androidTest").assets.directories.add(testPhotos.get().asFile.path)
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_11
        targetCompatibility = JavaVersion.VERSION_11
    }
    // Keep metadata accessible to JVM-only preview fixtures without duplicating image/shader assets.
    sourceSets.getByName("test").resources.directories.add("src/main/assets")
    buildFeatures {
        compose = true
        buildConfig = true
    }
}

androidComponents {
    beforeVariants(selector().withBuildType("debug")) {
        it.hostTests.getValue(com.android.build.api.variant.HostTestBuilder.UNIT_TEST_TYPE).enable = true
    }
}

dependencies {
    implementation(project(":network-base-push"))
    implementation(platform(libs.androidx.compose.bom))
    implementation(libs.androidx.activity.compose)
    implementation("androidx.window:window:1.5.0")
    implementation("com.google.code.gson:gson:2.13.2")
    implementation("org.commonmark:commonmark:0.24.0")
    implementation("org.commonmark:commonmark-ext-gfm-strikethrough:0.24.0")
    implementation("org.commonmark:commonmark-ext-gfm-tables:0.24.0")
    implementation("org.commonmark:commonmark-ext-task-list-items:0.24.0")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    implementation("io.github.webrtc-sdk:android:144.7559.15")
    implementation("androidx.lifecycle:lifecycle-viewmodel-ktx:2.10.0")
    implementation(libs.androidx.compose.material3)
    implementation(libs.androidx.compose.ui)
    implementation(libs.androidx.compose.ui.graphics)
    implementation(libs.androidx.compose.ui.tooling.preview)
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.lifecycle.runtime.ktx)
    testImplementation(libs.junit)
    testImplementation("com.squareup.okhttp3:mockwebserver:4.12.0")
    androidTestImplementation("com.squareup.okhttp3:mockwebserver:4.12.0")
    androidTestImplementation(platform(libs.androidx.compose.bom))
    androidTestImplementation(libs.androidx.compose.ui.test.junit4)
    androidTestImplementation(libs.androidx.espresso.core)
    androidTestImplementation(libs.androidx.junit)
    debugImplementation(libs.androidx.compose.ui.test.manifest)
    debugImplementation(libs.androidx.compose.ui.tooling)
    add("uiTestImplementation", libs.androidx.compose.ui.test.manifest)
    add("uiTestImplementation", libs.androidx.compose.ui.tooling)
}

// Keep the documented invocation compatible without building a test APK for
// the production application ID. The actual outputs are under uiTest/.
tasks.register("assembleDebugAndroidTest") {
    dependsOn("assembleUiTest", "assembleUiTestAndroidTest")
    doLast { delete(layout.buildDirectory.dir("outputs/apk/androidTest/debug")) }
}
tasks.register("connectedDebugAndroidTest") {
    dependsOn("connectedUiTestAndroidTest")
}

// An ordinary (skipped) test run must not satisfy a later opt-in gateway run.
tasks.withType<Test>().configureEach {
    inputs.property("skiffGatewayIntegration", System.getenv("SKIFF_GATEWAY_INTEGRATION") ?: "0")
}
