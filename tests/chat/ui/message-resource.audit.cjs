// Run exactly one action in the native Playwright driver, including multi-shot transitions.
const {spawnSync} = require("node:child_process");
const {resolve} = require("node:path");

const [platform, theme, action, ...extra] = process.argv.slice(2);
if (!["chrome", "electron"].includes(platform) || !["light", "dark"].includes(theme) ||
    !/^(files|transfer|artifact|live)\/[a-zA-Z]+$/.test(action) || extra.length) {
  throw Error("Expected: chrome|electron light|dark group/action");
}
if (action.startsWith("live/") && !process.env.RESOURCE_SNAPSHOT) {
  throw Error("BLOCKED: live actions require RESOURCE_SNAPSHOT");
}
const name = "messages/" + action;
const result = spawnSync(process.execPath, [
  "--test", "--test-reporter=tap", "--test-name-pattern=^" + name + "$", "src/components/MessageResource.audit.cjs"
], {
  cwd: resolve(__dirname, "../../../apps/web"),
  env: {...process.env, RESOURCE_PLATFORM: platform, RESOURCE_THEME: theme},
  encoding: "utf8", stdio: ["ignore", "pipe", "inherit"]
});
if (result.error) throw result.error;
process.stdout.write(result.stdout);
if (result.status !== 0) process.exit(result.status || 1);
// Node can report the file itself as one passing test when no test name matches.
const lines = result.stdout.split(/\r?\n/);
if (!["ok 1 - " + name, "# tests 1", "# pass 1", "# skipped 0"].every(line => lines.includes(line))) {
  throw Error("Expected exactly one matching resource action: " + name);
}
