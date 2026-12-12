import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createManagedQuotaProbe, parseBailianQuota } from "./managed-quota.mjs";

const reset = Date.UTC(2026, 11, 15);

test("official plan windows preserve measured zero, known durations and resets", () => {
  assert.deepEqual(parseBailianQuota("token-plan", {
    hasQuotaData: true,
    per1MonthPercentage: .0045, per1MonthResetTime: reset,
    per1WeekPercentage: 1, per1WeekResetTime: reset,
    per5HourPercentage: 0, per5HourResetTime: reset,
    per12DayPercentage: 110, per4HourPercentage: "0.5",
    workspaceId: "never-returned",
  }), [
    { name: "5小时窗口", window_minutes: 300, used_percent: 0, resets_at: new Date(reset).toISOString() },
    { name: "7天窗口", window_minutes: 10080, used_percent: 100, resets_at: new Date(reset).toISOString() },
    { name: "月度窗口", used_percent: .0045 * 100, resets_at: new Date(reset).toISOString() },
  ]);
  assert.deepEqual(parseBailianQuota("coding-plan", {
    per5Hour: { usedQuota: 1, totalQuota: 2, percentage: .5, resetTime: reset },
    perWeek: { usedQuota: 0, totalQuota: 0, resetTime: reset },
    perBillMonth: { percentage: .1, resetTime: reset / 1_000 },
  }), [
    { name: "5小时窗口", window_minutes: 300, used_percent: 50, resets_at: new Date(reset).toISOString() },
    { name: "7天窗口", window_minutes: 10080, resets_at: new Date(reset).toISOString() },
    { name: "月度窗口", used_percent: 10 },
  ]);
  assert.deepEqual(parseBailianQuota("token-plan", { hasQuotaData: false, per5HourPercentage: .5 }), []);
  assert.deepEqual(parseBailianQuota("coding-plan", {}), []);
  assert.deepEqual(parseBailianQuota("api", { context_percent: 0, balance: 50 }), []);
});

test("managed probe coalesces, rate limits and bounds stale data", async () => {
  let now = reset - 60 * 60_000;
  let calls = 0;
  let result = { status: "available", windows: [{ name: "5小时窗口", used_percent: 25 }] };
  const env = { SKIFF_BAILIAN_QUOTA_PLAN: "token-plan" };
  const probe = createManagedQuotaProbe({ now: () => now, read: async () => { calls++; return result; } });
  assert.equal((await probe(true, {})).status, "not_configured");
  assert.equal((await probe(true, { SKIFF_BAILIAN_QUOTA_PLAN: "api" })).status, "unsupported");
  const [first, second] = await Promise.all([probe(false, env), probe(true, env)]);
  assert.equal(calls, 1);
  assert.deepEqual(first, second);
  result = { status: "unavailable" };
  now += 29_000;
  assert.equal((await probe(true, env)).status, "available");
  now += 1_000;
  const stale = await probe(true, env);
  assert.equal(calls, 2);
  assert.equal(stale.status, "stale");
  assert.equal(stale.updated_at, first.updated_at);
  assert.deepEqual(stale.windows, first.windows);
  now += 60 * 60_000;
  assert.equal((await probe(false, env)).windows, undefined);
  result = { status: "no_data" };
  now += 30_000;
  assert.equal((await probe(true, env)).status, "no_data");
  result = { status: "available", windows: first.windows };
  now += 30_000;
  await probe(true, env);
  result = { status: "unavailable" };
  const changed = await probe(true, { ...env, SKIFF_BAILIAN_QUOTA_PROFILE: "different" });
  assert.equal(changed.status, "unavailable");
  assert.equal(changed.windows, undefined);
});

test("CLI receives the designated profile and no model or shell credentials", async t => {
  const home = await mkdtemp(join(tmpdir(), "skiff-bailian-fixture-"));
  t.after(() => rm(home, { recursive: true, force: true }));
  const cli = join(home, "fake-bl");
  const env = {
    SKIFF_BAILIAN_QUOTA_PLAN: "token-plan", SKIFF_BAILIAN_QUOTA_HOME: home,
    SKIFF_BAILIAN_QUOTA_PROFILE: "operations", SKIFF_BAILIAN_QUOTA_CLI: cli,
    DASHSCOPE_API_KEY: "synthetic-key", BOT_RUNTIME_SECRET: "synthetic-secret",
  };
  await writeFile(cli, `#!/bin/sh
    [ "$HOME" = "$BAILIAN_CONFIG_DIR" ] && [ "$DO_NOT_TRACK" = 1 ] && [ "$NO_UPDATE_NOTIFIER" = 1 ] || exit 1
    [ -z "$DASHSCOPE_API_KEY" ] && [ -z "$BOT_RUNTIME_SECRET" ] || exit 1
    [ "$*" = "usage token-plan --config operations --timeout 6 --quiet --output json" ] || exit 1
    printf '%s' '{"hasQuotaData":true,"per5HourPercentage":0.25,"account":"hidden"}'
  `, { mode: 0o700 });
  let now = reset - 60 * 60_000;
  const probe = createManagedQuotaProbe({ now: () => now });
  const quota = await probe(true, env);
  assert.equal(quota.status, "available");
  assert.equal(quota.windows[0].used_percent, 25);
  assert.doesNotMatch(JSON.stringify(quota), /hidden|operations/);
  now += 30_000;
  await writeFile(cli, "#!/bin/sh\nprintf 'private account diagnostic' >&2\nexit 3\n");
  assert.deepEqual(await probe(true, env), { provider: "bailian", plan: "token-plan", status: "permission_denied" });
  now += 30_000;
  await writeFile(cli, "#!/bin/sh\nprintf bad-json\n");
  assert.equal((await probe(true, env)).status, "unavailable");
  await rm(cli);
  now += 30_000;
  assert.equal((await probe(true, env)).status, "not_configured");
});
