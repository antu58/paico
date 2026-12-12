import test from "node:test";
import assert from "node:assert/strict";
import { validatedImages, promptBytes, chatCatalog, maxChatBody, maxImageBytes, maxImages } from "./attachments.mjs";

const image = {type:"image",mimeType:"image/png",data:"YWJj"};

test("RPC images preserve exact data and allowed MIME types", () => {
  assert.deepEqual(validatedImages(undefined), []);
  assert.deepEqual(validatedImages(null), []);
  for(const mimeType of ["image/png","image/jpeg","image/webp","image/gif"]){
    assert.deepEqual(validatedImages([{...image,mimeType}]), [{...image,mimeType}]);
  }
  assert.ok(promptBytes("hello",[image]) > promptBytes("hello"));
  assert.equal(promptBytes("你好吗"), 9);
});

test("RPC rejects unsupported MIME, invalid base64, too many or oversized images", () => {
  for(const invalid of [
    [{...image,type:"file"}], [{...image,mimeType:"image/svg+xml"}],
    [{...image,data:"????"}], [{...image,data:"a==="}], [{...image,data:"abc"}],
    [{...image,data:""}], Array(maxImages+1).fill(image),
  ]) assert.throws(()=>validatedImages(invalid));
  const atLimit = Buffer.alloc(maxImageBytes).toString("base64");
  const aboveLimit = Buffer.alloc(maxImageBytes+1).toString("base64");
  assert.equal(validatedImages([{...image,data:atLimit}])[0].data.length,atLimit.length);
  assert.throws(()=>validatedImages([{...image,data:aboveLimit}]));
  assert.ok(maxChatBody > atLimit.length * maxImages);
});

test("only the operator's implicit default OpenAI model gains image input; catalog remains immutable", () => {
  const original = Buffer.from(JSON.stringify({providers:{
    example: {api:"openai-completions",models:[{id:"implicit"},{id:"text-only",input:["text"]},{id:"vision",input:["text","image"]}]},
    other: {api:"anthropic-messages",models:[{id:"implicit"}]},
  }}));
  const read = x=>JSON.parse(x);
  const changed = read(chatCatalog(original,"example/implicit")).providers.example.models;
  assert.deepEqual(changed.map(m=>m.input),[["text","image"],["text"],["text","image"]]);
  assert.equal(read(original).providers.example.models[0].input,undefined);
  for(const model of ["", "example/vision","example/text-only","other/implicit","example/nonexistent"]) {
    assert.strictEqual(chatCatalog(original,model),original);
  }
});
