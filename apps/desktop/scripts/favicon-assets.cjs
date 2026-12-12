// Operations serves a single SVG, so wrap the two official drawings
// inside one media-aware image. Raster fallbacks are original light ICO frames.
function faviconAssets(light, dark, ico) {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256" width="256" height="256">
<style>.dark{display:none}@media(prefers-color-scheme:dark){.light{display:none}.dark{display:inline}}</style>
<g class="light">${light}</g><g class="dark">${dark}</g></svg>\n`;
  const files = {"favicon.svg": Buffer.from(svg.replace(/[ \t]+$/gm,"")), "favicon.ico": ico};
  for (const size of [16, 32, 48]) {
    let entry = 6;
    const end = entry + 16 * ico.readUInt16LE(4);
    while (entry < end && ico[entry] !== size) entry += 16;
    if (entry === end) throw Error(`Missing ${size}px light ICO frame`);
    const start = ico.readUInt32LE(entry + 12);
    files[`favicon-${size}.png`] = ico.subarray(start, start + ico.readUInt32LE(entry + 8));
  }
  return files;
}
module.exports = { faviconAssets };
