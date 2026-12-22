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
function sync(path, data, legacy = false) {
  fs.writeFileSync((legacy ? "../soft-avatars/" : "") + path, data);
  for (const dirs of platforms) fs.writeFileSync(dirs[+legacy] + path, data);
}
const base = fs.readFileSync("svg/00-ella.svg", "utf8");
const ornaments = [
  "",
  `<path d="M51 269 C39 3 432 -13 456 240" fill="none" stroke="#323667" stroke-width="22"/>
   <g fill="#343567"><ellipse cx="65" cy="247" rx="44" ry="62"/><ellipse cx="452" cy="294" rx="30" ry="56"/></g>
   <ellipse cx="53" cy="245" rx="31" ry="51" fill="#FFE4A0"/>
   <path fill="#C66837" d="M52 212L60 234L76 236L64 251L68 270L51 259L34 271L39 251L27 236L45 234Z"/>`,
  `<g transform="translate(146 125) rotate(-14)" fill="#FFF0CC">
    <path d="M0 0C-78 -72 -93 -47 -81 20Q-77 54 0 6Q76 54 81 21C96 -50 77 -72 0 0Z"/>
    <circle r="24" fill="#FFA725"/></g>`,
  `<g transform="translate(140 140)" fill="#FFFAE9">
    ${Array.from({length:6}, (_,i)=>'<ellipse cy="-34" rx="21" ry="32" transform="rotate('+i*60+')"/>').join("")}
    <circle r="25" fill="#F3AB24"/></g>`,
  `<path d="M156 74C72 72 65 184 134 193Q178 199 198 158C136 183 108 109 156 74Z" fill="#FFCE59"/>
    <path fill="#FFFCEB" d="M174 87L183 103L203 106L190 121L193 141L175 132L157 141L160 121L146 106L165 103Z"/>`,
  `<path d="M107 126Q143 100 147 67Q159 100 176 119" stroke="#376745" fill="none" stroke-width="10"/>
    <path fill="#288650" d="M146 79Q95 96 74 57Q114 38 146 69Q169 19 211 40Q205 85 146 79Z"/>
    <circle cx="110" cy="139" r="31" fill="#B92147"/><circle cx="176" cy="119" r="32" fill="#F54354"/>`,
  `<g transform="translate(186 90) rotate(-12)">
    <ellipse cy="17" rx="85" ry="26" fill="#147263"/><ellipse rx="106" ry="39" fill="#29BD96"/>
    <circle cy="-37" r="11" fill="#147263"/><circle cx="-63" cy="7" r="14" fill="#FFE2A2"/></g>`,
  `<g stroke="#FFBD50" stroke-width="12" fill="none">
    <path d="M62 243Q130 182 254 188M354 194Q363 181 371 200M450 215L462 221"/>
    <ellipse cx="304" cy="193" rx="50" ry="53"/><ellipse cx="410" cy="209" rx="40" ry="52"/></g>`,
  `<g transform="translate(200 94) rotate(-8)">
    <path fill="#FF8B4E" d="M-52 -9L-9 -73V-9ZM3 -58L41 -9H3Z"/>
    <path fill="#FFD480" d="M-79 -21Q0 -10 79 -21Q62 22 31 21H-31Q-62 22 -79 -21Z"/>
    <path d="M-75 -23Q0 -14 75 -23" stroke="#CB7439" stroke-width="8" fill="none"/>
    <circle cx="-15" r="6" fill="#41629E"/><circle cx="12" r="6" fill="#41629E"/></g>`,
];
async function main() {
  const browser = await chromium.launch({channel:"chrome"});
  try {
    const page = await browser.newPage({offline:true});
    for (const a of [flat.exclusiveAvatar,...flat.avatars,...flat.retiredAvatars]) {
      const old = soft.avatars.find(v=>v.id===a.id);
      if (old) Object.assign(old,{name:a.name,description:a.nameEn,color:a.color});
      let svg=base.replaceAll("#6068DE",a.color);
      if (a.ornament) svg=svg.replace("</svg>",ornaments[a.ornament]+"\n</svg>");
      fs.writeFileSync(a.png512.replace("png-512/","svg/").replace(".png",".svg"),svg);
      for (const size of [256,512]) {
        await page.setViewportSize({width:size,height:size});
        await page.setContent('<style>body{margin:0}svg{display:block;width:100%;height:auto}</style>'+svg);
        const bytes=await page.screenshot({omitBackground:true});
        const path=a["png"+size];
        sync(path,bytes);
        flat.files[path]={bytes:bytes.length,sha256:digest(bytes)};
        if(old) sync(size===256?old.png:old.png512,bytes,true);
        if(size===256){
          fs.writeFileSync("../../server/assets/flat-bot-avatars/"+a.id+".png",bytes);
          if(old)fs.writeFileSync("../../server/assets/bot-avatars/"+a.id+".png",bytes);
        }
      }
    }
    sync("manifest.json",json(flat));
    sync("manifest.json",json(soft),true);
    const hashes=require("../soft-avatars/checksums.json");
    for(const path of Object.keys(hashes))hashes[path]=digest(fs.readFileSync("../soft-avatars/"+path));
    fs.writeFileSync("../soft-avatars/checksums.json",json(hashes));
    const presets = {};
    for (const a of [flat.exclusiveAvatar, ...flat.avatars, ...flat.retiredAvatars]) {
      presets["mascot:" + a.id] = [a.color, a.ornament];
    }
    const aliases = require("../soft-avatars/legacy-mapping.json").legacyToCanonical;
    for (const [id, target] of Object.entries(aliases)) presets[id] = presets[target];
    const editor = "../jelly-avatar/editor.html";
    fs.writeFileSync(editor, fs.readFileSync(editor,"utf8").replace(/^const presets=.*;$/m, "const presets=" + JSON.stringify(presets) + ";"));
    const images=flat.avatars.map(a=>a.png256);
    for(const [file,paths,n] of [["preview-flat-final.png",images,7],["preview-ella-exclusive.png",[flat.exclusiveAvatar.png512],1]]){
      const size=n===1?360:144;
      await page.setViewportSize({width:size*n,height:size*Math.ceil(paths.length/n)});
      await page.setContent('<style>body{margin:0;background:#f7f8f9}img{display:block;float:left;width:'+size+'px}</style>'+paths.map(path=>'<img src="data:image/png;base64,'+fs.readFileSync(path).toString('base64')+'">').join(''));
      await page.evaluate(()=>Promise.all(Array.from(document.images,i=>i.decode())));
      await page.screenshot({path:file});
    }
  } finally { await browser.close(); }
}
main().catch(e=>{console.error(e);process.exitCode=1});
