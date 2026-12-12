const {execFileSync} = require("node:child_process");
const {copyFileSync, mkdirSync, writeFileSync} = require("node:fs");
const {join} = require("node:path");

function installMacAppIcon(stage, contents, assets) {
  const catalog = join(stage, "Icons.xcassets");
  const set = join(catalog, "AppIcon.appiconset");
  const stack = join(stage, "AppIcon.icon");
  const output = join(stage, "compiled-icons");
  const variants = ["light", "dark"];
  const info = {author:"xcode", version:1};
  for (const dir of [set, join(stack, "Assets"), output]) mkdirSync(dir, {recursive:true});
  for (const variant of variants) {
    const file = `icon-${variant}.png`;
    copyFileSync(join(assets,file), join(set,file));
    const fullbleed = `icon-fullbleed-${variant}.png`;
    copyFileSync(join(assets,fullbleed), join(stack,"Assets",fullbleed));
  }
  writeFileSync(join(catalog,"Contents.json"), JSON.stringify({info}));
  writeFileSync(join(set,"Contents.json"), JSON.stringify({info, images:variants.map(variant=>({
    idiom:"mac", size:"512x512", scale:"2x", filename:`icon-${variant}.png`,
    ...(variant === "dark" ? {appearances:[{appearance:"luminosity",value:"dark"}]} : {}),
  }))}));
  // macOS actool drops the dark rendition from a classic .appiconset alone.
  // Icon Composer adds the macOS mask and margins; only its layers need full-bleed art.
  writeFileSync(join(stack,"icon.json"), JSON.stringify({
    "fill-specializations":[
      {value:{solid:"extended-srgb:0.9725,0.9765,0.9922,1.0"}},
      {appearance:"dark",value:{solid:"extended-srgb:0.0706,0.0784,0.1176,1.0"}},
    ],
    groups:[{shadow:{kind:"neutral",opacity:0}, specular:false, layers:variants.map(variant=>({
      name:variant, "image-name":`icon-fullbleed-${variant}.png`, glass:false,
      "hidden-specializations":[{value:variant === "dark"},{appearance:"dark",value:variant !== "dark"}],
    }))}], "supported-platforms":{squares:["macOS"]},
  }));
  const plist = join(contents,"Info.plist");
  const minimum = execFileSync("/usr/bin/plutil",["-extract","LSMinimumSystemVersion","raw",plist],{encoding:"utf8"}).trim();
  execFileSync("/usr/bin/xcrun",["actool","--platform","macosx","--target-device","mac","--minimum-deployment-target",minimum,
    "--app-icon","AppIcon","--compile",output,"--output-partial-info-plist",join(stage,"icons.plist"),catalog,stack],{stdio:"inherit"});
  copyFileSync(join(output,"Assets.car"),join(contents,"Resources/Assets.car"));
  copyFileSync(join(assets,"icon-light.icns"),join(contents,"Resources/icon.icns"));
  for (const [key,value] of [["CFBundleIconName","AppIcon"],["CFBundleIconFile","icon.icns"]])
    execFileSync("/usr/bin/plutil",["-replace",key,"-string",value,plist]);
}
module.exports = {installMacAppIcon};
