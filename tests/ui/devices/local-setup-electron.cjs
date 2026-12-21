// Isolated preview shell. Never load the signed-in app, native runner or keychain.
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
  ipcMain.handle("skiff:runner-status",()=>({node_id:"node-mac",running:true,configured:true}));
  ipcMain.handle("skiff:claim-setup-hint",(_,user)=>claimSetupHint(join(app.getPath("userData"),"desktop-settings.json"),"fixture","node-mac",user));
  const window = new BrowserWindow({width:1280,height:850,show:false,webPreferences:{
    preload:join(dist,"preload.js"),sandbox:true,contextIsolation:true,nodeIntegration:false,
  }});
  void window.loadURL("about:blank");
});
