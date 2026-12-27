import {build} from "esbuild";
import {copyFile,mkdir} from "node:fs/promises";
import {join} from "node:path";

const dir=process.argv[2];
await mkdir(dir,{recursive:true});
for(const file of ["managed.mjs","device.mjs","extension.mjs"])
  await copyFile(join("web",file),join(dir,file));
await copyFile("node_modules/pi-web-access/LICENSE",join(dir,"LICENSE"));
// No second Pi CLI. Eager registration needs neither interactive session
// hooks nor a model provider. Fail closed if the plugin tries to use them.
await build({
  entryPoints:["web/worker.mjs"],outfile:join(dir,"worker.mjs"),bundle:true,format:"esm",platform:"node",target:"node24",
  banner:{js:'import {createRequire as _cr} from "node:module";const require=_cr(import.meta.url);'},
  external:["@earendil-works/pi-ai"],
  plugins:[{name:"no-session",setup(b){
    b.onResolve({filter:/^@earendil-works\/pi-coding-agent$/},()=>({path:"disabled",namespace:"session"}));
    b.onLoad({filter:/.*/,namespace:"session"},()=>({contents:"export function buildSessionContext(){throw Error()} export function getAgentDir(){throw Error()}"}));
  }}]
});
