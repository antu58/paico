// Exercise the actual main process + sandboxed preload, without a login or
// touching the regular application profile.
const { app, nativeTheme, screen } = require("electron");
const assert = require("node:assert/strict");
const { once } = require("node:events");
const { assertIsolatedDesktopUserData, assertDesktopUserData } = require("./auth-session-harness.cjs");
const { getWindowChrome } = require("../dist/window-chrome");
const { windowBackgroundColor } = require("../dist/branding");

const profile = process.argv.find(arg => arg.startsWith("--user-data-dir="))?.slice("--user-data-dir=".length);
assertIsolatedDesktopUserData(profile);

async function check(window) {
  await assertDesktopUserData({
    evaluate: (fn) => fn({ app }),
  }, profile);
  const bridge = await window.webContents.executeJavaScript(`
    ({
      chrome: window.skiffDesktop.windowChrome,
      frozen: Object.isFrozen(window.skiffDesktop.windowChrome),
      themeSetter: typeof window.skiffDesktop.setTitleBarTheme,
    })
  `);
  assert.deepEqual(bridge.chrome, getWindowChrome(process.platform));
  assert.equal(bridge.frozen, true);
  assert.equal(bridge.themeSetter, "function");
  if (process.platform === "darwin")
    assert.deepEqual(window.getWindowButtonPosition(), { x: 14, y: 15 });
  if (process.platform === "win32")
    assert.equal(await window.webContents.executeJavaScript(
      "Boolean(navigator.windowControlsOverlay?.visible)"
    ), false);

  // Before the renderer sends its own preference, the native theme drives the
  // native window background. A renderer preference then wins.
  const expectBackground = (theme) =>
    assert.equal(window.getBackgroundColor().toLowerCase(), windowBackgroundColor(theme === "dark"));
  const systemTheme = nativeTheme.shouldUseDarkColors ? "dark" : "light";
  expectBackground(systemTheme);
  const opposite = systemTheme === "dark" ? "light" : "dark";
  const update = once(nativeTheme, "updated");
  nativeTheme.themeSource = opposite;
  await update;
  expectBackground(opposite);
  for (const theme of ["light", "dark"]) {
    await window.webContents.executeJavaScript(
      `window.skiffDesktop.setTitleBarTheme(${JSON.stringify(theme)})`
    );
    expectBackground(theme);
  }
  await assert.rejects(window.webContents.executeJavaScript(
    "window.skiffDesktop.setTitleBarTheme('invalid')"
  ), /Invalid title bar theme/);
  expectBackground("dark");
  const restored = once(nativeTheme, "updated");
  nativeTheme.themeSource = systemTheme;
  await restored;
  expectBackground("dark");

  const execute = (script) => window.webContents.executeJavaScript(script);
  const invoke = (method) => execute(`window.skiffDesktop.${method}()`);
  assert.equal(await invoke("isWindowMaximized"), window.isMaximized());

  // The initial window can fill a small display's work area already. Shrink
  // it first so both transitions exercise the real Electron window methods.
  const workArea = screen.getDisplayMatching(window.getBounds()).workArea;
  window.setMinimumSize(200, 200);
  window.setBounds({ x: workArea.x + 20, y: workArea.y + 20,
    width: Math.min(800, workArea.width - 40), height: Math.min(600, workArea.height - 40) });
  await execute(`
    window.maximizedHistory = [];
    window.unsubscribeMaximized = window.skiffDesktop.onWindowMaximizedChanged(value => {
      window.maximizedHistory.push(value);
    });
    true;
  `);
  async function nextBroadcast(action) {
    await execute(`
      window.nextMaximized = new Promise(resolve => {
        const unsubscribe = window.skiffDesktop.onWindowMaximizedChanged(value => {
          unsubscribe();
          resolve(value);
        });
      });
      true;
    `);
    await action();
    return execute("window.nextMaximized");
  }
  assert.equal(await nextBroadcast(async () => {
    const maximized = once(window, "maximize");
    assert.equal(await invoke("toggleMaximizeWindow"), true);
    await maximized;
    assert.equal(await invoke("isWindowMaximized"), true);
    assert.equal(window.isMaximized(), true);
  }), true);
  assert.equal(await nextBroadcast(async () => {
    const unmaximized = once(window, "unmaximize");
    assert.equal(await invoke("toggleMaximizeWindow"), false);
    await unmaximized;
    assert.equal(await invoke("isWindowMaximized"), false);
    assert.equal(window.isMaximized(), false);
  }), false);
  // Full-screen transitions also publish the current maximized state. Emit
  // the native event without actually switching the user's desktop workspace.
  for (const event of ["enter-full-screen", "leave-full-screen"])
    assert.equal(await nextBroadcast(() => window.emit(event)), window.isMaximized());
  assert.deepEqual(await execute("window.maximizedHistory"), [true, false, false, false]);
  await execute("window.unsubscribeMaximized()");
  assert.equal(await nextBroadcast(() => window.emit("maximize")), false);
  assert.deepEqual(await execute("window.maximizedHistory"), [true, false, false, false]);

  // Keep the isolated fixture renderer responsive while minimized/hidden.
  window.webContents.backgroundThrottling = false;
  if (process.platform === "win32") {
    const minimized = once(window, "minimize");
    const minimizing = invoke("minimizeWindow");
    await minimized;
    assert.equal(window.isMinimized(), true);
    const restoredWindow = once(window, "restore");
    window.restore();
    await restoredWindow;
    await minimizing;
    assert.equal(window.isMinimized(), false);
  } else {
    // On other platforms use a method spy: the host Desktop/Dock may not
    // support minimizing in a test session, and the custom buttons are Windows-only.
    let minimizeCalls = 0;
    const originalMinimize = window.minimize;
    window.minimize = () => { minimizeCalls++; };
    try {
      await invoke("minimizeWindow");
      assert.equal(minimizeCalls, 1);
    } finally {
      window.minimize = originalMinimize;
    }
  }

  // Main-webContents identity alone is insufficient: the sender must still
  // be on the app's trusted origin. Load only a local test document here.
  const trustedURL = window.webContents.getURL();
  await window.loadURL("data:text/html,<title>Untrusted fixture</title>");
  for (const method of ["minimizeWindow", "toggleMaximizeWindow", "closeWindow", "isWindowMaximized"])
    await assert.rejects(invoke(method), /Untrusted renderer/);
  assert.equal(window.isMinimized(), false);
  assert.equal(window.isMaximized(), false);
  assert.equal(window.isVisible(), true);
  await window.loadURL(trustedURL);

  // Closing through the bridge preserves the app's existing hide-to-tray
  // handling (rather than force-destroying the main window).
  await execute(`
    window.closedToTray = new Promise(resolve => {
      const unsubscribe = window.skiffDesktop.onWindowHidden(() => {
        unsubscribe();
        resolve(true);
      });
    });
    true;
  `);
  const closing = invoke("closeWindow");
  // On macOS Electron may change visibility without delivering a native
  // "hide" event. Verify the actual state rather than waiting for that event.
  const deadline = Date.now() + 2000;
  while (window.isVisible() && Date.now() < deadline) {
    await new Promise(resolve => setTimeout(resolve, 10));
  }
  assert.equal(window.isVisible(), false);
  assert.equal(window.isDestroyed(), false);
  // Read the renderer notification after resuming the isolated window.
  window.showInactive();
  await closing;
  assert.equal(await execute("window.closedToTray"), true);
}

app.once("browser-window-created", (_event, window) => {
  window.webContents.once("did-finish-load", () => {
    check(window).then(() => app.quit(), error => {
      console.error(error);
      app.exit(1);
    });
  });
});

require("../dist/main");
