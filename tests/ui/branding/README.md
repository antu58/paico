# 派派协作图标

彩色源稿是 [三只水母](../../../apps/web/public/icon-light.svg)。[单色轮廓](../../../apps/desktop/assets/jelly-template.svg) 专供 Mac 菜单栏、Android 主题图标和通知。两份源稿都不依赖头像目录。

在仓库根目录使用 Python 3.11、Pillow 13.0.0 和 resvg-py 0.5.0。生成到独立目录后，可以直接只读比对已提交资源。

```sh
pack=$(mktemp -d)
python3 scripts/build-icon-pack.py "$pack"
python3 tests/ui/branding/verify-icon-pack.py "$pack"
```

需要同步新稿时，生成后运行以下命令，再做上面的比对。同步会重写各端品牌资源，包括静态 404 的内嵌图标。外观变更要核对桌面测试的固定摘要和 Web 离线缓存版本。

```sh
node apps/desktop/scripts/sync-icons.cjs "$pack"
swift apps/mobile/ios/scripts/generate-app-icons.swift "$pack"
python3 apps/mobile/android/scripts/generate_app_icons.py "$pack"
```

- 桌面编译后跑 `node --test apps/desktop/test/{app-icon,mac-app-icon,package-win}.test.cjs`。按 [浏览器检查](desktop-app-icon-browser.audit.cjs) 验证系统外观、Dock 和菜单栏 Template 的 18 点、1× 与 2× 两档。
- Android 比对可追加 `--apk 文件路径`。优化后的发行包需在 PATH 提供 Android SDK 的 aapt2。隔离模拟器跑 `LauncherAssetsUiTest`，分别检查手机和平板密度下三只彩色水母分离、单色伞盖空心和双眼实心。
- iOS 跑 `PaiCoTests/PaiCoTests/testAppIconAssetsAndBundleMetadata` 和 `PaiCoTests/PaiCoTests/testBrandIconFollowsColorScheme`。
