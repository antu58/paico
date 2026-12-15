import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createNodeCapabilitiesApi, p2pFailure, stunUrls, type Transfer } from "./nodeCapabilities";
import type { WorkspaceEvent } from "./notifications";

const fetcher = vi.hoisted(()=>vi.fn());
vi.mock("./auth",()=>({authorizedFetch:fetcher}));

class MockPeer {
  static instance:MockPeer;
  connectionState="disconnected"; // Safari transiently disconnects during ICE gathering.
  iceConnectionState="disconnected";
  remoteDescription:unknown;
  onicecandidate?: (event:unknown)=>void;
  onconnectionstatechange?:()=>void;
  oniceconnectionstatechange?:()=>void;
  ended=false;
  channel={readyState:"connecting",bufferedAmount:0,binaryType:"",bufferedAmountLowThreshold:0,onopen:()=>{},onclose:()=>{},send:(value:string|ArrayBuffer)=>{if(typeof value==="string"&&JSON.parse(value).type==="end")this.ended=true;},close:()=>{}};
  added:RTCIceCandidateInit[]=[];
  constructor(readonly config:RTCConfiguration){MockPeer.instance=this;}
  createDataChannel(){return this.channel;}
  async createOffer(){return {type:"offer",sdp:"fixture offer"};}
  async setLocalDescription(){
    for(const candidate of [{candidate:"",type:"host"},{candidate:"relay",type:"relay"},{candidate:"local",type:"host",sdpMid:"0",sdpMLineIndex:0,usernameFragment:null}])this.onicecandidate?.({candidate});
  }
  async setRemoteDescription(value:unknown){this.remoteDescription=value;}
  async addIceCandidate(value:RTCIceCandidateInit){
    this.added.push(value);
    if(value.candidate==="bad")throw Error("WebKit candidate format");
    if(value.candidate==="good"){this.channel.readyState="open";this.channel.onopen();}
  }
  close(){}
}

const file = {name:"sample.bin",size:100_000,slice(start=0,end=100_000){return {arrayBuffer:async()=>new ArrayBuffer(Math.min(100_000,end)-start)};}} as File;
const record:Transfer={id:"transfer-1",source_node_id:null,target_node_id:"target",file_name:file.name,file_size:file.size,sha256:"fixture",status:"connecting",saved_path:"",error_message:"",created_at:"2026-12-07T00:00:00Z"};
let polls:number[],posts:unknown[],failures:unknown[];
function setup(answerAfter=3,ice_servers?:RTCIceServer[]){
  fetcher.mockImplementation(async (path:string,init:RequestInit)=>{
    if(path==="/api/v1/transfers")return Response.json({...record,ice_servers});
    if(path.endsWith("/fail")){failures.push(JSON.parse(String(init.body)));return Response.json({...record,status:"failed",error_message:p2pFailure});}
    if(path.endsWith("/signals")){posts.push(JSON.parse(String(init.body)));return new Response(null,{status:204});}
    if(path.includes("/signals?")){
      polls.push(Date.now());
      if(polls.length!==answerAfter)return Response.json([]);
      return Response.json([
        {seq:1,signal:{type:"ice_candidate",candidate:{candidate:"",usernameFragment:null}}},
        {seq:2,signal:{type:"ice_candidate",candidate:{candidate:"bad",sdpMid:"0",sdpMLineIndex:0,usernameFragment:null}}},
        {seq:3,signal:{type:"answer",sdp:"fixture answer"}},
        {seq:4,signal:{type:"ice_candidate",candidate:{candidate:"good",sdpMid:"0",sdpMLineIndex:0,usernameFragment:null}}},
      ]);
    }
    if(path.endsWith(record.id)) return Response.json(MockPeer.instance?.ended?{...record,status:"completed",saved_path:"/tmp/sample.bin"}:record);
    throw Error("Unexpected request "+path);
  });
  return createNodeCapabilitiesApi("remote","");
}
beforeEach(()=>{vi.useFakeTimers();vi.setSystemTime(0);vi.stubGlobal("RTCPeerConnection",MockPeer);polls=[];posts=[];failures=[];fetcher.mockReset();});
afterEach(()=>{vi.useRealTimers();vi.unstubAllGlobals();});

describe("direct file transfer",()=>{
  it("uses authenticated TURN and STUN from the active record, including host-only []",async()=>{
    for(const supplied of [[{urls:["stun:example.com"]},{urls:["turns:turn.example.com:5349?transport=tcp","turn:turn.example.com:3478?transport=udp"],username:"user",credential:"fixture"}],[]]){
      polls=[];
      const api=setup(1,supplied);
      const done=api.send(file,"target",undefined,new AbortController().signal,()=>{});
      await vi.advanceTimersByTimeAsync(1);
      await done;
      expect(MockPeer.instance.config).toEqual({iceServers:supplied,iceTransportPolicy:"all"});
    }
  });
  it("polls signaling every 300ms without SSE, tolerates Safari ICE candidates and reports each chunk",async()=>{
    expect(stunUrls()).toEqual(["stun:stun.miwifi.com:3478","stun:stun.cloudflare.com:3478"]);
    const api=setup(),progress:(string|number)[][]=[];
    const done=api.send(file,"target",undefined,new AbortController().signal,(r,bytes)=>progress.push([r.status,bytes??-1]));
    await vi.advanceTimersByTimeAsync(299);
    expect(polls).toEqual([0,0]);
    await vi.advanceTimersByTimeAsync(1);
    expect((await done).status).toBe("completed");
    expect(polls).toEqual([0,0,300]);
    expect(MockPeer.instance.config.iceServers).toEqual(stunUrls().map(url=>({urls:url})));
    expect(posts).toEqual([{type:"offer",sdp:"fixture offer"},{type:"ice_candidate",candidate:{candidate:"relay"}},{type:"ice_candidate",candidate:{candidate:"local",sdpMid:"0",sdpMLineIndex:0}}]);
    expect(MockPeer.instance.added).toEqual([{candidate:"bad",sdpMid:"0",sdpMLineIndex:0},{candidate:"good",sdpMid:"0",sdpMLineIndex:0}]);
    expect(progress).toEqual([["connecting",0],["transferring",0],["transferring",65536],["transferring",100000],["completed",100000]]);
    expect(failures).toEqual([]);
    expect(api.latestSentFor("target")?.status).toBe("completed");
  });
  it("wakes immediately on SSE before the fallback timer",async()=>{
    const api=setup();const done=api.send(file,"target",undefined,new AbortController().signal,()=>{});
    await vi.advanceTimersByTimeAsync(50);
    api.onEvent({type:"transfer.signal",resource_id:record.id,payload:{}} as WorkspaceEvent);
    await vi.advanceTimersByTimeAsync(0);
    expect(await done).toMatchObject({status:"completed"});expect(polls).toEqual([0,0,50]);
  });
  it("reports genuine timeouts after 25s with the failure reason and clears active progress",async()=>{
    const api=setup(Infinity);const update=vi.fn();
    const done=api.send(file,"target",undefined,new AbortController().signal,update).catch(e=>e);
    await vi.advanceTimersByTimeAsync(24_999);expect(failures).toEqual([]);
    await vi.advanceTimersByTimeAsync(1);expect(await done).toMatchObject({message:p2pFailure});
    expect(failures).toEqual([{reason:p2pFailure,canceled:false}]);
    expect(update).toHaveBeenLastCalledWith(expect.objectContaining({status:"failed",error_message:p2pFailure}),undefined);
    expect(api.activeFor("target")).toEqual([]);
    expect(api.latestSentFor("target")).toMatchObject({status:"failed",error_message:p2pFailure});
    api.dismissLatestSent("target");expect(api.latestSentFor("target")).toBeUndefined();
  });
  it("cancels without a failure state or red error",async()=>{
    const api=setup(Infinity),abort=new AbortController(),update=vi.fn();
    const done=api.send(file,"target",undefined,abort.signal,update).catch(e=>e);
    await vi.advanceTimersByTimeAsync(50);abort.abort();await vi.advanceTimersByTimeAsync(0);
    expect(await done).toMatchObject({canceled:true});expect(failures).toEqual([{canceled:true}]);
    expect(update.mock.calls.map(call=>call[0].status)).toEqual(["connecting"]);expect(api.activeFor("target")).toEqual([]);
  });
});
