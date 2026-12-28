#!/usr/bin/env python3
"""Pack a verified, read-only v1.1 export. Python 3.11+, NumPy, SciPy and Pillow."""
import argparse
import json
import math
import struct
import zlib
from functools import cache
from pathlib import Path

import numpy as np
from PIL import Image
from scipy.sparse import csr_matrix
from scipy.spatial import cKDTree

WIDTH = 208
x = np.arange(256, dtype="f") / 255
LINEAR = np.where(x <= .04045, x / 12.92, ((x + .055) / 1.055)**2.4)


def srgb(x):
    return np.where(x <= .0031308, 12.92*x, 1.055*np.maximum(x, 0)**(1/2.4) - .055)


def byte(x):
    return np.clip(x + .5, 0, 255).astype("u1")


def straight(x, alpha):
    return np.divide(x, alpha, out=np.zeros_like(x), where=alpha > 0)


@cache
def weights(n, size):
    # Exact area integral, including fractional boundary pixels.
    step = n / size
    starts = np.arange(size)[:, None] * step
    i = np.arange(n)[None, :]
    return csr_matrix(np.maximum(0, np.minimum(i+1, starts+step) - np.maximum(i, starts))/step, dtype="f")


def area(a, w, h):
    return (weights(a.shape[1], w) @ (weights(a.shape[0], h) @ a).T).T


def load(path, w, h):
    with Image.open(path) as image:
        if image.mode != "RGBA" or image.size != (w,h):
            raise ValueError(path)
        return np.asarray(image)


def compress(data):
    blob = zlib.compress(data.tobytes(), level=9, wbits=-15)
    assert zlib.decompress(blob, wbits=-15) == data.tobytes()
    return blob


def layers(root, name, frame, pose, w, h, size):
    path = f"{name}/{frame:04}.png"
    body, fixed, mask = [load(root / p, *size) for p in ("body/"+path, "fixed/"+path, pose["occlusionMask"])]
    m = mask[:, :, 3]
    if body[:, :, 0].any() or (name != "work" and m.any()) or np.any((m != 0) & (m != fixed[:, :, 3])):
        raise ValueError(f"Unexpected body or mask channels in {path}")

    def down(x):
        return area(np.pad(x, ((52, 0), (0, 0))), w, h)

    # Resolve the screen tag on the original 2x grid before filtering. Eye and
    # screen supports must still be disjoint after integration.
    f = fixed[:, :, 3].astype("f") / 255
    b = body[:, :, 3].astype("f") / 255 * (1-f)
    a, t = down(f), down(b)
    screen = down(m.astype("f")) > 0
    if np.any(screen & (down(f*(m == 0)) > 0)):
        raise ValueError(f"Eyes and screen mixed in {path}")
    # Average visible contributions, then undo occlusion once. Do not premultiply
    # or quantize the two neutral lighting channels with an image codec.
    body_a = byte(255 * straight(t, 1-a))
    fixed_a = byte(255*a)
    shade = [byte(straight(down(body[:, :, j]*b), t)) for j in (1, 2)]
    rgb = [byte(srgb(straight(down(LINEAR[fixed[:, :, j]]*f), a))*255) for j in range(3)]
    for channel in shade:
        channel[body_a == 0] = 0
    for channel in rgb:
        channel[fixed_a == 0] = 0
    planes = np.stack([*shade, body_a, *rgb, fixed_a, np.where(screen, fixed_a, 0)]).ravel()
    delta = np.diff(planes, prepend=np.uint8(0))
    assert np.array_equal(np.cumsum(delta, dtype=np.uint8), planes)
    return compress(delta)


def inverse(pose, size, w, h):
    # Inverse pose from release pixel centres to normalized patch coordinates.
    # The patch pivot is [256,128] on 512². Only the output has top bleed.
    x, y = pose["position"]
    sx, sy = pose["scale"]
    c, s = math.cos(pose["rotation"]), math.sin(pose["rotation"])
    dx, dy = size[0]/w, (size[1]+26)/h
    u, v = dx/2-x, dy/2-y-26
    return (c*dx/(512*sx), s*dy/(512*sx), .5+(u*c+v*s)/(512*sx),
            -s*dx/(512*sy), c*dy/(512*sy), .25+(v*c-u*s)/(512*sy))


def bundle(magic, w, h, records, scale=0, swap=0, canvas=(0, 0), palette=b""):
    header = struct.pack("<4s3H2B2H", magic, w, h, len(records), scale, swap, *canvas) + palette
    offsets = [len(header)+4*(len(records)+1)]
    for block in records:
        offsets.append(offsets[-1]+len(block))
    return header + struct.pack(f"<{len(offsets)}I", *offsets) + b"".join(records)


def samples(name, count):
    if name == "nap":
        # Retain the exact opening hold, the rapid wake-up and the blink.
        return [0, *range(1, 125, 3), *range(125, 145), *range(145, count, 2)]
    return list(range(0, count, 2))


def animation(root, name, clip, time, factor, views):
    size = clip["canvas"]
    w, h = WIDTH, round(WIDTH*(size[1]+26)/size[0])
    assert clip["bleed"] == [26, 0, 0, 0] and size == time["canvas"]
    assert len(clip["frames"]) == time["count"] == len(time["durationMs"])
    assert sum(time["durationMs"]) == time["totalMs"]
    swap = int(clip.get("fixedOverFrontMaskFor", 0))
    records = []
    ids = samples(name, time["count"])
    for i, end in zip(ids, ids[1:]+[time["count"]]):
        pose = clip["frames"][i]
        delay = sum(time["durationMs"][i:end])
        fields = struct.pack("<4H6f", delay, i, views[pose["angle"]], round(pose["visibility"]*65535),
                             *inverse(pose, size, w, h))
        records.append(fields + layers(root, name, i, pose, w, h, [2*n for n in size]))
    return bundle(b"PMA1", w, h, records, factor, swap, size)


def patch(path, w, h):
    data = load(path, 512, 512)
    alpha = data[:, :, 3].astype("f") / 255
    channels = [area(LINEAR[data[:, :, j]]*alpha, w, h) for j in range(3)]
    return np.stack([*channels, area(alpha, w, h)], -1)


def features(v):
    # Train only the accessory palette. Measure the light and dark composites
    # together so antialiased edges are not biased toward either background.
    return np.hstack([srgb(v[:, :3]), srgb(v[:, :3]+(1-v[:, 3:])), 2*v[:, 3:]])


def palette(pixels):
    colors = np.zeros((256,4), "f")
    rng = np.random.default_rng(42)
    # Reserve transparent black and keep opaque pixels exactly opaque.
    for start, end, group in ((1, 151, pixels[pixels[:, 3] < .999]), (151, 256, pixels[pixels[:, 3] >= .999])):
        if not len(group):
            continue
        x = group[rng.choice(len(group), min(len(group), 60000), replace=False)]
        points = features(x)
        c = colors[start:end]
        c[:] = x[rng.choice(len(x), len(c))]
        for _ in range(12):
            ids = cKDTree(features(c)).query(points)[1]
            counts = np.bincount(ids, minlength=len(c))
            for j in range(4):
                sums = np.bincount(ids, weights=x[:, j], minlength=len(c))
                np.divide(sums, counts, out=c[:, j], where=counts > 0)
    colors[151:, 3] = 1
    rgba = byte(np.column_stack((srgb(straight(colors[:, :3], colors[:, 3:])), colors[:, 3]))*255)
    v = rgba.astype("f")/255
    v[:, :3] = LINEAR[rgba[:, :3]] * v[:, 3:]
    return rgba.tobytes(), cKDTree(features(v[:151])), cKDTree(features(v[151:]))


def ornament(root, bank, views, w, h):
    # Only the active ornament is loaded. A view is independent of colour,
    # animation timing and placement. A missing rear plane is transparent.
    images = []
    for key in views:
        for layer in ("back", "front"):
            image = patch(root / bank[key][layer], w, h) if layer in bank[key] else np.zeros((h, w, 4), "f")
            covered = image[:, :, 3] > 0
            images.append((covered, image[covered]))
    table, edges, solid = palette(np.concatenate([x for _, x in images]))
    records = []
    planes = np.empty((2,h,w), "u1")
    for i in range(0, len(images), 2):
        planes.fill(0)
        for plane, (covered, pixels) in zip(planes, images[i:i+2]):
            if not len(pixels):
                continue
            opaque = pixels[:, 3] >= .999
            ids = np.empty(len(pixels), "u1")
            ids[opaque] = 151 + solid.query(features(pixels[opaque]))[1]
            ids[~opaque] = edges.query(features(pixels[~opaque]))[1]
            plane[covered] = ids
        records.append(compress(planes))
    return bundle(b"PMO1", w, h, records, palette=table)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--only", help="rebuild a single action or ornament-N")
    args = parser.parse_args()
    root = args.source
    if args.output.resolve().is_relative_to(root.resolve()):
        raise ValueError("output must be outside the read-only source")
    doc = json.loads((root / "tracks.json").read_text())
    times = json.loads((root / "phase2-timing.json").read_text())["tracks"]
    assert doc["version"] == "1.1" and doc["fixedScale"] == 8
    assert doc["patch"] == {"size": [512,512], "pivot": [256,128]}
    assert doc["animations"]["work"]["fixedOverFrontMaskFor"] == "7"
    clips = doc["animations"]
    # Stable view vocabulary, independent of JSON order. Further actions
    # reference these angles in their tracks, never extend each bank silently.
    views = [f"{name}-{i:04}" for name, count in (("ponder", 168), ("work", 96), ("nap", 192))
             for i in samples(name, count)]
    views = {key: index for index, key in enumerate(views)}
    args.output.mkdir(exist_ok=True, parents=True)
    names = list(clips) + ["ornament-"+key for key in doc["ornaments"]]
    for name in [args.only] if args.only else names:
        if name not in names:
            parser.error(f"Unknown entry {name}")
        if name in clips:
            data = animation(root, name, clips[name], times[name], doc["fixedScale"], views)
        else:
            key = name.removeprefix("ornament-")
            size = (184, 128) if key in ("1", "7", "8") else (144, 96)
            data = ornament(root, doc["ornaments"][key], views, *size)
        (args.output / (name+".pma")).write_bytes(data)
        print(name, len(data), flush=True)


if __name__ == "__main__":
    main()
