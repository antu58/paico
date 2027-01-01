const {EventEmitter}=require("node:events");
const test=require("node:test");
const assert=require("node:assert/strict");
const {watchPortraitVisibility}=require("../dist/portrait-visibility");

function fixture(mac=true,idle="idle"){
  const power=Object.assign(new EventEmitter(),{getSystemIdleState:()=>idle});
  const notices=new Map(),sent=[];
  const workspace=mac?{
    subscribeWorkspaceNotification:(event,fn)=>{notices.set(event,fn);return event;},
    unsubscribeWorkspaceNotification:event=>notices.delete(event),
  }:undefined;
  const page={
    ipc:new EventEmitter(),mainFrame:{},isDestroyed:()=>false,getURL:()=>"http://localhost/chat",
    send:(channel,value)=>{assert.equal(channel,"skiff:portrait-visibility");sent.push(value);},
  };
  const win=Object.assign(new EventEmitter(),{webContents:page,isVisible:()=>true,isMinimized:()=>false});
  watchPortraitVisibility(win,"http://localhost",power,workspace);
  const read=()=>sent.at(-1);
  const check=(source,event,expected)=>{
    source.emit(event);
    assert.equal(read(),expected,event);
  };
  const subscribe=()=>page.ipc.emit("skiff:portrait-visibility",{senderFrame:page.mainFrame});
  const snapshot=expected=>{
    const before=sent.length;
    subscribe();
    assert.deepEqual(sent.slice(before),[expected]);
  };
  return {win,page,power,notices,read,check,sent,snapshot,subscribe};
}

test("Mac needs actual exposure, not just isVisible or a restore while the display sleeps",()=>{
  const {win,check,sent,snapshot}=fixture();
  // The initial lock event can predate process startup. AppKit emits no show
  // or hide while the window remains occluded, even across hide/showInactive.
  snapshot(false);
  check(win,"minimize",false);
  check(win,"restore",false);
  check(win,"close",false);
  snapshot(false);
  assert(!sent.includes(true));
  check(win,"show",true);
  check(win,"blur",true);
  // Recheck a real minimize on reload, even if an event was missed.
  win.isMinimized=()=>true;
  snapshot(false);
  win.isMinimized=()=>false;
  check(win,"hide",false);
  check(win,"show",true);
  check(win,"close",false);
  check(win,"show",true);
  check(win,"minimize",false);
  check(win,"show",false);
  check(win,"restore",true);
});

test("power, display sleep, occlusion and navigation are independent; close releases subscriptions",()=>{
  const {win,page,power,notices,read,check,sent,snapshot,subscribe}=fixture();
  win.emit("show");
  sent.length=0;
  page.ipc.emit("skiff:portrait-visibility",{senderFrame:{}});
  assert.deepEqual(sent,[]);
  snapshot(true);
  check(power,"lock-screen",false);
  check(power,"suspend",false);
  check(power,"unlock-screen",false);
  check(power,"resume",true);
  notices.get("NSWorkspaceScreensDidSleepNotification")();
  assert.equal(read(),false);
  check(power,"lock-screen",false);
  notices.get("NSWorkspaceScreensDidWakeNotification")();
  assert.equal(read(),false);
  check(win,"hide",false);
  check(power,"unlock-screen",false);
  check(win,"show",true);
  page.getURL=()=>"https://other.invalid/";
  sent.length=0;
  win.emit("hide");
  subscribe();
  assert.deepEqual(sent,[]);
  win.emit("closed");
  assert.equal(page.ipc.listenerCount("skiff:portrait-visibility"),0);
  assert.equal(notices.size,0);
  assert.equal(power.eventNames().length,0);
});

test("Windows starts locked, then supports minimize and restore without focus",()=>{
  const {win,power,snapshot,check}=fixture(false,"locked");
  check(win,"show",false);
  snapshot(false);
  check(power,"unlock-screen",true);
  check(win,"minimize",false);
  check(win,"restore",true);
  check(win,"hide",false);
  check(win,"show",true);
  check(win,"blur",true);
  win.isVisible=()=>false;
  snapshot(false);
  win.isVisible=()=>true;
  check(win,"show",true);
  check(power,"suspend",false);
  check(power,"lock-screen",false);
  check(power,"resume",false);
  check(power,"unlock-screen",true);
});

test("preload replays the latest native snapshot to late mounts and drops duplicate transitions",()=>{
  const {win,page,power}=fixture();
  const ipcRenderer=new EventEmitter();
  ipcRenderer.send=channel=>page.ipc.emit(channel,{senderFrame:page.mainFrame});
  page.send=(channel,value)=>ipcRenderer.emit(channel,{},value);
  let bridge;
  const contextBridge={exposeInMainWorld:(_,api)=>{bridge=api;}};
  require("node:vm").runInNewContext(require("node:fs").readFileSync(require.resolve("../dist/preload"),"utf8"),{
    exports:{},process:{argv:[]},require:name=>{
      assert.equal(name,"electron");
      return {contextBridge,ipcRenderer};
    },
  });
  const seen=[];
  assert.equal(ipcRenderer.listenerCount("skiff:portrait-visibility"),0);
  const off=bridge.onPortraitVisibility(value=>seen.push(value));
  win.emit("show");
  win.emit("show");
  assert.deepEqual(seen,[false,true]);
  off();
  assert.equal(ipcRenderer.listenerCount("skiff:portrait-visibility"),0);
  power.emit("lock-screen");
  assert.deepEqual(seen,[false,true]);
  const next=[];
  bridge.onPortraitVisibility(value=>next.push(value));
  power.emit("unlock-screen");
  win.emit("close");
  assert.deepEqual(next,[false,true,false]);
});
