# Network Base Push Android SDK (`:network-base-push`)

纯官方通道直连 Android 推送接入库（零第三方商业聚合 SDK），按设备品牌自动优先选用官方通道（小米 / OPPO / vivo / 荣耀）并回退至 Google FCM。

## 引入方式

在宿主 Android 工程中引入 `:network-base-push` 模块后，按需添加官方厂商 SDK 依赖（均只需一行，缺失某家私有 AAR 不会影响其他通道或编译）：

```kotlin
dependencies {
    implementation(project(":network-base-push"))

    // 海外 / 通用 Android：Google Firebase Cloud Messaging
    implementation("com.google.firebase:firebase-messaging:24.1.0")

    // 国内四大厂商官方通道（按需引入官方 Maven / AAR）：
    // 小米 MiPush：   implementation(files("libs/MiPush_SDK_Client_xxx.aar"))
    // OPPO Push：    implementation(files("libs/com.heytap.msp-push-xxx.aar"))
    // vivo Push：    implementation(files("libs/vivo_push_xxx.aar"))
    // 荣耀 Honor：    implementation("com.hihonor.mcs:push:7.0.61.303")
}
```

## 本地单元测试

```bash
export JAVA_HOME="/Applications/Android Studio.app/Contents/jbr/Contents/Home"
export ANDROID_HOME="$HOME/Library/Android/sdk"
./gradlew :network-base-push:testDebugUnitTest
```
