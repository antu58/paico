const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const {join} = require("node:path");
const {PNG} = require("../../../desktop/node_modules/pngjs");

const plates = {pi:0x6556cf, cursor:0xb45c16, opencode:0x297b83, githubcopilot:0x08872b, grok:0x226bb1};

function checkPixels(mark, image, box) {
  const {width, height, data} = PNG.sync.read(image);
  const {x, y, width:w, height:h} = box ?? {x:0, y:0, width, height};
  let color=0, white=0;
  for (let j=Math.ceil(y); j<y+h; j++) {
    // Count only white pixels between two plate pixels, never the menu surface.
    let inside=false, glyph=0;
    for (let i=Math.ceil(x); i<x+w; i++) {
      const pixel=data.readUInt32BE(4*(j*width+i));
      if ((pixel>>>8)===plates[mark] && (pixel&255)===255) {
        color++;
        white+=glyph;
        glyph=0;
        inside=true;
      } else if (inside && pixel===0xffffffff) glyph++;
    }
  }
  console.log(mark, width, height, {color, white});
  assert(color>=30 && white>=4, mark+" missing colored plate or white glyph");
  return data;
}

// Read the painted control, including menu pseudo-elements and inherited styles.
exports.checkMark = async (image, locator, mark) => {
  const box=await locator.boundingBox();
  assert(box, mark+" not visible");
  checkPixels(mark, image, box);
};

exports.checkAssets = async page => {
  for (const mark of Object.keys(plates)) {
    const svg=readFileSync(join(__dirname,"service-marks",mark+".svg"),"base64");
    const png=await page.evaluate(async source=>{
      const image=new Image();
      image.src="data:image/svg+xml;base64,"+source;
      await image.decode();
      const canvas=document.createElement("canvas");
      canvas.width=canvas.height=96;
      canvas.getContext("2d").drawImage(image,0,0,96,96);
      return canvas.toDataURL().split(",")[1];
    },svg);
    const pixels=checkPixels(mark,Buffer.from(png,"base64"));
    for (const file of ["ios/PaiCo/Assets.xcassets/Model-"+mark+".imageset/"+mark+".png",
                        "android/app/src/main/res/drawable/ic_"+mark+".png"]) {
      const asset=PNG.sync.read(readFileSync(join(__dirname,"../../../mobile",file)));
      assert(asset.width===96 && asset.height===96 && asset.data.equals(pixels), file+" differs from SVG");
    }
  }
};
