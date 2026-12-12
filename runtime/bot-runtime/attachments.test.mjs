import test from "node:test";
import assert from "node:assert/strict";
import { validatedImages, promptBytes, maxChatBody, maxImageBytes, maxImages } from "./attachments.mjs";

const image = {type:"image",mimeType:"image/png",data:"YWJj"};

test("CLI images preserve exact data and allowed MIME types", () => {
  assert.deepEqual(validatedImages(undefined), []);
  assert.deepEqual(validatedImages(null), []);
  for(const mimeType of ["image/png","image/jpeg","image/webp","image/gif"]){
    assert.deepEqual(validatedImages([{...image,mimeType}]), [{...image,mimeType}]);
  }
  assert.ok(promptBytes("hello",[image]) > promptBytes("hello"));
  assert.equal(promptBytes("你好吗"), 9);
});

test("CLI rejects unsupported MIME, invalid base64, too many or oversized images", () => {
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
