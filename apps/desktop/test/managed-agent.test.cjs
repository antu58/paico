const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { existsSync, mkdirSync, writeFileSync, symlinkSync } = require("node:fs");
const { join } = require("node:path");
const { removeRetiredDefaultAgentFiles, runnerEnvironment } = require("../dist/managed-agent.js");

test("retired default Agent files are removed without touching external profiles", () => {
  const { userData: root, cleanup } = resolveDesktopTestUserData();
  const { userData: outside, cleanup: cleanupOutside } = resolveDesktopTestUserData();
  try {
    const user = "a".repeat(32), other = "b".repeat(32);
    const credential = join(root, `default-agent-${user}.enc`);
    const independent = join(root,"default-agent-unrelated.enc");
    const old = join(root,"node-state",user,"builtin-pi");
    const external = join(root,"node-state",user,"external-pi");
    const oldOther = join(root,"node-state",other,"builtin-pi");
    mkdirSync(old,{recursive:true});
    mkdirSync(external,{recursive:true});
    mkdirSync(oldOther,{recursive:true});
    writeFileSync(credential,"retired-encrypted-key");
    writeFileSync(independent,"untouched");
    writeFileSync(join(old,"auth.json"),"retired-key");
    writeFileSync(join(oldOther,"auth.json"),"other-retired-key");
    writeFileSync(join(external,"auth.json"),"existing-independent-auth");
    mkdirSync(join(outside,"builtin-pi"));
    symlinkSync(outside,join(root,"node-state","c".repeat(32)),"dir");
    removeRetiredDefaultAgentFiles(root);
    removeRetiredDefaultAgentFiles(root); // idempotent on a fresh launch
    assert.ok(!existsSync(credential));
    assert.ok(!existsSync(old));
    assert.ok(!existsSync(oldOther));
    assert.ok(existsSync(join(external,"auth.json")));
    assert.ok(existsSync(join(outside,"builtin-pi")));
    assert.ok(existsSync(independent));
  } finally {
    cleanup();
    cleanupOutside();
  }
});

test("managed-only runner receives no provider key; external engines keep their own environment", () => {
  const ambient = { PATH:"/bin", HTTPS_PROXY:"http://proxy:8080", OPENAI_API_KEY:"independent-key", CUSTOM_API_KEY:"independent-custom-key", SKIFF_DEFAULT_PI_API_KEY:"retired", SKIFF_DEFAULT_PI_MODEL:"retired-model", SKIFF_DEFAULT_PI_PROVIDER:"retired-provider", SKIFF_LLM_TOKEN:"stale", SKIFF_TOKEN:"previous-user" };
  assert.deepEqual(runnerEnvironment(ambient,false), { PATH:"/bin", HTTPS_PROXY:"http://proxy:8080" });
  assert.deepEqual(runnerEnvironment(ambient,true), { PATH:"/bin", HTTPS_PROXY:"http://proxy:8080", OPENAI_API_KEY:"independent-key", CUSTOM_API_KEY:"independent-custom-key" });
});
