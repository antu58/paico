// Persistent synthetic login for the chat audit. Use the shipped preload and media
// handlers, without signing a build or touching the person's desktop profile.
const {app,BrowserWindow,ipcMain}=require("electron");
const {join}=require("node:path");
const {assertIsolatedDesktopUserData}=require("./auth-session-harness.cjs");
const {MediaStore}=require("../dist/media-store");
const root=assertIsolatedDesktopUserData(app.commandLine.getSwitchValue("user-data-dir"));
const gateway=process.env.SKIFF_GATEWAY_URL;
const origin=new URL(process.env.SKIFF_WEB_URL).origin;
app.setPath("userData",root);
app.setPath("sessionData",root);
app.whenReady().then(()=>{
  const win=new BrowserWindow({width:1240,height:896,webPreferences:{preload:join(__dirname,"../dist/preload.js")}});
  const auth={token:"synthetic",refreshToken:"fixture",loginId:"fixture",email:"tester@example.test",expiresAt:Date.now()+900000};
  const runner={configured:true,running:true,node_id:"desk-1"};
  const handle=(channel,fn)=>ipcMain.handle(channel,(event,...args)=>{
    if(event.senderFrame!==win.webContents.mainFrame || new URL(event.senderFrame.url).origin!==origin)throw Error("Unexpected page");
    return fn(...args);
  });
  const media=new MediaStore(root);
  media.install(handle,async()=>({server:gateway,owner:"a".repeat(32)}));
  handle("skiff:server-settings",()=>({baseUrl:gateway,clientId:"test"}));
  handle("skiff:auth-session",()=>auth);
  handle("skiff:auth-state",()=>({status:"authenticated",session:auth}));
  handle("skiff:auth-clear",()=>{win.webContents.send("skiff:auth-state-changed",{status:"signed_out",session:null});});
  for(const op of ["status","configure","start"])handle("skiff:runner-"+op,()=>runner);
  handle("skiff:runner-stop",()=>({running:false}));
  handle("skiff:session-files",()=>({size_bytes:0}));
  handle("skiff:toolbox-status",()=>[]);
  handle("skiff:view-idle",()=>0);
  for(const op of ["avatar-cache-read","avatar-cache-write","user-avatar-cache-read","user-avatar-cache-write",
    "health-consent","claim-setup-hint","set-titlebar-theme","set-theme-preference"])handle("skiff:"+op,()=>false);
  win.loadURL("about:blank");
});
