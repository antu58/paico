// Actual sandboxed preload + main IPC on a loopback origin, with native UI
// boundaries stubbed so automation does not open Finder or a modal picker.
const { app, dialog, shell } = require("electron");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const { join } = require("node:path");
const { assertDesktopUserData, assertIsolatedDesktopUserData } = require("./auth-session-harness.cjs");

const profile = process.argv.find(arg => arg.startsWith("--user-data-dir="))?.slice("--user-data-dir=".length);
assertIsolatedDesktopUserData(profile);
const file = join(profile, "notes.txt"), folder = join(profile, "Folder"), png = join(profile, "photo.png");
const bytes = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACklEQVQIHWP4DwABAQEAG7buVgAAAABJRU5ErkJggg==", "base64");
fs.writeFileSync(file, "not uploaded");
fs.mkdirSync(folder);
fs.writeFileSync(png, bytes);
let dialogs = 0;
let revealed;
dialog.showOpenDialog = async (parent, options) => {
  dialogs++;
  assert.ok(parent);
  assert.deepEqual(options.properties, ["openFile", "openDirectory", "multiSelections"]);
  return { canceled: false, filePaths: [file, folder, png] };
};
shell.showItemInFolder = path => { revealed = path; };

async function check(window) {
  await assertDesktopUserData({ evaluate: fn => fn({ app }) }, profile);
  const wc = window.webContents;
  const execute = js => wc.executeJavaScript(js);
  await execute('skiffDesktop.serverSettings().then(s=>skiffDesktop.storeAuthSession({gateway:s.baseUrl,clientId:s.clientId,token:"fixture",email:"fixture@example.invalid",expiresAt:Date.now()+3600000}))');
  const localNodeId = (await execute("skiffDesktop.runnerStatus()")).node_id;
  if (process.platform === "darwin") {
    const selected = await execute("skiffDesktop.pickChatFiles()");
    assert.equal(dialogs, 1);
    assert.deepEqual(selected.local_files.map(f => [f.path, f.is_directory, f.node_id]), [[file, false, localNodeId], [folder, true, localNodeId]]);
    assert.equal(selected.images[0].mime_type, "image/png");
    assert.deepEqual(Buffer.from(selected.images[0].bytes), bytes);
  }

  wc.debugger.attach("1.3");
  try {
    await execute(`document.body.innerHTML = '<input type="file" multiple>';`);
    const { root } = await wc.debugger.sendCommand("DOM.getDocument");
    const { nodeId } = await wc.debugger.sendCommand("DOM.querySelector", { nodeId: root.nodeId, selector: "input" });
    await wc.debugger.sendCommand("DOM.setFileInputFiles", { nodeId, files: [file, png] });
    const inspected = await execute("skiffDesktop.inspectLocalPaths(Array.from(document.querySelector('input').files))");
    assert.deepEqual(inspected.local_files.map(f => [f.path, f.name, f.size_bytes, f.node_id]), [[file, "notes.txt", 12, localNodeId]]);
    assert.deepEqual(inspected.images, [1]);

    await execute(`
      document.body.style = "min-height: 100vh";
      document.addEventListener("dragover", event => event.preventDefault());
      window.inspectDrop = new Promise(resolve => document.addEventListener("drop", event => {
        event.preventDefault();
        resolve(skiffDesktop.inspectLocalPaths(Array.from(event.dataTransfer.files)));
      }, {once:true}));
      true
    `);
    const drop = {x:40,y:80,data:{items:[],files:[folder,png],dragOperationsMask:1}};
    for (const type of ["dragEnter","dragOver","drop"]) await wc.debugger.sendCommand("Input.dispatchDragEvent", {...drop,type});
    const fromDrop = await execute("window.inspectDrop");
    assert.deepEqual(fromDrop.local_files.map(f=>[f.path,f.is_directory]), [[folder,true]]);
    assert.deepEqual(fromDrop.images, [1]);
  } finally { wc.debugger.detach(); }
  assert.deepEqual(await execute("skiffDesktop.inspectLocalPaths([new File(['fake'], 'synthetic.txt')])"), {local_files:[],images:[],skipped:true,image_limit:false});
  await assert.rejects(execute(`skiffDesktop.inspectLocalPaths([${JSON.stringify(file)}])`));
  // A picker reference cannot stand in for an authenticated runner.
  await assert.rejects(execute(`skiffDesktop.revealLocalFile(${JSON.stringify(file)}, ${JSON.stringify(localNodeId)})`), /Local device unavailable/);
  await assert.rejects(execute(`skiffDesktop.revealLocalFile(${JSON.stringify(file)}, 'other-desktop')`), /Not on this device/);
  await assert.rejects(execute(`skiffDesktop.revealLocalFile('notes.txt', ${JSON.stringify(localNodeId)})`), /Invalid local path/);
  assert.equal(revealed, undefined);
  await window.loadURL("data:text/html,<title>Untrusted fixture</title>");
  await assert.rejects(execute("skiffDesktop.inspectLocalPaths([])"), /Untrusted renderer/);
  await assert.rejects(execute("skiffDesktop.pickChatFiles()"), /Untrusted renderer/);
}

app.once("browser-window-created", (_event, window) => {
  window.webContents.once("did-finish-load", () => {
    check(window).then(() => app.quit(), error => { console.error(error); app.exit(1); });
  });
});
require("../dist/main");
