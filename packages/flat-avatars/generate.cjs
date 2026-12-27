// Regenerate the static catalog, historical lookup assets and all bundled copies.
const fs = require("node:fs");
const {createHash} = require("node:crypto");
const {chromium} = require("playwright");
process.chdir(__dirname);
const flat = require("./manifest.json");
const soft = require("../soft-avatars/manifest.json");
const digest = bytes => createHash("sha256").update(bytes).digest("hex");
const json = obj => JSON.stringify(obj, null, 2) + "\n";
const mobile = "../../apps/mobile/";
const platforms = [
  [mobile + "ios/PaiCo/Resources/FlatAvatars/", mobile + "ios/PaiCo/Resources/SoftAvatars/"],
  [mobile + "android/app/src/main/assets/flat-avatars/", mobile + "android/app/src/main/assets/soft-avatars/"],
];
function sync(path, data) {
  fs.writeFileSync(path, data);
  for (const [dir] of platforms) fs.writeFileSync(dir + path, data);
}
async function main() {
  const all = [flat.exclusiveAvatar, ...flat.avatars, ...flat.retiredAvatars];
  const presets = Object.fromEntries(all.map(a => ["mascot:" + a.id, [a.color, a.ornament]]));
  const aliases = require("../soft-avatars/legacy-mapping.json").legacyToCanonical;
  for (const [id, target] of Object.entries(aliases)) presets[id] = presets[target];
  const editor = "../jelly-avatar/editor.html";
  const html = fs.readFileSync(editor,"utf8");
  const updated = html.replace(/^const presets=.*;$/m, "const presets=" + JSON.stringify(presets) + ";");
  if (html !== updated) fs.writeFileSync(editor, updated);
  const browser = await chromium.launch({channel:"chrome"});
  try {
    const page = await browser.newPage({offline:true});
    await page.setContent(updated);
    const fallback = {};
    for (const a of all) {
      const old = soft.avatars.find(v=>v.id===a.id);
      if (old) Object.assign(old,{name:a.name,description:a.nameEn,color:a.color});
      const frames = await page.evaluate(async avatar => {
        await window.ellaOpen("mascot:" + avatar.id, "zh", avatar.id === "ella");
        const model = document.getElementById("model");
        if (model.width !== 1024 || model.height !== 1024 ||
            document.getElementById("hex").value !== avatar.color ||
            Number(document.querySelector("#extras [aria-pressed=true]").dataset.style) !== avatar.ornament) {
          throw Error("Failed to render " + avatar.id);
        }
        const image = document.createElement("canvas");
        return Object.fromEntries([96,256,512].map(size => {
          image.width = image.height = size;
          const context = image.getContext("2d");
          context.imageSmoothingQuality = "high";
          context.drawImage(model,0,0,size,size);
          return [size, size === 96 ? image.toDataURL("image/webp", 0.9) : image.toDataURL()];
        }));
      }, a);
      fallback["mascot:" + a.id] = frames[96];
      for (const size of [256,512]) {
        const bytes = Buffer.from(frames[size].split(",")[1], "base64");
        const path=a["png"+size];
        sync(path,bytes);
        flat.files[path]={bytes:bytes.length,sha256:digest(bytes)};
        if (old) fs.writeFileSync("../soft-avatars/" + (size === 256 ? old.png : old.png512), bytes);
        if(size===256){
          fs.writeFileSync("../../server/assets/flat-bot-avatars/"+a.id+".png",bytes);
          if(old)fs.writeFileSync("../../server/assets/bot-avatars/"+a.id+".png",bytes);
        }
      }
    }
    sync("fallback.json", json(fallback));
    sync("manifest.json",json(flat));
    fs.writeFileSync("../soft-avatars/manifest.json", json(soft));
    for (const [,dir] of platforms) fs.copyFileSync("../soft-avatars/legacy-mapping.json", dir + "legacy-mapping.json");
    const hashes=require("../soft-avatars/checksums.json");
    for(const path of Object.keys(hashes))hashes[path]=digest(fs.readFileSync("../soft-avatars/"+path));
    fs.writeFileSync("../soft-avatars/checksums.json",json(hashes));
  } finally { await browser.close(); }
}
main().catch(e=>{console.error(e);process.exitCode=1});
