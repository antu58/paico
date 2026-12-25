// Discovery only: exercise the real Pi client's wire format without a tool executor.
import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import catalog from "./actions/catalog.json" with {type:"json"};
import { botKernel } from "./bot-context.mjs";

export async function discovery(t,mcpToolNames){
  const mcpToken=crypto.randomUUID();
  const tools=mcpToolNames.map(name=>{
    const {description,properties,required}=catalog[name];
    return {name,description,inputSchema:{type:"object",properties,required,additionalProperties:false}};
  });
  const ready=Promise.withResolvers();
  const server=createServer(async(req,res)=>{
    if(req.method!=="POST"||req.headers.authorization!=="Bearer "+mcpToken)return res.writeHead(403).end();
    let body="";for await(const chunk of req)body+=chunk;
    const {id,method,params}=JSON.parse(body);
    if(id===undefined)return res.writeHead(202).end();
    let result;
    if(method==="initialize")result={protocolVersion:params.protocolVersion,capabilities:{tools:{}},serverInfo:{name:"fixture",version:"1"}};
    else if(method==="tools/list"){result={tools};ready.resolve()}
    else return res.writeHead(405).end();
    res.writeHead(200,{"Content-Type":"application/json"}).end(JSON.stringify({jsonrpc:"2.0",id,result}));
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");
  t.after(()=>{server.closeAllConnections();server.close()});
  const rpc=JSON.stringify({jsonrpc:"2.0",id:1,result:{tools}});
  assert.ok(Buffer.byteLength(botKernel())<=190);
  assert.ok(Buffer.byteLength(rpc)<=2400);
  assert.ok(Buffer.byteLength(botKernel()+rpc)/3.75<=825);
  return {webAllowed:true,mcpToken,mcpToolNames,mcpURL:"http://127.0.0.1:"+server.address().port,mcpReady:()=>ready.promise,timeout:12000};
}
