#!/usr/bin/env python3
"""Build PaiCo's v4 pack from the approved SVGs. Requires Pillow and resvg-py."""
from hashlib import sha256
from io import BytesIO
import json
from pathlib import Path
from struct import pack
import sys
from xml.etree import ElementTree as ET

from PIL import Image, ImageFilter
from resvg_py import svg_to_bytes

SOURCE = Path(__file__).resolve().parents[1] / "apps/web/public/icon-light.svg"
DESKTOP_ASSETS = SOURCE.parents[2] / "desktop/assets"
LIGHT, DARK = "#F8F9FD", "#12141E"
ET.register_namespace("", "http://www.w3.org/2000/svg")


def render(svg, size):
    data = svg_to_bytes(svg_string=svg, width=size * 4, skip_system_fonts=True)
    return Image.open(BytesIO(data)).convert("RGBA").resize((size, size), Image.Resampling.BOX)


def png(image):
    out = BytesIO()
    image.save(out, "PNG")
    return out.getvalue()


def ico(frames):
    offset = 6 + 16 * len(frames)
    header = pack("<HHH", 0, 1, len(frames))
    for size, data in frames.items():
        header += pack("<BBBBHHII", size % 256, size % 256, 0, 0, 1, 32, len(data), offset)
        offset += len(data)
    return header + b"".join(frames.values())


def icns(image):
    chunks = bytearray()
    for kind, size in [(b"icp4", 16), (b"icp5", 32), (b"icp6", 64), (b"ic07", 128),
                       (b"ic08", 256), (b"ic09", 512), (b"ic10", 1024),
                       (b"ic11", 32), (b"ic12", 64), (b"ic13", 256), (b"ic14", 512)]:
        data = png(image.resize((size, size), Image.Resampling.LANCZOS))
        chunks.extend(pack(">4sI", kind, len(data) + 8) + data)
    return pack(">4sI", b"icns", len(chunks) + 8) + chunks


def drawing(art, scale, size):
    return render(f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">'
                  f'<g transform="translate(256 256) scale({scale}) translate(-256 -256)">{art}</g></svg>', size)


def opaque(layer, bg):
    base = Image.new("RGB", layer.size, bg)
    base.paste(layer, mask=layer.getchannel("A"))
    return base


def silhouette(art, bg):
    # The two background-coloured separators must cut through the figures behind them.
    group = ET.fromstring(art)
    for figure in group:
        figure.set("fill", "white")
        for path in figure:
            if path.get("stroke") == bg:
                path.attrib.update(fill="black", stroke="black")
            elif path.tag.endswith("}g"):
                path.set("fill", "white")
    return ET.tostring(group, encoding="unicode")


def android_template(size, color, adaptive=False):
    svg = (DESKTOP_ASSETS / "jelly-template.svg").read_text()
    if adaptive:
        # Render one outlined bell inside the 66dp safe circle on a 108dp canvas.
        svg = svg.replace('viewBox="0 0 36 36"', 'viewBox="-12 -12 60 60"')
    result = Image.new("RGBA", (size, size), color)
    result.putalpha(render(svg, size).getchannel("A"))
    return result


def build():
    light = SOURCE.read_text()
    dark = light.replace("sq-light", "sq-dark").replace(LIGHT, DARK).replace('stroke-opacity=".08"', 'stroke-opacity="0"')
    files = {}
    for style, svg, bg in [("light", light, LIGHT), ("dark", dark, DARK)]:
        files[f"svg/skiff-icon-{style}-squircle.svg"] = svg.encode()
        group = ET.fromstring(svg).find(".//*[@transform='scale(.5)']")
        group.attrib.clear()
        art = ET.tostring(group, encoding="unicode")
        layer = drawing(art, .96 / .92, 1024)
        files[f"ios/AppIcon-1024-{style}.png"] = png(opaque(layer, bg))
        files[f"web/apple-touch-icon-{style}.png"] = png(opaque(drawing(art, .96 / .92, 180), bg))
        for size in (192, 512, 1024):
            pixels = png(render(svg, size))
            files[f"png/{style}/icon-{size}.png"] = pixels
            if size != 1024:
                files[f"web/icon-{size}-{style}.png"] = pixels
                files[f"web/icon-maskable-{size}-{style}.png"] = png(opaque(drawing(art, .78, size), bg))

        # macOS uses an 824px plate in a transparent 1024px canvas.
        plate = render(svg.replace('viewBox="0 0 256 256"', 'viewBox="8 8 240 240"'), 824)
        mac = Image.new("RGBA", (1024, 1024))
        mac.paste((0, 0, 0, 45), (100, 112, 924, 936), plate.getchannel("A"))
        mac = mac.filter(ImageFilter.GaussianBlur(14))
        mac.alpha_composite(plate, (100, 100))
        files[f"macos/icon-1024-{style}.png"] = png(mac)
        frames = {n: png(render(svg, n)) for n in (16, 24, 32, 48, 64, 128, 256)}
        files[f"windows/skiff-{style}.ico"] = ico(frames)

        for size in (432, 1024):
            # 108dp canvas, centred within the 66dp safe circle.
            fg = drawing(art, .60, size)
            mask = opaque(drawing(silhouette(art, bg), .60, size), "black").getchannel("R")
            fg.putalpha(mask)
            files[f"android/ic_launcher_foreground_{style}_{size}.png"] = png(fg)
            files[f"android/ic_launcher_adaptive_opaque_{style}_{size}.png"] = png(opaque(fg, bg))
            if style == "light":
                files[f"android/ic_launcher_monochrome_{size}.png"] = png(android_template(size, "black", adaptive=True))
        if style == "light":
            files["macos/skiff-light.icns"] = icns(mac)
            tray = (DESKTOP_ASSETS / "trayTemplate.svg").read_text()
            files["tray/trayTemplate.png"] = png(render(tray, 18))
            files["tray/trayTemplate@2x.png"] = png(render(tray, 36))
            files["tray/tray-color.ico"] = ico({n: frames[n] for n in (16, 24, 32, 48)})
            for n in (24, 48):
                files[f"tray/tray-color-{n}.png"] = frames[n]
            files["android/ic_launcher_background_light_432.png"] = png(Image.new("RGB", (432, 432), bg))
            for n in (48, 72, 96, 144, 192):
                files[f"android/ic_launcher_light_{n}.png"] = png(opaque(drawing(art, .91, n), bg))
                files[f"android/ic_stat_paico_{n//2}.png"] = png(android_template(n//2, "white"))
    return files


if __name__ == "__main__":
    directory = Path(sys.argv[1])
    manifest = {}
    for name, data in build().items():
        path = directory / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        manifest[name] = {"bytes": len(data), "sha256": sha256(data).hexdigest()}
    (directory / "manifest.json").write_text(json.dumps({"version": "4.0.0", "files": manifest}, indent=2))
