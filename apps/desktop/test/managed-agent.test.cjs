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

test("desktop runner scopes provider credentials without changing OS home", () => {
  const ambient = { PATH:"/bin",HOME:"system", HTTPS_PROXY:"http://proxy:8080", OPENAI_API_KEY:"external",ANTHROPIC_API_KEY:"external",GEMINI_API_KEY:"external",GOOGLE_API_KEY:"external",CodeX_Home:"external",CLAUDE_CONFIG_DIR:"external",Paico_Managed_Home:"external",SKIFF_DEFAULT_PI_API_KEY:"retired",SKIFF_LLM_TOKEN:"stale",SKIFF_TOKEN:"previous-user" };
  const workspaces = join("external volume","workspaces");
  assert.equal(runnerEnvironment({...ambient, PAICO_WORKSPACES_DIR:workspaces},"managed").PAICO_WORKSPACES_DIR, workspaces);
  assert.deepEqual(runnerEnvironment(ambient,"managed"), { PATH:"/bin", HOME:"system", HTTPS_PROXY:"http://proxy:8080", PAICO_MANAGED_HOME:"managed",CODEX_HOME:join("managed",".codex"),CLAUDE_CONFIG_DIR:join("managed",".claude") });
});
