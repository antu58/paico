#!/usr/bin/env python3
"""Verify the v4 jelly pack and all direct client icon imports, read-only.

Usage: python3 tests/run.py ui/branding/verify-icon-pack.py /path/to/paico-icons [--apk app.apk]
"""
import argparse
import importlib.util
import json
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[3]
ANDROID = ROOT / "apps/mobile/android/scripts/generate_app_icons.py"
spec = importlib.util.spec_from_file_location("android_icons", ANDROID)
icons = importlib.util.module_from_spec(spec)
spec.loader.exec_module(icons)


def verify_safe_rgb(data, size, color, radius, label):
    icons.verify_rgb(data, size, color, label)
    rows = icons.decode_png(data, size, 3, label)
    bg = bytes.fromhex(color[1:])
    # A premultiplied RGB raster can differ from its background by a single
    # 8-bit quantization step at an anti-aliased edge. Identify the artwork
    # rather than this rounding noise; do not expand the platform safe circle.
    for y, row in enumerate(rows):
        for x in range(size):
            if max(abs(a - b) for a, b in zip(row[3*x:3*x+3], bg)) > 1:
                icons.require((x + .5 - size/2)**2 + (y + .5 - size/2)**2 <= radius**2,
                              f"{label}: artwork outside safe circle at ({x}, {y})")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("pack", type=Path)
    parser.add_argument("--apk", type=Path, action="append", default=[])
    args = parser.parse_args()
    pack = args.pack.resolve()
    manifest = json.loads((pack / "manifest.json").read_text(encoding="utf-8"))
    icons.require(manifest["version"] == "4.0.0", "Expected v4.0.0 delivery pack")
    for name in manifest["files"]:
        icons.read_source(pack, manifest, name)
    print(f"{len(manifest['files'])} manifest entries verified (SHA-256 and bytes)", flush=True)

    subprocess.run(["node", str(ROOT / "apps/desktop/scripts/sync-icons.cjs"), str(pack), "--verify-only"], check=True)
    for suffix, size in (("", 18), ("@2x", 36)):
        name = f"tray/trayTemplate{suffix}.png"
        icons.verify_rgba(icons.read_source(pack, manifest, name), size, "template", name)
    android_command = ["python3", str(ANDROID), str(pack), "--verify-only"]
    for apk in args.apk:
        android_command.extend(["--apk", str(apk)])
    subprocess.run(android_command, check=True)

    catalog = ROOT / "apps/mobile/ios/PaiCo/Assets.xcassets"
    ios_mappings = {
        "AppIcon.appiconset/AppIcon.png": ("ios/AppIcon-1024-light.png", "legacy", "#F8F9FD"),
        "AppIcon.appiconset/AppIconDark.png": ("ios/AppIcon-1024-dark.png", "legacy", "#12141E"),
        "BrandIconDark.imageset/BrandIconDark.png": ("png/dark/icon-1024.png", "brand", None),
        "BrandIconLight.imageset/BrandIconLight.png": ("png/light/icon-1024.png", "brand", None),
    }
    for name, (source, role, color) in ios_mappings.items():
        data = icons.read_source(pack, manifest, source)
        icons.require((catalog / name).read_bytes() == data, f"{name}: source bytes changed")
        icons.verify_png(data, 1024, role, color, name)
    print(f"{len(ios_mappings)} iOS PNGs match source bytes and RGB/RGBA geometry")

    for style, color in (("dark", "#12141E"), ("light", "#F8F9FD")):
        for size in (192, 512):
            name = f"web/icon-maskable-{size}-{style}.png"
            verify_safe_rgb(icons.read_source(pack, manifest, name), size, color, size * .4, name)
            name = f"web/icon-{size}-{style}.png"
            icons.verify_rgba(icons.read_source(pack, manifest, name), size, "brand", name)
        name = f"web/apple-touch-icon-{style}.png"
        icons.verify_rgb(icons.read_source(pack, manifest, name), 180, color, name)
        for size in (432, 1024):
            # Combined opaque adaptive art is an alternative in the source
            # pack; the APK deliberately uses the separate foreground/background.
            name = f"android/ic_launcher_adaptive_opaque_{style}_{size}.png"
            verify_safe_rgb(icons.read_source(pack, manifest, name), size, color, size * 33 / 108, name)
        name = f"android/ic_launcher_foreground_{style}_1024.png"
        icons.verify_rgba(icons.read_source(pack, manifest, name), 1024, "foreground", name)
    name = "android/ic_launcher_monochrome_1024.png"
    icons.verify_rgba(icons.read_source(pack, manifest, name), 1024, "monochrome", name)
    print("PWA light/dark maskable 80% circles, any/Touch PNGs, and Android adaptive opaque 66dp circles verified")


if __name__ == "__main__":
    main()
