const { test } = require("node:test");
const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const { existsSync, lstatSync, mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
const { runnerProfile } = require("../dist/runner-profile.js");
const { claimSetupHint } = require("../dist/desktop-settings.js");

test("a legacy folder binding alone identifies the account without reading its contents", t => {
  const { userData, cleanup } = resolveDesktopTestUserData();
  t.after(cleanup);
  const user = "b".repeat(32), node = "old-desktop";
  const key = createHash("sha256").update(["one",user,node].join("\0")).digest("hex");
  const legacy = join(userData,"node-state",user,"working-folders");
  mkdirSync(legacy,{recursive:true});
  writeFileSync(join(legacy,key+".json"),"invalid old data");
  writeFileSync(join(userData,"runner-settings.json"),JSON.stringify({node_id:node}));
  assert.notEqual(runnerProfile(userData,"two",user).node_id,node);
  assert.equal(runnerProfile(userData,"one",user).node_id,node);
});

test("same account ID at two gateways cannot claim another host or setup hint", t => {
  const { userData, cleanup } = resolveDesktopTestUserData();
  t.after(cleanup);
  const user = "a".repeat(32), node = "my-desktop";
  const key = createHash("sha256").update(["one",user,node].join("\0")).digest("hex");
  const old = join(userData,"node-state",user);
  mkdirSync(join(old,"hosts",key),{recursive:true});
  writeFileSync(join(userData,"runner-settings.json"),JSON.stringify({node_id:node}));
  claimSetupHint(join(userData,"desktop-settings.json"),"one",node,user);
  const other = runnerProfile(userData,"two",user);
  assert.notEqual(other.node_id,node);
  for (const name of [".codex", ".claude"])
    assert.ok(lstatSync(join(other.home, name)).isDirectory());
  assert.equal(claimSetupHint(other.path,"two",other.node_id,user),true);
  assert.ok(existsSync(old));
  const home = runnerProfile(userData,"one",user);
  assert.equal(home.node_id,node);
  assert.ok(existsSync(join(home.state,"hosts",key)));
  assert.equal(claimSetupHint(home.path,"one",node,user),false);
  assert.deepEqual(runnerProfile(userData,"two",user),other);
  writeFileSync(home.path,"{");
  assert.throws(()=>runnerProfile(userData,"one",user),/Invalid desktop settings/);
});
