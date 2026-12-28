from pathlib import Path
import sys

from dmgbuild import build_dmg

app = Path(sys.argv[1]).resolve(strict=True)
build_dmg(sys.argv[2], "PaiCo", settings={
    "format": "UDZO",
    "files": [str(app)],
    "symlinks": {"Applications": "/Applications"},
    "icon": str(app / "Contents/Resources/icon.icns"),
    "background": str(Path(__file__).with_name("mac-dmg.tiff")),
    "window_rect": ((490, 380), (700, 460)),
    "icon_locations": {app.name: (180, 200), "Applications": (520, 200)},
    "icon_size": 128,
    "text_size": 14,
})
