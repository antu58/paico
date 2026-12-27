import { expect, it } from "vitest";
import { Terminal } from "@xterm/xterm";
import { loginChallenge, loginEnd, loginResult } from "./ManagedLogin";

async function read(engine:string, output:string) {
  const term=new Terminal({cols:24,rows:8});
  try {
    for(let i=0;i<output.length;i+=7)await new Promise<void>(done=>term.write(output.slice(i,i+7),done));
    return loginChallenge(engine,term.buffer.active);
  } finally { term.dispose(); }
}

it("parses wrapped, fragmented Codex 0.180.0 prompts and other managed sign-ins",async()=>{
  const url="https://auth.openai.com/codex/device";
  expect(await read("codex","https://auth.openai.com/\r\ncodex/device\r\nDEMO-\r\n12345")).toEqual({url,code:"DEMO-12345"});
  expect(await read("codex",`Welcome to Codex [v0.180.0]\r\n1. Open this link\r\n  \x1b[34m${url}\x1b[0m\r\n2. Enter this one-time code (expires in 15 minutes)\r\n  DEMO-12345\r\n`)).toEqual({url,code:"DEMO-12345"});
  for(const [engine,domain] of [["kimi","www.kimi.com"],["qwen","chat.qwen.ai"]]){
    const url="https://"+domain+"/device?user_code=DEMO-1234";
    expect(await read(engine,url)).toEqual({url,code:"DEMO-1234"});
  }
  expect(await read("opencode","Code: DEMO-1234\r\nhttps://github.com/login/device")).toEqual({url:"https://github.com/login/device",code:"DEMO-1234"});
  for(const [engine,route] of [["claude","claude.ai/oauth/authorize"],["agy","accounts.google.com/o/oauth2/v2/auth"],["gemini","accounts.google.com/o/oauth2/auth"],["pi-agent","auth.openai.com/oauth/authorize"]]){
    const url="https://"+route+"?client_id=test&redirect_uri=fixture&state=example";
    expect(await read(engine,"Open "+url)).toEqual({url});
  }
});

it("does not offer untrusted links, incomplete codes or arbitrary CLI text",async()=>{
  for(const raw of ["http://auth.openai.com/codex/device","https://auth.openai.com.evil.invalid/codex/device",
    "https://auth.openai.com/codex/device?next=bad","https://auth.openai.com@evil.invalid/codex/device"])
    expect(await read("codex",raw+"\r\nDEMO-12345")).toBeUndefined();
  expect(await read("codex","https://auth.openai.com/codex/device\r\nDEMO-1")).toBeUndefined();
  expect(await read("agy","https://evil.invalid/authorize?client_id=test&redirect_uri=fixture")).toBeUndefined();
});

it("maps only known login outcomes",()=>{
  expect(loginResult("login_forbidden","en")).toContain("403");
  expect(loginResult("legacy fixture","en")).toBe(loginResult("login_failed","en"));
  expect(loginResult("","en")).toContain("Confirming");
});

it("keeps a confirmed close final, but surfaces errors and disconnects on a fresh attempt",()=>{
  expect(loginEnd(undefined,"")).toBe("");
  expect(loginEnd("","login_disconnected")).toBe("");
  expect(loginEnd(undefined,"login_disconnected")).toBe("login_disconnected");
  expect(loginEnd("login_disconnected","")).toBe("login_disconnected");
});
