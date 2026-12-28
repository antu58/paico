import { fields } from "./extension.mjs";
import { publicFetch, publicURL } from "./network.mjs";

process.on("disconnect",()=>process.exit());
globalThis.fetch=process.argv[2]==="--tenant"?(url,init)=>publicFetch(url,init,null):publicFetch;
const {default:install}=await import("pi-web-access/dist/index.js");
const tools=new Map(),credentials=new Set();
install({
  on(){},registerShortcut(){},registerCommand(){},appendEntry(){},
  registerTool(tool){if(Object.hasOwn(fields,tool.name))tools.set(tool.name,tool)}
});
process.send({id:0,result:Object.entries(fields).map(([name,keys])=>{
  const {label,description,parameters}=tools.get(name);
  const properties=Object.fromEntries(keys.map(k=>[k,parameters.properties[k]]));
  return {name,label,description:name==="fetch_content"?"Read public web pages and PDFs.":description,
    parameters:{...parameters,properties,additionalProperties:false}};
})});

process.on("message",async({id,name,args,access,model})=>{
  try{
    if(name==="fetch_content"){
      const urls=args.urls??[args.url];
      if(!Array.isArray(urls)||!urls.length||urls.length>8)throw new Error();
      args={urls:urls.map(u=>publicURL(u).href)};
    }
    const ctx={hasUI:false};
    if(access){
      credentials.add(access);
      ctx.model={id:model,provider:"openai-codex"};
      ctx.modelRegistry={getAll:()=>[ctx.model],getApiKeyAndHeaders:()=>({ok:true,apiKey:access})};
    }
    const result=await tools.get(name).execute(String(id),args,AbortSignal.timeout(90000),undefined,ctx);
    if(result.isError)throw new Error();
    const content=result.content.filter(c=>c.type==="text").map(({type,text})=>({
      type,text:text.replaceAll(process.env.HOME,"[private]").replace(/^PDF extracted and saved to: .*\n+/,"")
    }));
    for(const value of credentials)if(content.some(c=>c.text.includes(value)))throw new Error();
    process.send({id,result:{content}});
  }catch{
    process.send({id,result:{isError:true,content:[{type:"text",text:"Web request blocked or unavailable"}]}});
  }
});
