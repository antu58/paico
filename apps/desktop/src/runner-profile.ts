import { createHash, randomUUID } from "node:crypto";
import { existsSync, lstatSync, mkdirSync, readdirSync, renameSync } from "node:fs";
import { join } from "node:path";
import { patchDesktopSettings, readDesktopSettings } from "./desktop-settings";

const digest = (text:string) => createHash("sha256").update(text).digest("hex");

function directory(parent:string, name:string) {
  const path = join(parent, name);
  if (!existsSync(path)) mkdirSync(path, {mode:0o700});
  if (!lstatSync(path).isDirectory()) throw Error("Invalid desktop profile directory");
  return path;
}

export function runnerProfile(data:string, server:string, user:string) {
  if (!/^[a-f0-9]{32}$/.test(user)) throw Error("Invalid desktop account");
  const root = directory(directory(data, "accounts"), digest(server+"\0"+user));
  const path = join(root, "runner-settings.json");
  const states = directory(root, "node-state");
  const state = join(states, user);
  const settings = readDesktopSettings(path);
  if (existsSync(path) && (!lstatSync(path).isFile() || !settings.node_id)) throw Error("Invalid desktop settings");
  let node = settings.node_id;
  if (!node || !existsSync(state)) {
    // The installation-wide ID alone proves no ownership. Recover only
    // state bearing this exact host/grant binding; never merge profiles.
    const old = readDesktopSettings(join(data,"runner-settings.json")).node_id;
    const legacy = join(data,"node-state",user);
    if (typeof old === "string" && (!node || node === old) && existsSync(legacy)) {
      const key = digest([server,user,old].join("\0"));
      const bound = (dir:string, name:string) => {
        const folder=join(legacy,dir);
        if (!existsSync(folder)) return false;
        if (!lstatSync(folder).isDirectory()) throw Error("Invalid desktop state");
        const entries=readdirSync(folder);
        if (!entries.includes(name)) return entries.length ? null : false;
        if (entries.length !== 1) throw Error("Ambiguous desktop state");
        const info = lstatSync(join(folder,name));
        if (dir === "hosts" ? !info.isDirectory() : !info.isFile()) throw Error("Invalid desktop binding");
        return true;
      };
      if (!lstatSync(join(data,"node-state")).isDirectory() || !lstatSync(legacy).isDirectory()) throw Error("Invalid desktop state");
      const host = bound("hosts",key), grant = bound("working-folders",key+".json");
      if (host || grant) {
        if (host === null || grant === null) throw Error("Ambiguous desktop state");
        if (existsSync(state)) throw Error("Desktop state already exists");
        const seen = readDesktopSettings(join(data,"desktop-settings.json")).setupHints;
        const hint = digest(JSON.stringify([server,old,user]));
        patchDesktopSettings(path,{node_id:old,...(Array.isArray(seen) && seen.includes(hint) ? {setupHints:[hint]} : {})});
        renameSync(legacy,state);
        node=old;
      }
    }
    if (!node) {
      node="desktop-"+randomUUID().replaceAll("-","").slice(0,24);
      patchDesktopSettings(path,{node_id:node});
    }
  }
  if (typeof node!=="string" || !/^[A-Za-z0-9_-]{1,64}$/.test(node) || node==="cloud" || node.startsWith("browser-")) throw Error("Invalid desktop node");
  directory(states,user);
  const home = directory(state,"cli-home");
  // Explicit CODEX_HOME must exist before even the first login status check.
  directory(home, ".codex");
  directory(home, ".claude");
  return {root,state,path,user,node_id:node,home};
}
