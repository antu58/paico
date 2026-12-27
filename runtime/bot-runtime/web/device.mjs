// Pi release binaries may use a different JS runtime. Only the paired
// Node 24 process loads the plugin, without the device's keys or home.
import {execFile} from "node:child_process";
import {readFileSync} from "node:fs";
import {fileURLToPath} from "node:url";
import {proxyEnv} from "./extension.mjs";

const catalog=JSON.parse(readFileSync(new URL("../actions/catalog.json",import.meta.url),"utf8"));
const entry=fileURLToPath(new URL("./managed.mjs",import.meta.url));

export default function device(pi){
  for(const name of ["web_search","fetch_content"]){
    const {label,description,properties,required}=catalog[name];
    pi.registerTool({name,label,description,parameters:{type:"object",properties,required,additionalProperties:false},
      async execute(_,args,signal){
        const reply=await new Promise((resolve,reject)=>{
          const child=execFile(process.env.PAICO_WEB_NODE,[entry],{signal,timeout:100000,env:proxyEnv(process.env),windowsHide:true},
            (err,out)=>err?reject(err):resolve(out));
          child.stdin.on("error",reject);
          child.stdin.end(JSON.stringify({tool:name,args}));
        });
        const {ok,result}=JSON.parse(reply);
        if(!ok)throw Error("Web request blocked or unavailable");
        return {content:[{type:"text",text:result}]};
      }
    });
  }
}
