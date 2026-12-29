// Isolated shell for the production renderer. Never load the signed-in app, native runner or keychain.
const {app, BrowserWindow, ipcMain} = require("electron");
const {basename, join, resolve} = require("node:path");
const dist = resolve(__dirname, "../../../apps/desktop/dist");
const {claimSetupHint} = require(join(dist,"desktop-settings.js"));
if (!basename(app.getPath("userData")).startsWith("profile-") || !app.commandLine.hasSwitch("use-mock-keychain"))
  throw Error("Isolated profile required");
app.whenReady().then(() => {
  for (const name of ["set-titlebar-theme","set-theme-preference","avatar-cache-read","avatar-cache-write",
    "user-avatar-cache-read","user-avatar-cache-write","user-avatar-cache-clear","push-clear"])
    ipcMain.handle("skiff:"+name,()=>null);
  for(const action of ["status","configure","start","stop"])
    ipcMain.handle("skiff:runner-"+action,()=>({node_id:"node-mac",running:true,configured:true}));
  ipcMain.handle("skiff:server-settings",()=>({baseUrl:"http://127.0.0.1:46771",clientId:"fixture"}));
  const session=()=>({token:"fixture",name:"Demo",email:"demo@example.invalid",expiresAt:Date.now()+3600000,loginId:globalThis.qa.user});
  ipcMain.handle("skiff:auth-session",session);
  ipcMain.handle("skiff:auth-account-token",()=>({token:"fixture",expiresAt:Date.now()+3600000}));
  ipcMain.handle("skiff:auth-state",()=>({status:"authenticated",session:session()}));
  const qa=globalThis.qa={user:"new",pick:"cancel",calls:[],toolboxCalls:[]};
  ipcMain.handle("skiff:toolbox-status",(_,user,node)=>{
    if(user!==qa.user || node!=="node-mac") throw Error("Wrong target");
    qa.toolboxCalls.push([user,node]);
    if(!qa.toolbox) throw Error("Unavailable");
    return qa.toolbox;
  });
  ipcMain.handle("skiff:update-state",()=>({status:"idle",beta:false}));
  ipcMain.handle("skiff:power-settings",()=>({preventSleep:true}));
  ipcMain.handle("skiff:receive-dir",()=>"/Demo/Downloads");
  let bytes=24576;
  const stats=()=>({bytes,versions:bytes/12288,protectedVersions:1,skippedNodes:0,skippedVersions:0});
  ipcMain.handle("skiff:skill-cache-stats",()=>{qa.calls.push("stats");return stats();});
  ipcMain.handle("skiff:skill-cache-clear",()=>{
    qa.calls.push("clear");bytes=12288;
    return {...stats(),releasedBytes:12288,clearedVersions:1};
  });
  const permissions = require("./folder-permissions.fixture.cjs")();
  qa.permissions = permissions.calls;
  ipcMain.handle("skiff:folder-permissions-list",permissions.folderPermissionsList);
  ipcMain.handle("skiff:folder-permission-check",(_,id)=>permissions.folderPermissionCheck(id));
  ipcMain.handle("skiff:open-system-privacy-settings",(_,target)=>permissions.openSystemPrivacySettings(target));
  ipcMain.handle("skiff:claim-setup-hint",(_,user,mode)=>claimSetupHint(join(app.getPath("userData"),"desktop-settings.json"),"fixture",qa.node || "node-mac",user,mode));
  const window = new BrowserWindow({width:1280,height:850,show:false,webPreferences:{
    additionalArguments:["--skiff-app-version=1.0.2","--skiff-app-build=12","--skiff-window-chrome="+JSON.stringify(require(join(dist,"window-chrome.js")).getWindowChrome("darwin"))],
    preload:join(dist,"preload.js"),sandbox:true,contextIsolation:true,nodeIntegration:false,
  }});
  qa.switchTo=user=>{
    qa.user=user;
    window.webContents.send("skiff:auth-state-changed",{status:"authenticated",session:session()});
  };
  void window.loadURL("about:blank");
});
