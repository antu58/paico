const {test}=require("node:test");
const assert=require("node:assert/strict");
const {mkdtempSync,writeFileSync,rmSync}=require("node:fs");
const {tmpdir}=require("node:os");
const {join}=require("node:path");
function fixture(t) {
  const dir=mkdtempSync(join(tmpdir(),"skiff-settings-"));
  t.after(()=>rmSync(dir,{recursive:true,force:true}));
  return dir;
}
const {loadBuildConfig,loadServerSettings,validateServerSettings,resolveProxy,parseSystemProxy,toElectronProxyRules,proxyEnvironment,proxyReachable,defaultBaseUrl}=require("../dist/server-settings");
const expected={baseUrl:"https://paico.example.com",clientId:"skiff-client",proxyMode:"system",proxyUrl:""};
test("fresh desktop uses the public gateway, public OIDC client and system proxy for renderer and runner",async t=>{
  const dir=fixture(t);
  assert.deepEqual(loadServerSettings(false,{},dir),expected);
  const settings=loadServerSettings(true,{},dir);
  assert.deepEqual(settings,expected);
  const resolved=[];
  const systemProxy=async url=>{resolved.push(url);return "PROXY 127.0.0.1:7890; DIRECT";};
  // Relay HTTP/API and OIDC requests use the system proxy resolved by Electron;
  // the runner uses the same resolver and inherits the matching environment.
  const targets=[settings.baseUrl+"/api/v1/workspace",settings.baseUrl+"/oauth2/authorize",settings.baseUrl];
  for(const target of targets)assert.equal(await resolveProxy(settings,target,systemProxy,async()=>true),"http://127.0.0.1:7890");
  assert.deepEqual(resolved,targets);
  const env=proxyEnvironment(await resolveProxy(settings,settings.baseUrl,systemProxy,async()=>true));
  assert.equal(env.HTTP_PROXY,"http://127.0.0.1:7890");
  assert.equal(env.HTTPS_PROXY,env.HTTP_PROXY);
  assert.equal(env.ALL_PROXY,env.HTTP_PROXY);
  assert.equal(env.NO_PROXY,"localhost,127.0.0.1,::1");
});
test("local config, per-field environment priority and signed resources are independent", t=>{
  const dir=fixture(t);
  const local={gateway_origin:"https://local.example.test:9443",oidc_client_id:"local",apple_bundle_id:"org.example.local"};
  assert.equal(loadBuildConfig(false,{},dir).apple_bundle_id,"com.paico.app");
  const file=join(dir,"skiff.local.json");
  writeFileSync(file,JSON.stringify({...local,gateway_origin:local.gateway_origin+"/",deploy_public_origin:"https://other.example"}));
  assert.deepEqual(loadBuildConfig(false,{},dir),local);
  const env={SKIFF_GATEWAY_URL:"https://env.example.test/",SKIFF_APPLE_BUNDLE_ID:"org.example.env"};
  const build=loadBuildConfig(false,env,dir);
  assert.deepEqual(build,{...local,gateway_origin:"https://env.example.test",apple_bundle_id:env.SKIFF_APPLE_BUNDLE_ID});
  assert.equal(loadServerSettings(false,{SKIFF_OIDC_CLIENT_ID:"env-client"},dir).clientId,"env-client");
  writeFileSync(join(dir,"skiff-build-config.json"),JSON.stringify(build));
  writeFileSync(file,"{");
  assert.throws(()=>loadServerSettings(false,{},dir),/JSON/);
  assert.deepEqual(loadBuildConfig(true,{SKIFF_OIDC_CLIENT_ID:"ignore"},dir),build);
  assert.deepEqual(loadServerSettings(true,{SKIFF_GATEWAY_URL:"https://ignore.example"},dir),
    {...expected,baseUrl:build.gateway_origin,clientId:local.oidc_client_id});
});
test("only unpackaged development can override the public gateway and OIDC client",t=>{
 const dir=fixture(t);
 const env={SKIFF_GATEWAY_URL:"http://127.0.0.1:28130",SKIFF_OIDC_CLIENT_ID:"test-client"};
 assert.deepEqual(loadServerSettings(true,env,dir),expected);
 assert.deepEqual(loadServerSettings(true,{SKIFF_GATEWAY_URL:"not-a-url",SKIFF_OIDC_CLIENT_ID:"!"},dir),expected);
 assert.deepEqual(loadServerSettings(false,env,dir),{...expected,baseUrl:env.SKIFF_GATEWAY_URL,clientId:env.SKIFF_OIDC_CLIENT_ID});
 assert.deepEqual(loadServerSettings(false,{SKIFF_GATEWAY_URL:env.SKIFF_GATEWAY_URL},dir),{...expected,baseUrl:env.SKIFF_GATEWAY_URL,clientId:"skiff-local-cli"});
 assert.equal(loadServerSettings(false,{SKIFF_GATEWAY_URL:"https://private.example:8443/"},dir).baseUrl,"https://private.example:8443");
 for(const baseUrl of ["http://example.com","https://example.com/path","https://user:pass@example.com"])
  assert.throws(()=>loadServerSettings(false,{SKIFF_GATEWAY_URL:baseUrl},dir));
});
test("system proxy selection, direct fallback, and loopback bypass",async()=>{
 const settings={baseUrl:defaultBaseUrl,clientId:"skiff-client",proxyMode:"system",proxyUrl:""};
 const url="https://example.com";
 const available=async()=>true, unavailable=async()=>false;
 const system=async()=>"PROXY 127.0.0.1:7890; SOCKS5 127.0.0.1:7891; DIRECT";
 assert.equal(await resolveProxy(settings,url,system,available),"http://127.0.0.1:7890");
 assert.equal(await resolveProxy(settings,url,system,async proxy=>proxy.startsWith("socks5:")),"socks5://127.0.0.1:7891");
 assert.equal(await resolveProxy(settings,url,system,unavailable),undefined);
 assert.equal(await resolveProxy(settings,url,async()=>"DIRECT",available),undefined);
 assert.equal(await resolveProxy(settings,url,async()=>{throw Error("no system proxy")},available),undefined);
 assert.equal(await resolveProxy(settings,"http://localhost:28130",system,available),undefined);
 assert.equal(await resolveProxy(settings,"http://127.0.0.1:28130",system,available),undefined);
 assert.equal(await resolveProxy(settings,"http://[::1]:28130",system,available),undefined);
 for (const privateUrl of ["https://gateway.local:8443", "https://192.168.1.2:8443"]) {
  assert.equal(await resolveProxy(settings,privateUrl,async()=>"DIRECT",available),undefined);
  assert.equal(await resolveProxy(settings,privateUrl,system,unavailable),undefined);
  assert.equal(await resolveProxy(settings,privateUrl,async()=>"QUIC 127.0.0.1:7897",available),undefined);
 }
 assert.equal(await resolveProxy({...settings,proxyMode:"direct"},url,system,available),undefined);
 assert.equal(await resolveProxy({...settings,proxyMode:"custom",proxyUrl:"socks5://127.0.0.1:7891/"},url,system,available),"socks5://127.0.0.1:7891/");
 assert.deepEqual(parseSystemProxy("SOCKS5 127.0.0.1:7891; DIRECT"),["socks5://127.0.0.1:7891"]);
 const env=proxyEnvironment("http://127.0.0.1:7890/");
 assert.equal(env.HTTP_PROXY,env.HTTPS_PROXY);assert.equal(env.NO_PROXY,"localhost,127.0.0.1,::1");assert.equal(proxyEnvironment().HTTPS_PROXY,"");
 assert.equal(proxyEnvironment("http://127.0.0.1:7890/",["lan.example"]).NO_PROXY,"localhost,127.0.0.1,::1,lan.example");
});

test("runner merges both bypass lists and keeps protocol-specific proxy settings",()=>{
 const env=proxyEnvironment(undefined,["gateway.example"],{HTTP_PROXY:"http://localhost:7001",all_proxy:"http://localhost:7002",
  NO_PROXY:"skip.example",no_proxy:"second.example",SKIFF_TOKEN:"fixture"});
 assert.equal(env.HTTP_PROXY,"http://localhost:7001");
 assert.equal(env.HTTPS_PROXY,"http://localhost:7002");
 assert.equal(env.NO_PROXY,"localhost,127.0.0.1,::1,gateway.example,skip.example,second.example");
 assert.equal(env.SKIFF_TOKEN,undefined);
});

test("Chromium proxyRules normalize URL paths and SOCKS aliases without changing Node proxy schemes", () => {
 const expectedSchemes = {
  http: "http", https: "https", socks: "socks5", socks4: "socks4", socks5: "socks5", socks5h: "socks5",
 };
 for (const [input, output] of Object.entries(expectedSchemes)) {
  const address = `${input}://127.0.0.1:7897`;
  for (const suffix of ["", "/"]) {
   assert.equal(toElectronProxyRules(address + suffix), `${output}://127.0.0.1:7897`);
   const settings = validateServerSettings({baseUrl:defaultBaseUrl, clientId:"skiff-client", proxyMode:"custom", proxyUrl:address + suffix});
   assert.equal(settings.proxyUrl, address);
  }
 }
 assert.equal(toElectronProxyRules("socks5h://[::1]:7897/"), "socks5://[::1]:7897");
 for (const invalid of ["ftp://localhost:7897", "http://localhost/path", "http://user:pass@localhost:7897/", "socks5://", "socks5://proxy,direct"])
  assert.throws(()=>toElectronProxyRules(invalid));
 assert.deepEqual(parseSystemProxy("PROXY 127.0.0.1:7897; SOCKS 127.0.0.1:7897"), ["http://127.0.0.1:7897", "socks5://127.0.0.1:7897"]);
 assert.deepEqual(parseSystemProxy("PROXY 127.0.0.1:7897/path; HTTPS proxy.example:443; DIRECT; SOCKS 127.0.0.1:7897"), ["https://proxy.example"]);
});

test("real local TCP proxy-port reachability and closed-port fallback",async()=>{
 const server=require("node:net").createServer(socket=>socket.end());
 await new Promise((resolve,reject)=>{server.once("error",reject);server.listen(0,"127.0.0.1",resolve);});
 const address="http://127.0.0.1:"+server.address().port;
 assert.equal(await proxyReachable(address),true);
 await new Promise(resolve=>server.close(resolve));
 assert.equal(await proxyReachable(address),false);
});
