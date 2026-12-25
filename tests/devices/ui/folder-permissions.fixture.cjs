// Serialized in Chrome and installed as mock IPC handlers in Electron.
module.exports = function permissions() {
  const entries = [
    {id:"desktop",kind:"desktop",name:"Desktop",status:"granted"},
    {id:"documents",kind:"documents",name:"Documents",status:"denied"},
    {id:"downloads",kind:"downloads",name:"Downloads",status:"unchecked"},
    {id:"volume:Archive",kind:"volume",name:"Archive Backup SSD",status:"error"},
  ];
  const calls=[];
  return {
    calls,
    folderPermissionsList() { calls.push("list"); return {supported:true,entries}; },
    folderPermissionCheck(id) {
      calls.push(id);
      entries.find(e=>e.id===id).status="granted";
      return {supported:true,entries};
    },
    folderPermissionsAuthorizeAll() { calls.push("all"); throw Error("unexpected bulk request"); },
    openSystemPrivacySettings(target) { calls.push(target); },
  };
};
