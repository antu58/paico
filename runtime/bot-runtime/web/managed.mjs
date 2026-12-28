// One invocation, one private cache. Never read the user's Pi profile.
import {mkdir,mkdtemp,rm,writeFile} from "node:fs/promises";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {json} from "node:stream/consumers";
import "./device.mjs";
import web,{fakeIPRange,webConfig} from "./extension.mjs";
import catalog from "../actions/catalog.json" with {type:"json"};

const {tool,args}=await json(process.stdin);
const home=await mkdtemp(join(tmpdir(),"paico-web-"));
let stop,code="runtime";
try{
  if(process.versions.node.split(".")[0]!=="24")throw Error();
  process.env.HOME=home;
  const dir=join(home,"agent","web");
  await mkdir(join(dir,"cache"),{recursive:true,mode:0o700});
  const tenant=process.argv[2]==="--tenant";
  webConfig.ssrf={trustEnvProxy:true,allowRanges:tenant?[]:[fakeIPRange]};
  await writeFile(join(dir,"web-search.json"),JSON.stringify(webConfig));
  const tools=new Map();
  await web({registerTool:t=>tools.set(t.name,t),on:(_,fn)=>{stop=fn}},tenant?"--tenant":"--local");
  if(!tools.has("web_search")||!tools.has("fetch_content"))throw Error();
  if(!tool)process.stdout.write('{"ok":true}');
  else{
    code="arguments";
    if(tool!=="web_search"&&tool!=="fetch_content")throw Error();
    const {required:[key],properties}=catalog[tool];
    if(!args||Object.keys(args).length!==1||typeof args[key]!=="string"||!args[key].trim()||args[key].length>properties[key].maxLength)throw Error();
    code="runtime";
    const result=await tools.get(tool).execute("web",args,AbortSignal.timeout(90000),null,{});
    code=result.code;
    if(result.isError)throw Error();
    // This cache is discarded on exit, so never advertise its retrieval handle.
    const body=result.content.map(c=>c.text).join("\n").replace(/\n---\nFull (?:search results are|content is) stored as responseId [^\n]+$/,"");
    let resultText=body.slice(0,24000);
    while(Buffer.byteLength(JSON.stringify(resultText))>60000)resultText=resultText.slice(0,resultText.length/2);
    process.stdout.write(JSON.stringify({ok:true,code,result:resultText}));
  }
}catch{
  process.stdout.write(JSON.stringify({ok:false,code}));
}finally{
  stop?.();
  await rm(home,{recursive:true,force:true});
}
