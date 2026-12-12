// Isolated deterministic provider and quota callback for real Pi RPC tests.
// No real provider credentials, network-base data or user session is used.
import http from "node:http";
const png = "iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAFElEQVR4nGP4z8DAAMIM////ZwAAHu8E/KPItPcAAAAASUVORK5CYII=";
const dataURL = "data:image/png;base64," + png;
const fixtureText = "attachment-document-marker: 橙色按钮";
const limitedUser = "f".repeat(32);
const json = (res, status, value) => res.writeHead(status, {"Content-Type":"application/json"}).end(JSON.stringify(value));
let firstRequests=0, followupRequests=0, textOnlyRequests=0, quotaRefusals=0, retryRequests=0;
const server = http.createServer(async (req,res) => {
  if (req.method === "GET" && req.url === "/stats") return json(res,200,{firstRequests,followupRequests,textOnlyRequests,quotaRefusals,retryRequests});
  if (req.method !== "POST") return json(res,404,{});
  const chunks=[];
  for await(const chunk of req) chunks.push(chunk);
  const body=JSON.parse(Buffer.concat(chunks));
  if(req.url==="/internal/v1/cloud-storage/lease") return json(res,200,{lease:"fixture-lease"});
  if(req.url==="/internal/v1/cloud-storage/release") return res.writeHead(204).end();
  if(req.url==="/internal/v1/cloud-storage/check") {
    if(body.user_id===limitedUser && body.incoming_bytes>64*1024) {
      quotaRefusals++;
      return json(res,413,{code:"CLOUD_STORAGE_QUOTA_EXCEEDED",error:"fixture quota exceeded",used_bytes:0,quota_bytes:64*1024});
    }
    return json(res,200,{used_bytes:0,quota_bytes:5*1024*1024*1024});
  }
  if(req.url!=="/v1/chat/completions")return json(res,404,{});
  const users=(body.messages||[]).filter(m=>m.role==="user");
  const parts = m => typeof m.content==="string" ? [{type:"text",text:m.content}] : m.content||[];
  const userText = m => parts(m).filter(p=>p.type==="text").map(p=>p.text).join("\n");
  const hasImage = m => parts(m).some(p=>p.type==="image_url"&&p.image_url?.url===dataURL);
  const latest=users.at(-1), prompt=latest?userText(latest):"";
  let result="unexpected request";
  if(body.model==="fixture/fixture-text"){
    textOnlyRequests++;
    result="text-only provider must not receive an image request";
  }else if(prompt.includes("ATTACHMENT_RETRY")){
    retryRequests++;
    if(retryRequests===1)return json(res,400,{error:{message:"fixture model request failed",type:"invalid_request_error"}});
    result=hasImage(latest)&&users.filter(m=>userText(m).includes("ATTACHMENT_RETRY")).length===1?"retry-once-ok":"duplicate-retry-input";
  }else if(prompt.includes("ATTACHMENT_FIRST")){
    firstRequests++;
    result=hasImage(latest)&&prompt.includes(fixtureText)&&prompt.includes("note.txt")?"multimodal-first-ok":"multimodal-first-missing";
  }else if(prompt.includes("ATTACHMENT_FOLLOWUP")){
    followupRequests++;
    result=users.slice(0,-1).some(m=>hasImage(m)&&userText(m).includes(fixtureText))?"multimodal-followup-ok":"multimodal-followup-missing";
  }else if(prompt.includes("ATTACHMENT_LARGE")){
    const images=parts(latest).filter(p=>p.type==="image_url"&&p.image_url?.url?.startsWith("data:image/"));
    result=images.length===5?"multimodal-large-ok":"multimodal-large-missing";
  }else if(latest&&hasImage(latest)){
    result="multimodal-image-ok";
  }else if(prompt.includes("note.txt")&&prompt.includes(fixtureText)){
    result="attachment-document-ok";
  }
  const chunk=(delta,finish_reason=null)=>({id:"chatcmpl-attachment-fixture",object:"chat.completion.chunk",created:Math.floor(Date.now()/1000),model:body.model,choices:[{index:0,delta,finish_reason}]});
  res.writeHead(200,{"Content-Type":"text/event-stream","Cache-Control":"no-cache"});
  const send=value=>res.write("data: "+JSON.stringify(value)+"\n\n");
  send(chunk({role:"assistant"}));send(chunk({content:result}));send(chunk({},"stop"));
  res.end("data: [DONE]\n\n");
});
server.listen(19891,"0.0.0.0");
