import test from "node:test";
import assert from "node:assert/strict";
import { redactedTextProjection } from "./chat-stream.mjs";
import { redactor } from "./cloud-agents.mjs";

test("stream redaction holds split credentials and replaces sanitized prefixes",()=>{
  const literals=["private token value","fixture-login-private","/private/host/path"];
  const frames=[],projection=redactedTextProjection(frame=>frames.push(frame),redactor(literals,[]),()=>literals);
  projection.update("你好");
  assert.deepEqual(frames,[{type:"delta",delta:"你好"}]);
  for(const text of ["你好 private ","你好 private token ","你好 private token value ","你好 private token value fixture-login-","你好 private token value fixture-login-private ","你好 private token value fixture-login-private https://user:password@","你好 private token value fixture-login-private https://user:password@host 后续"]){projection.update(text)}
  projection.update("你好 private token value fixture-login-private https://user:password@host 后续",true);
  const serialized=JSON.stringify(frames);
  for(const secret of ["private token","fixture-login-","user:password"])assert.ok(!serialized.includes(secret),secret);
  const final=frames.reduce((text,frame)=>frame.type==="snapshot"?frame.text:text+frame.delta,"");
  assert.equal(final,"你好 [redacted] [redacted] https://[redacted]@host 后续");
});
