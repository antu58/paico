const {test}=require("node:test");
const assert=require("node:assert/strict");
const {join}=require("node:path");
const {writeFileSync,readFileSync,symlinkSync,readdirSync,mkdirSync}=require("node:fs");
const {resolveDesktopTestUserData}=require("./auth-session-harness.cjs");
const {MediaStore}=require("../dist/media-store");

const copy={key:"../../outside",session:"chat",size:4,type:"image/png"};
const index={copies:[copy],positions:[["chat",{position:7}]],time:1};
const bytes=new Uint8Array([1,2,3,4]);

test("media copies and cutoffs belong to one verified account and gateway; stale writes cannot resurrect them",()=>{
  const {userData,cleanup}=resolveDesktopTestUserData();
  try {
    const store=new MediaStore(userData);
    const neighbor=join(userData,"outside");
    writeFileSync(neighbor,"keep");
    for(const [gateway,user] of [["B","u"],["A","other"]]){
      const {id}=store.open("A","u");
      store.save(id,index,bytes);
      const next=new MediaStore(userData);
      const restored=next.open("A","u");
      assert.deepEqual(restored.index,index);
      assert.deepEqual([...next.read(restored.id,copy.key)], [...bytes]);
      assert.deepEqual(next.open(gateway,user).index.copies,[]);
      assert.throws(()=>next.save(restored.id,index,bytes));
      const again=next.open("A","u");
      assert.deepEqual(again.index.positions,[]);
      assert.equal(next.read(again.id,copy.key),null);
      next.save(again.id,index,bytes);
      next.forget();
      assert.throws(()=>next.save(again.id,index,bytes));
      assert.deepEqual(readdirSync(join(userData,"media-cache")),[]);
    }
    assert.equal(readFileSync(neighbor,"utf8"),"keep");
  } finally {cleanup();}
});

test("the bridge rejects unverified owners, gateway changes and pending opens after logout",async()=>{
  const {userData,cleanup}=resolveDesktopTestUserData();
  try {
    const ipc={};
    new MediaStore(userData).install((channel,fn)=>ipc[channel]=fn,async()=>({server:"A",owner:"u"}));
    await assert.rejects(ipc["skiff:media-open"]("B","u"));
    await assert.rejects(ipc["skiff:media-open"]("A","other"));
    const pending=ipc["skiff:media-open"]("A","u");
    ipc["skiff:media-forget"]();
    await assert.rejects(pending);
  } finally {cleanup();}
});

test("media storage rejects oversized entries, active content, excess count and symlinked cache roots",()=>{
  const {userData,cleanup}=resolveDesktopTestUserData();
  try {
    const store=new MediaStore(userData);
    const {id}=store.open("A","u");
    for(const [type,size] of [["text/html",1048577],["image/png",2097153],["image/svg+xml",4],["application/pdf",4],["image/png",0]]){
      assert.throws(()=>store.save(id,{...index,copies:[{...copy,type,size}]},new Uint8Array(size)));
    }
    for(const [count,size] of [[257,4],[33,2097152]]){
      const copies=Array.from({length:count},(_,i)=>({...copy,key:String(i),size}));
      assert.throws(()=>store.save(id,{...index,copies},new Uint8Array(size)));
    }
    const target=join(userData,"project");
    mkdirSync(target);
    const other=join(userData,"profile");
    mkdirSync(other);
    writeFileSync(join(target,"index.json"),"keep");
    symlinkSync(target,join(other,"media-cache"),"junction");
    const linked=new MediaStore(other);
    assert.throws(()=>linked.open("A","u"));
    assert.throws(()=>linked.forget());
    assert.equal(readFileSync(join(target,"index.json"),"utf8"),"keep");
  } finally {cleanup();}
});
