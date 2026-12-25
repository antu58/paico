// Isolated shell for the production renderer. Never load the signed-in app, native runner or keychain.
const {app, BrowserWindow, ipcMain} = require("electron");
const {basename, join, resolve} = require("node:path");
const dist = resolve(__dirname, "../../../apps/desktop/dist");
const {claimSetupHint} = require(join(dist,"desktop-settings.js"));
if (!basename(app.getPath("userData")).startsWith("profile-") || !app.commandLine.hasSwitch("use-mock-keychain"))
  throw Error("Isolated profile required");
app.whenReady().then(() => {
  for (const name of ["set-titlebar-theme","set-theme-preference","update-state","avatar-cache-read","avatar-cache-write",
    "user-avatar-cache-read","user-avatar-cache-write","user-avatar-cache-clear","push-clear"])
    ipcMain.handle("skiff:"+name,()=>null);
  for(const action of ["status","configure","start","stop"])
    ipcMain.handle("skiff:runner-"+action,()=>({node_id:"node-mac",running:true,configured:true}));
  ipcMain.handle("skiff:server-settings",()=>({baseUrl:"http://127.0.0.1:46771",clientId:"fixture"}));
  const session=()=>({token:"fixture",name:"Demo",email:"demo@example.invalid",expiresAt:Date.now()+3600000,loginId:globalThis.qa.user});
  ipcMain.handle("skiff:auth-session",session);
  ipcMain.handle("skiff:auth-state",()=>({status:"authenticated",session:session()}));
  const grants = new Map();
  const qa=globalThis.qa={user:"new",pick:"cancel",calls:[],toolboxCalls:[]};
  ipcMain.handle("skiff:toolbox-status",(_,user,node)=>{
    if(user!==qa.user || node!=="node-mac") throw Error("Wrong target");
    qa.toolboxCalls.push([user,node]);
    if(!qa.toolbox) throw Error("Unavailable");
    return qa.toolbox;
  });
  const permissions = require("./folder-permissions.fixture.cjs")();
  qa.permissions = permissions.calls;
  ipcMain.handle("skiff:folder-permissions-list",permissions.folderPermissionsList);
  ipcMain.handle("skiff:folder-permission-check",(_,id)=>permissions.folderPermissionCheck(id));
  ipcMain.handle("skiff:folder-permissions-authorize-all",permissions.folderPermissionsAuthorizeAll);
  ipcMain.handle("skiff:open-system-privacy-settings",(_,target)=>permissions.openSystemPrivacySettings(target));
  for(const action of ["list","add","remove"]) ipcMain.handle("skiff:working-folders-"+action,async(_,user,path)=>{
    if (user!==qa.user) throw Error("Wrong account");
    qa.calls.push([action,user]);
    if(qa.pick==="fail") throw Error("Unavailable");
    let rows=grants.get(user)||[];
    if(action==="add" && qa.pick==="multi") rows=["/Demo/PaiCo","/Demo/Design"];
    if(action==="remove" && qa.pick!=="cancel") rows=rows.filter(row=>row!==path);
    if(qa.pick==="expired") rows=[];
    grants.set(user,rows);
    return rows;
  });
  ipcMain.handle("skiff:claim-setup-hint",(_,user)=>claimSetupHint(join(app.getPath("userData"),"desktop-settings.json"),"fixture","node-mac",user));
  const window = new BrowserWindow({width:1280,height:850,show:false,webPreferences:{
    additionalArguments:["--skiff-window-chrome="+JSON.stringify(require(join(dist,"window-chrome.js")).getWindowChrome("darwin"))],
    preload:join(dist,"preload.js"),sandbox:true,contextIsolation:true,nodeIntegration:false,
  }});
  qa.switchTo=user=>{
    qa.user=user;
    window.webContents.send("skiff:auth-state-changed",{status:"authenticated",session:session()});
  };
  void window.loadURL("about:blank");
});
