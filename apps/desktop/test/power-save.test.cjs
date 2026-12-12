const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const { PowerSaveManager, preventSleepMenuItem } = require("../dist/power-save");

function fixture(t) {
  const { userData: dir, cleanup } = resolveDesktopTestUserData();
  t.after(cleanup);
  const path = join(dir, "desktop-settings.json");
  const active = new Set();
  const starts = [], stops = [];
  const blocker = {
    start(type) {
      assert.equal(type, "prevent-app-suspension");
      const id = starts.length;
      starts.push(id);
      active.add(id);
      return id;
    },
    stop(id) {
      assert.equal(active.delete(id), true, "only release a live owned blocker");
      stops.push(id);
    },
    isStarted: (id) => active.has(id),
  };
  return { path, active, starts, stops, blocker };
}

test("defaults off and ignores malformed or non-boolean persisted settings", (t) => {
  const { path, blocker, starts } = fixture(t);
  for (const content of [undefined, "{", '{"preventSleep":"true"}', "null"]) {
    if (content !== undefined) writeFileSync(path, content);
    const manager = new PowerSaveManager(path, blocker);
    assert.deepEqual(manager.state(), { preventSleep: false });
    manager.dispose();
  }
  assert.equal(starts.length, 0);
});

test("enabling and disabling are idempotent; disposal releases and preserves restart preference", (t) => {
  const { path, blocker, active, starts, stops } = fixture(t);
  const manager = new PowerSaveManager(path, blocker);
  assert.deepEqual(manager.setPreventSleep(false), { preventSleep: false });
  assert.deepEqual(manager.setPreventSleep(true), { preventSleep: true });
  assert.deepEqual(manager.setPreventSleep(true), { preventSleep: true });
  assert.deepEqual(starts, [0]);
  assert.equal(active.size, 1);
  assert.deepEqual(JSON.parse(readFileSync(path, "utf8")), { preventSleep: true });
  assert.throws(() => manager.setPreventSleep("false"), /Invalid/);
  manager.dispose();
  manager.dispose();
  assert.deepEqual(stops, [0]);
  assert.equal(active.size, 0);
  assert.throws(() => manager.setPreventSleep(true), /closed/);

  const restored = new PowerSaveManager(path, blocker);
  assert.deepEqual(restored.state(), { preventSleep: true });
  assert.deepEqual(starts, [0, 1]);
  restored.setPreventSleep(false);
  restored.setPreventSleep(false);
  restored.dispose();
  assert.deepEqual(stops, [0, 1]);
  assert.deepEqual(JSON.parse(readFileSync(path, "utf8")), { preventSleep: false });
  assert.deepEqual(new PowerSaveManager(path, blocker).state(), { preventSleep: false });
});

test("tray clicks notify renderer and renderer changes refresh the checked menu without duplicate events", (t) => {
  const { path, blocker } = fixture(t);
  const manager = new PowerSaveManager(path, blocker);
  const events = [];
  const fail = (error) => { throw error; };
  let menu = preventSleepMenuItem(manager, "zh-CN", fail);
  const unsubscribe = manager.subscribe((state) => {
    events.push(state);
    menu = preventSleepMenuItem(manager, "zh-CN", fail);
  });
  assert.equal(menu.label, "防止电脑休眠");
  assert.equal(menu.type, "checkbox");
  assert.equal(menu.checked, false);
  menu.click();
  assert.deepEqual(events, [{ preventSleep: true }]);
  assert.equal(menu.checked, true);
  manager.setPreventSleep(false); // The same operation used by the renderer IPC.
  manager.setPreventSleep(false);
  assert.deepEqual(events, [{ preventSleep: true }, { preventSleep: false }]);
  assert.equal(menu.checked, false);
  assert.equal(preventSleepMenuItem(manager, "en-US", fail).label, "Prevent Computer Sleep");
  unsubscribe();
  manager.setPreventSleep(true);
  assert.equal(events.length, 2);
  manager.dispose();
});

test("failed persistence does not leak an acquired blocker or publish a false state", (t) => {
  const { path, blocker, active } = fixture(t);
  // Make the intended settings directory a regular file so the write fails.
  writeFileSync(path, "not a directory");
  const manager = new PowerSaveManager(join(path, "settings.json"), blocker);
  const events = [];
  manager.subscribe((state) => events.push(state));
  assert.throws(() => manager.setPreventSleep(true));
  assert.equal(active.size, 0);
  assert.deepEqual(manager.state(), { preventSleep: false });
  assert.deepEqual(events, []);
});
