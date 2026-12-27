const { mkdirSync, readFileSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const { PNG } = require("pngjs");
const { NtExecutable, NtExecutableResource, Resource, Data } = require("resedit");

// Match the Win32 small-icon format used by Electron itself. Keep the
// approved pixels, but don't require PNG decoding for small HICONs.
function windowsIcon(sourceDir, assets, name, sizes) {
  const path = join(sourceDir, name);
  const source = readFileSync(path);
  const file = Data.IconFile.from(source);
  if (source.readUInt16LE(0) !== 0 || file.icons.length !== sizes.length)
    throw Error("Invalid ICO directory: " + path);
  file.icons.forEach((entry, i) => {
    const size = sizes[i];
    const { width, height, data } = PNG.sync.read(Buffer.from(entry.data.bin));
    if (width !== size || height !== size || (entry.width || 256) !== size ||
        (entry.height || 256) !== size || entry.planes !== 1 || entry.bitCount !== 32)
      throw Error("Invalid ICO frame: " + path);
    if (size === 256) return;
    // Bottom-up BGRA followed by a DWORD-aligned, one-bit transparency mask.
    const stride = Math.ceil(size / 32) * 4;
    const mask = 40 + data.length;
    const dib = Buffer.alloc(mask + stride * size);
    dib.writeUInt32LE(40, 0);
    dib.writeUInt32LE(size, 4);
    dib.writeUInt32LE(2 * size, 8);
    dib.writeUInt16LE(1, 12);
    dib.writeUInt16LE(32, 14);
    for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
      const src = ((size - 1 - y) * size + x) * 4;
      const dst = 40 + (y * size + x) * 4;
      dib[dst] = data[src + 2];
      dib[dst + 1] = data[src + 1];
      dib[dst + 2] = data[src];
      dib[dst + 3] = data[src + 3];
      if (!data[src + 3]) dib[mask + y * stride + (x >> 3)] |= 128 >> (x % 8);
    }
    entry.data = Data.IconItem.from(size, size, dib);
  });
  writeFileSync(join(assets, name), Buffer.from(file.generate()));
  return file.icons;
}

function installWindowsIcon(executable, assets, source) {
  const sizes = [16, 24, 32, 48, 64, 128, 256];
  mkdirSync(assets, { recursive: true });
  const icons = windowsIcon(source, assets, "icon-light.ico", sizes);
  windowsIcon(source, assets, "icon-dark.ico", sizes);
  windowsIcon(source, assets, "tray-color.ico", sizes.slice(0, 4));

  const exe = NtExecutable.from(readFileSync(executable));
  const resources = NtExecutableResource.from(exe);
  const groups = Resource.IconGroupEntry.fromEntries(resources.entries);
  if (groups.length !== 1) throw Error("Expected one Electron application icon group");
  const { id, lang } = groups[0];
  Resource.IconGroupEntry.replaceIconsForResource(resources.entries, id, lang, icons.map(icon => icon.data));
  resources.outputResource(exe);
  writeFileSync(executable, Buffer.from(exe.generate()));

  // Verify the serialized PE, not just the in-memory replacement.
  const { entries } = NtExecutableResource.from(NtExecutable.from(readFileSync(executable)));
  const [group] = Resource.IconGroupEntry.fromEntries(entries);
  if (group.id !== id || group.lang !== lang || group.icons.length !== sizes.length)
    throw Error("Invalid PaiCo.exe icon group");
  group.icons.forEach(({ width, height, bitCount, iconID }, i) => {
    const resource = entries.find(e => e.type === 3 && e.id === iconID && e.lang === lang);
    const { data } = icons[i];
    if (width !== icons[i].width || height !== icons[i].height || bitCount !== 32 ||
        !resource || !Buffer.from(resource.bin).equals(Buffer.from(data.isIcon() ? data.generate() : data.bin)))
      throw Error("Incorrect PaiCo.exe icon: " + sizes[i]);
  });
}

module.exports = { installWindowsIcon };
