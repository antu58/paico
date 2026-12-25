const { test } = require("node:test");
const { execFile } = require("node:child_process");
const { createServer } = require("node:http");
const { join } = require("node:path");
const { promisify } = require("node:util");
const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");

test("runner isolates A → B → A, rejects stale configuration and shares authenticated toolbox reads", async () => {
  const { userData: profile, cleanup } = resolveDesktopTestUserData();
  const gateway = createServer((req,res)=>{
    if(req.url.startsWith("/api/v1/message-resources/")) {
      res.setHeader("Content-Type","application/json");
      if(req.headers.authorization!=="Bearer fixture" || !req.url.endsWith("?reveal=fixture-node")){res.statusCode=403;return res.end('{"code":"ACCESS_REVOKED"}');}
      if(req.url.includes("/files/"+"c".repeat(32))){res.statusCode=404;return res.end('{"code":"NOT_FOUND"}');}
      return res.end(JSON.stringify({ticket:"d".repeat(32)}));
    }
    if(req.url==="/api/me")return res.end(JSON.stringify({user_id:(req.headers.authorization==="Bearer another-account"?"b":"a").repeat(32)}));
    if(req.url==="/oauth2/token")return res.end(JSON.stringify({access_token:"new-fixture-token",expires_in:900}));
    res.end("<!doctype html><title>Directory fixture</title>");
  });
  try {
    await new Promise((resolve,reject)=>{gateway.once("error",reject);gateway.listen(0,"127.0.0.1",resolve);});
    const origin = "http://127.0.0.1:" + gateway.address().port;
    const env = {...process.env, PAICO_HOST_NODE:process.execPath, SKIFF_WEB_URL:origin, SKIFF_GATEWAY_URL:origin, SKIFF_OIDC_CLIENT_ID:"skiff-local-cli", SKIFF_RUNNER_BINARY:join(profile,"fixture-runner"), SKIFF_AGENT_CONFIG:JSON.stringify({gemini:{executable:"fixture-gemini",args:["--fixture"]}})};
    Object.assign(env,{SKIFF_TOKEN:"sensitive",SKIFF_LLM_TOKEN:"sensitive",SKIFF_DEFAULT_PI_FIXTURE:"sensitive",OPENAI_API_KEY:"external-fixture-key"});
    delete env.ELECTRON_RUN_AS_NODE;
    await promisify(execFile)(require("electron"),[join(__dirname,"runner-config-ipc.fixture.cjs"),"--user-data-dir="+profile,"--use-mock-keychain","--disable-gpu"],{env,timeout:30000,killSignal:"SIGKILL"});
  } finally {
    await new Promise(resolve=>gateway.close(resolve));
    cleanup();
  }
});
