// Deterministic OpenAI-compatible model fixture for local integration tests.
import http from "node:http";
const server=http.createServer(async(req,res)=>{
  if(req.method!=="POST"||req.url!=="/v1/chat/completions"){res.writeHead(404).end();return}
  const chunks=[];for await(const chunk of req)chunks.push(chunk);
  const body=JSON.parse(Buffer.concat(chunks));
  const messages=body.messages||[];
  const last=messages.at(-1);
  const lastUser=[...messages].reverse().find(m=>m.role==="user");
  const content=x=>typeof x==="string"?x:(x||[]).map(p=>p.text||"").join("");
  const prompt=content(lastUser?.content);
  const chunk=(delta,finish_reason=null)=>({id:"chatcmpl-skiff-fixture",object:"chat.completion.chunk",created:Math.floor(Date.now()/1000),model:body.model,choices:[{index:0,delta,finish_reason}]});
  res.writeHead(200,{"Content-Type":"text/event-stream","Cache-Control":"no-cache"});
  const send=value=>res.write("data: "+JSON.stringify(value)+"\n\n");
  send(chunk({role:"assistant"}));
  if(last?.role==="tool") {
    send(chunk({content:content(last.content)}));send(chunk({},"stop"));
  } else if(prompt.includes("SKIFF_TEST_WORKER_WRITE") && body.tools?.some(t=>t.function?.name==="write")) {
    send(chunk({tool_calls:[{index:0,id:"write_proof",type:"function",function:{name:"write",arguments:JSON.stringify({path:"proof.txt",content:"Worker proof from Pi"})}}]}));
    send(chunk({},"tool_calls"));
  } else if(prompt.startsWith("SKIFF_TEST_TOOL ")&&body.tools?.length) {
    const tool=JSON.parse(prompt.slice("SKIFF_TEST_TOOL ".length));
    const match=body.tools.find(x=>x.function?.name===tool.name||x.function?.name==="mcp__skiff__"+tool.name);
    if(!match){
      send(chunk({content:"tool missing: "+tool.name}));send(chunk({},"stop"));
    }else{
      send(chunk({tool_calls:[{index:0,id:"call_"+Date.now(),type:"function",function:{name:match.function.name,arguments:JSON.stringify(tool.args||{})}}]}));
      send(chunk({},"tool_calls"));
    }
  }else{
    send(chunk({content:"fixture worker completed"}));send(chunk({},"stop"));
  }
  res.end("data: [DONE]\n\n");
});
server.listen(19891,"127.0.0.1",()=>console.log("READY "+process.pid));
