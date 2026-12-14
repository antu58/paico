const { test } = require("node:test");
const assert = require("node:assert/strict");
const { execFile } = require("node:child_process");
const { createServer } = require("node:http");
const { join } = require("node:path");
const { promisify } = require("node:util");
const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
const { windowBackgroundColor } = require("../dist/branding");
const {
  TITLE_BAR_HEIGHT,
  getWindowChrome,
  windowChromeOptions,
  applyWindowChromeTheme,
} = require("../dist/window-chrome");

test("macOS uses inset traffic lights and only reserves space on the left", () => {
  assert.equal(TITLE_BAR_HEIGHT, 42);
  for (const theme of ["light", "dark"]) {
    assert.deepEqual(windowChromeOptions("darwin", theme), {
      titleBarStyle: "hiddenInset",
      trafficLightPosition: { x: 14, y: 15 },
    });
  }
  assert.deepEqual(getWindowChrome("darwin"), {
    platform: "darwin",
    immersive: true,
    titleBarHeight: 42,
    controlsSide: "left",
    customWindowControls: false,
    insetLeft: 80,
    insetRight: 0,
  });
});

test("Windows hides native controls and leaves room for custom renderer controls without a reserved inset", () => {
  for (const theme of ["light", "dark"]) {
    const options = windowChromeOptions("win32", theme);
    assert.deepEqual(options, { titleBarStyle: "hidden" });
    assert.equal("titleBarOverlay" in options, false);
  }
  assert.deepEqual(getWindowChrome("win32"), {
    platform: "win32",
    immersive: true,
    titleBarHeight: 42,
    controlsSide: "right",
    customWindowControls: true,
    insetLeft: 0,
    insetRight: 0,
  });
});

test("Linux and other platforms keep the normal system title bar with no reserved space", () => {
  for (const platform of ["linux", "freebsd"]) {
    assert.deepEqual(windowChromeOptions(platform, "light"), {});
    assert.deepEqual(windowChromeOptions(platform, "dark"), {});
    assert.deepEqual(getWindowChrome(platform), {
      platform,
      immersive: false,
      titleBarHeight: 42,
      controlsSide: "none",
      customWindowControls: false,
      insetLeft: 0,
      insetRight: 0,
    });
  }
});

test("live theme changes update only the window background, never the disabled native overlay", () => {
  const calls = [];
  const window = {
    isDestroyed: () => false,
    setBackgroundColor: (color) => calls.push(color),
    setTitleBarOverlay: () => assert.fail("unexpected overlay update"),
  };
  for (const theme of ["light", "dark", "light"])
    applyWindowChromeTheme(window, "win32", theme);
  assert.deepEqual(calls, ["light", "dark", "light"].map((theme) =>
    windowBackgroundColor(theme === "dark")));
});

test("theme updates tolerate closed windows and platforms without an overlay", () => {
  const calls = [];
  const window = {
    isDestroyed: () => false,
    setBackgroundColor: (color) => calls.push(color),
    setTitleBarOverlay: () => assert.fail("unexpected overlay update"),
  };
  applyWindowChromeTheme(window, "darwin", "dark");
  applyWindowChromeTheme(window, "linux", "light");
  applyWindowChromeTheme({ ...window, setTitleBarOverlay: undefined }, "win32", "dark");
  applyWindowChromeTheme({ isDestroyed: () => true }, "win32", "light");
  applyWindowChromeTheme(null, "win32", "light");
  assert.deepEqual(calls, ["#08090a", "#ffffff", "#08090a"]);
});

test("real Electron exposes immutable native chrome, applies themes, and handles trusted window control IPC and broadcasts", async () => {
  const { userData: profile, cleanup } = resolveDesktopTestUserData();
  const preview = createServer((_request, response) => {
    response.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
    response.end("<!doctype html><title>Window chrome fixture</title>");
  });
  try {
    await new Promise((resolve, reject) => {
      preview.once("error", reject);
      preview.listen(0, "127.0.0.1", resolve);
    });
    const env = {
      ...process.env,
      SKIFF_WEB_URL: "http://127.0.0.1:" + preview.address().port,
      SKIFF_GATEWAY_URL: "http://127.0.0.1:" + preview.address().port,
      SKIFF_RUNNER_BINARY: join(profile, "no-runner-in-test"),
    };
    delete env.ELECTRON_RUN_AS_NODE;
    await promisify(execFile)(require("electron"), [
      join(__dirname, "window-chrome-electron.fixture.cjs"),
      "--user-data-dir=" + profile,
      "--disable-gpu",
    ], { env, timeout: 30000, killSignal: "SIGKILL" });
  } finally {
    await new Promise((resolve) => preview.close(resolve));
    cleanup();
  }
});
