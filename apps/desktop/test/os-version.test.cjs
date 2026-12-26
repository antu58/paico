const { test } = require("node:test");
const assert = require("node:assert/strict");
const { localOSVersion } = require("../dist/os-version.js");

test("reports the macOS product name and version rather than the Darwin kernel", () => {
  const host = {platform:"darwin",type:"Darwin",release:"24.4.0"};
  assert.equal(localOSVersion(host,flag=>flag === "-productName" ? "macOS" : "15.4"),"macOS 15.4");
  assert.equal(localOSVersion(host,()=>{throw Error("missing sw_vers");}),"Darwin 24.4.0");
  assert.equal(localOSVersion(host,()=>""),"Darwin 24.4.0");
});
test("returns the OS type and release on other platforms without calling sw_vers",()=>{
  assert.equal(localOSVersion({platform:"linux",type:"Linux",release:"6.8.0"},()=>assert.fail("unexpected sw_vers call")),"Linux 6.8.0");
  assert.equal(localOSVersion({platform:"win32",type:"Windows_NT",release:"10.0.26100"},()=>assert.fail("unexpected sw_vers call")),"Windows_NT 10.0.26100");
});

const { localDeviceName } = require("../dist/os-version.js");
test("Mac device identity uses system names without DNS placeholders", () => {
  assert.equal(localDeviceName("darwin", key => key === "ComputerName" ? " 工作室 Mac\n" : "local"), "工作室 Mac");
  assert.equal(localDeviceName("darwin", key => key === "ComputerName" ? "BOGON.local" : "Studio"), "Studio");
  assert.equal(localDeviceName("darwin", () => "localhost"), "Mac");
  assert.equal(localDeviceName("darwin", () => { throw Error(); }), "Mac");
});
