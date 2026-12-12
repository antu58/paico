import { execFile } from "node:child_process";
import { access, lstat } from "node:fs/promises";
import { constants } from "node:fs";
import { isAbsolute } from "node:path";
import { promisify } from "node:util";

const run = promisify(execFile);
const provider = "bailian";
const plans = ["token-plan", "coding-plan", "api"];
const refreshMs = 5 * 60_000;
const rescanMs = 30_000;
const keepMs = 60 * 60_000;
const units = {
  Hour: ["小时", 60], Day: ["天", 1440], Week: ["天", 10080], Month: ["月", null],
};

function parseWindow(value, reset, count, unit) {
  const resetsAt = Number.isSafeInteger(reset) && reset >= 1e12 && reset < 4102444800000
    ? new Date(reset).toISOString() : undefined;
  const measured = typeof value === "number" && Number.isFinite(value) && value >= 0 && value <= 1;
  if (!measured && (value !== undefined || !resetsAt)) return null;
  const [label, duration] = units[unit];
  const minutes = duration && count * duration;
  const length = unit === "Week" ? count * 7 : count;
  return {
    name: unit === "Month" && count === 1 ? "月度窗口" : `${length}${label}窗口`,
    ...(measured ? { used_percent: value * 100 } : {}),
    ...(minutes ? { window_minutes: minutes } : {}),
    ...(resetsAt ? { resets_at: resetsAt } : {}),
  };
}

// Both official commands report the fraction used. Token Plan window fields
// are dynamic; calendar months don't have a fixed duration in minutes.
export function parseBailianQuota(plan, data) {
  if (!data || typeof data !== "object" || Array.isArray(data)) return [];
  const windows = [];
  if (plan === "token-plan" && data.hasQuotaData === true) {
    const prefixes = new Set(Object.keys(data).map(key => key.replace(/(Percentage|ResetTime)$/, "")));
    for (const prefix of prefixes) {
      const m = /^per([1-9][0-9]?)(Hour|Day|Week|Month)$/.exec(prefix);
      if (m) windows.push(parseWindow(data[prefix + "Percentage"], data[prefix + "ResetTime"], Number(m[1]), m[2]));
    }
  } else if (plan === "coding-plan") {
    for (const [key, count, unit] of [["per5Hour", 5, "Hour"], ["perWeek", 1, "Week"], ["perBillMonth", 1, "Month"]]) {
      const row = data[key];
      if (row) windows.push(parseWindow(row.percentage, row.resetTime, count, unit));
    }
  }
  return [...new Map(windows.filter(Boolean).map(window => [window.name, window])).values()]
    .sort((a, b) => (a.window_minutes ?? Infinity) - (b.window_minutes ?? Infinity))
    .slice(0, 16);
}

async function readBailian(plan, { cli, profile, home }) {
  if (!isAbsolute(cli) || !isAbsolute(home) || !/^[a-zA-Z0-9_.-]{1,64}$/.test(profile)) {
    return { status: "not_configured" };
  }
  try {
    await access(cli, constants.X_OK);
    const directory = await lstat(home);
    if (!directory.isDirectory() || (directory.mode & 0o077) !== 0) return { status: "not_configured" };
    await access(home, constants.X_OK);
  } catch {
    return { status: "not_configured" };
  }
  try {
    const { stdout } = await run(cli, ["usage", plan, "--config", profile, "--timeout", "6", "--quiet", "--output", "json"], {
      cwd: home,
      env: {
        HOME: home, BAILIAN_CONFIG_DIR: home, XDG_CONFIG_HOME: home, XDG_CACHE_HOME: home,
        PATH: "/usr/local/bin:/usr/bin:/bin", LANG: "C.UTF-8", NO_COLOR: "1",
        DO_NOT_TRACK: "1", NO_UPDATE_NOTIFIER: "1",
      },
      timeout: 8_000, maxBuffer: 128 * 1024, killSignal: "SIGKILL",
    });
    const windows = parseBailianQuota(plan, JSON.parse(stdout));
    return windows.some(window => window.used_percent !== undefined)
      ? { status: "available", windows } : { status: "no_data" };
  } catch (error) {
    if (error.code === 3) return { status: "permission_denied" };
    if (error.code === 2) return { status: "not_configured" };
    return { status: "unavailable" };
  }
}

// Cache per configured source, including failures. Never reuse a previous
// profile's data on reconfiguration or after an authorization error.
export function createManagedQuotaProbe({ read = readBailian, now = Date.now } = {}) {
  let sourceKey, snapshot, lastGood, inFlight, checkedAt;
  return async function managedQuota(rescan, env = process.env) {
    const plan = env.SKIFF_BAILIAN_QUOTA_PLAN || "";
    const config = {
      cli: env.SKIFF_BAILIAN_QUOTA_CLI || "",
      profile: env.SKIFF_BAILIAN_QUOTA_PROFILE || "",
      home: env.SKIFF_BAILIAN_QUOTA_HOME || "",
    };
    const key = JSON.stringify([plan, config]);
    if (inFlight) {
      if (key === sourceKey) return inFlight;
      await inFlight;
      return managedQuota(rescan, env);
    }
    if (key !== sourceKey) {
      sourceKey = key;
      snapshot = lastGood = undefined;
    }
    if (!plans.includes(plan)) return { provider, status: "not_configured" };
    if (plan === "api") return { provider, plan, status: "unsupported" };
    if (snapshot && now() - checkedAt < (rescan ? rescanMs : refreshMs)) return snapshot;
    inFlight = (async () => {
      const result = await read(plan, config).catch(() => ({ status: "unavailable" }));
      checkedAt = now();
      if (result.status === "available") {
        lastGood = { ...result, updated_at: new Date(checkedAt).toISOString(), expires_at: new Date(checkedAt + refreshMs).toISOString() };
      } else if (result.status !== "unavailable" || (lastGood && checkedAt - Date.parse(lastGood.updated_at) >= keepMs)) {
        lastGood = undefined;
      }
      snapshot = {
        provider, plan,
        ...(result.status === "available" ? lastGood
          : lastGood ? { ...lastGood, status: "stale" } : result),
      };
      return snapshot;
    })();
    try {
      return await inFlight;
    } finally {
      inFlight = undefined;
    }
  };
}

export const probeManagedQuota = createManagedQuotaProbe();
