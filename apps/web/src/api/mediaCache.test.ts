import {expect, it, vi} from "vitest";
import {MediaCache, type MediaScope} from "./mediaCache";
import type {MediaIndex} from "../media-store";
import {emptySession} from "./sessions";

const row={...emptySession("chat","pai"),revision:5};
const photo=(position:number):MediaScope=>({session:"chat",owner:"u",position,created:"2026-01-01"});
const blob=(size=4,type="image/png")=>new Blob([new Uint8Array(size)],{type});
const read=vi.fn(async()=>blob());

it("gates missing old images, still accepts explicit reloads and visible new images",async()=>{
 const c=new MediaCache(8);
 await c.bind("u",[row]);
 const load=(position:number,manual=false)=>c.load(photo(position),"a"+position,read,manual);
 await load(1);
 expect(c.bytes()).toBe(4);
 expect(await c.clear([row])).toBe(4);
 read.mockClear();
 expect(await load(4)).toBeUndefined();
 expect(read).not.toHaveBeenCalled();
 await load(4,true);
 await load(4);
 await load(6);
 expect(read).toHaveBeenCalledTimes(2);
 expect(c.bytes()).toBe(8);
 await c.clear([row]);
 expect(await c.load({...photo(1),position:undefined},"old",read)).toBeUndefined();
});
it("evicts by use and refuses reports, videos, scripts and oversized images",async()=>{
 const c=new MediaCache(8);
 await c.bind("u",[row]);
 const get=async(k:string)=>c.load(photo(1),k,read);
 await get("a");await get("b");await get("a");await get("c");read.mockClear();
 await get("a");expect(read).not.toHaveBeenCalled();
 await get("b");expect(read).toHaveBeenCalledOnce();
 await c.clear([row]);
 for(const b of [blob(1,"application/pdf"),blob(1,"video/mp4"),blob(1,"application/javascript"),blob(2097153)])
   await c.load(photo(6),"file",async()=>b);
 expect(c.bytes()).toBe(0);
 await c.load(photo(6),"html",async()=>blob(5,"text/html"));
 expect(c.bytes()).toBe(5);
});
it("rejects late completions after clear, switch, logout, revocation and synced deletions",async()=>{
 for(const action of ["clear","logout","switch","delete","history","revoke"]){
   const c=new MediaCache();
   await c.bind("u",[row]);
   await c.load(photo(2),"a",read);
   let finish!:(b:Blob)=>void;
   const flight=new Promise<Blob>(ok=>{finish=ok;});
   const pending=c.load(photo(1),"late",()=>flight);
   await Promise.resolve();
   if(action==="clear")await c.clear([row]);
   else if(action==="logout")c.reset();
   else if(action==="switch")await c.bind("other",[row]);
   else if(action==="delete")await c.bind("u",[]);
   else if(action==="history")await c.bind("u",[{...row,history_cleared_through:4}]);
   else await expect(c.load(photo(3),"blocked",async()=>{throw Error("ACCESS_REVOKED")})).rejects.toThrow();
   finish(blob());
   await expect(pending).rejects.toMatchObject({name:"AbortError"});
   expect(c.bytes()).toBe(0);
 }
});

it("drops in-flight reads when permission is lost or the exact file is retired",async()=>{
 for(const retired of [false,true]){
   const c=new MediaCache();
   await c.bind("u",[row],"",new Set(["pc"]));
   let finish!:(b:Blob)=>void;
   const flight=new Promise<Blob>(ok=>{finish=ok;});
   const pending=c.load(photo(1),"a/img",()=>flight,false,"pc");
   await Promise.resolve();
   const next={...row,messages:[{message_id:"m",role:"user" as const,content:"",created_at:"",status:"sent",
     attachments:[{id:"img",filename:"photo.png",mime_type:"image/png",size_bytes:4,kind:"image" as const,cleared:retired}]}]};
   await c.bind("u",[next],"",new Set(retired?["pc"]:[]));
   finish(blob());
   await expect(pending).rejects.toMatchObject({name:"AbortError"});
   expect(c.bytes()).toBe(0);
 }
});

it("keeps late updates from undoing a clear when two snapshots arrive together",async()=>{
 const c=new MediaCache();
 await c.bind("u",[row]);
 let finish!:(b:Blob)=>void;
 const flight=new Promise<Blob>(ok=>{finish=ok;});
 const pending=c.load(photo(1),"a/late",()=>flight);
 await Promise.resolve();
 const next={...row,history_cleared_through:6};
 await Promise.all([c.bind("u",[next]),c.bind("u",[{...next,revision:7}])]);
 finish(blob());
 await expect(pending).rejects.toMatchObject({name:"AbortError"});
 expect(c.bytes()).toBe(0);
});

it("prunes persisted copies and cutoffs when history is cleared, deleted or recreated during open",async()=>{
 for(const rows of [[],[{...row,history_cleared_through:7}],[{...row,created_at:"other"}]]){
   const generation={created:row.created_at};
   const index:MediaIndex={time:1,positions:[["chat",{position:5,...generation}]],
     copies:[{key:"file",session:"chat",type:"image/png",size:4,...generation}]};
   const save=vi.fn(),open=vi.fn(async()=>({id:"one",index}));
   save.mockResolvedValue(undefined);
   const c=new MediaCache(8,{open,save,read:vi.fn(),forget:vi.fn()});
   await Promise.all([c.bind("u",[row]),c.bind("u",rows)]);
   expect(save).toHaveBeenCalledWith("one",{time:0,copies:[],positions:[]},undefined);
   expect(c.bytes()).toBe(0);
   expect(c.manual(photo(1),"old")).toBe(false);
 }
});

it("retains other computers' files when an exact version has been cleared",async()=>{
 const c=new MediaCache();
 const at=photo(1);
 await c.bind("u",[row],"",new Set(["A","B"]));
 for(const key of ["v/doc/1","v/doc/2"])await c.load(at,key,async()=>blob(3,"text/html"),true);
 const version={name:"doc.html",mime_type:"text/html",size_bytes:3};
 await c.bind("u",[{...row,messages:[{message_id:"doc",role:"assistant",content:"",created_at:"",resource_card:{
   id:"doc",schema:1,rev:2,kind:"artifact",title:"示例",status:"cleared",
   versions:[{...version,version:1},{...version,version:2,status:"cleared"}]}}]}],"",new Set(["A","B"]));
 expect(c.has(at,"v/doc/1")).toBe(true);
 expect(c.has(at,"v/doc/2")).toBe(false);
 await c.bind("u",[row],"",new Set(["B"]));
 expect(c.bytes()).toBe(0);
});
